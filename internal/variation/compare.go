package variation

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/audition"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

const (
	defaultCompareBars   = 2
	maxCompareBars       = 8
	defaultCompareCycles = 1
	maxCompareCycles     = 4
)

// CompareABRequest configures creating one variation and auditioning A vs B.
type CompareABRequest struct {
	Kind             string
	Variation        string
	TrackIndex       *int
	SourceClipIndex  *int
	TargetClipIndex  *int
	SourceSceneIndex *int
	TrackIndices     []int
	Strength         *float64
	VelocityDelta    *int
	Seed             *int64
	BarsPerVersion   *int
	Cycles           *int
	StopAfter        bool
}

// CompareABResult reports the variation created and the audition result.
type CompareABResult struct {
	Kind             string
	Variation        string
	TrackIndex       *int
	SourceIndex      int
	VariationIndex   int
	NotesChanged     int
	NotesAdded       int
	NotesSkipped     int
	TracksChanged    []int
	Seed             int64
	Audition         audition.Result
	PreferencePrompt string
}

// CompareAB creates a drum, bass, or scene variation and runs an A/B audition.
func CompareAB(ctx context.Context, client *live.Client, req CompareABRequest, sleep timing.Sleeper) (CompareABResult, error) {
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	variationName := strings.ToLower(strings.TrimSpace(req.Variation))
	if variationName == "" {
		return CompareABResult{}, errors.New("variation is required")
	}
	bars, cycles := defaultCompareBars, defaultCompareCycles
	if req.BarsPerVersion != nil {
		bars = *req.BarsPerVersion
	}
	if req.Cycles != nil {
		cycles = *req.Cycles
	}
	if bars < 1 || bars > maxCompareBars {
		return CompareABResult{}, fmt.Errorf("bars_per_version must be between 1 and %d", maxCompareBars)
	}
	if cycles < 1 || cycles > maxCompareCycles {
		return CompareABResult{}, fmt.Errorf("cycles must be between 1 and %d", maxCompareCycles)
	}

	var (
		out        CompareABResult
		a, b       []audition.Clip
		targetType = "clip"
		err        error
	)
	switch kind {
	case "drum":
		out, a, b, err = createDrumCompare(ctx, client, req, variationName)
	case "bass":
		out, a, b, err = createBassCompare(ctx, client, req, variationName)
	case "scene":
		targetType = "scene"
		out, a, b, err = createSceneCompare(ctx, client, req, variationName)
	default:
		return CompareABResult{}, errors.New("kind must be drum, bass, or scene")
	}
	if err != nil {
		return CompareABResult{}, err
	}

	play := make([]string, 0, 2*cycles)
	for i := 0; i < cycles; i++ {
		play = append(play, "A", "B")
	}
	aud, err := audition.Run(ctx, client, sleep, audition.Request{
		Variants: []audition.Variant{
			{Label: "A", Description: fmt.Sprintf("source (%s %d)", targetType, out.SourceIndex), Clips: a},
			{Label: "B", Description: fmt.Sprintf("%s variation (%s %d)", variationName, targetType, out.VariationIndex), Clips: b},
		},
		BarsPerVariant: bars,
		Play:           play,
		StopAfter:      req.StopAfter,
	})
	if err != nil {
		return CompareABResult{}, fmt.Errorf("audition after %s variation: %w", kind, err)
	}
	aud.Prompt = ""
	out.Audition = aud
	out.PreferencePrompt = PreferencePrompt(targetType, kind, variationName)
	return out, nil
}

func createDrumCompare(ctx context.Context, client *live.Client, req CompareABRequest, variationName string) (CompareABResult, []audition.Clip, []audition.Clip, error) {
	trackIndex, sourceClip, targetClip, err := requireClipCompareSlots(req)
	if err != nil {
		return CompareABResult{}, nil, nil, err
	}
	if req.SourceSceneIndex != nil || len(req.TrackIndices) > 0 || req.VelocityDelta != nil {
		return CompareABResult{}, nil, nil, errors.New("scene fields must be omitted for drum comparisons")
	}
	created, err := CreateDrum(ctx, client, DrumRequest{
		TrackIndex:      trackIndex,
		SourceClipIndex: sourceClip,
		TargetClipIndex: targetClip,
		Variation:       variationName,
		Strength:        req.Strength,
		Seed:            req.Seed,
		Fire:            false,
	})
	if err != nil {
		return CompareABResult{}, nil, nil, err
	}
	track := created.TrackIndex
	return CompareABResult{
			Kind:           "drum",
			Variation:      created.Variation,
			TrackIndex:     &track,
			SourceIndex:    created.SourceClipIndex,
			VariationIndex: created.TargetClipIndex,
			NotesChanged:   created.NotesChanged,
			NotesAdded:     created.NotesAdded,
			Seed:           created.Seed,
		},
		[]audition.Clip{{TrackIndex: track, ClipIndex: created.SourceClipIndex}},
		[]audition.Clip{{TrackIndex: track, ClipIndex: created.TargetClipIndex}},
		nil
}

func createBassCompare(ctx context.Context, client *live.Client, req CompareABRequest, variationName string) (CompareABResult, []audition.Clip, []audition.Clip, error) {
	trackIndex, sourceClip, targetClip, err := requireClipCompareSlots(req)
	if err != nil {
		return CompareABResult{}, nil, nil, err
	}
	if req.SourceSceneIndex != nil || len(req.TrackIndices) > 0 || req.VelocityDelta != nil {
		return CompareABResult{}, nil, nil, errors.New("scene fields must be omitted for bass comparisons")
	}
	created, err := CreateBass(ctx, client, BassRequest{
		TrackIndex:      trackIndex,
		SourceClipIndex: sourceClip,
		TargetClipIndex: targetClip,
		Variation:       variationName,
		Strength:        req.Strength,
		Seed:            req.Seed,
		Fire:            false,
	})
	if err != nil {
		return CompareABResult{}, nil, nil, err
	}
	track := created.TrackIndex
	return CompareABResult{
			Kind:           "bass",
			Variation:      created.Variation,
			TrackIndex:     &track,
			SourceIndex:    created.SourceClipIndex,
			VariationIndex: created.TargetClipIndex,
			NotesChanged:   created.NotesChanged,
			NotesSkipped:   created.NotesSkipped,
			Seed:           created.Seed,
		},
		[]audition.Clip{{TrackIndex: track, ClipIndex: created.SourceClipIndex}},
		[]audition.Clip{{TrackIndex: track, ClipIndex: created.TargetClipIndex}},
		nil
}

func createSceneCompare(ctx context.Context, client *live.Client, req CompareABRequest, variationName string) (CompareABResult, []audition.Clip, []audition.Clip, error) {
	if req.SourceSceneIndex == nil {
		return CompareABResult{}, nil, nil, errors.New("source_scene_index is required for scene comparisons")
	}
	if req.TrackIndex != nil || req.SourceClipIndex != nil || req.TargetClipIndex != nil {
		return CompareABResult{}, nil, nil, errors.New("clip fields must be omitted for scene comparisons")
	}
	if req.Strength != nil || req.Seed != nil {
		return CompareABResult{}, nil, nil, errors.New("strength and seed must be omitted for scene comparisons")
	}
	created, err := CreateSceneEnergy(ctx, client, SceneEnergyRequest{
		SourceSceneIndex: *req.SourceSceneIndex,
		TrackIndices:     req.TrackIndices,
		Variation:        variationName,
		VelocityDelta:    req.VelocityDelta,
		Fire:             false,
	})
	if err != nil {
		return CompareABResult{}, nil, nil, err
	}
	numTracks, err := client.NumTracks(ctx)
	if err != nil {
		return CompareABResult{}, nil, nil, fmt.Errorf("list the clips of scene %d: %w", created.TargetSceneIndex, err)
	}
	numScenes, err := client.NumScenes(ctx)
	if err != nil {
		return CompareABResult{}, nil, nil, fmt.Errorf("list the clips of scene %d: %w", created.TargetSceneIndex, err)
	}
	tracks, err := client.TracksWithClipInScene(ctx, numTracks, numScenes, created.TargetSceneIndex)
	if err != nil {
		return CompareABResult{}, nil, nil, fmt.Errorf("list the clips of scene %d: %w", created.TargetSceneIndex, err)
	}
	var a, b []audition.Clip
	for _, track := range tracks {
		a = append(a, audition.Clip{TrackIndex: track, ClipIndex: created.SourceSceneIndex})
		b = append(b, audition.Clip{TrackIndex: track, ClipIndex: created.TargetSceneIndex})
	}
	return CompareABResult{
		Kind:           "scene",
		Variation:      created.Variation,
		SourceIndex:    created.SourceSceneIndex,
		VariationIndex: created.TargetSceneIndex,
		NotesChanged:   created.NotesChanged,
		TracksChanged:  created.TracksChanged,
	}, a, b, nil
}

func requireClipCompareSlots(req CompareABRequest) (trackIndex, sourceClip, targetClip int, err error) {
	if req.TrackIndex == nil {
		return 0, 0, 0, errors.New("track_index is required for clip comparisons")
	}
	if req.SourceClipIndex == nil {
		return 0, 0, 0, errors.New("source_clip_index is required for clip comparisons")
	}
	if req.TargetClipIndex == nil {
		return 0, 0, 0, errors.New("target_clip_index is required for clip comparisons")
	}
	return *req.TrackIndex, *req.SourceClipIndex, *req.TargetClipIndex, nil
}

// VariationsFor returns the canonical variation names for a taste instrument family.
func VariationsFor(instrument string) []string {
	switch instrument {
	case "drum":
		return []string{"density", "fill", "groove"}
	case "bass":
		return []string{"groove", "octave_down", "octave_up", "staccato"}
	case "scene":
		return []string{"lift", "pullback"}
	case "mix":
		return []string{"volume"}
	case "fx":
		return []string{"bypass"}
	default:
		return nil
	}
}

// PreferencePrompt builds the follow-up prompt asking the listener to pick A or B.
func PreferencePrompt(targetType, instrument, variation string) string {
	if instrument != "" && variation != "" {
		return fmt.Sprintf(
			"Which was closer to your ideal: source or variation? Record with ableton_taste (action=record_preference) using instrument=%s variation=%s.",
			instrument, variation,
		)
	}
	if instrument != "" {
		candidates := strings.Join(VariationsFor(instrument), ", ")
		return fmt.Sprintf(
			"Which was closer to your ideal: source or variation? Record with ableton_taste (action=record_preference) using instrument=%s and the variation you compared (%s).",
			instrument, candidates,
		)
	}
	if targetType == "scene" {
		return "Which was closer to your ideal: source or variation? Record with ableton_taste (action=record_preference) using instrument=scene and variation=lift or pullback."
	}
	return "Which was closer to your ideal: source or variation? Record with ableton_taste (action=record_preference) using instrument=drum or bass and the variation you compared (e.g. groove, density, octave_up)."
}
