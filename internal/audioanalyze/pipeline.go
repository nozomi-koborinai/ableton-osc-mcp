package audioanalyze

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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
	// of three bands. It costs more than the rest, so it is opt-in.
	Deep        bool
	DownbeatSec float64 // time of a bar line, from the start of the window, when it is known
	DownbeatSet bool    // DownbeatSec was given (zero is a bar line like any other)
}

// windowFrames picks the frames of [StartSec, EndSec) out of a source. It
// returns the window actually used, or a zero window when none was asked for.
func windowFrames(src *audioSource, opts Options) (from, to int, window [2]float64, err error) {
	if opts.StartSec == 0 && opts.EndSec == 0 {
		return 0, src.frames, window, nil
	}
	if opts.StartSec < 0 || opts.EndSec < 0 {
		return 0, 0, window, errors.New("start_sec and end_sec must be >= 0")
	}
	if opts.EndSec != 0 && opts.EndSec <= opts.StartSec {
		return 0, 0, window, errors.New("end_sec must be greater than start_sec")
	}
	rate := float64(src.sampleRate)
	total := float64(src.frames) / rate
	if opts.StartSec >= total {
		return 0, 0, window, fmt.Errorf("start_sec %.2f is past the end of the audio (%.2f s)", opts.StartSec, total)
	}
	end := opts.EndSec
	if end == 0 || end > total {
		end = total
	}
	if end-opts.StartSec < MinWindowSec {
		return 0, 0, window, errors.New("analysis window must be at least 1 second")
	}
	return int(opts.StartSec * rate), min(int(end*rate), src.frames), [2]float64{opts.StartSec, end}, nil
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

// ProbeDuration reads the headers of a local WAV or AIFF file and returns its
// length in seconds, without decoding any audio.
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
	src, err := openFileSource(f, maxFileBytes+1)
	if err != nil {
		return 0, err
	}
	if src.sampleRate <= 0 {
		return 0, errors.New("no audio samples decoded")
	}
	return float64(src.frames) / float64(src.sampleRate), nil
}

// AnalyzeFile analyzes a local WAV or AIFF file already present on disk. It never
// downloads or writes audio; callers must supply audio they have rights to use.
// It stops early when ctx is done.
func AnalyzeFile(ctx context.Context, path string, opts Options) (Result, error) {
	abs, src, f, err := openAnalysisFile(path)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = f.Close() }()

	out, err := analyzeSource(ctx, src, opts)
	if err != nil {
		return Result{}, err
	}
	out.Path = abs
	out.Note = "Local-file analysis only. No download, transcription, or melody/note extraction — use onsets, rms_per_beat, band_balance, sections, and match_axes for placement decisions."
	return out, nil
}

// MeasureMixFile measures only the mix profile of [startSec, endSec) of a
// local file: the same MixProfile AnalyzeFile reports, without the rest.
func MeasureMixFile(ctx context.Context, path string, startSec, endSec float64) (MixProfile, error) {
	_, src, f, err := openAnalysisFile(path)
	if err != nil {
		return MixProfile{}, err
	}
	defer func() { _ = f.Close() }()
	from, to, _, err := windowFrames(src, Options{StartSec: startSec, EndSec: endSec})
	if err != nil {
		return MixProfile{}, err
	}
	audio, err := src.decode(ctx, from, to, false)
	if err != nil {
		return MixProfile{}, err
	}
	return measureMixCtx(ctx, audio.left, audio.right, audio.sampleRate, audio.channels)
}

func openAnalysisFile(path string) (string, *audioSource, *os.File, error) {
	abs, err := validateLocalAudioPath(path)
	if err != nil {
		return "", nil, nil, err
	}

	info, err := os.Stat(abs)
	if err != nil {
		return "", nil, nil, fmt.Errorf("stat audio file: %w", err)
	}
	if info.IsDir() {
		return "", nil, nil, errors.New("path must be a file")
	}
	if info.Size() <= 0 {
		return "", nil, nil, errors.New("audio file is empty")
	}
	if info.Size() > maxFileBytes {
		return "", nil, nil, fmt.Errorf("audio file too large (%d bytes); max is %d", info.Size(), maxFileBytes)
	}

	f, err := os.Open(abs)
	if err != nil {
		return "", nil, nil, fmt.Errorf("open audio file: %w", err)
	}
	src, err := openFileSource(f, maxFileBytes+1)
	if err == nil && src.sampleRate <= 0 {
		err = errors.New("no audio samples decoded")
	}
	if err != nil {
		_ = f.Close()
		return "", nil, nil, err
	}
	return abs, src, f, nil
}

// analyzeBytes decodes WAV or AIFF audio from b and computes sampling- and
// mix-oriented metadata. Path and Note are left for the caller to fill in.
func analyzeBytes(ctx context.Context, b []byte, opts Options) (Result, error) {
	src, err := openBytesSource(b[:min(len(b), maxFileBytes+1)])
	if err != nil {
		return Result{}, err
	}
	if src.sampleRate <= 0 {
		return Result{}, errors.New("no audio samples decoded")
	}
	return analyzeSource(ctx, src, opts)
}

func analyzeSource(ctx context.Context, src *audioSource, opts Options) (Result, error) {
	from, to, window, err := windowFrames(src, opts)
	if err != nil {
		return Result{}, err
	}
	if opts.DownbeatSet {
		if !opts.Deep {
			return Result{}, errors.New("downbeat_sec only means something with deep=true")
		}
		total := float64(to-from) / float64(src.sampleRate)
		if opts.DownbeatSec < 0 || opts.DownbeatSec >= total {
			return Result{}, fmt.Errorf("downbeat_sec %.2f is outside the analyzed audio (%.2f s)", opts.DownbeatSec, total)
		}
		if opts.DownbeatSec >= deepMaxSec {
			return Result{}, fmt.Errorf("downbeat_sec %.2f is beyond the %d s the deep analysis reads; move the window there with start_sec and give the downbeat from its start", opts.DownbeatSec, deepMaxSec)
		}
	}
	audio, err := src.decode(ctx, from, to, true)
	if err != nil {
		return Result{}, err
	}
	projectTempo := opts.ProjectTempo
	mono := audio.mono
	sampleRate := audio.sampleRate
	channels := audio.channels

	duration := float64(len(mono)) / float64(sampleRate)
	analyze := mono
	if len(analyze) > maxAnalyzeSamples {
		analyze = analyze[:maxAnalyzeSamples]
	}

	// Independent measurements run side by side.
	var (
		peak, rms, width, bpm, confidence float64
		onsetList                         []Onset
		spec                              *spectrum
		mix                               MixProfile
		deep                              deepInput
		errSpec, errMix, errDeep          error
	)
	tasks := []func(){
		func() {
			spec, errSpec = computeSpectrum(ctx, mono, sampleRate, spectrumNeeds{centroid: true, bands: true})
		},
		func() { mix, errMix = measureMixCtx(ctx, audio.left, audio.right, sampleRate, channels) },
		func() { peak, rms = levels(mono) },
		func() { width = stereoWidth(audio.left, audio.right, channels) },
		func() {
			env := energyEnvelope(analyze, envelopeHop)
			bpm, confidence = estimateBPMFrom(env, len(analyze), sampleRate)
			onsetList = detectOnsetsFrom(env, sampleRate)
		},
	}
	if opts.Deep {
		tasks = append(tasks, func() { deep, errDeep = prepareDeep(ctx, mono, sampleRate) })
	}
	concurrently(tasks...)
	if err := errors.Join(errSpec, errMix, errDeep, ctx.Err()); err != nil {
		return Result{}, cmp.Or(ctx.Err(), err)
	}

	onsets := len(onsetList)
	warpMode := "beats"
	if duration >= 8 || onsets < 8 {
		warpMode = "complex"
	}

	out := Result{
		Format:            src.format,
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
	frames := spec.framesIn(len(analyze))
	tuning := spec.tuning(frames)
	out.Tuning = &tuning
	correction := tuning.correction()

	// Sections read untuned chroma over everything; key, chords and the
	// downbeat read tuned chroma over their own stretch.
	tunedFrames := frames
	if opts.Deep {
		tunedFrames = max(frames, spec.framesIn(deep.n))
	}
	plain := spec.chroma(spec.frames, 0, keyMinFreq, keyMaxFreq)
	tuned := plain
	if correction != 0 {
		tuned = spec.chroma(tunedFrames, correction, keyMinFreq, keyMaxFreq)
	}

	key, keyOK := keyOf(sumChroma(tuned[:frames]))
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

	var (
		chords   []ChordSegment
		summary  string
		chordsOK bool
		sections []Section
		sectOK   bool
		deepOut  Result
	)
	concurrently(
		func() {
			if opts.Deep {
				deepOut.DeepNote, errDeep = analyzeDeep(ctx, &deepOut, spec, tuned, deep, sampleRate, opts, bpm, correction, key, keyOK)
			}
		},
		func() { chords, summary, chordsOK = chordsOf(tuned[:frames], sampleRate) },
		// Structure uses the full decoded audio (URL sources are already capped at
		// fetch time), so local files get whole-track sections.
		func() { sections, sectOK = sectionsOf(plain, sampleRate) },
	)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if errDeep != nil {
		return Result{}, errDeep
	}
	if chordsOK {
		out.ChordProgression = chords
		out.ChordSummary = summary
	}
	out.Grid, out.Harmony, out.DrumGrid, out.DeepNote = deepOut.Grid, deepOut.Harmony, deepOut.DrumGrid, deepOut.DeepNote
	if sectOK {
		out.Sections = sections
	}
	out.BrightnessHz = round1(spec.meanCentroid())
	out.CrestFactorDB = round2(crestOf(peak, rms))
	out.StereoWidth = round2(width)
	bands := BandBalance{}
	if b, ok := spec.bandBalance(frames); ok {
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
	out.MatchAxes = buildMatchAxes(out.RhythmDensity, bands, out.StereoWidth, out.CrestFactorDB)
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
	peak, sumSq := peakAndEnergy(samples)
	return peak, math.Sqrt(sumSq / float64(len(samples)))
}

// peakAndEnergy returns the largest |sample| and the sum of squares, summed
// in fixed chunks so that the result is the same on any number of cores.
func peakAndEnergy(x []float64) (peak, sumSq float64) {
	const chunk = 1 << 16
	parts := make([][2]float64, chunkCount(len(x), chunk))
	_ = parallelChunks(background, len(x), chunk, noScratch, func(_ struct{}, c, from, to int) {
		parts[c] = [2]float64{absMax(x[from:to]), sumSquares(x[from:to])}
	})
	for _, p := range parts {
		peak = max(peak, p[0])
		sumSq += p[1]
	}
	return peak, sumSq
}

func sumSquares(x []float64) float64 {
	var s0, s1, s2, s3 float64
	for len(x) >= 4 {
		v := (*[4]float64)(x)
		s0 += v[0] * v[0]
		s1 += v[1] * v[1]
		s2 += v[2] * v[2]
		s3 += v[3] * v[3]
		x = x[4:]
	}
	for _, v := range x {
		s0 += v * v
	}
	return (s0 + s1) + (s2 + s3)
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
