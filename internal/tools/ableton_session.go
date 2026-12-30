package tools

import (
	"context"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type SessionTrack struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

type SessionSnapshotOutput struct {
	TempoBPM  float64        `json:"tempo_bpm"`
	IsPlaying bool           `json:"is_playing"`
	NumScenes int            `json:"num_scenes"`
	Tracks    []SessionTrack `json:"tracks"`
}

func newAbletonGetSessionSnapshot(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[EmptyInput, SessionSnapshotOutput]{
		Name:        "ableton_get_session_snapshot",
		Description: "Ableton Live: get tempo, playback state, scenes, and indexed track names. Use when you need track or scene indices you do not already have; a request that names its own target does not need this first.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ EmptyInput) (SessionSnapshotOutput, error) {
			return getSessionSnapshot(ctx, client)
		},
	})
}

func getSessionSnapshot(ctx context.Context, client *live.Client) (SessionSnapshotOutput, error) {
	tempo, err := client.Tempo(ctx)
	if err != nil {
		return SessionSnapshotOutput{}, fmt.Errorf("get tempo: %w", err)
	}
	isPlaying, err := client.IsPlaying(ctx)
	if err != nil {
		return SessionSnapshotOutput{}, fmt.Errorf("get playback state: %w", err)
	}
	numScenes, err := client.NumScenes(ctx)
	if err != nil {
		return SessionSnapshotOutput{}, fmt.Errorf("get scene count: %w", err)
	}
	trackNames, err := client.TrackNames(ctx)
	if err != nil {
		return SessionSnapshotOutput{}, fmt.Errorf("get track names: %w", err)
	}
	tracks := make([]SessionTrack, 0, len(trackNames))
	for index, name := range trackNames {
		tracks = append(tracks, SessionTrack{Index: index, Name: name})
	}

	return SessionSnapshotOutput{
		TempoBPM:  tempo,
		IsPlaying: isPlaying,
		NumScenes: numScenes,
		Tracks:    tracks,
	}, nil
}
