package tools

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/abletonosc"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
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

func NewAbletonGetTrackMeter(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[TrackMeterInput, MeterOutput]{
		Name:        "ableton_get_track_meter",
		Description: "Ableton Live: get track output meter levels",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input TrackMeterInput) (MeterOutput, error) {
			if input.TrackIndex < 0 {
				return MeterOutput{}, errors.New("track_index must be >= 0")
			}
			idx := int32(input.TrackIndex)
			level, err := queryMeter(client, "/live/track/get/output_meter_level", idx)
			if err != nil {
				return MeterOutput{}, err
			}
			left, err := queryMeter(client, "/live/track/get/output_meter_left", idx)
			if err != nil {
				return MeterOutput{}, err
			}
			right, err := queryMeter(client, "/live/track/get/output_meter_right", idx)
			if err != nil {
				return MeterOutput{}, err
			}
			ti := input.TrackIndex
			return MeterOutput{TrackIndex: &ti, Level: level, Left: left, Right: right}, nil
		},
	})
}

func NewAbletonGetMasterMeter(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[struct{}, MeterOutput]{
		Name:        "ableton_get_master_meter",
		Description: "Ableton Live: get master output meter levels (requires master patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (MeterOutput, error) {
			level, err := queryMeter(client, "/live/master/get/output_meter_level")
			if err != nil {
				return MeterOutput{}, err
			}
			left, err := queryMeter(client, "/live/master/get/output_meter_left")
			if err != nil {
				return MeterOutput{}, err
			}
			right, err := queryMeter(client, "/live/master/get/output_meter_right")
			if err != nil {
				return MeterOutput{}, err
			}
			return MeterOutput{Level: level, Left: left, Right: right}, nil
		},
	})
}

func NewAbletonGetMasterVolume(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[struct{}, MasterVolumeOutput]{
		Name:        "ableton_get_master_volume",
		Description: "Ableton Live: get master volume, raw and as Live displays it in dB (requires master patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (MasterVolumeOutput, error) {
			return getMasterVolume(client)
		},
	})
}

func getMasterVolume(client oscQuerier) (MasterVolumeOutput, error) {
	res, err := client.Query("/live/master/get/volume")
	if err != nil {
		return MasterVolumeOutput{}, err
	}
	if err := ensureResponseLen(res, 1); err != nil {
		return MasterVolumeOutput{}, err
	}
	v, err := abletonosc.AsFloat64(res[0])
	if err != nil {
		return MasterVolumeOutput{}, err
	}
	out := MasterVolumeOutput{Volume: v}
	if level, err := queryMixerLevel(client, masterVolumeTarget()); err == nil {
		out.Display = level.Display
	}
	return out, nil
}

func NewAbletonSetMasterVolume(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[SetMasterVolumeInput, MixerLevelOutput]{
		Name:        "ableton_set_master_volume",
		Description: "Ableton Live: set master volume as dB (`db`), as a change in dB (`delta_db`), or as a raw position (`volume`). Returns the level Live now displays (requires master patch).",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetMasterVolumeInput) (MixerLevelOutput, error) {
			return setMasterVolume(client, input)
		},
	})
}

func setMasterVolume(c mixerDBClient, input SetMasterVolumeInput) (MixerLevelOutput, error) {
	level, err := applyLevelChange(c, masterVolumeTarget(),
		levelChange{Raw: input.Volume, DB: input.DB, DeltaDB: input.DeltaDB}, "volume")
	if err != nil {
		return MixerLevelOutput{}, err
	}
	return MixerLevelOutput{Value: level.Raw, Display: level.Display}, nil
}

func NewAbletonGetMasterDevices(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[struct{}, MasterDevicesOutput]{
		Name:        "ableton_get_master_devices",
		Description: "Ableton Live: list devices on master track (requires master patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (MasterDevicesOutput, error) {
			namesRes, err := client.Query("/live/master/get/devices/name")
			if err != nil {
				return MasterDevicesOutput{}, err
			}
			classRes, err := client.Query("/live/master/get/devices/class_name")
			if err != nil {
				return MasterDevicesOutput{}, err
			}
			typeRes, err := client.Query("/live/master/get/devices/type")
			if err != nil {
				return MasterDevicesOutput{}, err
			}
			n := len(namesRes)
			if len(classRes) < n {
				n = len(classRes)
			}
			if len(typeRes) < n {
				n = len(typeRes)
			}
			devices := make([]TrackDevice, 0, n)
			for i := 0; i < n; i++ {
				t, err := abletonosc.AsInt(typeRes[i])
				if err != nil {
					return MasterDevicesOutput{}, err
				}
				devices = append(devices, TrackDevice{
					Name:      fmt.Sprint(namesRes[i]),
					ClassName: fmt.Sprint(classRes[i]),
					Type:      t,
				})
			}
			return MasterDevicesOutput{Devices: devices}, nil
		},
	})
}

func NewAbletonGetMasterDeviceParameters(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[MasterDeviceParametersInput, DeviceParametersOutput]{
		Name:        "ableton_get_master_device_parameters",
		Description: "Ableton Live: get master device parameters (requires master patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input MasterDeviceParametersInput) (DeviceParametersOutput, error) {
			if input.DeviceIndex < 0 {
				return DeviceParametersOutput{}, errors.New("device_index must be >= 0")
			}
			idx := int32(input.DeviceIndex)
			namesRes, err := client.Query("/live/master/device/get/parameters/name", idx)
			if err != nil {
				return DeviceParametersOutput{}, err
			}
			valuesRes, err := client.Query("/live/master/device/get/parameters/value", idx)
			if err != nil {
				return DeviceParametersOutput{}, err
			}
			minsRes, err := client.Query("/live/master/device/get/parameters/min", idx)
			if err != nil {
				return DeviceParametersOutput{}, err
			}
			maxsRes, err := client.Query("/live/master/device/get/parameters/max", idx)
			if err != nil {
				return DeviceParametersOutput{}, err
			}
			names := skipLeadingIndex(namesRes)
			values := skipLeadingIndex(valuesRes)
			mins := skipLeadingIndex(minsRes)
			maxs := skipLeadingIndex(maxsRes)
			n := len(names)
			if len(values) < n {
				n = len(values)
			}
			if len(mins) < n {
				n = len(mins)
			}
			if len(maxs) < n {
				n = len(maxs)
			}
			params := make([]DeviceParameter, 0, n)
			for i := 0; i < n; i++ {
				v, err := abletonosc.AsFloat64(values[i])
				if err != nil {
					return DeviceParametersOutput{}, err
				}
				mn, err := abletonosc.AsFloat64(mins[i])
				if err != nil {
					return DeviceParametersOutput{}, err
				}
				mx, err := abletonosc.AsFloat64(maxs[i])
				if err != nil {
					return DeviceParametersOutput{}, err
				}
				params = append(params, DeviceParameter{
					Index: i,
					Name:  fmt.Sprint(names[i]),
					Value: v,
					Min:   mn,
					Max:   mx,
				})
			}
			return DeviceParametersOutput{
				TrackIndex:  -1,
				DeviceIndex: input.DeviceIndex,
				Parameters:  params,
			}, nil
		},
	})
}

func NewAbletonSetMasterDeviceParameter(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[SetMasterDeviceParameterInput, SentOutput]{
		Name:        "ableton_set_master_device_parameter",
		Description: "Ableton Live: set a master device parameter (requires master patch)",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetMasterDeviceParameterInput) (SentOutput, error) {
			if input.DeviceIndex < 0 || input.ParameterIndex < 0 {
				return SentOutput{}, errors.New("device_index and parameter_index must be >= 0")
			}
			if _, err := client.Query(
				"/live/master/device/set/parameter/value",
				int32(input.DeviceIndex),
				int32(input.ParameterIndex),
				float32(input.Value),
			); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func NewAbletonLoadOnMaster(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[LoadOnMasterInput, LoadOnMasterOutput]{
		Name:        "ableton_load_on_master",
		Description: "Ableton Live: load a Browser item onto the master track (requires browser+master patch)",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input LoadOnMasterInput) (LoadOnMasterOutput, error) {
			if input.RootName == "" || input.ItemName == "" {
				return LoadOnMasterOutput{}, errors.New("root_name and item_name are required")
			}
			res, err := client.QueryWithTimeout(
				10*time.Second,
				"/live/browser/load_at_path",
				loadAtPathArgs(-1, input.RootName, input.PathParts, input.ItemName)...,
			)
			if err != nil {
				return LoadOnMasterOutput{}, err
			}
			parsed, err := parseLoadAtPathResponse(res)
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

func queryMeter(client *abletonosc.Client, address string, args ...interface{}) (float64, error) {
	res, err := client.Query(address, args...)
	if err != nil {
		return 0, err
	}
	// track meter: [track_index, value]; master meter: [value]
	if len(res) >= 2 {
		return abletonosc.AsFloat64(res[1])
	}
	if len(res) >= 1 {
		return abletonosc.AsFloat64(res[0])
	}
	return 0, errors.New("empty meter response")
}

func skipLeadingIndex(res []interface{}) []interface{} {
	if len(res) == 0 {
		return res
	}
	return res[1:]
}
