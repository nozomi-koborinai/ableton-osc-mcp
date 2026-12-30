package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

type AutogainTracksInput struct {
	TrackIndices  []int    `json:"track_indices,omitempty" jsonschema:"Tracks to adjust; omit to include all regular tracks"`
	TargetLevel   *float64 `json:"target_level,omitempty" jsonschema:"Target output meter level 0-1 (default 0.45)" schema:"minimum=0.05,maximum=0.95"`
	Tolerance     *float64 `json:"tolerance,omitempty" jsonschema:"Acceptable meter error (default 0.05)" schema:"minimum=0.01,maximum=0.3"`
	MaxIterations *int     `json:"max_iterations,omitempty" jsonschema:"Max adjust loops per track (default 6)" schema:"minimum=1,maximum=20"`
	SettleMs      *int     `json:"settle_ms,omitempty" jsonschema:"Wait after each volume change in ms (default 150)" schema:"minimum=0,maximum=2000"`
}

type AutogainTrackResult struct {
	TrackIndex   int     `json:"track_index"`
	Status       string  `json:"status" jsonschema:"ok, silent, unchanged, capped, or partial"`
	VolumeBefore float64 `json:"volume_before"`
	VolumeAfter  float64 `json:"volume_after"`
	MeterBefore  float64 `json:"meter_before"`
	MeterAfter   float64 `json:"meter_after"`
	Iterations   int     `json:"iterations"`
}

type AutogainTracksOutput struct {
	TargetLevel float64               `json:"target_level"`
	Tolerance   float64               `json:"tolerance"`
	Results     []AutogainTrackResult `json:"results"`
}

func newAbletonAutogainTracks(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[AutogainTracksInput, AutogainTracksOutput]{
		Name:        "ableton_autogain_tracks",
		Description: "Ableton Live: iteratively adjust track volumes toward a target meter level while audio is playing",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input AutogainTracksInput) (AutogainTracksOutput, error) {
			return autogainTracks(ctx, client, input, timing.Sleep)
		},
	})
}

func autogainTracks(ctx context.Context, client *live.Client, input AutogainTracksInput, sleep timing.Sleeper) (AutogainTracksOutput, error) {
	res, err := mixer.Autogain(ctx, client, mixer.AutogainOptions{
		TrackIndices:  input.TrackIndices,
		TargetLevel:   input.TargetLevel,
		Tolerance:     input.Tolerance,
		MaxIterations: input.MaxIterations,
		SettleMs:      input.SettleMs,
	}, sleep)
	if err != nil {
		return AutogainTracksOutput{}, err
	}
	results := make([]AutogainTrackResult, len(res.Results))
	for i, r := range res.Results {
		results[i] = AutogainTrackResult{
			TrackIndex:   r.TrackIndex,
			Status:       r.Status,
			VolumeBefore: r.VolumeBefore,
			VolumeAfter:  r.VolumeAfter,
			MeterBefore:  r.MeterBefore,
			MeterAfter:   r.MeterAfter,
			Iterations:   r.Iterations,
		}
	}
	return AutogainTracksOutput{
		TargetLevel: res.TargetLevel,
		Tolerance:   res.Tolerance,
		Results:     results,
	}, nil
}
