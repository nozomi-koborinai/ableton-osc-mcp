package tools

import (
	"context"
	"errors"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
)

type TrackMeterInput struct {
	TrackIndex int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
}

type MeterOutput struct {
	TrackIndex *int    `json:"track_index,omitempty"`
	Level      float64 `json:"level" jsonschema:"Combined output meter level (0.0-1.0)"`
	Left       float64 `json:"left"`
	Right      float64 `json:"right"`
}

type MasterVolumeOutput struct {
	Volume  float64 `json:"volume" jsonschema:"Master volume, raw (0.0=silence, ~0.85=0dB)"`
	Display string  `json:"display,omitempty" jsonschema:"The level as Live shows it, e.g. -3.0 dB (needs the dB mixer patch)"`
}

type SetMasterVolumeInput struct {
	Volume  *float64 `json:"volume,omitempty" jsonschema:"Raw master volume 0.0-1.0 (~0.85 = 0 dB). Give exactly one of volume, db, delta_db" schema:"minimum=0,maximum=1"`
	DB      *float64 `json:"db,omitempty" jsonschema:"Absolute level in dB as Live displays it (e.g. -3)"`
	DeltaDB *float64 `json:"delta_db,omitempty" jsonschema:"Change from the current level in dB"`
}

type MasterDevicesOutput struct {
	Devices []TrackDevice `json:"devices"`
}

type MasterDeviceParametersInput struct {
	DeviceIndex int `json:"device_index" jsonschema:"Device index on the master track (0-based; from ableton_get_master_devices)" schema:"minimum=0"`
}

type SetMasterDeviceParameterInput struct {
	DeviceIndex    int     `json:"device_index" jsonschema:"Device index on the master track (0-based; from ableton_get_master_devices)" schema:"minimum=0"`
	ParameterIndex int     `json:"parameter_index" jsonschema:"Parameter index (from get_master_device_parameters)" schema:"minimum=0"`
	Value          float64 `json:"value" jsonschema:"Parameter value to set"`
}

type LoadOnMasterInput struct {
	RootName  string   `json:"root_name" jsonschema:"Browser root (e.g. Audio Effects)"`
	PathParts []string `json:"path_parts,omitempty" jsonschema:"Optional folder path under root"`
	ItemName  string   `json:"item_name" jsonschema:"Preset/device filename (e.g. Limiter.adv)"`
}

type LoadOnMasterOutput struct {
	Loaded        string `json:"loaded"`
	DevicesBefore int    `json:"devices_before"`
	DevicesAfter  int    `json:"devices_after"`
}

func newAbletonGetTrackMeter(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TrackMeterInput, MeterOutput]{
		Name:        "ableton_get_track_meter",
		Description: "Ableton Live: get track output meter levels",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input TrackMeterInput) (MeterOutput, error) {
			if input.TrackIndex < 0 {
				return MeterOutput{}, errors.New("track_index must be >= 0")
			}
			m, err := client.TrackMeter(ctx, input.TrackIndex)
			if err != nil {
				return MeterOutput{}, err
			}
			ti := input.TrackIndex
			return MeterOutput{TrackIndex: &ti, Level: m.Level, Left: m.Left, Right: m.Right}, nil
		},
	})
}

func newAbletonGetMasterMeter(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[struct{}, MeterOutput]{
		Name:        "ableton_get_master_meter",
		Description: "Ableton Live: get master output meter levels (requires master patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (MeterOutput, error) {
			m, err := client.TrackMeter(ctx, live.MasterTrack)
			if err != nil {
				return MeterOutput{}, err
			}
			return MeterOutput{Level: m.Level, Left: m.Left, Right: m.Right}, nil
		},
	})
}

func newAbletonGetMasterVolume(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[struct{}, MasterVolumeOutput]{
		Name:        "ableton_get_master_volume",
		Description: "Ableton Live: get master volume, raw and as Live displays it in dB (requires master patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (MasterVolumeOutput, error) {
			return getMasterVolume(ctx, client)
		},
	})
}

func getMasterVolume(ctx context.Context, client *live.Client) (MasterVolumeOutput, error) {
	v, err := client.TrackVolumeRaw(ctx, live.MasterTrack)
	if err != nil {
		return MasterVolumeOutput{}, err
	}
	out := MasterVolumeOutput{Volume: v}
	if level, err := mixer.QueryLevel(ctx, client, live.MasterVolumeTarget()); err == nil {
		out.Display = level.Display
	}
	return out, nil
}

func newAbletonSetMasterVolume(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetMasterVolumeInput, MixerLevelOutput]{
		Name:        "ableton_set_master_volume",
		Description: "Ableton Live: set master volume as dB (`db`), as a change in dB (`delta_db`), or as a raw position (`volume`). Returns the level Live now displays (requires master patch).",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetMasterVolumeInput) (MixerLevelOutput, error) {
			return setMasterVolume(ctx, client, input)
		},
	})
}

func setMasterVolume(ctx context.Context, c *live.Client, input SetMasterVolumeInput) (MixerLevelOutput, error) {
	level, err := mixer.ApplyLevelChange(ctx, c, live.MasterVolumeTarget(),
		mixer.LevelChange{Raw: input.Volume, DB: input.DB, DeltaDB: input.DeltaDB}, "volume")
	if err != nil {
		return MixerLevelOutput{}, err
	}
	return MixerLevelOutput{Value: level.Raw, Display: level.Display}, nil
}

func newAbletonGetMasterDevices(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[struct{}, MasterDevicesOutput]{
		Name:        "ableton_get_master_devices",
		Description: "Ableton Live: list devices on master track (requires master patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (MasterDevicesOutput, error) {
			raw, err := client.Devices(ctx, live.MasterTrack)
			if err != nil {
				return MasterDevicesOutput{}, err
			}
			devices := make([]TrackDevice, 0, len(raw))
			for _, d := range raw {
				devices = append(devices, TrackDevice{
					Name:      d.Name,
					ClassName: d.ClassName,
					Type:      d.Type,
				})
			}
			return MasterDevicesOutput{Devices: devices}, nil
		},
	})
}

func newAbletonGetMasterDeviceParameters(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[MasterDeviceParametersInput, DeviceParametersOutput]{
		Name:        "ableton_get_master_device_parameters",
		Description: "Ableton Live: get master device parameters (requires master patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input MasterDeviceParametersInput) (DeviceParametersOutput, error) {
			if input.DeviceIndex < 0 {
				return DeviceParametersOutput{}, errors.New("device_index must be >= 0")
			}
			params, err := client.DeviceParameters(ctx, live.MasterTrack, input.DeviceIndex)
			if err != nil {
				return DeviceParametersOutput{}, err
			}
			return DeviceParametersOutput{
				TrackIndex:  live.MasterTrack,
				DeviceIndex: input.DeviceIndex,
				Parameters:  deviceParametersFromLive(params),
			}, nil
		},
	})
}

func newAbletonSetMasterDeviceParameter(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetMasterDeviceParameterInput, SentOutput]{
		Name:        "ableton_set_master_device_parameter",
		Description: "Ableton Live: set a master device parameter (requires master patch)",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetMasterDeviceParameterInput) (SentOutput, error) {
			if input.DeviceIndex < 0 || input.ParameterIndex < 0 {
				return SentOutput{}, errors.New("device_index and parameter_index must be >= 0")
			}
			if err := client.SetDeviceParameter(ctx, live.MasterTrack, input.DeviceIndex, input.ParameterIndex, input.Value); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func newAbletonLoadOnMaster(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[LoadOnMasterInput, LoadOnMasterOutput]{
		Name:        "ableton_load_on_master",
		Description: "Ableton Live: load a Browser item onto the master track (requires browser+master patch)",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input LoadOnMasterInput) (LoadOnMasterOutput, error) {
			if input.RootName == "" || input.ItemName == "" {
				return LoadOnMasterOutput{}, errors.New("root_name and item_name are required")
			}
			parsed, err := client.LoadBrowserPath(ctx, live.MasterTrack, input.RootName, input.PathParts, input.ItemName)
			if err != nil {
				return LoadOnMasterOutput{}, err
			}
			return LoadOnMasterOutput{
				Loaded:        parsed.Loaded,
				DevicesBefore: parsed.DevicesBefore,
				DevicesAfter:  parsed.DevicesAfter,
			}, nil
		},
	})
}
