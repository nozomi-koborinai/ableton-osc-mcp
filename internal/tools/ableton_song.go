package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type TransportInput struct {
	Action string `json:"action" jsonschema:"Transport action: play, stop, or stop_all_clips" schema:"enum=play,enum=stop,enum=stop_all_clips"`
}

type TransportOutput struct {
	Action     string `json:"action"`
	IsPlaying  *bool  `json:"is_playing,omitempty"`
	StoppedAll *bool  `json:"stopped_all,omitempty"`
}

type SongInput struct {
	TempoBPM      *float64 `json:"tempo_bpm,omitempty" jsonschema:"Set song tempo in BPM (> 0)"`
	RootNote      *int     `json:"root_note,omitempty" jsonschema:"Set song scale root note pitch class (0=C, 1=C#, ..., 11=B); requires scale_name" schema:"minimum=0,maximum=11"`
	ScaleName     string   `json:"scale_name,omitempty" jsonschema:"Set Live scale name (e.g. Major, Minor, Dorian); requires root_note"`
	Metronome     *bool    `json:"metronome,omitempty" jsonschema:"Enable or disable the metronome"`
	SessionRecord *bool    `json:"session_record,omitempty" jsonschema:"Enable or disable Session Record"`
}

type SongOutput struct {
	TempoBPM      float64 `json:"tempo_bpm"`
	IsPlaying     bool    `json:"is_playing"`
	RootNote      *int    `json:"root_note,omitempty"`
	ScaleName     string  `json:"scale_name,omitempty"`
	Metronome     *bool   `json:"metronome,omitempty"`
	SessionRecord *bool   `json:"session_record,omitempty"`
}

func newAbletonTransport(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TransportInput, TransportOutput]{
		Name:        "ableton_transport",
		Description: "Ableton Live: control transport playback (play, stop, or stop_all_clips).",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in TransportInput) (TransportOutput, error) {
			action := strings.ToLower(strings.TrimSpace(in.Action))
			switch action {
			case "play":
				if err := client.StartPlaying(ctx); err != nil {
					return TransportOutput{}, err
				}
				playing := true
				return TransportOutput{Action: "play", IsPlaying: &playing}, nil
			case "stop":
				if err := client.StopPlaying(ctx); err != nil {
					return TransportOutput{}, err
				}
				playing := false
				return TransportOutput{Action: "stop", IsPlaying: &playing}, nil
			case "stop_all_clips":
				if err := client.StopAllClips(ctx); err != nil {
					return TransportOutput{}, err
				}
				stopped := true
				return TransportOutput{Action: "stop_all_clips", StoppedAll: &stopped}, nil
			default:
				return TransportOutput{}, fmt.Errorf("action must be play, stop, or stop_all_clips, got %q", in.Action)
			}
		},
	})
}

func newAbletonSong(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SongInput, SongOutput]{
		Name:        "ableton_song",
		Description: "Ableton Live: get current tempo/playback state (when called with no arguments) or set tempo_bpm, song key (root_note + scale_name), metronome, and/or session_record.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in SongInput) (SongOutput, error) {
			scaleName := strings.TrimSpace(in.ScaleName)
			if in.TempoBPM != nil && *in.TempoBPM <= 0 {
				return SongOutput{}, fmt.Errorf("tempo_bpm must be > 0")
			}
			if (in.RootNote != nil) != (scaleName != "") {
				return SongOutput{}, fmt.Errorf("root_note and scale_name must both be provided together")
			}
			if in.RootNote != nil && (*in.RootNote < 0 || *in.RootNote > 11) {
				return SongOutput{}, fmt.Errorf("root_note must be 0..11 (0=C, 11=B)")
			}

			var out SongOutput
			if in.TempoBPM != nil {
				if _, err := client.SetTempo(ctx, *in.TempoBPM); err != nil {
					return SongOutput{}, err
				}
			}
			if in.RootNote != nil {
				if err := client.SetSongKey(ctx, *in.RootNote, scaleName); err != nil {
					return SongOutput{}, err
				}
				rn := *in.RootNote
				out.RootNote = &rn
				out.ScaleName = scaleName
			}
			if in.Metronome != nil {
				if err := client.SetMetronome(ctx, *in.Metronome); err != nil {
					return SongOutput{}, err
				}
				m := *in.Metronome
				out.Metronome = &m
			}
			if in.SessionRecord != nil {
				if err := client.SetSessionRecord(ctx, *in.SessionRecord); err != nil {
					return SongOutput{}, err
				}
				sr := *in.SessionRecord
				out.SessionRecord = &sr
			}

			tempo, err := client.Tempo(ctx)
			if err != nil {
				return SongOutput{}, fmt.Errorf("get tempo: %w", err)
			}
			isPlaying, err := client.IsPlaying(ctx)
			if err != nil {
				return SongOutput{}, fmt.Errorf("get playback state: %w", err)
			}
			out.TempoBPM = tempo
			out.IsPlaying = isPlaying
			if out.SessionRecord == nil {
				if sr, err := client.SessionRecord(ctx); err == nil {
					out.SessionRecord = &sr
				}
			}
			return out, nil
		},
	})
}
