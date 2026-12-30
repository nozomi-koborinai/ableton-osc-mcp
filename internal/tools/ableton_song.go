package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/abletonosc"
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

func NewAbletonTest(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[EmptyInput, AbletonTestOutput]{
		Name:        "ableton_test",
		Description: "AbletonOSC: test connection",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ EmptyInput) (AbletonTestOutput, error) {
			res, err := client.Query("/live/test")
			if err != nil {
				return AbletonTestOutput{}, err
			}
			ok := "ok"
			if len(res) > 0 {
				ok = fmt.Sprint(res[0])
			}
			return AbletonTestOutput{OK: ok}, nil
		},
	})
}

func NewAbletonGetTempo(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[EmptyInput, TempoOutput]{
		Name:        "ableton_get_tempo",
		Description: "Ableton Live: get tempo",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ EmptyInput) (TempoOutput, error) {
			res, err := client.Query("/live/song/get/tempo")
			if err != nil {
				return TempoOutput{}, err
			}
			if err := ensureResponseLen(res, 1); err != nil {
				return TempoOutput{}, err
			}
			tempo, err := abletonosc.AsFloat64(res[0])
			if err != nil {
				return TempoOutput{}, err
			}
			return TempoOutput{TempoBPM: tempo}, nil
		},
	})
}

func NewAbletonPlay(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[EmptyInput, PlayingOutput]{
		Name:        "ableton_play",
		Description: "Ableton Live: start playback",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, _ EmptyInput) (PlayingOutput, error) {
			if err := client.Send("/live/song/start_playing"); err != nil {
				return PlayingOutput{}, err
			}
			return PlayingOutput{IsPlaying: true}, nil
		},
	})
}

func NewAbletonStop(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[EmptyInput, PlayingOutput]{
		Name:        "ableton_stop",
		Description: "Ableton Live: stop playback",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, _ EmptyInput) (PlayingOutput, error) {
			if err := client.Send("/live/song/stop_playing"); err != nil {
				return PlayingOutput{}, err
			}
			return PlayingOutput{IsPlaying: false}, nil
		},
	})
}

func NewAbletonStopAllClips(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[EmptyInput, StopAllClipsOutput]{
		Name:        "ableton_stop_all_clips",
		Description: "Ableton Live: stop all playing clips",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, _ EmptyInput) (StopAllClipsOutput, error) {
			if err := client.Send("/live/song/stop_all_clips"); err != nil {
				return StopAllClipsOutput{}, err
			}
			return StopAllClipsOutput{Stopped: true}, nil
		},
	})
}

func NewAbletonSetSongKey(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[SetSongKeyInput, SongKeyOutput]{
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
			if err := client.Send("/live/song/set/root_note", int32(input.RootNote)); err != nil {
				return SongKeyOutput{}, err
			}
			if err := client.Send("/live/song/set/scale_name", input.ScaleName); err != nil {
				return SongKeyOutput{}, err
			}
			return SongKeyOutput(input), nil
		},
	})
}

func NewAbletonSetMetronome(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[MetronomeInput, MetronomeOutput]{
		Name:        "ableton_set_metronome",
		Description: "Ableton Live: enable or disable metronome",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input MetronomeInput) (MetronomeOutput, error) {
			val := int32(0)
			if input.Enabled {
				val = 1
			}
			if err := client.Send("/live/song/set/metronome", val); err != nil {
				return MetronomeOutput{}, err
			}
			return MetronomeOutput(input), nil
		},
	})
}

func NewAbletonSetTempo(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[SetTempoInput, TempoOutput]{
		Name:        "ableton_set_tempo",
		Description: "Ableton Live: set tempo",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetTempoInput) (TempoOutput, error) {
			if input.TempoBPM <= 0 {
				return TempoOutput{}, errors.New("tempo_bpm must be positive")
			}
			if err := client.Send("/live/song/set/tempo", float32(input.TempoBPM)); err != nil {
				return TempoOutput{}, err
			}
			res, err := client.Query("/live/song/get/tempo")
			if err != nil {
				return TempoOutput{}, err
			}
			if err := ensureResponseLen(res, 1); err != nil {
				return TempoOutput{}, err
			}
			tempo, err := abletonosc.AsFloat64(res[0])
			if err != nil {
				return TempoOutput{}, err
			}
			return TempoOutput{TempoBPM: tempo}, nil
		},
	})
}
