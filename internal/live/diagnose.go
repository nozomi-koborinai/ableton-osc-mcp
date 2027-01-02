package live

import (
	"context"
	"errors"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// VersionInfo reports Ableton Live's major.minor version.
type VersionInfo struct {
	Major int
	Minor int
	Label string
}

// ProbeResult is the outcome of one diagnostic OSC probe.
type ProbeResult struct {
	OK     bool
	Detail string
}

// PatchCapabilityProbe describes one optional remote-script patch endpoint to probe.
type PatchCapabilityProbe struct {
	Name     string
	Address  string
	NextStep string
}

// PatchCapabilities lists all optional remote-script capability probes in
// diagnostic report order.
var PatchCapabilities = []PatchCapabilityProbe{
	{"parameter_value_string", "/live/device/get/parameters/value_string", "Install/update the browser patch (value_string handler), then restart Live."},
	{"parameter_set_string", "/live/device/set/parameter/string", "Install/update the browser patch (set/parameter/string), then restart Live."},
	{"delete_device_confirmed", "/live/device/delete", "Install/update the browser patch (device/delete), then restart Live."},
	{"simpler_control", "/live/device/simpler/get", "Install/update the browser patch (simpler handlers), then restart Live."},
	{"slice_preset_restore", "/live/device/simpler/set/slices", "Install/update the browser patch (simpler/set/slices), then restart Live."},
	{"return_tracks_list", "/live/song/get/return_tracks", "Install/update the browser patch (return_tracks handler), then restart or hot-reload AbletonOSC."},
	{"device_sidechain", "/live/device/get/available_input_routing_types", "Install/update the browser patch (device sidechain handlers), then restart or hot-reload AbletonOSC."},
	{"clip_envelope", "/live/clip/envelope/get", "Install/update the browser patch (clip envelope handlers), then restart or hot-reload AbletonOSC."},
	{"arrangement_clips", "/live/track/get/arrangement_clips", "Run `ableton-osc-mcp install-patch` (Arrangement handlers), then restart Live."},
	{"arrangement_copy", "/live/song/duplicate_clips_to_arrangement", "Run `ableton-osc-mcp install-patch` (Arrangement copy handler), then restart Live."},
	{"mixer_db", "/live/track/get/volume_db", "Copy remote-script/abletonosc/browser.py and master.py into AbletonOSC again (dB mixer handlers), then restart or hot-reload AbletonOSC."},
}

// FormatProbeError turns a transport error into a human-readable diagnostic detail.
func FormatProbeError(err error) string {
	if errors.Is(err, osc.ErrQueryTimeout) {
		return "no response (timeout or endpoint missing)"
	}
	return err.Error()
}

// ProbeAbletonOSC checks stock AbletonOSC reachability via /live/test.
func (c *Client) ProbeAbletonOSC(ctx context.Context) (ProbeResult, error) {
	detail, err := c.Test(ctx)
	if err != nil {
		return ProbeResult{OK: false, Detail: FormatProbeError(err)}, err
	}
	return ProbeResult{OK: true, Detail: detail}, nil
}

// ProbeBrowserPatch checks that the browser patch is loaded via /live/browser/list_folder.
func (c *Client) ProbeBrowserPatch(ctx context.Context) ProbeResult {
	res, err := c.transport.Query(ctx, "/live/browser/list_folder")
	if err != nil {
		return ProbeResult{OK: false, Detail: FormatProbeError(err)}
	}
	if len(res) == 0 {
		return ProbeResult{OK: false, Detail: "empty reply from /live/browser/list_folder"}
	}
	if fmt.Sprint(res[0]) != "roots" {
		return ProbeResult{OK: false, Detail: fmt.Sprintf("unexpected reply: %v", res)}
	}
	return ProbeResult{OK: true, Detail: fmt.Sprintf("roots=%d", len(res)-1)}
}

// ProbeMasterPatch checks that the master patch is loaded via /live/master/get/volume.
func (c *Client) ProbeMasterPatch(ctx context.Context) ProbeResult {
	vol, err := c.TrackVolumeRaw(ctx, MasterTrack)
	if err != nil {
		return ProbeResult{OK: false, Detail: FormatProbeError(err)}
	}
	return ProbeResult{OK: true, Detail: fmt.Sprintf("volume=%.3f", vol)}
}

// LiveVersion queries Ableton Live's major.minor version.
func (c *Client) LiveVersion(ctx context.Context) (*VersionInfo, ProbeResult) {
	res, err := c.transport.Query(ctx, "/live/application/get/version")
	if err != nil {
		return nil, ProbeResult{OK: false, Detail: FormatProbeError(err)}
	}
	if err := ensureLen(res, 2); err != nil {
		return nil, ProbeResult{OK: false, Detail: err.Error()}
	}
	major, err := osc.AsInt(res[0])
	if err != nil {
		return nil, ProbeResult{OK: false, Detail: err.Error()}
	}
	minor, err := osc.AsInt(res[1])
	if err != nil {
		return nil, ProbeResult{OK: false, Detail: err.Error()}
	}
	ver := &VersionInfo{
		Major: major,
		Minor: minor,
		Label: fmt.Sprintf("%d.%d", major, minor),
	}
	return ver, ProbeResult{OK: true, Detail: ver.Label}
}

// HandlerPresent reports whether address replied to a probe query. Any reply
// (including an argument/status error payload) produces err == nil and confirms
// the handler is registered; timeouts, cancellations, and other transport
// errors return false.
func (c *Client) HandlerPresent(ctx context.Context, address string) bool {
	_, err := c.transport.Query(ctx, address)
	return err == nil
}

// HasCreateAudioClipHandler reports whether /live/clip_slot/create_audio_clip is registered.
func (c *Client) HasCreateAudioClipHandler(ctx context.Context) bool {
	return c.HandlerPresent(ctx, "/live/clip_slot/create_audio_clip")
}
