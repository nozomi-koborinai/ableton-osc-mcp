package audioanalyze

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxFileBytes      = 80 << 20 // 80 MiB
	maxAnalyzeSamples = 44100 * 60
)

// MinWindowSec is the shortest stretch of audio worth analyzing. Callers that
// decide the window themselves (a recording of N bars) should check against it
// before doing the work.
const MinWindowSec = 1.0

// Options narrows and annotates one analysis run.
type Options struct {
	ProjectTempo float64 // project BPM for length_bars_at_project_tempo; 0 when unknown
	StartSec     float64 // window start in seconds; 0 means from the beginning
	EndSec       float64 // window end in seconds; 0 means to the end
	// Deep adds what one takes from a reference track: a beat and bar grid,
	// chords on that grid with their bass, degree and loop, and the drum pattern
	// of three bands. It costs seconds, so a mix measurement does not ask for it.
	Deep        bool
	DownbeatSec float64 // time of a bar line, from the start of the window, when it is known
	DownbeatSet bool    // DownbeatSec was given (zero is a bar line like any other)
}

// applyWindow cuts the decoded audio down to [StartSec, EndSec). It returns the
// window actually used, or a zero window when none was asked for.
func applyWindow(audio wavAudio, opts Options) (wavAudio, [2]float64, error) {
	if opts.StartSec == 0 && opts.EndSec == 0 {
		return audio, [2]float64{}, nil
	}
	if opts.StartSec < 0 || opts.EndSec < 0 {
		return wavAudio{}, [2]float64{}, errors.New("start_sec and end_sec must be >= 0")
	}
	if opts.EndSec != 0 && opts.EndSec <= opts.StartSec {
		return wavAudio{}, [2]float64{}, errors.New("end_sec must be greater than start_sec")
	}
	total := float64(len(audio.mono)) / float64(audio.sampleRate)
	if opts.StartSec >= total {
		return wavAudio{}, [2]float64{}, fmt.Errorf("start_sec %.2f is past the end of the audio (%.2f s)", opts.StartSec, total)
	}
	end := opts.EndSec
	if end == 0 || end > total {
		end = total
	}
	if end-opts.StartSec < MinWindowSec {
		return wavAudio{}, [2]float64{}, errors.New("analysis window must be at least 1 second")
	}
	from := int(opts.StartSec * float64(audio.sampleRate))
	to := int(end * float64(audio.sampleRate))
	if to > len(audio.mono) {
		to = len(audio.mono)
	}
	audio.mono = audio.mono[from:to]
	audio.left = audio.left[from:to]
	audio.right = audio.right[from:to]
	return audio, [2]float64{opts.StartSec, end}, nil
}

type Result struct {
	Path              string            `json:"path"`
	Format            string            `json:"format"`
	DurationSec       float64           `json:"duration_sec"`
	SampleRate        int               `json:"sample_rate"`
	Channels          int               `json:"channels"`
	PeakLevel         float64           `json:"peak_level"`
	RMSLevel          float64           `json:"rms_level"`
	EstimatedBPM      float64           `json:"estimated_bpm"`
	BPMConfidence     float64           `json:"bpm_confidence"`
	BPMAlternatives   []TempoHypothesis `json:"bpm_alternatives,omitempty"`
	OnsetCount        int               `json:"onset_count"`
	Onsets            []Onset           `json:"onsets,omitempty"`
	RhythmDensity     float64           `json:"rhythm_density,omitempty" jsonschema:"Onsets per bar at estimated BPM"`
	RMSPerBeat        []float64         `json:"rms_per_beat,omitempty" jsonschema:"RMS level per beat for chop/energy decisions"`
	BandBalance       *BandBalance      `json:"band_balance,omitempty"`
	SuggestedWarpMode string            `json:"suggested_warp_mode"`
	Key               string            `json:"key,omitempty"`
	Scale             string            `json:"scale,omitempty"`
	KeyConfidence     float64           `json:"key_confidence,omitempty"`
	KeyAlternatives   []KeyHypothesis   `json:"key_alternatives,omitempty"`
	Tuning            *Tuning           `json:"tuning,omitempty"`
	Grid              *BeatGrid         `json:"grid,omitempty"`
	Harmony           *Harmony          `json:"harmony,omitempty"`
	DrumGrid          *DrumGrid         `json:"drum_grid,omitempty"`
	DeepNote          string            `json:"deep_note,omitempty"`
	ChordProgression  []ChordSegment    `json:"chord_progression,omitempty"`
	ChordSummary      string            `json:"chord_summary,omitempty"`
	Sections          []Section         `json:"sections,omitempty"`
	MatchAxes         []MatchAxis       `json:"match_axes,omitempty" jsonschema:"Three production axes to match when referencing this audio"`
	BrightnessHz      float64           `json:"brightness_hz,omitempty"`
	CrestFactorDB     float64           `json:"crest_factor_db,omitempty"`
	StereoWidth       float64           `json:"stereo_width"`
	RangeStartSec     float64           `json:"range_start_sec,omitempty" jsonschema:"Set when a window was requested; everything reported describes the window"`
	RangeEndSec       float64           `json:"range_end_sec,omitempty"`
	MixProfile        *MixProfile       `json:"mix_profile,omitempty"`
	LengthBarsAtBPM   float64           `json:"length_bars_at_project_tempo,omitempty"`
	Note              string            `json:"note"`
}

// ProbeDuration decodes a local WAV or AIFF file and returns its length in
// seconds, without running any analysis.
func ProbeDuration(path string) (float64, error) {
	abs, err := validateLocalAudioPath(path)
	if err != nil {
		return 0, err
	}
	f, err := os.Open(abs)
	if err != nil {
		return 0, fmt.Errorf("open audio file: %w", err)
	}
	defer func() { _ = f.Close() }()
	audio, _, err := loadAudio(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return 0, err
	}
	if audio.sampleRate <= 0 {
		return 0, errors.New("no audio samples decoded")
	}
	return float64(len(audio.mono)) / float64(audio.sampleRate), nil
}

// AnalyzeFile analyzes a local WAV or AIFF file already present on disk. It never
// downloads or writes audio; callers must supply audio they have rights to use.
func AnalyzeFile(path string, opts Options) (Result, error) {
	abs, err := validateLocalAudioPath(path)
	if err != nil {
		return Result{}, err
	}

	info, err := os.Stat(abs)
	if err != nil {
		return Result{}, fmt.Errorf("stat audio file: %w", err)
	}
	if info.IsDir() {
		return Result{}, errors.New("path must be a file")
	}
	if info.Size() <= 0 {
		return Result{}, errors.New("audio file is empty")
	}
	if info.Size() > maxFileBytes {
		return Result{}, fmt.Errorf("audio file too large (%d bytes); max is %d", info.Size(), maxFileBytes)
	}

	f, err := os.Open(abs)
	if err != nil {
		return Result{}, fmt.Errorf("open audio file: %w", err)
	}
	defer func() { _ = f.Close() }()

	out, err := analyzeStream(f, opts)
	if err != nil {
		return Result{}, err
	}
	out.Path = abs
	out.Note = "Local-file analysis only. No download, transcription, or melody/note extraction — use onsets, rms_per_beat, band_balance, sections, and match_axes for placement decisions."
	return out, nil
}

// analyzeStream decodes WAV or AIFF audio from r and computes sampling- and
// mix-oriented metadata. Path and Note are left for the caller to fill in.
func analyzeStream(r io.Reader, opts Options) (Result, error) {
	audio, format, err := loadAudio(io.LimitReader(r, maxFileBytes+1))
	if err != nil {
		return Result{}, err
	}
	if len(audio.mono) == 0 || audio.sampleRate <= 0 {
		return Result{}, errors.New("no audio samples decoded")
	}
	audio, window, err := applyWindow(audio, opts)
	if err != nil {
		return Result{}, err
	}
	if opts.DownbeatSet {
		if !opts.Deep {
			return Result{}, errors.New("downbeat_sec only means something with deep=true")
		}
		total := float64(len(audio.mono)) / float64(audio.sampleRate)
		if opts.DownbeatSec < 0 || opts.DownbeatSec >= total {
			return Result{}, fmt.Errorf("downbeat_sec %.2f is outside the analyzed audio (%.2f s)", opts.DownbeatSec, total)
		}
		if opts.DownbeatSec >= deepMaxSec {
			return Result{}, fmt.Errorf("downbeat_sec %.2f is beyond the %d s the deep analysis reads; move the window there with start_sec and give the downbeat from its start", opts.DownbeatSec, deepMaxSec)
		}
	}
	projectTempo := opts.ProjectTempo
	mono := audio.mono
	sampleRate := audio.sampleRate
	channels := audio.channels

	duration := float64(len(mono)) / float64(sampleRate)
	peak, rms := levels(mono)
	analyze := mono
	if len(analyze) > maxAnalyzeSamples {
		analyze = analyze[:maxAnalyzeSamples]
	}
	bpm, confidence := estimateBPM(analyze, sampleRate)
	onsetList := detectOnsets(analyze, sampleRate)
	onsets := len(onsetList)
	warpMode := "beats"
	if duration >= 8 || onsets < 8 {
		warpMode = "complex"
	}

	out := Result{
		Format:            format,
		DurationSec:       duration,
		SampleRate:        sampleRate,
		Channels:          channels,
		PeakLevel:         peak,
		RMSLevel:          rms,
		EstimatedBPM:      bpm,
		BPMConfidence:     confidence,
		BPMAlternatives:   bpmAlternatives(bpm, confidence),
		OnsetCount:        onsets,
		SuggestedWarpMode: warpMode,
	}
	tuning := estimateTuning(analyze, sampleRate)
	out.Tuning = &tuning
	key, keyOK := estimateKey(analyze, sampleRate, tuning.correction())
	if keyOK {
		out.Key = key.Tonic
		out.Scale = key.Scale
		out.KeyConfidence = key.Confidence
		alts := []KeyHypothesis{{
			Tonic: key.Tonic, Scale: key.Scale, Confidence: key.Confidence, Label: "primary",
		}}
		if key.AltTonic != "" {
			alts = append(alts, KeyHypothesis{
				Tonic: key.AltTonic, Scale: key.AltScale, Confidence: key.AltConfidence, Label: "alternative",
			})
		}
		out.KeyAlternatives = alts
	}
	if chords, summary, ok := estimateChords(analyze, sampleRate, tuning.correction()); ok {
		out.ChordProgression = chords
		out.ChordSummary = summary
	}
	if opts.Deep {
		out.DeepNote = analyzeDeep(&out, mono, sampleRate, opts, bpm, tuning.correction(), key, keyOK)
	}
	// Structure uses the full decoded audio (URL sources are already capped at
	// fetch time), so local files get whole-track sections.
	if sections, ok := estimateSections(mono, sampleRate); ok {
		out.Sections = sections
	}
	tex := estimateTexture(audio.mono, audio.left, audio.right, sampleRate, channels)
	out.BrightnessHz = tex.BrightnessHz
	out.CrestFactorDB = tex.CrestFactorDB
	out.StereoWidth = tex.StereoWidth
	bands := BandBalance{}
	if b, ok := estimateBandBalance(analyze, sampleRate); ok {
		bands = b
		out.BandBalance = &b
	}
	beatBPM := bpm
	if beatBPM <= 0 {
		beatBPM = projectTempo
	}
	if beatBPM > 0 {
		for i := range onsetList {
			onsetList[i].Beat = round2(onsetList[i].Sec * beatBPM / 60.0)
		}
		out.RMSPerBeat = rmsEnvelopePerBeat(analyze, sampleRate, beatBPM)
		out.RhythmDensity = rhythmDensityOnsetsPerBar(onsets, duration, beatBPM)
	}
	out.Onsets = onsetList
	out.MatchAxes = buildMatchAxes(out.RhythmDensity, bands, tex.StereoWidth, tex.CrestFactorDB)
	mix := measureMix(audio.left, audio.right, sampleRate, channels)
	out.MixProfile = &mix
	if window != ([2]float64{}) {
		out.RangeStartSec = round2(window[0])
		out.RangeEndSec = round2(window[1])
	}
	if projectTempo > 0 && duration > 0 {
		beats := duration * (projectTempo / 60)
		out.LengthBarsAtBPM = beats / 4
	}
	return out, nil
}

func validateLocalAudioPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("path is required")
	}
	lower := strings.ToLower(path)
	if strings.Contains(lower, "://") || strings.HasPrefix(lower, "//") {
		return "", errors.New("remote URLs are not supported; provide a local file path to audio you already have")
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("path must be absolute")
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".wav", ".aif", ".aiff":
	default:
		return "", errors.New("only local .wav, .aif, or .aiff files are supported")
	}
	return filepath.Clean(path), nil
}

func levels(samples []float64) (peak, rms float64) {
	if len(samples) == 0 {
		return 0, 0
	}
	var sumSq float64
	for _, s := range samples {
		a := math.Abs(s)
		if a > peak {
			peak = a
		}
		sumSq += s * s
	}
	rms = math.Sqrt(sumSq / float64(len(samples)))
	return peak, rms
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
