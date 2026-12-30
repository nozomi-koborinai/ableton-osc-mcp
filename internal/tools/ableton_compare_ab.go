package tools

import (
	"context"
	"errors"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/variation"
)

type CompareABVariationInput struct {
	Kind             string   `json:"kind" jsonschema:"What to compare: drum, bass, or scene" schema:"enum=drum,enum=bass,enum=scene"`
	Variation        string   `json:"variation" jsonschema:"One-axis variation for the chosen kind (drum: groove|density|fill; bass: octave_up|octave_down|staccato|groove; scene: lift|pullback)"`
	TrackIndex       *int     `json:"track_index,omitempty" jsonschema:"Required for drum/bass; omit for scene" schema:"minimum=0"`
	SourceClipIndex  *int     `json:"source_clip_index,omitempty" jsonschema:"Required for drum/bass A clip" schema:"minimum=0"`
	TargetClipIndex  *int     `json:"target_clip_index,omitempty" jsonschema:"Required for drum/bass empty B slot" schema:"minimum=0"`
	SourceSceneIndex *int     `json:"source_scene_index,omitempty" jsonschema:"Required for scene A" schema:"minimum=0"`
	TrackIndices     []int    `json:"track_indices,omitempty" jsonschema:"Required for scene: MIDI tracks to vary"`
	Strength         *float64 `json:"strength,omitempty" jsonschema:"Drum/bass variation intensity 0-1" schema:"minimum=0,maximum=1"`
	VelocityDelta    *int     `json:"velocity_delta,omitempty" jsonschema:"Scene velocity change (default 12)" schema:"minimum=1,maximum=30"`
	Seed             *int64   `json:"seed,omitempty" jsonschema:"Optional RNG seed for drum/bass groove or density"`
	Audition         *bool    `json:"audition,omitempty" jsonschema:"Play A then B on bar lines after creating the variation (default true). Set false with kind=scene to create only without blocking for audition"`
	Fire             bool     `json:"fire,omitempty" jsonschema:"When audition=false (kind=scene), fire the duplicated B scene after creating it"`
	BarsPerVersion   *int     `json:"bars_per_version,omitempty" jsonschema:"Bars to hear each version during audition (default 2)" schema:"minimum=1,maximum=8"`
	Cycles           *int     `json:"cycles,omitempty" jsonschema:"How many A→B cycles to play (default 1)" schema:"minimum=1,maximum=4"`
	StopAfter        bool     `json:"stop_after,omitempty" jsonschema:"Stop playback after the last B"`
}

type CompareABVariationOutput struct {
	Kind             string          `json:"kind"`
	Variation        string          `json:"variation"`
	TrackIndex       *int            `json:"track_index,omitempty"`
	SourceIndex      int             `json:"source_index"`
	VariationIndex   int             `json:"variation_index"`
	VelocityDelta    int             `json:"velocity_delta,omitempty"`
	NotesChanged     int             `json:"notes_changed,omitempty"`
	NotesAdded       int             `json:"notes_added,omitempty"`
	NotesSkipped     int             `json:"notes_skipped,omitempty"`
	TracksChanged    []int           `json:"tracks_changed,omitempty"`
	TracksSkipped    []int           `json:"tracks_skipped,omitempty"`
	Seed             int64           `json:"seed,omitempty"`
	Fired            bool            `json:"fired,omitempty"`
	Audition         *AuditionOutput `json:"audition,omitempty"`
	PreferencePrompt string          `json:"preference_prompt"`
}

func newAbletonCompareABVariation(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[CompareABVariationInput, CompareABVariationOutput]{
		Name:        "ableton_compare_ab_variation",
		Description: "Ableton Live: create a one-axis drum, bass, or scene energy A/B variation into an empty target, and (by default, audition=true) play A then B on bar lines showing A/B in an 'Audition' track name before restoring playback. Set audition=false with kind=scene to create the energy variation without auditioning (optional fire=true). Record listener choices only after they state one via ableton_taste.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input CompareABVariationInput) (CompareABVariationOutput, error) {
			return compareABVariation(ctx, client, input, timing.Sleep)
		},
	})
}

func compareABVariation(ctx context.Context, client *live.Client, input CompareABVariationInput, sleep timing.Sleeper) (CompareABVariationOutput, error) {
	doAudition := input.Audition == nil || *input.Audition
	if !doAudition {
		if strings.ToLower(strings.TrimSpace(input.Kind)) != "scene" {
			return CompareABVariationOutput{}, errors.New("audition=false is supported for kind=scene only")
		}
		if input.SourceSceneIndex == nil {
			return CompareABVariationOutput{}, errors.New("source_scene_index is required for kind=scene")
		}
		res, err := variation.CreateSceneEnergy(ctx, client, variation.SceneEnergyRequest{
			SourceSceneIndex: *input.SourceSceneIndex,
			TrackIndices:     input.TrackIndices,
			Variation:        input.Variation,
			VelocityDelta:    input.VelocityDelta,
			Fire:             input.Fire,
		})
		if err != nil {
			return CompareABVariationOutput{}, err
		}
		return CompareABVariationOutput{
			Kind:             "scene",
			Variation:        res.Variation,
			SourceIndex:      res.SourceSceneIndex,
			VariationIndex:   res.TargetSceneIndex,
			VelocityDelta:    res.VelocityDelta,
			TracksChanged:    res.TracksChanged,
			TracksSkipped:    res.TracksSkipped,
			NotesChanged:     res.NotesChanged,
			Fired:            res.Fired,
			PreferencePrompt: res.PreferencePrompt,
		}, nil
	}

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
	aud := fromAuditionResult(res.Audition)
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
		Audition:         &aud,
		PreferencePrompt: res.PreferencePrompt,
	}, nil
}
