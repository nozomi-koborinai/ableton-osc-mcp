package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type GetDeviceParametersInput struct {
	TrackIndex  int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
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

type DeviceParametersOutput struct {
	TrackIndex  int               `json:"track_index"`
	DeviceIndex int               `json:"device_index"`
	Parameters  []DeviceParameter `json:"parameters"`
}

type SetDeviceParameterInput struct {
	TrackIndex     int     `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex    int     `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	ParameterIndex int     `json:"parameter_index" jsonschema:"Parameter index (from get_device_parameters)" schema:"minimum=0"`
	Value          float64 `json:"value" jsonschema:"Parameter value to set"`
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

func buildDeviceParameters(names []string, values, mins, maxs, displays, quantized []any) ([]DeviceParameter, error) {
	raw, err := live.BuildDeviceParameters(names, values, mins, maxs, displays, quantized)
	if err != nil {
		return nil, err
	}
	return deviceParametersFromLive(raw), nil
}

func newAbletonGetDeviceParameters(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[GetDeviceParametersInput, DeviceParametersOutput]{
		Name:        "ableton_get_device_parameters",
		Description: "Ableton Live: get all parameters of a device on a track, including human-readable display values (units/enum names) when the browser patch is installed",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input GetDeviceParametersInput) (DeviceParametersOutput, error) {
			if input.TrackIndex < 0 {
				return DeviceParametersOutput{}, errors.New("track_index must be >= 0")
			}
			if input.DeviceIndex < 0 {
				return DeviceParametersOutput{}, errors.New("device_index must be >= 0")
			}
			params, err := client.DeviceParameters(ctx, input.TrackIndex, input.DeviceIndex)
			if err != nil {
				return DeviceParametersOutput{}, err
			}
			return DeviceParametersOutput{
				TrackIndex:  input.TrackIndex,
				DeviceIndex: input.DeviceIndex,
				Parameters:  deviceParametersFromLive(params),
			}, nil
		},
	})
}

func newAbletonSetDeviceParameter(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetDeviceParameterInput, SentOutput]{
		Name:        "ableton_set_device_parameter",
		Description: "Ableton Live: set a device parameter value",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetDeviceParameterInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			if input.DeviceIndex < 0 {
				return SentOutput{}, errors.New("device_index must be >= 0")
			}
			if input.ParameterIndex < 0 {
				return SentOutput{}, errors.New("parameter_index must be >= 0")
			}
			if err := client.SetDeviceParameter(ctx, input.TrackIndex, input.DeviceIndex, input.ParameterIndex, input.Value); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

type SetDeviceParameterStringInput struct {
	TrackIndex     int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex    int    `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	ParameterIndex int    `json:"parameter_index" jsonschema:"Parameter index (from get_device_parameters)" schema:"minimum=0"`
	Value          string `json:"value" jsonschema:"Human-readable value: enum name (e.g. Ins) or numeric with unit (e.g. 180 Hz, -3.5 dB, 50 %)"`
}

type SetDeviceParameterStringOutput struct {
	TrackIndex     int      `json:"track_index"`
	DeviceIndex    int      `json:"device_index"`
	ParameterIndex int      `json:"parameter_index"`
	Status         string   `json:"status" jsonschema:"set, or no_match / invalid_* on failure"`
	Value          float64  `json:"value,omitempty" jsonschema:"Resolved numeric value when status is set"`
	DisplayValue   string   `json:"display_value,omitempty" jsonschema:"Resolved human-readable value when status is set"`
	Options        []string `json:"options,omitempty" jsonschema:"Available enum options when status is no_match"`
}

func convertSetParamStringResult(r live.SetParameterStringResult) SetDeviceParameterStringOutput {
	return SetDeviceParameterStringOutput{
		TrackIndex:     r.TrackIndex,
		DeviceIndex:    r.DeviceIndex,
		ParameterIndex: r.ParameterIndex,
		Status:         r.Status,
		Value:          r.Value,
		DisplayValue:   r.DisplayValue,
		Options:        r.Options,
	}
}

func parseSetDeviceParameterStringResponse(res []any) (SetDeviceParameterStringOutput, error) {
	r, err := live.ParseSetDeviceParameterString(res)
	return convertSetParamStringResult(r), err
}

func newAbletonSetDeviceParameterString(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetDeviceParameterStringInput, SetDeviceParameterStringOutput]{
		Name:        "ableton_set_device_parameter_string",
		Description: "Ableton Live: set a device parameter from a human-readable string such as an enum name (Ins) or a numeric value with unit (180 Hz, -3.5 dB, 50 %); requires the browser patch",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetDeviceParameterStringInput) (SetDeviceParameterStringOutput, error) {
			if input.TrackIndex < 0 {
				return SetDeviceParameterStringOutput{}, errors.New("track_index must be >= 0")
			}
			if input.DeviceIndex < 0 {
				return SetDeviceParameterStringOutput{}, errors.New("device_index must be >= 0")
			}
			if input.ParameterIndex < 0 {
				return SetDeviceParameterStringOutput{}, errors.New("parameter_index must be >= 0")
			}
			value := strings.TrimSpace(input.Value)
			if value == "" {
				return SetDeviceParameterStringOutput{}, errors.New("value is required")
			}
			r, err := client.SetDeviceParameterString(ctx, input.TrackIndex, input.DeviceIndex, input.ParameterIndex, value)
			out := convertSetParamStringResult(r)
			if err != nil {
				if out.Status != "" {
					return out, err
				}
				return out, fmt.Errorf("set parameter string failed (browser patch required): %w", err)
			}
			return out, nil
		},
	})
}

type DeleteDeviceInput struct {
	TrackIndex  int  `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int  `json:"device_index" jsonschema:"Device index on the track (from get_track_devices)" schema:"minimum=0"`
	Confirm     bool `json:"confirm,omitempty" jsonschema:"Must be true to execute; omit/false returns a preview error without deleting. Prefer ableton_preview_destructive first."`
}

type DeleteDeviceOutput struct {
	TrackIndex    int    `json:"track_index"`
	DeviceIndex   int    `json:"device_index"`
	Status        string `json:"status" jsonschema:"deleted, or invalid_track_index / invalid_device_index / error on failure"`
	DeviceName    string `json:"device_name,omitempty" jsonschema:"Name of the deleted device"`
	DevicesBefore *int   `json:"devices_before,omitempty" jsonschema:"Device count before deletion"`
	DevicesAfter  *int   `json:"devices_after,omitempty" jsonschema:"Device count after deletion; confirms success"`
}

func convertDeleteDeviceResult(r live.DeleteDeviceResult) DeleteDeviceOutput {
	return DeleteDeviceOutput{
		TrackIndex:    r.TrackIndex,
		DeviceIndex:   r.DeviceIndex,
		Status:        r.Status,
		DeviceName:    r.DeviceName,
		DevicesBefore: r.DevicesBefore,
		DevicesAfter:  r.DevicesAfter,
	}
}

func parseDeleteDeviceResponse(res []any) (DeleteDeviceOutput, error) {
	r, err := live.ParseDeleteDevice(res)
	return convertDeleteDeviceResult(r), err
}

func newAbletonDeleteDevice(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[DeleteDeviceInput, DeleteDeviceOutput]{
		Name:        "ableton_delete_device",
		Description: "Ableton Live: delete a device from a track by index. Requires confirm=true. Returns device_name and devices_before/after so success is confirmed instead of fire-and-forget; requires the browser patch. To replace a device, delete then load the new one",
		Annotations: mcpserver.DestructiveIdempotent(),
		Handler: func(ctx context.Context, input DeleteDeviceInput) (DeleteDeviceOutput, error) {
			if input.TrackIndex < 0 {
				return DeleteDeviceOutput{}, errors.New("track_index must be >= 0")
			}
			if input.DeviceIndex < 0 {
				return DeleteDeviceOutput{}, errors.New("device_index must be >= 0")
			}
			if err := requireConfirm(input.Confirm, "delete_device",
				fmt.Sprintf("device %d on track %d", input.DeviceIndex, input.TrackIndex)); err != nil {
				return DeleteDeviceOutput{}, err
			}
			r, err := client.DeleteDevice(ctx, input.TrackIndex, input.DeviceIndex)
			out := convertDeleteDeviceResult(r)
			if err != nil {
				if out.Status != "" {
					return out, wrapActionable(err, "delete_device_failed",
						"Call ableton_get_track_devices to verify indices, then retry with confirm=true.")
				}
				return DeleteDeviceOutput{}, wrapActionable(err, "delete_device_failed",
					"Install/update the browser patch and restart Live, or delete the device manually in Live.")
			}
			return out, nil
		},
	})
}
