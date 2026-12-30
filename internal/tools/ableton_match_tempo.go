package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

const (
	warpModeBeats   = 0
	warpModeComplex = 4
)

type MatchClipTempoInput struct {
	TrackIndex int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex  int    `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
	WarpMode   string `json:"warp_mode,omitempty" jsonschema:"Warp algorithm: beats (default, good for drums/loops) or complex (longer tonal samples)"`
	Fire       bool   `json:"fire,omitempty" jsonschema:"Fire the clip after enabling warp"`
}

type MatchClipTempoOutput struct {
	TrackIndex        int     `json:"track_index"`
	ClipIndex         int     `json:"clip_index"`
	TempoBPM          float64 `json:"tempo_bpm"`
	Warping           bool    `json:"warping"`
	WarpMode          string  `json:"warp_mode"`
	LengthBeats       float64 `json:"length_beats"`
	LengthBeatsBefore float64 `json:"length_beats_before"`
	Fired             bool    `json:"fired"`
	Note              string  `json:"note"`
}

func newAbletonMatchClipTempo(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[MatchClipTempoInput, MatchClipTempoOutput]{
		Name:        "ableton_match_clip_tempo",
		Description: "Ableton Live: enable Warp on an audio clip so it follows the project tempo (useful after loading a Splice sample)",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input MatchClipTempoInput) (MatchClipTempoOutput, error) {
			return matchClipTempo(ctx, client, input)
		},
	})
}

func matchClipTempo(ctx context.Context, client *live.Client, input MatchClipTempoInput) (MatchClipTempoOutput, error) {
	if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
		return MatchClipTempoOutput{}, err
	}
	warpModeName, warpModeValue, err := resolveWarpMode(input.WarpMode)
	if err != nil {
		return MatchClipTempoOutput{}, err
	}

	hasClip, err := client.SlotHasClip(ctx, input.TrackIndex, input.ClipIndex)
	if err != nil {
		return MatchClipTempoOutput{}, fmt.Errorf("check clip slot: %w", err)
	}
	if !hasClip {
		return MatchClipTempoOutput{}, errors.New("clip slot is empty")
	}

	isAudio, err := client.ClipIsAudio(ctx, input.TrackIndex, input.ClipIndex)
	if err != nil {
		return MatchClipTempoOutput{}, fmt.Errorf("get is_audio_clip: %w", err)
	}
	if !isAudio {
		return MatchClipTempoOutput{}, errors.New("match tempo only works on audio clips")
	}

	tempo, err := timing.Tempo(ctx, client)
	if err != nil {
		return MatchClipTempoOutput{}, err
	}

	lengthBefore := positiveClipLength(ctx, client, input.TrackIndex, input.ClipIndex)

	if err := client.SetClipWarping(ctx, input.TrackIndex, input.ClipIndex, true); err != nil {
		return MatchClipTempoOutput{}, fmt.Errorf("enable warping: %w", err)
	}
	if err := client.SetClipWarpMode(ctx, input.TrackIndex, input.ClipIndex, warpModeValue); err != nil {
		return MatchClipTempoOutput{}, fmt.Errorf("set warp mode: %w", err)
	}

	warping, err := client.ClipWarping(ctx, input.TrackIndex, input.ClipIndex)
	if err != nil {
		return MatchClipTempoOutput{}, fmt.Errorf("get warping: %w", err)
	}
	lengthAfter := positiveClipLength(ctx, client, input.TrackIndex, input.ClipIndex)

	fired := false
	if input.Fire {
		if err := client.FireClipSlot(ctx, input.TrackIndex, input.ClipIndex); err != nil {
			return MatchClipTempoOutput{}, fmt.Errorf("fire clip: %w", err)
		}
		fired = true
	}

	return MatchClipTempoOutput{
		TrackIndex:        input.TrackIndex,
		ClipIndex:         input.ClipIndex,
		TempoBPM:          tempo,
		Warping:           warping,
		WarpMode:          warpModeName,
		LengthBeats:       lengthAfter,
		LengthBeatsBefore: lengthBefore,
		Fired:             fired,
		Note:              "Warp is on so the clip follows the project tempo. Adjust warp markers in Live if the transient alignment is off.",
	}, nil
}

func resolveWarpMode(raw string) (string, int, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode == "" {
		mode = "beats"
	}
	switch mode {
	case "beats":
		return "beats", warpModeBeats, nil
	case "complex":
		return "complex", warpModeComplex, nil
	default:
		return "", 0, errors.New("warp_mode must be beats or complex")
	}
}

func positiveClipLength(ctx context.Context, client *live.Client, trackIndex, clipIndex int) float64 {
	length, err := client.ClipLength(ctx, trackIndex, clipIndex)
	if err != nil || length < 0 {
		return 0
	}
	return length
}
