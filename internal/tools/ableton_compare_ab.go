package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/variation"
)

type CompareABVariationInput struct {
	Kind             string   `json:"kind" jsonschema:"What to compare: drum, bass, or scene"`
	Variation        string   `json:"variation" jsonschema:"One-axis variation for the chosen kind"`
	TrackIndex       *int     `json:"track_index,omitempty" jsonschema:"Required for drum/bass; omit for scene" schema:"minimum=0"`
	SourceClipIndex  *int     `json:"source_clip_index,omitempty" jsonschema:"Required for drum/bass A clip" schema:"minimum=0"`
	TargetClipIndex  *int     `json:"target_clip_index,omitempty" jsonschema:"Required for drum/bass empty B slot" schema:"minimum=0"`
	SourceSceneIndex *int     `json:"source_scene_index,omitempty" jsonschema:"Required for scene A" schema:"minimum=0"`
	TrackIndices     []int    `json:"track_indices,omitempty" jsonschema:"Required for scene: MIDI tracks to vary"`
	Strength         *float64 `json:"strength,omitempty" jsonschema:"Drum/bass variation intensity 0-1" schema:"minimum=0,maximum=1"`
	VelocityDelta    *int     `json:"velocity_delta,omitempty" jsonschema:"Scene velocity change (default 12)" schema:"minimum=1,maximum=30"`
	Seed             *int64   `json:"seed,omitempty" jsonschema:"Optional RNG seed for drum/bass groove or density"`
	BarsPerVersion   *int     `json:"bars_per_version,omitempty" jsonschema:"Bars to hear each version (default 2)" schema:"minimum=1,maximum=8"`
	Cycles           *int     `json:"cycles,omitempty" jsonschema:"How many A→B cycles to play (default 1)" schema:"minimum=1,maximum=4"`
	StopAfter        bool     `json:"stop_after,omitempty" jsonschema:"Stop playback after the last B"`
}

type CompareABVariationOutput struct {
	Kind             string         `json:"kind"`
	Variation        string         `json:"variation"`
	TrackIndex       *int           `json:"track_index,omitempty"`
	SourceIndex      int            `json:"source_index"`
	VariationIndex   int            `json:"variation_index"`
	NotesChanged     int            `json:"notes_changed,omitempty"`
	NotesAdded       int            `json:"notes_added,omitempty"`
	NotesSkipped     int            `json:"notes_skipped,omitempty"`
	TracksChanged    []int          `json:"tracks_changed,omitempty"`
	Seed             int64          `json:"seed,omitempty"`
	Audition         AuditionOutput `json:"audition"`
	PreferencePrompt string         `json:"preference_prompt"`
}

func newAbletonCompareABVariation(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[CompareABVariationInput, CompareABVariationOutput]{
		Name:        "ableton_compare_ab_variation",
		Description: "Ableton Live: preferred entry for drum/bass/scene A/B — create one variation into an empty target, play A then B on bar lines, and return a preference prompt. Blocks in real time (cycles × 2 × bars_per_version bars), shows A or B in the name of an 'Audition' track it adds at the end of the set, and afterwards every track plays what it played before. Stop here and wait: the choice is the listener's to make, and nothing is recorded until they state one.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input CompareABVariationInput) (CompareABVariationOutput, error) {
			return compareABVariation(ctx, client, input, timing.Sleep)
		},
	})
}

func compareABVariation(ctx context.Context, client *live.Client, input CompareABVariationInput, sleep timing.Sleeper) (CompareABVariationOutput, error) {
	res, err := variation.CompareAB(ctx, client, variation.CompareABRequest{
		Kind:             input.Kind,
		Variation:        input.Variation,
		TrackIndex:       input.TrackIndex,
		SourceClipIndex:  input.SourceClipIndex,
		TargetClipIndex:  input.TargetClipIndex,
		SourceSceneIndex: input.SourceSceneIndex,
		TrackIndices:     input.TrackIndices,
		Strength:         input.Strength,
		VelocityDelta:    input.VelocityDelta,
		Seed:             input.Seed,
		BarsPerVersion:   input.BarsPerVersion,
		Cycles:           input.Cycles,
		StopAfter:        input.StopAfter,
	}, sleep)
	if err != nil {
		return CompareABVariationOutput{}, err
	}
	return CompareABVariationOutput{
		Kind:             res.Kind,
		Variation:        res.Variation,
		TrackIndex:       res.TrackIndex,
		SourceIndex:      res.SourceIndex,
		VariationIndex:   res.VariationIndex,
		NotesChanged:     res.NotesChanged,
		NotesAdded:       res.NotesAdded,
		NotesSkipped:     res.NotesSkipped,
		TracksChanged:    res.TracksChanged,
		Seed:             res.Seed,
		Audition:         fromAuditionResult(res.Audition),
		PreferencePrompt: res.PreferencePrompt,
	}, nil
}
