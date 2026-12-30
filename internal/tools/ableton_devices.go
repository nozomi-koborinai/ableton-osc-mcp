package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/intent"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

// IntentStore persists named device-parameter intents.
type IntentStore interface {
	Dir() string
	Save(item intent.Intent) (string, error)
	Load(name string) (intent.Intent, error)
	List() ([]string, error)
}

type TrackDevice struct {
	Index     int    `json:"index"`
	Name      string `json:"name"`
	ClassName string `json:"class_name"`
	Type      int    `json:"type"`
}

type DevicesInput struct {
	Action      string `json:"action" jsonschema:"Action: list (list devices on a track or Master) or delete (delete a device from a regular track)" schema:"enum=list,enum=delete"`
	TrackIndex  int    `json:"track_index" jsonschema:"Track index (0-based regular tracks), or -1 for Master track (list only; requires master patch)" schema:"minimum=-1"`
	DeviceIndex *int   `json:"device_index,omitempty" jsonschema:"For delete: 0-based device index on the track" schema:"minimum=0"`
	Confirm     bool   `json:"confirm,omitempty" jsonschema:"For delete: must be true to execute; omit/false returns a preview showing device name and count without deleting"`
}

type DevicesOutput struct {
	Action        string        `json:"action"`
	TrackIndex    int           `json:"track_index"`
	Devices       []TrackDevice `json:"devices,omitempty"`
	DeviceIndex   *int          `json:"device_index,omitempty"`
	Status        string        `json:"status,omitempty"`
	DeviceName    string        `json:"device_name,omitempty"`
	DevicesBefore *int          `json:"devices_before,omitempty"`
	DevicesAfter  *int          `json:"devices_after,omitempty"`
}

type DeviceParameter struct {
	Index        int     `json:"index"`
	Name         string  `json:"name"`
	Value        float64 `json:"value"`
	DisplayValue string  `json:"display_value,omitempty" jsonschema:"Human-readable value with units or enum name (e.g. 37.0 Hz, 1/2, Ins); requires the browser patch"`
	Min          float64 `json:"min"`
	Max          float64 `json:"max"`
	IsQuantized  *bool   `json:"is_quantized,omitempty" jsonschema:"true for stepped/enum parameters such as filter type or mix mode"`
}

type DeviceParamsInput struct {
	TrackIndex     int      `json:"track_index" jsonschema:"Track index (0-based regular tracks), or -1 for Master track (requires master patch)" schema:"minimum=-1"`
	DeviceIndex    int      `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_devices)" schema:"minimum=0"`
	ParameterIndex *int     `json:"parameter_index,omitempty" jsonschema:"Omit to list all parameters; provide with value or display_value to set one parameter" schema:"minimum=0"`
	Value          *float64 `json:"value,omitempty" jsonschema:"Raw numeric parameter value to set (mutually exclusive with display_value)"`
	DisplayValue   string   `json:"display_value,omitempty" jsonschema:"Human-readable value to set on regular tracks (e.g. '180 Hz', '-3.5 dB', '50 %', 'Ins'); requires browser patch"`
}

type DeviceParamsOutput struct {
	TrackIndex     int               `json:"track_index"`
	DeviceIndex    int               `json:"device_index"`
	Parameters     []DeviceParameter `json:"parameters,omitempty"`
	ParameterIndex *int              `json:"parameter_index,omitempty"`
	Status         string            `json:"status,omitempty"`
	Value          *float64          `json:"value,omitempty"`
	DisplayValue   string            `json:"display_value,omitempty"`
	Options        []string          `json:"options,omitempty" jsonschema:"Available enum options when display_value does not match"`
}

type DeviceSidechainInput struct {
	TrackIndex     int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex    int    `json:"device_index" jsonschema:"Device index on the track (0-based; usually a Compressor)" schema:"minimum=0"`
	RoutingType    string `json:"routing_type,omitempty" jsonschema:"Set sidechain source track name (from available_types). Omit both routing_type and routing_channel to read"`
	RoutingChannel string `json:"routing_channel,omitempty" jsonschema:"Set sidechain channel within the source (from available_channels)"`
}

type DeviceSidechainOutput struct {
	TrackIndex        int      `json:"track_index"`
	DeviceIndex       int      `json:"device_index"`
	RoutingType       string   `json:"routing_type,omitempty"`
	RoutingChannel    string   `json:"routing_channel,omitempty"`
	AvailableTypes    []string `json:"available_types,omitempty"`
	AvailableChannels []string `json:"available_channels,omitempty"`
}

type IntentSetting struct {
	Param string `json:"param" jsonschema:"Parameter name (e.g. Frequency) or numeric index"`
	Value string `json:"value" jsonschema:"Human-readable value (e.g. 180 Hz, HP, 60 %)"`
}

type ApplyIntentResult struct {
	Param        string  `json:"param"`
	ParamIndex   int     `json:"param_index"`
	Requested    string  `json:"requested"`
	Status       string  `json:"status"`
	Value        float64 `json:"value,omitempty"`
	DisplayValue string  `json:"display_value,omitempty"`
	Error        string  `json:"error,omitempty"`
}

type DeviceIntentInput struct {
	Action      string          `json:"action" jsonschema:"Action: apply (apply inline settings and/or a saved intent) or list (list saved intent names)" schema:"enum=apply,enum=list"`
	TrackIndex  *int            `json:"track_index,omitempty" jsonschema:"For apply: track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex *int            `json:"device_index,omitempty" jsonschema:"For apply: device index on the track (0-based)" schema:"minimum=0"`
	Name        string          `json:"name,omitempty" jsonschema:"For apply: intent name. With settings: also save under this name. Without settings: load and apply this saved intent"`
	Settings    []IntentSetting `json:"settings,omitempty" jsonschema:"For apply: inline parameter settings to apply (and save when name is given)"`
}

type DeviceIntentOutput struct {
	Action      string              `json:"action"`
	TrackIndex  *int                `json:"track_index,omitempty"`
	DeviceIndex *int                `json:"device_index,omitempty"`
	Name        string              `json:"name,omitempty"`
	Applied     *int                `json:"applied,omitempty"`
	Failed      *int                `json:"failed,omitempty"`
	Results     []ApplyIntentResult `json:"results,omitempty"`
	SavedPath   string              `json:"saved_path,omitempty"`
	Dir         string              `json:"dir,omitempty"`
	Intents     []string            `json:"intents,omitempty"`
}

func deviceParametersFromLive(in []live.DeviceParameter) []DeviceParameter {
	out := make([]DeviceParameter, 0, len(in))
	for _, p := range in {
		out = append(out, DeviceParameter{
			Index:        p.Index,
			Name:         p.Name,
			Value:        p.Value,
			DisplayValue: p.DisplayValue,
			Min:          p.Min,
			Max:          p.Max,
			IsQuantized:  p.IsQuantized,
		})
	}
	return out
}

func mapSidechainError(err error) error {
	var se *live.StatusError
	if !errors.As(err, &se) {
		return err
	}
	switch se.Code {
	case "unsupported_device":
		return actionable("unsupported_device", se.Message,
			"Load Ableton Compressor on the track, enable Sidechain, then retry.")
	case "invalid_track_index", "invalid_device_index":
		return actionable(se.Code, se.Message,
			"Call ableton_devices (action=list) and pick a valid Compressor device_index.")
	case "routing_not_found":
		return actionable("routing_not_found", se.Message,
			fmt.Sprintf("Pick one of: %s", strings.Join(se.Options, ", ")))
	default:
		return err
	}
}

func newAbletonDevices(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[DevicesInput, DevicesOutput]{
		Name:        "ableton_devices",
		Description: "Ableton Live: list devices on a track or Master (action=list; track_index=-1 for Master, requires master patch), or delete a device from a regular track (action=delete; requires browser patch and confirm=true — omit/false returns a preview with device name and count).",
		Annotations: mcpserver.Destructive(),
		Handler: func(ctx context.Context, in DevicesInput) (DevicesOutput, error) {
			if in.TrackIndex < live.MasterTrack {
				return DevicesOutput{}, errors.New("track_index must be -1 (Master) or >= 0")
			}
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "list":
				raw, err := client.Devices(ctx, in.TrackIndex)
				if err != nil {
					return DevicesOutput{}, err
				}
				devices := make([]TrackDevice, 0, len(raw))
				for i, d := range raw {
					devices = append(devices, TrackDevice{
						Index:     i,
						Name:      d.Name,
						ClassName: d.ClassName,
						Type:      d.Type,
					})
				}
				return DevicesOutput{Action: "list", TrackIndex: in.TrackIndex, Devices: devices}, nil

			case "delete":
				if in.TrackIndex < 0 {
					return DevicesOutput{}, errors.New("delete requires a regular track (track_index >= 0)")
				}
				if in.DeviceIndex == nil || *in.DeviceIndex < 0 {
					return DevicesOutput{}, errors.New("device_index (>= 0) is required for delete")
				}
				di := *in.DeviceIndex
				if !in.Confirm {
					desc := fmt.Sprintf("device %d on track %d", di, in.TrackIndex)
					if names, err := client.DeviceNames(ctx, in.TrackIndex); err == nil {
						if di < len(names) {
							desc = fmt.Sprintf("device %d %q from track %d (%d → %d devices)", di, names[di], in.TrackIndex, len(names), len(names)-1)
						}
					}
					return DevicesOutput{}, requireConfirm(false, "delete_device", desc)
				}
				r, err := client.DeleteDevice(ctx, in.TrackIndex, di)
				out := DevicesOutput{
					Action:        "delete",
					TrackIndex:    r.TrackIndex,
					DeviceIndex:   &di,
					Status:        r.Status,
					DeviceName:    r.DeviceName,
					DevicesBefore: r.DevicesBefore,
					DevicesAfter:  r.DevicesAfter,
				}
				if err != nil {
					if out.Status != "" {
						return out, wrapActionable(err, "delete_device_failed",
							"Call ableton_devices (action=list) to verify indices, then retry with confirm=true.")
					}
					return DevicesOutput{}, wrapActionable(err, "delete_device_failed",
						"Install/update the browser patch via `ableton-osc-mcp install-patch` and restart Live, or delete the device manually in Live.")
				}
				return out, nil

			default:
				return DevicesOutput{}, fmt.Errorf("action must be list or delete, got %q", in.Action)
			}
		},
	})
}

func newAbletonDeviceParams(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[DeviceParamsInput, DeviceParamsOutput]{
		Name:        "ableton_device_params",
		Description: "Ableton Live: list all parameters of a device on a track or Master (track_index=-1) when parameter_index is omitted, or set a single parameter by raw numeric `value` (regular tracks & Master) or human-readable `display_value` (e.g. '180 Hz', '-3.5 dB', 'Ins'; regular tracks, requires browser patch).",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in DeviceParamsInput) (DeviceParamsOutput, error) {
			if in.TrackIndex < live.MasterTrack {
				return DeviceParamsOutput{}, errors.New("track_index must be -1 (Master) or >= 0")
			}
			if in.DeviceIndex < 0 {
				return DeviceParamsOutput{}, errors.New("device_index must be >= 0")
			}

			displayVal := strings.TrimSpace(in.DisplayValue)
			if in.ParameterIndex == nil {
				if in.Value != nil || displayVal != "" {
					return DeviceParamsOutput{}, errors.New("parameter_index is required when setting value or display_value")
				}
				params, err := client.DeviceParameters(ctx, in.TrackIndex, in.DeviceIndex)
				if err != nil {
					return DeviceParamsOutput{}, err
				}
				return DeviceParamsOutput{
					TrackIndex:  in.TrackIndex,
					DeviceIndex: in.DeviceIndex,
					Parameters:  deviceParametersFromLive(params),
				}, nil
			}

			pi := *in.ParameterIndex
			if pi < 0 {
				return DeviceParamsOutput{}, errors.New("parameter_index must be >= 0")
			}
			if in.Value != nil && displayVal != "" {
				return DeviceParamsOutput{}, errors.New("provide either value or display_value, not both")
			}
			if in.Value == nil && displayVal == "" {
				return DeviceParamsOutput{}, errors.New("provide value or display_value when parameter_index is set")
			}

			if displayVal != "" {
				if in.TrackIndex == live.MasterTrack {
					return DeviceParamsOutput{}, errors.New("display_value is not supported on Master track (use numeric value)")
				}
				r, err := client.SetDeviceParameterString(ctx, in.TrackIndex, in.DeviceIndex, pi, displayVal)
				val := r.Value
				out := DeviceParamsOutput{
					TrackIndex:     r.TrackIndex,
					DeviceIndex:    r.DeviceIndex,
					ParameterIndex: &pi,
					Status:         r.Status,
					Value:          &val,
					DisplayValue:   r.DisplayValue,
					Options:        r.Options,
				}
				if err != nil {
					if out.Status != "" {
						return out, err
					}
					return out, fmt.Errorf("set parameter string failed (browser patch required): %w", err)
				}
				return out, nil
			}

			if err := client.SetDeviceParameter(ctx, in.TrackIndex, in.DeviceIndex, pi, *in.Value); err != nil {
				return DeviceParamsOutput{}, err
			}
			val := *in.Value
			return DeviceParamsOutput{
				TrackIndex:     in.TrackIndex,
				DeviceIndex:    in.DeviceIndex,
				ParameterIndex: &pi,
				Status:         "set",
				Value:          &val,
			}, nil
		},
	})
}

func newAbletonDeviceSidechain(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[DeviceSidechainInput, DeviceSidechainOutput]{
		Name:        "ableton_device_sidechain",
		Description: "Ableton Live: get a device's sidechain input routing and available sources/channels (omit routing_type and routing_channel), or set routing_type and/or routing_channel (e.g. Compressor on Live 11+). Requires the browser patch.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in DeviceSidechainInput) (DeviceSidechainOutput, error) {
			if in.TrackIndex < 0 || in.DeviceIndex < 0 {
				return DeviceSidechainOutput{}, errors.New("track_index and device_index must be >= 0")
			}
			typeName := strings.TrimSpace(in.RoutingType)
			channelName := strings.TrimSpace(in.RoutingChannel)

			if typeName == "" && channelName == "" {
				sc, err := client.DeviceSidechain(ctx, in.TrackIndex, in.DeviceIndex)
				if err != nil {
					var se *live.StatusError
					if errors.As(err, &se) {
						return DeviceSidechainOutput{}, mapSidechainError(err)
					}
					return DeviceSidechainOutput{}, wrapActionable(err, "sidechain_unavailable",
						"Install/update the browser patch via `ableton-osc-mcp install-patch` and restart AbletonOSC, then retry.")
				}
				return DeviceSidechainOutput{
					TrackIndex:        sc.TrackIndex,
					DeviceIndex:       sc.DeviceIndex,
					RoutingType:       sc.RoutingType,
					RoutingChannel:    sc.RoutingChannel,
					AvailableTypes:    sc.AvailableTypes,
					AvailableChannels: sc.AvailableChannels,
				}, nil
			}

			out := DeviceSidechainOutput{TrackIndex: in.TrackIndex, DeviceIndex: in.DeviceIndex}
			if typeName != "" {
				set, err := client.SetDeviceSidechainType(ctx, in.TrackIndex, in.DeviceIndex, typeName)
				if err != nil {
					var se *live.StatusError
					if errors.As(err, &se) {
						return out, mapSidechainError(err)
					}
					return out, wrapActionable(err, "sidechain_unavailable",
						"Install/update the browser patch via `ableton-osc-mcp install-patch` and restart AbletonOSC, then retry.")
				}
				out.RoutingType = set
			}
			if channelName != "" {
				set, err := client.SetDeviceSidechainChannel(ctx, in.TrackIndex, in.DeviceIndex, channelName)
				if err != nil {
					var se *live.StatusError
					if errors.As(err, &se) {
						return out, mapSidechainError(err)
					}
					return out, wrapActionable(err, "sidechain_unavailable",
						"Install/update the browser patch via `ableton-osc-mcp install-patch` and restart AbletonOSC, then retry.")
				}
				out.RoutingChannel = set
			}
			return out, nil
		},
	})
}

func newAbletonDeviceIntent(client *live.Client, store IntentStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[DeviceIntentInput, DeviceIntentOutput]{
		Name:        "ableton_device_intent",
		Description: "Ableton Live: apply a set of human-readable parameter settings to a device by parameter name (action=apply; pass inline settings, a saved intent name, or both to save+apply — requires browser patch), or list saved intents (action=list).",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in DeviceIntentInput) (DeviceIntentOutput, error) {
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "list":
				if store == nil {
					return DeviceIntentOutput{}, errors.New("intent store is not configured")
				}
				intents, err := store.List()
				if err != nil {
					return DeviceIntentOutput{}, err
				}
				return DeviceIntentOutput{Action: "list", Dir: store.Dir(), Intents: intents}, nil

			case "apply":
				if in.TrackIndex == nil || *in.TrackIndex < 0 {
					return DeviceIntentOutput{}, errors.New("track_index (>= 0) is required for apply")
				}
				if in.DeviceIndex == nil || *in.DeviceIndex < 0 {
					return DeviceIntentOutput{}, errors.New("device_index (>= 0) is required for apply")
				}
				ti, di := *in.TrackIndex, *in.DeviceIndex
				name := strings.TrimSpace(in.Name)
				settings := make([]intent.Setting, len(in.Settings))
				for i, s := range in.Settings {
					settings[i] = intent.Setting{Param: s.Param, Value: s.Value}
				}
				saveIt := false
				switch {
				case len(settings) == 0 && name == "":
					return DeviceIntentOutput{}, errors.New("provide settings and/or a saved intent name")
				case len(settings) == 0:
					if store == nil {
						return DeviceIntentOutput{}, errors.New("intent store is not configured")
					}
					loaded, err := store.Load(name)
					if err != nil {
						return DeviceIntentOutput{}, err
					}
					settings = loaded.Settings
				case name != "":
					saveIt = true
				}
				if len(settings) == 0 {
					return DeviceIntentOutput{}, errors.New("intent has no settings")
				}

				names, err := client.DeviceParameterNames(ctx, ti, di)
				if err != nil {
					return DeviceIntentOutput{}, fmt.Errorf("get parameter names: %w", err)
				}

				applied, failed := 0, 0
				results := make([]ApplyIntentResult, 0, len(settings))
				for _, s := range settings {
					r := ApplyIntentResult{Param: s.Param, Requested: s.Value, ParamIndex: -1}
					idx, ok := intent.ResolveParamIndex(names, s.Param)
					if !ok {
						r.Status = "unknown_param"
						r.Error = "no parameter matched"
						failed++
						results = append(results, r)
						continue
					}
					r.ParamIndex = idx
					value := strings.TrimSpace(s.Value)
					parsed, perr := client.SetDeviceParameterString(ctx, ti, di, idx, value)
					if perr != nil {
						if parsed.Status != "" {
							r.Status = parsed.Status
						} else {
							r.Status = "error"
						}
						r.Error = perr.Error()
						failed++
					} else {
						r.Status = parsed.Status
						r.Value = parsed.Value
						r.DisplayValue = parsed.DisplayValue
						applied++
					}
					results = append(results, r)
				}

				out := DeviceIntentOutput{
					Action:      "apply",
					TrackIndex:  &ti,
					DeviceIndex: &di,
					Name:        name,
					Applied:     &applied,
					Failed:      &failed,
					Results:     results,
				}
				if saveIt {
					if store == nil {
						return out, errors.New("intent store is not configured")
					}
					path, err := store.Save(intent.Intent{Name: name, Settings: settings})
					if err != nil {
						return out, err
					}
					out.SavedPath = path
				}
				return out, nil

			default:
				return DeviceIntentOutput{}, fmt.Errorf("action must be apply or list, got %q", in.Action)
			}
		},
	})
}
