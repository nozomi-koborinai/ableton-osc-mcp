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

func sliceStartSamples(slices []SimplerSlice) []int {
	out := make([]int, 0, len(slices))
	for _, s := range slices {
		out = append(out, s.StartSample)
	}
	return out
}

func derefIntOr(p *int, def int) int {
	if p != nil {
		return *p
	}
	return def
}

type SaveSlicePresetInput struct {
	TrackIndex  int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int    `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	Name        string `json:"name" jsonschema:"Preset name (stored as JSON under the app config dir)"`
}

type SlicePresetOutput struct {
	Name         string `json:"name"`
	Path         string `json:"path"`
	NumSlices    int    `json:"num_slices"`
	SampleRate   int    `json:"sample_rate"`
	SampleLength int    `json:"sample_length"`
	Note         string `json:"note,omitempty"`
}

func newAbletonSaveSlicePreset(client *live.Client, store SlicePresetStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SaveSlicePresetInput, SlicePresetOutput]{
		Name:        "ableton_save_slice_preset",
		Description: "Ableton Live: save a Simpler's slice map (slice points in sample frames + slicing/playback modes) to a reusable JSON preset under the app config dir. Reproduce later on the same sample with ableton_load_slice_preset. Requires the browser patch",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SaveSlicePresetInput) (SlicePresetOutput, error) {
			if input.TrackIndex < 0 || input.DeviceIndex < 0 {
				return SlicePresetOutput{}, errors.New("track_index and device_index must be >= 0")
			}
			if store == nil {
				return SlicePresetOutput{}, errors.New("slice preset store is not configured")
			}
			rawSlices, err := client.SimplerSlices(ctx, input.TrackIndex, input.DeviceIndex)
			if err != nil {
				return SlicePresetOutput{}, err
			}
			slicesOut := convertSimplerSlices(rawSlices)
			state, err := client.Simpler(ctx, input.TrackIndex, input.DeviceIndex)
			if err != nil {
				return SlicePresetOutput{}, err
			}
			p := preset.SlicePreset{
				Name:                strings.TrimSpace(input.Name),
				SampleRate:          slicesOut.SampleRate,
				SampleLength:        slicesOut.SampleLength,
				PlaybackMode:        state.PlaybackMode,
				SlicingStyle:        derefIntOr(state.SlicingStyle, 3),
				SlicingBeatDivision: derefIntOr(state.SlicingBeatDivision, -1),
				Slices:              sliceStartSamples(slicesOut.Slices),
			}
			if len(p.Slices) == 0 {
				return SlicePresetOutput{}, errors.New("no slices to save (slice the sample first, or check the Simpler is in a sliced state)")
			}
			path, err := store.Save(p)
			if err != nil {
				return SlicePresetOutput{}, err
			}
			return SlicePresetOutput{
				Name:         p.Name,
				Path:         path,
				NumSlices:    len(p.Slices),
				SampleRate:   p.SampleRate,
				SampleLength: p.SampleLength,
			}, nil
		},
	})
}

type LoadSlicePresetInput struct {
	TrackIndex  int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int    `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	Name        string `json:"name" jsonschema:"Preset name to restore"`
	Force       *bool  `json:"force,omitempty" jsonschema:"Apply even if the loaded sample length differs from the preset (default false)"`
}

func newAbletonLoadSlicePreset(client *live.Client, store SlicePresetStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[LoadSlicePresetInput, SimplerState]{
		Name:        "ableton_load_slice_preset",
		Description: "Ableton Live: restore a saved slice preset onto a Simpler (switches to Manual slicing and re-inserts the saved slice points). Guards against a mismatched sample by length unless force=true. Requires the browser patch. Returns the resulting Simpler state",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input LoadSlicePresetInput) (SimplerState, error) {
			if input.TrackIndex < 0 || input.DeviceIndex < 0 {
				return SimplerState{}, errors.New("track_index and device_index must be >= 0")
			}
			if store == nil {
				return SimplerState{}, errors.New("slice preset store is not configured")
			}
			p, err := store.Load(input.Name)
			if err != nil {
				return SimplerState{}, err
			}
			if len(p.Slices) == 0 {
				return SimplerState{}, errors.New("preset has no slices")
			}
			force := input.Force != nil && *input.Force
			if !force {
				current, err := client.SimplerSlices(ctx, input.TrackIndex, input.DeviceIndex)
				if err != nil {
					return SimplerState{}, err
				}
				if p.SampleLength > 0 && current.SampleLength > 0 && p.SampleLength != current.SampleLength {
					return SimplerState{}, fmt.Errorf("loaded sample length %d != preset %d; load the same sample or set force=true", current.SampleLength, p.SampleLength)
				}
			}
			if _, err := client.SetSimplerSlices(ctx, input.TrackIndex, input.DeviceIndex, p.Slices); err != nil {
				return SimplerState{}, err
			}
			// Restore playback mode so a slicing preset plays as slices again.
			if err := client.SetSimplerProperty(ctx, input.TrackIndex, input.DeviceIndex, "playback_mode", p.PlaybackMode); err != nil {
				return SimplerState{}, err
			}
			s, err := client.Simpler(ctx, input.TrackIndex, input.DeviceIndex)
			return convertSimplerState(s), err
		},
	})
}

type ListSlicePresetsOutput struct {
	Dir     string   `json:"dir"`
	Presets []string `json:"presets"`
}

func newAbletonListSlicePresets(store SlicePresetStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[struct{}, ListSlicePresetsOutput]{
		Name:        "ableton_list_slice_presets",
		Description: "Ableton Live: list saved slice presets (names) available for ableton_load_slice_preset.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (ListSlicePresetsOutput, error) {
			if store == nil {
				return ListSlicePresetsOutput{}, errors.New("slice preset store is not configured")
			}
			presets, err := store.List()
			if err != nil {
				return ListSlicePresetsOutput{}, err
			}
			return ListSlicePresetsOutput{Dir: store.Dir(), Presets: presets}, nil
		},
	})
}
