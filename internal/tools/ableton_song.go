package tools

import (
	"context"
	"errors"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type AbletonTestOutput struct {
	OK string `json:"ok" jsonschema:"Should be 'ok' when AbletonOSC is reachable"`
}

type SentOutput struct {
	Sent bool `json:"sent"`
}

type TempoOutput struct {
	TempoBPM float64 `json:"tempo_bpm"`
}

type SetTempoInput struct {
	TempoBPM float64 `json:"tempo_bpm" jsonschema:"Tempo in BPM" schema:"minimum=10,maximum=400"`
}

type StopAllClipsOutput struct {
	Stopped bool `json:"stopped"`
}

type SetSongKeyInput struct {
	RootNote  int    `json:"root_note" jsonschema:"Root note (0=C 1=C# 2=D ... 11=B)" schema:"minimum=0,maximum=11"`
	ScaleName string `json:"scale_name" jsonschema:"Scale name (e.g. Major Minor Dorian Mixolydian Pentatonic)"`
}

type SongKeyOutput struct {
	RootNote  int    `json:"root_note"`
	ScaleName string `json:"scale_name"`
}

type PlayingOutput struct {
	IsPlaying bool `json:"is_playing"`
}

type MetronomeInput struct {
	Enabled bool `json:"enabled" jsonschema:"true to enable metronome; false to disable"`
}

type MetronomeOutput struct {
	Enabled bool `json:"enabled"`
}

func newAbletonTest(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[EmptyInput, AbletonTestOutput]{
		Name:        "ableton_test",
		Description: "AbletonOSC: test connection",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ EmptyInput) (AbletonTestOutput, error) {
			ok, err := client.Test(ctx)
			if err != nil {
				return AbletonTestOutput{}, err
			}
			return AbletonTestOutput{OK: ok}, nil
		},
	})
}

func newAbletonGetTempo(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[EmptyInput, TempoOutput]{
		Name:        "ableton_get_tempo",
		Description: "Ableton Live: get tempo",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ EmptyInput) (TempoOutput, error) {
			tempo, err := client.Tempo(ctx)
			if err != nil {
				return TempoOutput{}, err
			}
			return TempoOutput{TempoBPM: tempo}, nil
		},
	})
}

func newAbletonPlay(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[EmptyInput, PlayingOutput]{
		Name:        "ableton_play",
		Description: "Ableton Live: start playback",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, _ EmptyInput) (PlayingOutput, error) {
			if err := client.StartPlaying(ctx); err != nil {
				return PlayingOutput{}, err
			}
			return PlayingOutput{IsPlaying: true}, nil
		},
	})
}

func newAbletonStop(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[EmptyInput, PlayingOutput]{
		Name:        "ableton_stop",
		Description: "Ableton Live: stop playback",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, _ EmptyInput) (PlayingOutput, error) {
			if err := client.StopPlaying(ctx); err != nil {
				return PlayingOutput{}, err
			}
			return PlayingOutput{IsPlaying: false}, nil
		},
	})
}

func newAbletonStopAllClips(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[EmptyInput, StopAllClipsOutput]{
		Name:        "ableton_stop_all_clips",
		Description: "Ableton Live: stop all playing clips",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, _ EmptyInput) (StopAllClipsOutput, error) {
			if err := client.StopAllClips(ctx); err != nil {
				return StopAllClipsOutput{}, err
			}
			return StopAllClipsOutput{Stopped: true}, nil
		},
	})
}

func newAbletonSetSongKey(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetSongKeyInput, SongKeyOutput]{
		Name:        "ableton_set_song_key",
		Description: "Ableton Live: set song root note and scale (0=C 1=C# 2=D ... 11=B)",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetSongKeyInput) (SongKeyOutput, error) {
			if input.RootNote < 0 || input.RootNote > 11 {
				return SongKeyOutput{}, errors.New("root_note must be 0-11 (0=C, 1=C#, 2=D, ... 11=B)")
			}
			if strings.TrimSpace(input.ScaleName) == "" {
				return SongKeyOutput{}, errors.New("scale_name is required")
			}
			if err := client.SetSongKey(ctx, input.RootNote, input.ScaleName); err != nil {
				return SongKeyOutput{}, err
			}
			return SongKeyOutput(input), nil
		},
	})
}

func newAbletonSetMetronome(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[MetronomeInput, MetronomeOutput]{
		Name:        "ableton_set_metronome",
		Description: "Ableton Live: enable or disable metronome",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input MetronomeInput) (MetronomeOutput, error) {
			if err := client.SetMetronome(ctx, input.Enabled); err != nil {
				return MetronomeOutput{}, err
			}
			return MetronomeOutput(input), nil
		},
	})
}

func newAbletonSetTempo(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetTempoInput, TempoOutput]{
		Name:        "ableton_set_tempo",
		Description: "Ableton Live: set tempo",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetTempoInput) (TempoOutput, error) {
			if input.TempoBPM <= 0 {
				return TempoOutput{}, errors.New("tempo_bpm must be positive")
			}
			tempo, err := client.SetTempo(ctx, input.TempoBPM)
			if err != nil {
				return TempoOutput{}, err
			}
			return TempoOutput{TempoBPM: tempo}, nil
		},
	})
}
