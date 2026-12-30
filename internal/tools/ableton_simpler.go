package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/preset"
)

// SlicePresetStore persists Simpler slice-map presets.
type SlicePresetStore interface {
	Dir() string
	Save(p preset.SlicePreset) (string, error)
	Load(name string) (preset.SlicePreset, error)
	List() ([]string, error)
}

type SimplerInput struct {
	Action       string `json:"action" jsonschema:"Action: get (read Simpler state), get_slices (read slice map with sample/sec/MIDI note), or set (update playback_mode, slicing_style, and/or beat_division)" schema:"enum=get,enum=get_slices,enum=set"`
	TrackIndex   int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex  int    `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_devices)" schema:"minimum=0"`
	PlaybackMode string `json:"playback_mode,omitempty" jsonschema:"For set: classic, one_shot, or slicing"`
	SlicingStyle string `json:"slicing_style,omitempty" jsonschema:"For set: transient, beat, region, or manual"`
	BeatDivision string `json:"beat_division,omitempty" jsonschema:"For set (when style=beat): 1/16, 1/16T, 1/8, 1/8T, 1/4, 1/4T, 1/2, 1/2T, 1 Bar, 2 Bars, 4 Bars"`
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

type SimplerSlice struct {
	Index       int     `json:"index"`
	StartSample int     `json:"start_sample"`
	StartSec    float64 `json:"start_sec"`
	Note        int     `json:"note" jsonschema:"Default C1-based MIDI note (36 + index); Live's slice-to-note mapping in Slicing mode"`
}

type SimplerOutput struct {
	Action       string         `json:"action"`
	TrackIndex   int            `json:"track_index"`
	DeviceIndex  int            `json:"device_index"`
	State        *SimplerState  `json:"state,omitempty"`
	SampleRate   *int           `json:"sample_rate,omitempty"`
	SampleLength *int           `json:"sample_length,omitempty"`
	LengthSec    *float64       `json:"length_sec,omitempty"`
	Slices       []SimplerSlice `json:"slices,omitempty"`
}

type SlicePresetInput struct {
	Action      string `json:"action" jsonschema:"Action: save (save Simpler slice map to JSON preset), load (restore saved preset onto Simpler), or list (list saved presets)" schema:"enum=save,enum=load,enum=list"`
	TrackIndex  *int   `json:"track_index,omitempty" jsonschema:"For save/load: track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex *int   `json:"device_index,omitempty" jsonschema:"For save/load: device index on the track (0-based)" schema:"minimum=0"`
	Name        string `json:"name,omitempty" jsonschema:"For save/load: preset name"`
	Force       *bool  `json:"force,omitempty" jsonschema:"For load: apply even if the loaded sample length differs from the preset (default false)"`
}

type SlicePresetOutput struct {
	Action       string        `json:"action"`
	Name         string        `json:"name,omitempty"`
	Path         string        `json:"path,omitempty"`
	NumSlices    *int          `json:"num_slices,omitempty"`
	SampleRate   *int          `json:"sample_rate,omitempty"`
	SampleLength *int          `json:"sample_length,omitempty"`
	State        *SimplerState `json:"state,omitempty"`
	Dir          string        `json:"dir,omitempty"`
	Presets      []string      `json:"presets,omitempty"`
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

func convertSimplerSlicesList(in []live.SimplerSlice) []SimplerSlice {
	out := make([]SimplerSlice, 0, len(in))
	for _, s := range in {
		out = append(out, SimplerSlice{
			Index:       s.Index,
			StartSample: s.StartSample,
			StartSec:    s.StartSec,
			Note:        s.Note,
		})
	}
	return out
}

func derefIntOr(p *int, def int) int {
	if p != nil {
		return *p
	}
	return def
}

func newAbletonSimpler(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SimplerInput, SimplerOutput]{
		Name:        "ableton_simpler",
		Description: "Ableton Live: inspect or configure a Simpler device — read state (action=get), read slice map with sample/sec/MIDI note positions (action=get_slices), or update playback_mode, slicing_style, and/or beat_division (action=set). Requires the browser patch.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in SimplerInput) (SimplerOutput, error) {
			if in.TrackIndex < 0 || in.DeviceIndex < 0 {
				return SimplerOutput{}, errors.New("track_index and device_index must be >= 0")
			}
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "get":
				s, err := client.Simpler(ctx, in.TrackIndex, in.DeviceIndex)
				if err != nil {
					return SimplerOutput{}, err
				}
				st := convertSimplerState(s)
				return SimplerOutput{Action: "get", TrackIndex: in.TrackIndex, DeviceIndex: in.DeviceIndex, State: &st}, nil

			case "get_slices":
				sl, err := client.SimplerSlices(ctx, in.TrackIndex, in.DeviceIndex)
				if err != nil {
					return SimplerOutput{}, err
				}
				sr, slen, lsec := sl.SampleRate, sl.SampleLength, sl.LengthSec
				return SimplerOutput{
					Action:       "get_slices",
					TrackIndex:   sl.TrackIndex,
					DeviceIndex:  sl.DeviceIndex,
					SampleRate:   &sr,
					SampleLength: &slen,
					LengthSec:    &lsec,
					Slices:       convertSimplerSlicesList(sl.Slices),
				}, nil

			case "set":
				pm := strings.TrimSpace(in.PlaybackMode)
				style := strings.TrimSpace(in.SlicingStyle)
				bd := strings.TrimSpace(in.BeatDivision)
				if pm == "" && style == "" && bd == "" {
					return SimplerOutput{}, errors.New("provide playback_mode, slicing_style, and/or beat_division")
				}
				pmIdx, styleIdx, bdIdx := -1, -1, -1
				if pm != "" {
					idx, ok := live.IndexForName(live.SimplerPlaybackModes, pm)
					if !ok {
						return SimplerOutput{}, fmt.Errorf("invalid playback_mode %q; use one of: %s", pm, strings.Join(live.SimplerPlaybackModes, ", "))
					}
					pmIdx = idx
				}
				if style != "" {
					idx, ok := live.IndexForName(live.SimplerSlicingStyles, style)
					if !ok {
						return SimplerOutput{}, fmt.Errorf("invalid slicing_style %q; use one of: %s", style, strings.Join(live.SimplerSlicingStyles, ", "))
					}
					styleIdx = idx
				}
				if bd != "" {
					idx, ok := live.IndexForName(live.SimplerBeatDivisions, bd)
					if !ok {
						return SimplerOutput{}, fmt.Errorf("invalid beat_division %q; use one of: %s", bd, strings.Join(live.SimplerBeatDivisions, ", "))
					}
					bdIdx = idx
				}

				if pmIdx >= 0 {
					if err := client.SetSimplerProperty(ctx, in.TrackIndex, in.DeviceIndex, "playback_mode", pmIdx); err != nil {
						return SimplerOutput{}, err
					}
				}
				if styleIdx >= 0 {
					if err := client.SetSimplerProperty(ctx, in.TrackIndex, in.DeviceIndex, "slicing_style", styleIdx); err != nil {
						return SimplerOutput{}, err
					}
				}
				if bdIdx >= 0 {
					if err := client.SetSimplerProperty(ctx, in.TrackIndex, in.DeviceIndex, "slicing_beat_division", bdIdx); err != nil {
						return SimplerOutput{}, err
					}
				}
				s, err := client.Simpler(ctx, in.TrackIndex, in.DeviceIndex)
				if err != nil {
					return SimplerOutput{}, err
				}
				st := convertSimplerState(s)
				return SimplerOutput{Action: "set", TrackIndex: in.TrackIndex, DeviceIndex: in.DeviceIndex, State: &st}, nil

			default:
				return SimplerOutput{}, fmt.Errorf("action must be get, get_slices, or set, got %q", in.Action)
			}
		},
	})
}

func newAbletonSlicePreset(client *live.Client, store SlicePresetStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SlicePresetInput, SlicePresetOutput]{
		Name:        "ableton_slice_preset",
		Description: "Ableton Live: save a Simpler's slice map to a reusable JSON preset (action=save), restore a saved preset onto a Simpler (action=load; guards sample length unless force=true), or list saved presets (action=list). Save/load require the browser patch.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in SlicePresetInput) (SlicePresetOutput, error) {
			if store == nil {
				return SlicePresetOutput{}, errors.New("slice preset store is not configured")
			}
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "list":
				presets, err := store.List()
				if err != nil {
					return SlicePresetOutput{}, err
				}
				return SlicePresetOutput{Action: "list", Dir: store.Dir(), Presets: presets}, nil

			case "save":
				if in.TrackIndex == nil || *in.TrackIndex < 0 || in.DeviceIndex == nil || *in.DeviceIndex < 0 {
					return SlicePresetOutput{}, errors.New("track_index and device_index (>= 0) are required for save")
				}
				rawSlices, err := client.SimplerSlices(ctx, *in.TrackIndex, *in.DeviceIndex)
				if err != nil {
					return SlicePresetOutput{}, err
				}
				state, err := client.Simpler(ctx, *in.TrackIndex, *in.DeviceIndex)
				if err != nil {
					return SlicePresetOutput{}, err
				}
				starts := make([]int, 0, len(rawSlices.Slices))
				for _, s := range rawSlices.Slices {
					starts = append(starts, s.StartSample)
				}
				if len(starts) == 0 {
					return SlicePresetOutput{}, errors.New("no slices to save (slice the sample first, or check the Simpler is in a sliced state)")
				}
				p := preset.SlicePreset{
					Name:                strings.TrimSpace(in.Name),
					SampleRate:          rawSlices.SampleRate,
					SampleLength:        rawSlices.SampleLength,
					PlaybackMode:        state.PlaybackMode,
					SlicingStyle:        derefIntOr(state.SlicingStyle, 3),
					SlicingBeatDivision: derefIntOr(state.SlicingBeatDivision, -1),
					Slices:              starts,
				}
				path, err := store.Save(p)
				if err != nil {
					return SlicePresetOutput{}, err
				}
				n, sr, slen := len(p.Slices), p.SampleRate, p.SampleLength
				return SlicePresetOutput{
					Action:       "save",
					Name:         p.Name,
					Path:         path,
					NumSlices:    &n,
					SampleRate:   &sr,
					SampleLength: &slen,
				}, nil

			case "load":
				if in.TrackIndex == nil || *in.TrackIndex < 0 || in.DeviceIndex == nil || *in.DeviceIndex < 0 {
					return SlicePresetOutput{}, errors.New("track_index and device_index (>= 0) are required for load")
				}
				p, err := store.Load(in.Name)
				if err != nil {
					return SlicePresetOutput{}, err
				}
				if len(p.Slices) == 0 {
					return SlicePresetOutput{}, errors.New("preset has no slices")
				}
				force := in.Force != nil && *in.Force
				if !force {
					current, err := client.SimplerSlices(ctx, *in.TrackIndex, *in.DeviceIndex)
					if err != nil {
						return SlicePresetOutput{}, err
					}
					if p.SampleLength > 0 && current.SampleLength > 0 && p.SampleLength != current.SampleLength {
						return SlicePresetOutput{}, fmt.Errorf("loaded sample length %d != preset %d; load the same sample or set force=true", current.SampleLength, p.SampleLength)
					}
				}
				if _, err := client.SetSimplerSlices(ctx, *in.TrackIndex, *in.DeviceIndex, p.Slices); err != nil {
					return SlicePresetOutput{}, err
				}
				if err := client.SetSimplerProperty(ctx, *in.TrackIndex, *in.DeviceIndex, "playback_mode", p.PlaybackMode); err != nil {
					return SlicePresetOutput{}, err
				}
				s, err := client.Simpler(ctx, *in.TrackIndex, *in.DeviceIndex)
				if err != nil {
					return SlicePresetOutput{}, err
				}
				st := convertSimplerState(s)
				return SlicePresetOutput{Action: "load", Name: p.Name, State: &st}, nil

			default:
				return SlicePresetOutput{}, fmt.Errorf("action must be save, load, or list, got %q", in.Action)
			}
		},
	})
}
