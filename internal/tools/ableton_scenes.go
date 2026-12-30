package tools

import (
	"context"
	"errors"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/abletonosc"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type FireSceneInput struct {
	SceneIndex int `json:"scene_index" jsonschema:"Scene index (0-based)" schema:"minimum=0"`
}

func NewAbletonFireScene(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[FireSceneInput, FiredOutput]{
		Name:        "ableton_fire_scene",
		Description: "Ableton Live: fire (launch) a scene",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input FireSceneInput) (FiredOutput, error) {
			if input.SceneIndex < 0 {
				return FiredOutput{}, errors.New("scene_index must be >= 0")
			}
			if err := client.Send("/live/scene/fire", int32(input.SceneIndex)); err != nil {
				return FiredOutput{}, err
			}
			return FiredOutput{Fired: true}, nil
		},
	})
}
