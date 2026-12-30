package recorder

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/audioanalyze"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/reference"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

const (
	MeasureTrackName   = "Measure"
	measureDefaultBars = 8
	measureMaxGroups   = 6
	measureSilenceDBFS = -80.0
	measureSquashedDB  = 8.0
)

// MeasureGroup selects tracks to solo together for an additional measurement pass.
type MeasureGroup struct {
	Name         string
	TrackIndices []int
}

// MeasuredGroup is the measured mix profile for one soloed track group.
type MeasuredGroup struct {
	Name         string
	TrackIndices []int
	LUFS         float64
	LevelVsMixDB float64
	Mix          audioanalyze.MixProfile
}

// MeasureRequest configures a Resampling mix measurement pass.
type MeasureRequest struct {
	SceneIndex    *int
	Bars          int
	Groups        []MeasureGroup
	KeepRecording bool
	// RefMix and RefBlend carry an already-blended reference profile (if any).
	RefMix   *audioanalyze.MixProfile
	RefBlend []reference.Weight
}

// MeasureResult summarizes the full-mix and per-group measurements.
type MeasureResult struct {
	Mix           audioanalyze.MixProfile
	Groups        []MeasuredGroup
	Reference     *reference.Comparison
	RecordedFiles []string
	DurationSec   float64
	Note          string
}

// MeasureDeps supplies recording, audio duration, and DSP analysis callbacks.
type MeasureDeps struct {
	Record   Deps
	Analyze  func(path string, opts audioanalyze.Options) (audioanalyze.Result, error)
	Duration func(path string) (float64, error)
}

func (d MeasureDeps) resolved() MeasureDeps {
	out := d
	out.Record = out.Record.resolved()
	if out.Analyze == nil {
		out.Analyze = audioanalyze.AnalyzeFile
	}
	if out.Duration == nil {
		out.Duration = audioanalyze.ProbeDuration
	}
	return out
}

// MeasureMix records Live's master output (and optional soloed track groups)
// and computes LUFS, peak, crest, 9-band spectrum, and optional reference deltas.
func MeasureMix(ctx context.Context, c *live.Client, deps MeasureDeps, req MeasureRequest) (MeasureResult, error) {
	deps = deps.resolved()
	bars := req.Bars
	if bars == 0 {
		bars = measureDefaultBars
	}
	if bars < 1 || bars > MaxBars {
		return MeasureResult{}, fmt.Errorf("bars must be between 1 and %d", MaxBars)
	}
	if req.SceneIndex != nil && *req.SceneIndex < 0 {
		return MeasureResult{}, errors.New("scene_index must be >= 0")
	}
	if len(req.Groups) > measureMaxGroups {
		return MeasureResult{}, fmt.Errorf("at most %d groups (each one is another real-time pass)", measureMaxGroups)
	}
	for _, g := range req.Groups {
		if strings.TrimSpace(g.Name) == "" || len(g.TrackIndices) == 0 {
			return MeasureResult{}, errors.New("every group needs a name and at least one track index")
		}
		for _, t := range g.TrackIndices {
			if t < 0 {
				return MeasureResult{}, errors.New("group track_indices must be >= 0")
			}
		}
	}
	if err := checkMeasureWindow(ctx, c, bars); err != nil {
		return MeasureResult{}, err
	}

	started := time.Now()
	out := MeasureResult{RecordedFiles: []string{}}
	pass := func(sceneIndex *int) (audioanalyze.MixProfile, error) {
		mix, path, err := measureOnePass(ctx, c, deps, sceneIndex, bars, req.KeepRecording)
		if path != "" {
			out.RecordedFiles = append(out.RecordedFiles, path)
		}
		return mix, err
	}

	mix, err := pass(req.SceneIndex)
	if err != nil {
		return MeasureResult{}, err
	}
	out.Mix = mix

	if len(req.Groups) > 0 {
		groups, err := measureGroups(ctx, c, req, pass)
		if err != nil {
			return MeasureResult{}, err
		}
		for i := range groups {
			groups[i].LevelVsMixDB = math.Round((groups[i].LUFS-mix.LUFSIntegrated)*100) / 100
		}
		out.Groups = groups
	}

	if req.RefMix != nil {
		comparison := reference.Compare(mix, *req.RefMix, req.RefBlend)
		out.Reference = &comparison
	}
	out.DurationSec = math.Round(time.Since(started).Seconds()*10) / 10
	out.Note = measureNote(mix)
	return out, nil
}

func checkMeasureWindow(ctx context.Context, c *live.Client, bars int) error {
	tempo, err := timing.Tempo(ctx, c)
	if err != nil {
		return err
	}
	beatsPerBar, err := timing.BeatsPerBar(ctx, c)
	if err != nil {
		return err
	}
	barSec := float64(beatsPerBar) * 60 / tempo
	const margin = 0.05
	if windowSec := float64(bars) * barSec; windowSec < audioanalyze.MinWindowSec+margin {
		enough := int(math.Ceil((audioanalyze.MinWindowSec + margin) / barSec))
		return actionerr.New("window_too_short",
			fmt.Sprintf("%d bar(s) last %.2f s at %.0f BPM with %d beats to the bar, and the analysis needs at least %.0f s", bars, windowSec, tempo, beatsPerBar, audioanalyze.MinWindowSec),
			fmt.Sprintf("Measure at least %d bars.", enough))
	}
	return nil
}

func measureOnePass(ctx context.Context, c *live.Client, deps MeasureDeps, sceneIndex *int, bars int, keep bool) (audioanalyze.MixProfile, string, error) {
	take, err := RecordPass(ctx, c, deps.Record, Plan{
		TrackName: MeasureTrackName,
		Spans:     []Span{{SceneIndex: sceneIndex, Bars: bars}},
	})
	if !keep {
		defer func() {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeoutBudget)
			defer cancel()
			for _, slot := range take.Slots {
				_ = c.DeleteClip(cleanupCtx, take.TrackIndex, slot)
			}
		}()
	}
	if err != nil {
		return audioanalyze.MixProfile{}, "", err
	}
	if len(take.FilePaths) != 1 {
		return audioanalyze.MixProfile{}, "", actionerr.New("recording_split",
			fmt.Sprintf("Live split the pass into %d clips, so there is no single file to measure", len(take.FilePaths)),
			"In Live's Record/Warp/Launch preferences, turn off 'Start Recording on Scene Launch', then try again.")
	}
	path := take.FilePaths[0]

	total, err := deps.Duration(path)
	if err != nil {
		return audioanalyze.MixProfile{}, path, err
	}
	startSec, endSec, err := LocateWindow(total, take)
	if err != nil {
		return audioanalyze.MixProfile{}, path, err
	}
	res, err := deps.Analyze(path, audioanalyze.Options{StartSec: startSec, EndSec: endSec})
	if err != nil {
		return audioanalyze.MixProfile{}, path, err
	}
	if res.MixProfile == nil || res.MixProfile.SamplePeakDBFS <= measureSilenceDBFS {
		return audioanalyze.MixProfile{}, path, actionerr.New("recording_silent",
			"the pass recorded silence",
			"Check that sound reaches the master and that no other track is soloed, then try again.")
	}
	return *res.MixProfile, path, nil
}

func measureGroups(ctx context.Context, c *live.Client, req MeasureRequest, pass func(*int) (audioanalyze.MixProfile, error)) ([]MeasuredGroup, error) {
	original, err := c.AllTrackSoloStates(ctx)
	if err != nil {
		return nil, fmt.Errorf("read solo states: %w", err)
	}
	current := append([]bool{}, original...)
	setSolo := func(callCtx context.Context, want func(track int) bool) error {
		for track := range current {
			if w := want(track); w != current[track] {
				if err := c.SetTrackSolo(callCtx, track, w); err != nil {
					return err
				}
				current[track] = w
			}
		}
		return nil
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeoutBudget)
		defer cancel()
		_ = setSolo(cleanupCtx, func(track int) bool { return original[track] })
	}()

	groups := make([]MeasuredGroup, 0, len(req.Groups))
	for _, g := range req.Groups {
		members := make(map[int]bool, len(g.TrackIndices))
		for _, t := range g.TrackIndices {
			if t >= len(current) {
				return nil, fmt.Errorf("group %q: no track at index %d", g.Name, t)
			}
			members[t] = true
		}
		if err := setSolo(ctx, func(track int) bool { return members[track] }); err != nil {
			return nil, err
		}
		mix, err := pass(req.SceneIndex)
		if err != nil {
			return nil, fmt.Errorf("group %q: %w", g.Name, err)
		}
		groups = append(groups, MeasuredGroup{Name: g.Name, TrackIndices: g.TrackIndices, LUFS: mix.LUFSIntegrated, Mix: mix})
	}
	return groups, nil
}

func measureNote(mix audioanalyze.MixProfile) string {
	note := "Measured from a Resampling recording of Live's master output. The audio files stay in the Live project's recordings folder; Live does not delete them."
	if mix.CrestDB < measureSquashedDB {
		note = fmt.Sprintf("Crest is %.1f dB: the master is being limited hard. While that lasts, fader moves barely reach the output, so check the input stage of the master chain before balancing. ", mix.CrestDB) + note
	}
	return note
}
