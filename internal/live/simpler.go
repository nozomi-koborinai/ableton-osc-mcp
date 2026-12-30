package live

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// Simpler LOM enum lookup tables (SimplerDevice, Sample).
var (
	SimplerPlaybackModes        = []string{"classic", "one_shot", "slicing"}
	SimplerSlicingPlaybackModes = []string{"mono", "poly", "thru"}
	SimplerSlicingStyles        = []string{"transient", "beat", "region", "manual"}
	SimplerBeatDivisions        = []string{"1/16", "1/16T", "1/8", "1/8T", "1/4", "1/4T", "1/2", "1/2T", "1 Bar", "2 Bars", "4 Bars"}
)

// SimplerState holds the typed state of a Live Simpler device.
type SimplerState struct {
	TrackIndex              int
	DeviceIndex             int
	PlaybackMode            int
	PlaybackModeName        string
	SlicingPlaybackMode     int
	SlicingPlaybackModeName string
	SlicingStyle            *int
	SlicingStyleName        string
	SlicingBeatDivision     *int
	SlicingBeatDivisionName string
	NumSlices               int
	HasSample               bool
}

// SimplerSlice describes one slice marker inside a Simpler sample.
type SimplerSlice struct {
	Index       int
	StartSample int
	StartSec    float64
	Note        int
}

// SimplerSlices holds a Simpler device's slice map and sample metadata.
type SimplerSlices struct {
	TrackIndex   int
	DeviceIndex  int
	SampleRate   int
	SampleLength int
	LengthSec    float64
	Slices       []SimplerSlice
}

// NameForIndex returns list[idx] when in bounds, or empty string.
func NameForIndex(list []string, idx int) string {
	if idx >= 0 && idx < len(list) {
		return list[idx]
	}
	return ""
}

// IndexForName resolves a human name (case-insensitive) or numeric string to an
// enum index within list.
func IndexForName(list []string, s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n >= 0 && n < len(list) {
			return n, true
		}
		return 0, false
	}
	low := strings.ToLower(s)
	for i, name := range list {
		if strings.ToLower(name) == low {
			return i, true
		}
	}
	return 0, false
}

func simplerStatusError(status string) error {
	switch status {
	case "invalid_track_index":
		return errors.New("invalid track_index")
	case "invalid_device_index":
		return errors.New("invalid device_index")
	case "not_simpler":
		return errors.New("device is not a Simpler (OriginalSimpler)")
	case "no_sample":
		return errors.New("simpler has no sample loaded")
	default:
		return fmt.Errorf("simpler op failed: status=%s", status)
	}
}

// Simpler reads a Simpler device's playback and slicing state (browser patch).
func (c *Client) Simpler(ctx context.Context, trackIndex, deviceIndex int) (SimplerState, error) {
	res, err := osc.QueryWithTimeout(ctx, c.transport, 3*time.Second, "/live/device/simpler/get",
		int32(trackIndex), int32(deviceIndex))
	if err != nil {
		return SimplerState{}, fmt.Errorf("get simpler failed (browser patch required): %w", err)
	}
	return ParseSimplerState(res)
}

// ParseSimplerState unpacks a /live/device/simpler/get OSC reply.
func ParseSimplerState(res []any) (SimplerState, error) {
	if err := ensureLen(res, 3); err != nil {
		return SimplerState{}, err
	}
	track, err := osc.AsInt(res[0])
	if err != nil {
		return SimplerState{}, fmt.Errorf("parse track_index: %w", err)
	}
	device, err := osc.AsInt(res[1])
	if err != nil {
		return SimplerState{}, fmt.Errorf("parse device_index: %w", err)
	}
	status := fmt.Sprint(res[2])
	if status != "ok" {
		return SimplerState{TrackIndex: track, DeviceIndex: device}, simplerStatusError(status)
	}
	if err := ensureLen(res, 9); err != nil {
		return SimplerState{}, err
	}
	pm, _ := osc.AsInt(res[3])
	spm, _ := osc.AsInt(res[4])
	ss, _ := osc.AsInt(res[5])
	bd, _ := osc.AsInt(res[6])
	ns, _ := osc.AsInt(res[7])
	hs, _ := osc.AsInt(res[8])
	state := SimplerState{
		TrackIndex:              track,
		DeviceIndex:             device,
		PlaybackMode:            pm,
		PlaybackModeName:        NameForIndex(SimplerPlaybackModes, pm),
		SlicingPlaybackMode:     spm,
		SlicingPlaybackModeName: NameForIndex(SimplerSlicingPlaybackModes, spm),
		NumSlices:               ns,
		HasSample:               hs != 0,
	}
	if ss >= 0 {
		state.SlicingStyle = &ss
		state.SlicingStyleName = NameForIndex(SimplerSlicingStyles, ss)
	}
	if bd >= 0 {
		state.SlicingBeatDivision = &bd
		state.SlicingBeatDivisionName = NameForIndex(SimplerBeatDivisions, bd)
	}
	return state, nil
}

// SetSimplerProperty updates a Simpler enum property (playback_mode,
// slicing_style, slicing_beat_division) via the browser patch.
func (c *Client) SetSimplerProperty(ctx context.Context, trackIndex, deviceIndex int, prop string, value int) error {
	res, err := osc.QueryWithTimeout(ctx, c.transport, 3*time.Second, "/live/device/simpler/set",
		int32(trackIndex), int32(deviceIndex), prop, int32(value))
	if err != nil {
		return fmt.Errorf("set %s failed (browser patch required): %w", prop, err)
	}
	if err := ensureLen(res, 3); err != nil {
		return err
	}
	status := fmt.Sprint(res[2])
	if status == "set" {
		return nil
	}
	if status == "error" && len(res) > 4 {
		return fmt.Errorf("set %s failed: %s", prop, fmt.Sprint(res[4]))
	}
	return simplerStatusError(status)
}

// SimplerSlices reads the slice markers of a Simpler device (browser patch).
func (c *Client) SimplerSlices(ctx context.Context, trackIndex, deviceIndex int) (SimplerSlices, error) {
	res, err := osc.QueryWithTimeout(ctx, c.transport, 3*time.Second, "/live/device/simpler/get/slices",
		int32(trackIndex), int32(deviceIndex))
	if err != nil {
		return SimplerSlices{}, fmt.Errorf("get simpler slices failed (browser patch required): %w", err)
	}
	return ParseSimplerSlices(res)
}

// ParseSimplerSlices unpacks a /live/device/simpler/get/slices OSC reply.
func ParseSimplerSlices(res []any) (SimplerSlices, error) {
	if err := ensureLen(res, 3); err != nil {
		return SimplerSlices{}, err
	}
	track, err := osc.AsInt(res[0])
	if err != nil {
		return SimplerSlices{}, fmt.Errorf("parse track_index: %w", err)
	}
	device, err := osc.AsInt(res[1])
	if err != nil {
		return SimplerSlices{}, fmt.Errorf("parse device_index: %w", err)
	}
	status := fmt.Sprint(res[2])
	if status != "ok" {
		return SimplerSlices{TrackIndex: track, DeviceIndex: device}, simplerStatusError(status)
	}
	if err := ensureLen(res, 5); err != nil {
		return SimplerSlices{}, err
	}
	sampleRate, _ := osc.AsInt(res[3])
	sampleLength, _ := osc.AsInt(res[4])
	out := SimplerSlices{
		TrackIndex:   track,
		DeviceIndex:  device,
		SampleRate:   sampleRate,
		SampleLength: sampleLength,
	}
	if sampleRate > 0 {
		out.LengthSec = float64(sampleLength) / float64(sampleRate)
	}
	for i, raw := range res[5:] {
		startSample, err := osc.AsInt(raw)
		if err != nil {
			continue
		}
		slice := SimplerSlice{Index: i, StartSample: startSample, Note: 36 + i}
		if sampleRate > 0 {
			slice.StartSec = float64(startSample) / float64(sampleRate)
		}
		out.Slices = append(out.Slices, slice)
	}
	return out, nil
}

// SetSimplerSlices replaces a Simpler device's manual slice points (sample
// frames) via the browser patch and returns the resulting slice count.
func (c *Client) SetSimplerSlices(ctx context.Context, trackIndex, deviceIndex int, slices []int) (int, error) {
	args := make([]any, 0, 2+len(slices))
	args = append(args, int32(trackIndex), int32(deviceIndex))
	for _, s := range slices {
		args = append(args, int32(s))
	}
	res, err := osc.QueryWithTimeout(ctx, c.transport, 5*time.Second, "/live/device/simpler/set/slices", args...)
	if err != nil {
		return 0, fmt.Errorf("set slices failed (browser patch required): %w", err)
	}
	if err := ensureLen(res, 3); err != nil {
		return 0, err
	}
	status := fmt.Sprint(res[2])
	if status != "ok" {
		if status == "error" && len(res) > 4 {
			return 0, fmt.Errorf("set slices failed at %s: %s", fmt.Sprint(res[3]), fmt.Sprint(res[4]))
		}
		return 0, simplerStatusError(status)
	}
	num := 0
	if len(res) > 3 {
		num, _ = osc.AsInt(res[3])
	}
	return num, nil
}
