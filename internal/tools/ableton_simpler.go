package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type GetSimplerInput struct {
	TrackIndex  int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
}

type SimplerState struct {
	TrackIndex              int    `json:"track_index"`
	DeviceIndex             int    `json:"device_index"`
	PlaybackMode            int    `json:"playback_mode"`
	PlaybackModeName        string `json:"playback_mode_name"`
	SlicingPlaybackMode     int    `json:"slicing_playback_mode"`
	SlicingPlaybackModeName string `json:"slicing_playback_mode_name"`
	SlicingStyle            *int   `json:"slicing_style,omitempty"`
	SlicingStyleName        string `json:"slicing_style_name,omitempty"`
	SlicingBeatDivision     *int   `json:"slicing_beat_division,omitempty"`
	SlicingBeatDivisionName string `json:"slicing_beat_division_name,omitempty"`
	NumSlices               int    `json:"num_slices"`
	HasSample               bool   `json:"has_sample"`
}

func convertSimplerState(s live.SimplerState) SimplerState {
	return SimplerState{
		TrackIndex:              s.TrackIndex,
		DeviceIndex:             s.DeviceIndex,
		PlaybackMode:            s.PlaybackMode,
		PlaybackModeName:        s.PlaybackModeName,
		SlicingPlaybackMode:     s.SlicingPlaybackMode,
		SlicingPlaybackModeName: s.SlicingPlaybackModeName,
		SlicingStyle:            s.SlicingStyle,
		SlicingStyleName:        s.SlicingStyleName,
		SlicingBeatDivision:     s.SlicingBeatDivision,
		SlicingBeatDivisionName: s.SlicingBeatDivisionName,
		NumSlices:               s.NumSlices,
		HasSample:               s.HasSample,
	}
}

func parseSimplerState(res []any) (SimplerState, error) {
	s, err := live.ParseSimplerState(res)
	return convertSimplerState(s), err
}

func newAbletonGetSimpler(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[GetSimplerInput, SimplerState]{
		Name:        "ableton_get_simpler",
		Description: "Ableton Live: get Simpler state (playback mode, slicing mode/style/beat division, slice count) with human-readable names; requires the browser patch",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input GetSimplerInput) (SimplerState, error) {
			if input.TrackIndex < 0 || input.DeviceIndex < 0 {
				return SimplerState{}, errors.New("track_index and device_index must be >= 0")
			}
			s, err := client.Simpler(ctx, input.TrackIndex, input.DeviceIndex)
			return convertSimplerState(s), err
		},
	})
}

type SetSimplerPlaybackModeInput struct {
	TrackIndex  int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int    `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	Mode        string `json:"mode" jsonschema:"Playback mode: classic, one_shot, or slicing"`
}

func newAbletonSetSimplerPlaybackMode(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetSimplerPlaybackModeInput, SimplerState]{
		Name:        "ableton_set_simpler_playback_mode",
		Description: "Ableton Live: set Simpler playback mode (classic / one_shot / slicing); requires the browser patch. Returns the resulting Simpler state",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetSimplerPlaybackModeInput) (SimplerState, error) {
			if input.TrackIndex < 0 || input.DeviceIndex < 0 {
				return SimplerState{}, errors.New("track_index and device_index must be >= 0")
			}
			idx, ok := live.IndexForName(live.SimplerPlaybackModes, input.Mode)
			if !ok {
				return SimplerState{}, fmt.Errorf("invalid mode %q; use one of: %s", input.Mode, strings.Join(live.SimplerPlaybackModes, ", "))
			}
			if err := client.SetSimplerProperty(ctx, input.TrackIndex, input.DeviceIndex, "playback_mode", idx); err != nil {
				return SimplerState{}, err
			}
			s, err := client.Simpler(ctx, input.TrackIndex, input.DeviceIndex)
			return convertSimplerState(s), err
		},
	})
}

type SetSimplerSlicingInput struct {
	TrackIndex   int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex  int    `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	Style        string `json:"style,omitempty" jsonschema:"Slicing style: transient, beat, region, or manual"`
	BeatDivision string `json:"beat_division,omitempty" jsonschema:"Beat division when style=beat: 1/16, 1/16T, 1/8, 1/8T, 1/4, 1/4T, 1/2, 1/2T, 1 Bar, 2 Bars, 4 Bars"`
}

func newAbletonSetSimplerSlicing(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetSimplerSlicingInput, SimplerState]{
		Name:        "ableton_set_simpler_slicing",
		Description: "Ableton Live: set Simpler slicing style and/or beat division (requires a loaded sample). Does not switch playback mode; call ableton_set_simpler_playback_mode with slicing to hear slices. Returns the resulting Simpler state",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetSimplerSlicingInput) (SimplerState, error) {
			if input.TrackIndex < 0 || input.DeviceIndex < 0 {
				return SimplerState{}, errors.New("track_index and device_index must be >= 0")
			}
			style := strings.TrimSpace(input.Style)
			bd := strings.TrimSpace(input.BeatDivision)
			if style == "" && bd == "" {
				return SimplerState{}, errors.New("provide style and/or beat_division")
			}
			if style != "" {
				idx, ok := live.IndexForName(live.SimplerSlicingStyles, style)
				if !ok {
					return SimplerState{}, fmt.Errorf("invalid style %q; use one of: %s", style, strings.Join(live.SimplerSlicingStyles, ", "))
				}
				if err := client.SetSimplerProperty(ctx, input.TrackIndex, input.DeviceIndex, "slicing_style", idx); err != nil {
					return SimplerState{}, err
				}
			}
			if bd != "" {
				idx, ok := live.IndexForName(live.SimplerBeatDivisions, bd)
				if !ok {
					return SimplerState{}, fmt.Errorf("invalid beat_division %q; use one of: %s", bd, strings.Join(live.SimplerBeatDivisions, ", "))
				}
				if err := client.SetSimplerProperty(ctx, input.TrackIndex, input.DeviceIndex, "slicing_beat_division", idx); err != nil {
					return SimplerState{}, err
				}
			}
			s, err := client.Simpler(ctx, input.TrackIndex, input.DeviceIndex)
			return convertSimplerState(s), err
		},
	})
}

type GetSimplerSlicesInput struct {
	TrackIndex  int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
}

type SimplerSlice struct {
	Index       int     `json:"index"`
	StartSample int     `json:"start_sample"`
	StartSec    float64 `json:"start_sec"`
	Note        int     `json:"note" jsonschema:"Default C1-based MIDI note (36 + index); Live's slice-to-note mapping in Slicing mode"`
}

type SimplerSlicesOutput struct {
	TrackIndex   int            `json:"track_index"`
	DeviceIndex  int            `json:"device_index"`
	SampleRate   int            `json:"sample_rate"`
	SampleLength int            `json:"sample_length"`
	LengthSec    float64        `json:"length_sec"`
	Slices       []SimplerSlice `json:"slices"`
}

func convertSimplerSlices(in live.SimplerSlices) SimplerSlicesOutput {
	out := SimplerSlicesOutput{
		TrackIndex:   in.TrackIndex,
		DeviceIndex:  in.DeviceIndex,
		SampleRate:   in.SampleRate,
		SampleLength: in.SampleLength,
		LengthSec:    in.LengthSec,
	}
	for _, s := range in.Slices {
		out.Slices = append(out.Slices, SimplerSlice{
			Index:       s.Index,
			StartSample: s.StartSample,
			StartSec:    s.StartSec,
			Note:        s.Note,
		})
	}
	return out
}

func parseSimplerSlices(res []any) (SimplerSlicesOutput, error) {
	in, err := live.ParseSimplerSlices(res)
	return convertSimplerSlices(in), err
}

func newAbletonGetSimplerSlices(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[GetSimplerSlicesInput, SimplerSlicesOutput]{
		Name:        "ableton_get_simpler_slices",
		Description: "Ableton Live: get the Simpler slice map (start position in samples and seconds per slice, plus default C1-based MIDI note); requires a sliced sample and the browser patch",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input GetSimplerSlicesInput) (SimplerSlicesOutput, error) {
			if input.TrackIndex < 0 || input.DeviceIndex < 0 {
				return SimplerSlicesOutput{}, errors.New("track_index and device_index must be >= 0")
			}
			in, err := client.SimplerSlices(ctx, input.TrackIndex, input.DeviceIndex)
			return convertSimplerSlices(in), err
		},
	})
}
