package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/variation"
)

type CreateSceneEnergyVariationInput struct {
	SourceSceneIndex int    `json:"source_scene_index" jsonschema:"Scene to copy the clips from (0-based)" schema:"minimum=0"`
	TrackIndices     []int  `json:"track_indices" jsonschema:"MIDI tracks whose clips in the source scene will change" schema:"minItems=1"`
	Variation        string `json:"variation" jsonschema:"One change only: lift or pullback"`
	VelocityDelta    *int   `json:"velocity_delta,omitempty" jsonschema:"Velocity change in MIDI units (default 12)" schema:"minimum=1,maximum=30"`
	Fire             bool   `json:"fire,omitempty" jsonschema:"Fire the duplicated B scene after creating it"`
}

type CreateSceneEnergyVariationOutput struct {
	SourceSceneIndex int    `json:"source_scene_index"`
	TargetSceneIndex int    `json:"target_scene_index" jsonschema:"Duplicated B scene, inserted directly after the source scene"`
	Variation        string `json:"variation"`
	VelocityDelta    int    `json:"velocity_delta"`
	TracksChanged    []int  `json:"tracks_changed"`
	TracksSkipped    []int  `json:"tracks_skipped,omitempty"`
	NotesChanged     int    `json:"notes_changed"`
	Fired            bool   `json:"fired"`
	PreferencePrompt string `json:"preference_prompt"`
}

func newAbletonCreateSceneEnergyVariation(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[CreateSceneEnergyVariationInput, CreateSceneEnergyVariationOutput]{
		Name:        "ableton_create_scene_energy_variation",
		Description: "Ableton Live: create only a scene energy A/B variation (lift or pullback) — prefer ableton_compare_ab_variation when you also want to audition",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input CreateSceneEnergyVariationInput) (CreateSceneEnergyVariationOutput, error) {
			return createSceneEnergyVariation(ctx, client, input)
		},
	})
}

func createSceneEnergyVariation(ctx context.Context, client *live.Client, input CreateSceneEnergyVariationInput) (CreateSceneEnergyVariationOutput, error) {
	res, err := variation.CreateSceneEnergy(ctx, client, variation.SceneEnergyRequest{
		SourceSceneIndex: input.SourceSceneIndex,
		TrackIndices:     input.TrackIndices,
		Variation:        input.Variation,
		VelocityDelta:    input.VelocityDelta,
		Fire:             input.Fire,
	})
	if err != nil {
		return CreateSceneEnergyVariationOutput{}, err
	}
	return CreateSceneEnergyVariationOutput{
		SourceSceneIndex: res.SourceSceneIndex,
		TargetSceneIndex: res.TargetSceneIndex,
		Variation:        res.Variation,
		VelocityDelta:    res.VelocityDelta,
		TracksChanged:    res.TracksChanged,
		TracksSkipped:    res.TracksSkipped,
		NotesChanged:     res.NotesChanged,
		Fired:            res.Fired,
		PreferencePrompt: res.PreferencePrompt,
	}, nil
}
