package live

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// Device describes a device in a track or Master chain.
type Device struct {
	Index     int
	Name      string
	ClassName string
	Type      int
}

// DeviceParameter describes one parameter on a track or Master device.
type DeviceParameter struct {
	Index        int
	Name         string
	Value        float64
	DisplayValue string
	Min          float64
	Max          float64
	IsQuantized  *bool
}

// SetParameterStringResult holds the parsed reply of /live/device/set/parameter/string.
type SetParameterStringResult struct {
	TrackIndex     int
	DeviceIndex    int
	ParameterIndex int
	Status         string
	Value          float64
	DisplayValue   string
	Options        []string
}

// DeleteDeviceResult holds the parsed reply of /live/device/delete.
type DeleteDeviceResult struct {
	TrackIndex    int
	DeviceIndex   int
	Status        string
	DeviceName    string
	DevicesBefore *int
	DevicesAfter  *int
}

// DeviceSidechain holds a device's current and available sidechain input routing.
type DeviceSidechain struct {
	TrackIndex        int
	DeviceIndex       int
	RoutingType       string
	RoutingChannel    string
	AvailableTypes    []string
	AvailableChannels []string
}

// NumDevices returns the number of devices on a regular track.
func (c *Client) NumDevices(ctx context.Context, trackIndex int) (int, error) {
	res, err := c.transport.Query(ctx, "/live/track/get/num_devices", int32(trackIndex))
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 2); err != nil {
		return 0, err
	}
	return osc.AsInt(res[1])
}

// DeviceNames returns the device names on trackIndex (or MasterTrack).
func (c *Client) DeviceNames(ctx context.Context, trackIndex int) ([]string, error) {
	if trackIndex == MasterTrack {
		res, err := c.transport.Query(ctx, "/live/master/get/devices/name")
		if err != nil {
			return nil, err
		}
		return osc.ToStringSlice(res), nil
	}
	res, err := c.transport.Query(ctx, "/live/track/get/devices/name", int32(trackIndex))
	if err != nil {
		return nil, err
	}
	if err := ensureLen(res, 1); err != nil {
		return nil, err
	}
	return osc.ToStringSlice(res[1:]), nil
}

// DevicesSummary lists devices (name and class_name) on a regular track.
func (c *Client) DevicesSummary(ctx context.Context, trackIndex int) ([]Device, error) {
	namesRes, err := c.transport.Query(ctx, "/live/track/get/devices/name", int32(trackIndex))
	if err != nil {
		return nil, fmt.Errorf("get devices name track %d: %w", trackIndex, err)
	}
	classRes, err := c.transport.Query(ctx, "/live/track/get/devices/class_name", int32(trackIndex))
	if err != nil {
		return nil, fmt.Errorf("get devices class track %d: %w", trackIndex, err)
	}
	if err := ensureLen(namesRes, 1); err != nil {
		return nil, err
	}
	names := osc.ToStringSlice(namesRes[1:])
	var classes []string
	if len(classRes) > 1 {
		classes = osc.ToStringSlice(classRes[1:])
	}
	devs := make([]Device, 0, len(names))
	for i, n := range names {
		d := Device{Index: i, Name: n}
		if i < len(classes) {
			d.ClassName = classes[i]
		}
		devs = append(devs, d)
	}
	return devs, nil
}

// Devices returns every device (name, class_name, type) on trackIndex or MasterTrack.
func (c *Client) Devices(ctx context.Context, trackIndex int) ([]Device, error) {
	if trackIndex == MasterTrack {
		return c.masterDevices(ctx)
	}
	namesRes, err := c.transport.Query(ctx, "/live/track/get/devices/name", int32(trackIndex))
	if err != nil {
		return nil, err
	}
	if err := ensureLen(namesRes, 1); err != nil {
		return nil, err
	}
	echoTrack, err := osc.AsInt(namesRes[0])
	if err != nil {
		return nil, err
	}
	names := osc.ToStringSlice(namesRes[1:])

	classRes, err := c.transport.Query(ctx, "/live/track/get/devices/class_name", int32(trackIndex))
	if err != nil {
		return nil, err
	}
	if err := ensureLen(classRes, 1); err != nil {
		return nil, err
	}
	classTrack, err := osc.AsInt(classRes[0])
	if err != nil {
		return nil, err
	}
	if classTrack != echoTrack {
		return nil, fmt.Errorf("unexpected track index in class_name response: %d", classTrack)
	}
	classNames := osc.ToStringSlice(classRes[1:])

	typesRes, err := c.transport.Query(ctx, "/live/track/get/devices/type", int32(trackIndex))
	if err != nil {
		return nil, err
	}
	if err := ensureLen(typesRes, 1); err != nil {
		return nil, err
	}
	typeTrack, err := osc.AsInt(typesRes[0])
	if err != nil {
		return nil, err
	}
	if typeTrack != echoTrack {
		return nil, fmt.Errorf("unexpected track index in type response: %d", typeTrack)
	}
	types := make([]int, 0, len(typesRes)-1)
	for _, v := range typesRes[1:] {
		t, err := osc.AsInt(v)
		if err != nil {
			return nil, err
		}
		types = append(types, t)
	}
	if len(names) != len(classNames) || len(names) != len(types) {
		return nil, fmt.Errorf("unexpected device list lengths: names=%d class_names=%d types=%d", len(names), len(classNames), len(types))
	}
	devices := make([]Device, 0, len(names))
	for i := range names {
		devices = append(devices, Device{
			Index:     i,
			Name:      names[i],
			ClassName: classNames[i],
			Type:      types[i],
		})
	}
	return devices, nil
}

func (c *Client) masterDevices(ctx context.Context) ([]Device, error) {
	namesRes, err := c.transport.Query(ctx, "/live/master/get/devices/name")
	if err != nil {
		return nil, err
	}
	classRes, err := c.transport.Query(ctx, "/live/master/get/devices/class_name")
	if err != nil {
		return nil, err
	}
	typeRes, err := c.transport.Query(ctx, "/live/master/get/devices/type")
	if err != nil {
		return nil, err
	}
	n := len(namesRes)
	if len(classRes) < n {
		n = len(classRes)
	}
	if len(typeRes) < n {
		n = len(typeRes)
	}
	devices := make([]Device, 0, n)
	for i := 0; i < n; i++ {
		t, err := osc.AsInt(typeRes[i])
		if err != nil {
			return nil, err
		}
		devices = append(devices, Device{
			Index:     i,
			Name:      fmt.Sprint(namesRes[i]),
			ClassName: fmt.Sprint(classRes[i]),
			Type:      t,
		})
	}
	return devices, nil
}

// BuildDeviceParameters merges parallel parameter lists returned by AbletonOSC
// into structured DeviceParameter values. displays and quantized are optional.
func BuildDeviceParameters(names []string, values, mins, maxs, displays, quantized []any) ([]DeviceParameter, error) {
	if len(values) != len(names) || len(mins) != len(names) || len(maxs) != len(names) {
		return nil, fmt.Errorf("parameter list length mismatch: names=%d values=%d mins=%d maxs=%d",
			len(names), len(values), len(mins), len(maxs))
	}
	params := make([]DeviceParameter, 0, len(names))
	for i := range names {
		val, err := osc.AsFloat64(values[i])
		if err != nil {
			return nil, err
		}
		mn, err := osc.AsFloat64(mins[i])
		if err != nil {
			return nil, err
		}
		mx, err := osc.AsFloat64(maxs[i])
		if err != nil {
			return nil, err
		}
		param := DeviceParameter{Index: i, Name: names[i], Value: val, Min: mn, Max: mx}
		if i < len(displays) {
			param.DisplayValue = fmt.Sprint(displays[i])
		}
		if i < len(quantized) {
			if q, err := osc.AsBool(quantized[i]); err == nil {
				param.IsQuantized = &q
			}
		}
		params = append(params, param)
	}
	return params, nil
}

// DeviceParameterNames returns just the parameter names of a regular track device.
func (c *Client) DeviceParameterNames(ctx context.Context, trackIndex, deviceIndex int) ([]string, error) {
	res, err := c.transport.Query(ctx, "/live/device/get/parameters/name", int32(trackIndex), int32(deviceIndex))
	if err != nil {
		return nil, err
	}
	if err := ensureLen(res, 2); err != nil {
		return nil, err
	}
	return osc.ToStringSlice(res[2:]), nil
}

// DeviceParameters returns all parameters of a device on trackIndex or MasterTrack.
func (c *Client) DeviceParameters(ctx context.Context, trackIndex, deviceIndex int) ([]DeviceParameter, error) {
	if trackIndex == MasterTrack {
		return c.masterDeviceParameters(ctx, deviceIndex)
	}
	args := []any{int32(trackIndex), int32(deviceIndex)}

	namesRes, err := c.transport.Query(ctx, "/live/device/get/parameters/name", args...)
	if err != nil {
		return nil, err
	}
	if err := ensureLen(namesRes, 2); err != nil {
		return nil, err
	}
	names := osc.ToStringSlice(namesRes[2:])

	valuesRes, err := c.transport.Query(ctx, "/live/device/get/parameters/value", args...)
	if err != nil {
		return nil, err
	}
	if err := ensureLen(valuesRes, 2); err != nil {
		return nil, err
	}

	minsRes, err := c.transport.Query(ctx, "/live/device/get/parameters/min", args...)
	if err != nil {
		return nil, err
	}
	if err := ensureLen(minsRes, 2); err != nil {
		return nil, err
	}

	maxsRes, err := c.transport.Query(ctx, "/live/device/get/parameters/max", args...)
	if err != nil {
		return nil, err
	}
	if err := ensureLen(maxsRes, 2); err != nil {
		return nil, err
	}

	// Best-effort optional metadata: display strings (browser patch) and is_quantized.
	var displays, quantized []any
	if dispRes, err := c.transport.Query(ctx, "/live/device/get/parameters/value_string", args...); err == nil && len(dispRes) >= 2 {
		displays = dispRes[2:]
	}
	if quantRes, err := c.transport.Query(ctx, "/live/device/get/parameters/is_quantized", args...); err == nil && len(quantRes) >= 2 {
		quantized = quantRes[2:]
	}

	return BuildDeviceParameters(names, valuesRes[2:], minsRes[2:], maxsRes[2:], displays, quantized)
}

func (c *Client) masterDeviceParameters(ctx context.Context, deviceIndex int) ([]DeviceParameter, error) {
	idx := int32(deviceIndex)
	namesRes, err := c.transport.Query(ctx, "/live/master/device/get/parameters/name", idx)
	if err != nil {
		return nil, err
	}
	valuesRes, err := c.transport.Query(ctx, "/live/master/device/get/parameters/value", idx)
	if err != nil {
		return nil, err
	}
	minsRes, err := c.transport.Query(ctx, "/live/master/device/get/parameters/min", idx)
	if err != nil {
		return nil, err
	}
	maxsRes, err := c.transport.Query(ctx, "/live/master/device/get/parameters/max", idx)
	if err != nil {
		return nil, err
	}
	namesRaw := skipLeadingIndex(namesRes)
	values := skipLeadingIndex(valuesRes)
	mins := skipLeadingIndex(minsRes)
	maxs := skipLeadingIndex(maxsRes)
	n := len(namesRaw)
	if len(values) < n {
		n = len(values)
	}
	if len(mins) < n {
		n = len(mins)
	}
	if len(maxs) < n {
		n = len(maxs)
	}
	return BuildDeviceParameters(osc.ToStringSlice(namesRaw[:n]), values[:n], mins[:n], maxs[:n], nil, nil)
}

// DeviceParameterValue returns a single numeric parameter value.
func (c *Client) DeviceParameterValue(ctx context.Context, trackIndex, deviceIndex, paramIndex int) (float64, error) {
	res, err := c.transport.Query(ctx, "/live/device/get/parameter/value",
		int32(trackIndex), int32(deviceIndex), int32(paramIndex))
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 4); err != nil {
		return 0, err
	}
	return osc.AsFloat64(res[3])
}

// DeviceOn reports whether a device's "Device On" parameter is enabled.
func (c *Client) DeviceOn(ctx context.Context, trackIndex, deviceIndex int) (bool, error) {
	val, err := c.DeviceParameterValue(ctx, trackIndex, deviceIndex, DeviceOnParameter)
	if err != nil {
		return false, err
	}
	return val >= 0.5, nil
}

// SetDeviceParameter sets a parameter value on a track or Master device.
func (c *Client) SetDeviceParameter(ctx context.Context, trackIndex, deviceIndex, paramIndex int, value float64) error {
	if trackIndex == MasterTrack {
		_, err := c.transport.Query(ctx, "/live/master/device/set/parameter/value",
			int32(deviceIndex), int32(paramIndex), float32(value))
		return err
	}
	return c.transport.Send(ctx, "/live/device/set/parameter/value",
		int32(trackIndex), int32(deviceIndex), int32(paramIndex), float32(value))
}

// SetDeviceParameterString sets a device parameter from a display string
// (requires the browser patch).
func (c *Client) SetDeviceParameterString(ctx context.Context, trackIndex, deviceIndex, paramIndex int, value string) (SetParameterStringResult, error) {
	res, err := osc.QueryWithTimeout(ctx, c.transport, 3*time.Second, "/live/device/set/parameter/string",
		int32(trackIndex), int32(deviceIndex), int32(paramIndex), value)
	if err != nil {
		return SetParameterStringResult{}, err
	}
	return ParseSetDeviceParameterString(res)
}

// ParseSetDeviceParameterString unpacks a /live/device/set/parameter/string reply.
func ParseSetDeviceParameterString(res []any) (SetParameterStringResult, error) {
	if err := ensureLen(res, 4); err != nil {
		return SetParameterStringResult{}, err
	}
	trackIndex, err := osc.AsInt(res[0])
	if err != nil {
		return SetParameterStringResult{}, fmt.Errorf("parse track_index: %w", err)
	}
	deviceIndex, err := osc.AsInt(res[1])
	if err != nil {
		return SetParameterStringResult{}, fmt.Errorf("parse device_index: %w", err)
	}
	parameterIndex, err := osc.AsInt(res[2])
	if err != nil {
		return SetParameterStringResult{}, fmt.Errorf("parse parameter_index: %w", err)
	}
	status := fmt.Sprint(res[3])
	out := SetParameterStringResult{
		TrackIndex:     trackIndex,
		DeviceIndex:    deviceIndex,
		ParameterIndex: parameterIndex,
		Status:         status,
	}
	switch status {
	case "set":
		if len(res) >= 6 {
			if v, err := osc.AsFloat64(res[4]); err == nil {
				out.Value = v
			}
			out.DisplayValue = fmt.Sprint(res[5])
		}
		return out, nil
	case "no_match":
		target := ""
		if len(res) > 4 {
			target = fmt.Sprint(res[4])
		}
		if len(res) > 5 {
			out.Options = osc.ToStringSlice(res[5:])
		}
		if len(out.Options) > 0 {
			return out, fmt.Errorf("no value matched %q; options: %s", target, strings.Join(out.Options, ", "))
		}
		return out, fmt.Errorf("no value matched %q for parameter index %d", target, parameterIndex)
	case "out_of_range":
		if len(res) >= 7 {
			return out, fmt.Errorf("%q is out of range for parameter index %d (%v to %v)", fmt.Sprint(res[4]), parameterIndex, res[5], res[6])
		}
		return out, fmt.Errorf("value is out of range for parameter index %d", parameterIndex)
	default:
		return out, fmt.Errorf("set parameter string failed: status=%s reply=%v", status, res)
	}
}

// DeleteDevice removes a device from a track and confirms via before/after counts.
func (c *Client) DeleteDevice(ctx context.Context, trackIndex, deviceIndex int) (DeleteDeviceResult, error) {
	res, err := osc.QueryWithTimeout(ctx, c.transport, 5*time.Second, "/live/device/delete",
		int32(trackIndex), int32(deviceIndex))
	if err != nil {
		return DeleteDeviceResult{}, err
	}
	return ParseDeleteDevice(res)
}

// ParseDeleteDevice unpacks a /live/device/delete reply.
func ParseDeleteDevice(res []any) (DeleteDeviceResult, error) {
	if err := ensureLen(res, 3); err != nil {
		return DeleteDeviceResult{}, err
	}
	trackIndex, err := osc.AsInt(res[0])
	if err != nil {
		return DeleteDeviceResult{}, fmt.Errorf("parse track_index: %w", err)
	}
	deviceIndex, err := osc.AsInt(res[1])
	if err != nil {
		return DeleteDeviceResult{}, fmt.Errorf("parse device_index: %w", err)
	}
	status := fmt.Sprint(res[2])
	out := DeleteDeviceResult{
		TrackIndex:  trackIndex,
		DeviceIndex: deviceIndex,
		Status:      status,
	}
	if status != "deleted" {
		detail := ""
		if len(res) > 3 {
			detail = fmt.Sprint(res[3])
		}
		if detail != "" {
			return out, fmt.Errorf("delete device failed: status=%s detail=%s", status, detail)
		}
		return out, fmt.Errorf("delete device failed: status=%s", status)
	}
	if len(res) >= 6 {
		out.DeviceName = fmt.Sprint(res[3])
		if b, err := osc.AsInt(res[4]); err == nil {
			out.DevicesBefore = &b
		}
		if a, err := osc.AsInt(res[5]); err == nil {
			out.DevicesAfter = &a
		}
	}
	return out, nil
}

// DeviceSidechain reads a device's sidechain input routing (type, channel, and
// available options; requires the browser patch).
func (c *Client) DeviceSidechain(ctx context.Context, trackIndex, deviceIndex int) (DeviceSidechain, error) {
	args := []any{int32(trackIndex), int32(deviceIndex)}
	typesRes, err := c.transport.Query(ctx, "/live/device/get/available_input_routing_types", args...)
	if err != nil {
		return DeviceSidechain{}, err
	}
	_, _, types, err := ParseDeviceRoutingList(typesRes)
	if err != nil {
		return DeviceSidechain{}, err
	}
	typeRes, err := c.transport.Query(ctx, "/live/device/get/input_routing_type", args...)
	if err != nil {
		return DeviceSidechain{}, err
	}
	_, _, curType, err := ParseDeviceRoutingValue(typeRes)
	if err != nil {
		return DeviceSidechain{}, err
	}
	out := DeviceSidechain{
		TrackIndex:     trackIndex,
		DeviceIndex:    deviceIndex,
		RoutingType:    curType,
		AvailableTypes: types,
	}
	if chList, err := c.transport.Query(ctx, "/live/device/get/available_input_routing_channels", args...); err == nil {
		if _, _, chans, perr := ParseDeviceRoutingList(chList); perr == nil {
			out.AvailableChannels = chans
		}
	}
	if chRes, err := c.transport.Query(ctx, "/live/device/get/input_routing_channel", args...); err == nil {
		if _, _, ch, perr := ParseDeviceRoutingValue(chRes); perr == nil {
			out.RoutingChannel = ch
		}
	}
	return out, nil
}

// SetDeviceSidechainType sets a device's sidechain input routing type.
func (c *Client) SetDeviceSidechainType(ctx context.Context, trackIndex, deviceIndex int, typeName string) (string, error) {
	res, err := osc.QueryWithTimeout(ctx, c.transport, 3*time.Second, "/live/device/set/input_routing_type",
		int32(trackIndex), int32(deviceIndex), typeName)
	if err != nil {
		return "", err
	}
	return ParseDeviceRoutingSet(res)
}

// SetDeviceSidechainChannel sets a device's sidechain input routing channel.
func (c *Client) SetDeviceSidechainChannel(ctx context.Context, trackIndex, deviceIndex int, channelName string) (string, error) {
	res, err := osc.QueryWithTimeout(ctx, c.transport, 3*time.Second, "/live/device/set/input_routing_channel",
		int32(trackIndex), int32(deviceIndex), channelName)
	if err != nil {
		return "", err
	}
	return ParseDeviceRoutingSet(res)
}

// ParseDeviceRoutingList unpacks available_input_routing_types/channels replies.
func ParseDeviceRoutingList(res []any) (track, device int, names []string, err error) {
	if err = ensureLen(res, 3); err != nil {
		return
	}
	track, err = osc.AsInt(res[0])
	if err != nil {
		return
	}
	device, err = osc.AsInt(res[1])
	if err != nil {
		return
	}
	status := fmt.Sprint(res[2])
	switch status {
	case "ok":
		names = osc.ToStringSlice(res[3:])
		return
	case "unsupported":
		err = &StatusError{Code: "unsupported_device", Message: "device has no sidechain/input routing (need Compressor or similar)"}
		return
	case "invalid_track_index", "invalid_device_index":
		err = &StatusError{Code: status, Message: status}
		return
	default:
		err = fmt.Errorf("device routing list failed: status=%s reply=%v", status, res)
		return
	}
}

// ParseDeviceRoutingValue unpacks input_routing_type/channel getter replies.
func ParseDeviceRoutingValue(res []any) (track, device int, value string, err error) {
	if err = ensureLen(res, 3); err != nil {
		return
	}
	track, err = osc.AsInt(res[0])
	if err != nil {
		return
	}
	device, err = osc.AsInt(res[1])
	if err != nil {
		return
	}
	status := fmt.Sprint(res[2])
	switch status {
	case "ok":
		if len(res) < 4 {
			err = errors.New("missing routing value")
			return
		}
		value = fmt.Sprint(res[3])
		return
	case "unsupported":
		err = &StatusError{Code: "unsupported_device", Message: "device has no sidechain/input routing"}
		return
	default:
		err = fmt.Errorf("device routing get failed: status=%s", status)
		return
	}
}

// ParseDeviceRoutingSet unpacks input_routing_type/channel setter replies.
func ParseDeviceRoutingSet(res []any) (string, error) {
	if err := ensureLen(res, 3); err != nil {
		return "", err
	}
	status := fmt.Sprint(res[2])
	switch status {
	case "set":
		if len(res) >= 4 {
			return fmt.Sprint(res[3]), nil
		}
		return "", nil
	case "not_found":
		target := ""
		if len(res) > 3 {
			target = fmt.Sprint(res[3])
		}
		opts := osc.ToStringSlice(res[4:])
		return "", &StatusError{
			Code:    "routing_not_found",
			Message: fmt.Sprintf("no routing matched %q", target),
			Options: opts,
		}
	case "unsupported":
		return "", &StatusError{Code: "unsupported_device", Message: "device has no sidechain/input routing"}
	default:
		return "", fmt.Errorf("device routing set failed: status=%s reply=%v", status, res)
	}
}
