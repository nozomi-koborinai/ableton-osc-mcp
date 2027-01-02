package audioanalyze

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// MaxAnalyzeSec is the longest stretch of audio one analysis reads. Samples
// are streamed, so 20 minutes take about 70 MiB and a second at 44.1 kHz, and
// about 160 MiB and four seconds at 192 kHz. A URL source holds its 16-bit
// stream as well, another 200 MiB.
const MaxAnalyzeSec = 20 * 60

// maxFullRate is the highest sample rate that gets all of MaxAnalyzeSec.
// Above it the limit shrinks, so that no analysis reads more samples.
const maxFullRate = 192000

// ErrTooLong marks audio longer than one analysis reads.
var ErrTooLong = errors.New("audio too long to analyze at once")

// maxAnalyzeSec is the longest stretch analyzed at sampleRate.
func maxAnalyzeSec(sampleRate int) int {
	if sampleRate <= maxFullRate {
		return MaxAnalyzeSec
	}
	return max(1, int(int64(MaxAnalyzeSec)*maxFullRate/int64(sampleRate)))
}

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

func checkWindow(opts Options) error {
	if opts.StartSec < 0 || opts.EndSec < 0 {
		return errors.New("start_sec and end_sec must be >= 0")
	}
	if opts.EndSec != 0 && opts.EndSec <= opts.StartSec {
		return errors.New("end_sec must be greater than start_sec")
	}
	return nil
}

// windowFrames picks the frames of [StartSec, EndSec) out of a source. It
// returns the window actually used, or a zero window when none was asked for.
func windowFrames(src *audioSource, opts Options) (from, to int, window [2]float64, err error) {
	if opts.StartSec == 0 && opts.EndSec == 0 {
		return 0, src.frames, window, nil
	}
	if err := checkWindow(opts); err != nil {
		return 0, 0, window, err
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

// analysisFrames is windowFrames held to the longest stretch one analysis reads.
func analysisFrames(src *audioSource, opts Options) (from, to int, window [2]float64, err error) {
	from, to, window, err = windowFrames(src, opts)
	if err != nil {
		return 0, 0, window, err
	}
	if limit := maxAnalyzeSec(src.sampleRate); to-from > limit*src.sampleRate {
		asked := float64(to-from) / float64(src.sampleRate)
		return 0, 0, window, fmt.Errorf("%w: %s s asked for, at most %d s at %d Hz; choose a part with start_sec and end_sec",
			ErrTooLong, secondsUp(asked), limit, src.sampleRate)
	}
	return from, to, window, nil
}

// seconds writes a time without trailing zeros.
func seconds(sec float64) string { return strconv.FormatFloat(sec, 'f', -1, 64) }

// secondsUp writes a duration rounded up to a tenth, so that it never reads
// as the limit it exceeds.
func secondsUp(sec float64) string { return seconds(math.Ceil(sec*10-1e-9) / 10) }

// Truncation says that a list in a Result holds only its first entries.
type Truncation struct {
	Field    string  `json:"field" jsonschema:"The list that was cut short"`
	Shown    int     `json:"shown"`
	Total    int     `json:"total" jsonschema:"Entries found over the whole analyzed audio"`
	UntilSec float64 `json:"until_sec" jsonschema:"Time of the first entry left out; pass it as start_sec (plus range_start_sec) to see the rest"`
}

// capList keeps the first limit entries of a list and records the cut.
func capList[T any](cuts []Truncation, field string, list []T, limit int, at func(T) float64) ([]T, []Truncation) {
	if len(list) <= limit {
		return list, cuts
	}
	return list[:limit:limit], append(cuts, Truncation{Field: field, Shown: limit, Total: len(list), UntilSec: at(list[limit])})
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
	OnsetCount        int               `json:"onset_count" jsonschema:"All onsets in the analyzed audio, also those left out of onsets"`
	Onsets            []Onset           `json:"onsets,omitempty"`
	RhythmDensity     float64           `json:"rhythm_density,omitempty" jsonschema:"Onsets per bar at estimated BPM over the whole analyzed audio"`
	RMSPerBeat        []float64         `json:"rms_per_beat,omitempty" jsonschema:"RMS level per beat over the whole analyzed audio, for chop/energy decisions"`
	RMSBeatsPerPoint  int               `json:"rms_beats_per_point,omitempty" jsonschema:"Set on long audio: each rms_per_beat value spans this many beats. Without it, one beat each"`
	Truncated         []Truncation      `json:"truncated,omitempty" jsonschema:"Lists that show only their beginning. Counts and aggregates still cover everything"`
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
	DeepAnalyzedSec   float64           `json:"deep_analyzed_sec,omitempty" jsonschema:"Seconds from the start of the analyzed audio that grid, harmony and drum_grid describe"`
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
	SourceTruncated   bool              `json:"source_truncated,omitempty" jsonschema:"The URL source goes on past range_end_sec, where the length limit of one analysis cut it"`
	MixProfile        *MixProfile       `json:"mix_profile,omitempty"`
	LengthBarsAtBPM   float64           `json:"length_bars_at_project_tempo,omitempty"`
	Note              string            `json:"note"`
}

// ProbeDuration reads the headers of a local WAV or AIFF file of any size and
// returns its length in seconds, without decoding any audio.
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
	src, err := openFileSource(f)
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
	from, to, _, err := analysisFrames(src, Options{StartSec: startSec, EndSec: endSec})
	if err != nil {
		return MixProfile{}, err
	}
	return measureMixCtx(ctx, src.signal(from, to), src.sampleRate, nil)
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

	f, err := os.Open(abs)
	if err != nil {
		return "", nil, nil, fmt.Errorf("open audio file: %w", err)
	}
	src, err := openFileSource(f)
	if err == nil && src.sampleRate <= 0 {
		err = errors.New("no audio samples decoded")
	}
	if err != nil {
		_ = f.Close()
		return "", nil, nil, err
	}
	return abs, src, f, nil
}

// analyzeSource computes sampling- and mix-oriented metadata. Path and Note
// are left for the caller to fill in.
func analyzeSource(ctx context.Context, src *audioSource, opts Options) (Result, error) {
	from, to, window, err := analysisFrames(src, opts)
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
	sig := src.signal(from, to)
	projectTempo := opts.ProjectTempo
	sampleRate := src.sampleRate
	channels := src.channels
	duration := float64(sig.n) / float64(sampleRate)

	// Independent measurements run side by side, each reading the samples it
	// needs from the source.
	var (
		sc                                *scanResult
		bpm, confidence                   float64
		onsetList                         []Onset
		mix                               MixProfile
		deep                              deepInput
		errSpec, errMix, errDeep, errScan error
		errTempo                          error
	)
	// Musical measurements read the downmix at one fixed rate.
	music := sig.atAnalysisRate(sampleRate)
	spec, specWork := newSpectrum(music.n, analysisRate, spectrumNeeds{centroid: true, bands: true})
	work := []*consumer{specWork}
	var env []float64
	if music != sig {
		var c *consumer
		env, c = newEnvelope(music.n)
		work = append(work, c)
	}
	var finishDeep func(context.Context) (deepInput, error)
	if opts.Deep {
		var cs []*consumer
		cs, finishDeep = newDeepInput(music.n, analysisRate)
		work = append(work, cs...)
	}
	rhythm := func() {
		bpm, confidence, errTempo = estimateBPMFrom(ctx, env, music.n, analysisRate)
		onsetList = detectOnsetsFrom(env, analysisRate)
	}
	scanned := make(chan struct{})
	concurrently(
		func() {
			if errSpec = sweep(ctx, music, work...); errSpec != nil {
				return
			}
			var tasks []func()
			if music != sig {
				tasks = append(tasks, rhythm)
			}
			if finishDeep != nil {
				tasks = append(tasks, func() { deep, errDeep = finishDeep(ctx) })
			}
			concurrently(tasks...)
		},
		func() {
			mix, errMix = measureMixCtx(ctx, sig, sampleRate, func() (*scanResult, error) {
				<-scanned
				return sc, errScan
			})
		},
		func() {
			sc, errScan = scan(ctx, sig, true, music == sig)
			close(scanned)
			if errScan == nil && music == sig {
				env = sc.envelope
				rhythm()
			}
		},
	)
	if err := cmp.Or(ctx.Err(), errSpec, errMix, errDeep, errScan, errTempo); err != nil {
		return Result{}, err
	}
	peak, rms := sc.peak, sc.rms()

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
	frames := spec.frames
	tuning := spec.tuning(frames)
	out.Tuning = &tuning
	correction := tuning.correction()

	// Sections read untuned chroma; key, chords and the downbeat read tuned chroma.
	plain := spec.chroma(frames, 0, keyMinFreq, keyMaxFreq)
	tuned := plain
	if correction != 0 {
		tuned = spec.chroma(frames, correction, keyMinFreq, keyMaxFreq)
	}

	key, keyOK := keyOf(sumChroma(tuned))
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
		rmsList  []float64
		rmsGroup int
		errRMS   error
	)
	beatBPM := bpm
	if beatBPM <= 0 {
		beatBPM = projectTempo
	}
	concurrently(
		func() {
			if opts.Deep {
				deepOut.DeepNote, errDeep = analyzeDeep(ctx, &deepOut, spec, tuned, deep, analysisRate, opts, bpm, correction, key, keyOK)
			}
		},
		func() { chords, summary, chordsOK = chordsOf(tuned, analysisRate) },
		func() { sections, sectOK = sectionsOf(plain, analysisRate) },
		func() { rmsList, rmsGroup, errRMS = rmsEnvelope(ctx, sig, sampleRate, beatBPM) },
	)
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if err := cmp.Or(errDeep, errRMS); err != nil {
		return Result{}, err
	}
	onsetList, out.Truncated = capList(out.Truncated, "onsets", onsetList, maxOnsets, func(o Onset) float64 { return o.Sec })
	if chordsOK {
		out.ChordProgression, out.Truncated = capList(out.Truncated, "chord_progression", chords, maxChordsListed, func(c ChordSegment) float64 { return c.StartSec })
		out.ChordSummary = summary
	}
	out.Grid, out.Harmony, out.DrumGrid, out.DeepNote = deepOut.Grid, deepOut.Harmony, deepOut.DrumGrid, deepOut.DeepNote
	if opts.Deep {
		out.DeepAnalyzedSec = round2(float64(deep.n) / analysisRate)
		if deep.n < music.n {
			out.DeepNote = strings.TrimSpace(fmt.Sprintf("Deep analysis covers only the first %d s of %s s; tempo, tuning and key come from the whole audio. Choose another part with start_sec and end_sec. ", deepMaxSec, secondsUp(duration)) + out.DeepNote)
		}
	}
	if sectOK {
		out.Sections = sections
	}
	out.BrightnessHz = round1(spec.meanCentroid())
	out.CrestFactorDB = round2(crestOf(peak, rms))
	out.StereoWidth = round2(sc.stereoWidth())
	bands := BandBalance{}
	if b, ok := spec.bandBalance(); ok {
		bands = b
		out.BandBalance = &b
	}
	if beatBPM > 0 {
		for i := range onsetList {
			onsetList[i].Beat = round2(onsetList[i].Sec * beatBPM / 60.0)
		}
		out.RMSPerBeat = rmsList
		if rmsGroup > 1 {
			out.RMSBeatsPerPoint = rmsGroup
		}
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

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
