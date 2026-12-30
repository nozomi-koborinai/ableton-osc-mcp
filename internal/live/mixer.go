package live

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// ErrMixerDBPatchMissing is returned when the dB mixer handlers are not
// installed in the AbletonOSC remote script.
var ErrMixerDBPatchMissing = errors.New("mixer dB patch missing")

// MeterReadings holds Live's combined, left, and right output meter values (0..1).
type MeterReadings struct {
	Level float64
	Left  float64
	Right float64
}

// MixerLevel is one fader/send level as Live displays it.
type MixerLevel struct {
	Raw     float64
	Display string // empty when the dB handlers are not installed
	DB      float64
	Silent  bool // true when Display reads -inf dB
}

// MixerTarget names one mixer level: a track volume, a track send, or Master volume.
type MixerTarget struct {
	Kind  string // "track", "send", or "master"
	Track int
	Send  int
}

func TrackVolumeTarget(track int) MixerTarget { return MixerTarget{Kind: "track", Track: track} }
func TrackSendTarget(track, send int) MixerTarget {
	return MixerTarget{Kind: "send", Track: track, Send: send}
}
func MasterVolumeTarget() MixerTarget { return MixerTarget{Kind: "master"} }

func (t MixerTarget) indexArgs() []any {
	switch t.Kind {
	case "track":
		return []any{int32(t.Track)}
	case "send":
		return []any{int32(t.Track), int32(t.Send)}
	default:
		return nil
	}
}

func (t MixerTarget) levelAddress() string {
	switch t.Kind {
	case "track":
		return "/live/track/get/volume_db"
	case "send":
		return "/live/track/get/send_db"
	default:
		return "/live/master/get/volume_db"
	}
}

func (t MixerTarget) resolveAddress() string {
	switch t.Kind {
	case "track":
		return "/live/track/get/volume_for_db"
	case "send":
		return "/live/track/get/send_for_db"
	default:
		return "/live/master/get/volume_for_db"
	}
}

func (t MixerTarget) setAddress() string {
	switch t.Kind {
	case "track":
		return "/live/track/set/volume"
	case "send":
		return "/live/track/set/send"
	default:
		return "/live/master/set/volume"
	}
}

var dbNumberRe = regexp.MustCompile(`-?\d+(?:\.\d+)?`)

// ParseDBDisplay parses a Live mixer display string such as "-6.0 dB" or "-inf dB".
func ParseDBDisplay(display string) (db float64, silent bool, err error) {
	lowered := strings.ToLower(strings.TrimSpace(display))
	if strings.HasPrefix(lowered, "-inf") {
		return 0, true, nil
	}
	number := dbNumberRe.FindString(lowered)
	if number == "" || !strings.Contains(lowered, "db") {
		return 0, false, fmt.Errorf("not a dB display string: %q", display)
	}
	db, err = strconv.ParseFloat(number, 64)
	return db, false, err
}

func mixerQueryError(err error) error {
	if errors.Is(err, osc.ErrQueryTimeout) {
		return ErrMixerDBPatchMissing
	}
	return err
}

func mixerStatusError(payload []any) error {
	status := "unexpected_reply"
	if len(payload) > 0 {
		status = fmt.Sprint(payload[len(payload)-1])
	}
	switch status {
	case "invalid_track_index":
		return &StatusError{Code: status, Message: "no track at that index"}
	case "invalid_send_index":
		return &StatusError{Code: status, Message: "the track has no send at that index"}
	default:
		return fmt.Errorf("unexpected mixer reply: %v", payload)
	}
}

func levelFromReply(display, raw any) (MixerLevel, error) {
	rawValue, err := osc.AsFloat64(raw)
	if err != nil {
		return MixerLevel{}, err
	}
	text := fmt.Sprint(display)
	db, silent, err := ParseDBDisplay(text)
	if err != nil {
		return MixerLevel{}, err
	}
	return MixerLevel{Raw: rawValue, Display: text, DB: db, Silent: silent}, nil
}

// TrackVolumeRaw returns the raw (0..1) fader position of trackIndex or MasterTrack.
func (c *Client) TrackVolumeRaw(ctx context.Context, trackIndex int) (float64, error) {
	if trackIndex == MasterTrack {
		res, err := c.transport.Query(ctx, "/live/master/get/volume")
		if err != nil {
			return 0, err
		}
		if err := ensureLen(res, 1); err != nil {
			return 0, err
		}
		return osc.AsFloat64(res[0])
	}
	res, err := c.transport.Query(ctx, "/live/track/get/volume", int32(trackIndex))
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 2); err != nil {
		return 0, err
	}
	return osc.AsFloat64(res[1])
}

// SetTrackVolumeRaw sets the raw (0..1) fader position of trackIndex or MasterTrack.
func (c *Client) SetTrackVolumeRaw(ctx context.Context, trackIndex int, raw float64) error {
	if trackIndex == MasterTrack {
		return c.transport.Send(ctx, "/live/master/set/volume", float32(raw))
	}
	return c.transport.Send(ctx, "/live/track/set/volume", int32(trackIndex), float32(raw))
}

// SetTrackPanning sets a regular track's panning (-1.0 left .. 1.0 right).
func (c *Client) SetTrackPanning(ctx context.Context, trackIndex int, panning float64) error {
	return c.transport.Send(ctx, "/live/track/set/panning", int32(trackIndex), float32(panning))
}

// SetTrackSendRaw sets a regular track's raw send amount (0..1).
func (c *Client) SetTrackSendRaw(ctx context.Context, trackIndex, sendIndex int, raw float64) error {
	return c.transport.Send(ctx, "/live/track/set/send", int32(trackIndex), int32(sendIndex), float32(raw))
}

// MixerLevel reads a mixer level as Live displays it (requires dB mixer patch).
func (c *Client) MixerLevel(ctx context.Context, target MixerTarget) (MixerLevel, error) {
	res, err := c.transport.Query(ctx, target.levelAddress(), target.indexArgs()...)
	if err != nil {
		return MixerLevel{}, mixerQueryError(err)
	}
	payload := payloadAfterIndexEcho(res, len(target.indexArgs()))
	if len(payload) < 2 {
		return MixerLevel{}, mixerStatusError(payload)
	}
	return levelFromReply(payload[0], payload[1])
}

// ResolveRawForDB asks Live which raw fader/send position displays as db.
func (c *Client) ResolveRawForDB(ctx context.Context, target MixerTarget, db float64) (float64, error) {
	args := append(target.indexArgs(), float32(db))
	res, err := c.transport.Query(ctx, target.resolveAddress(), args...)
	if err != nil {
		return 0, mixerQueryError(err)
	}
	payload := payloadAfterIndexEcho(res, len(target.indexArgs()))
	if len(payload) < 3 {
		return 0, mixerStatusError(payload)
	}
	raw, err := osc.AsFloat64(payload[0])
	if err != nil {
		return 0, err
	}
	if fmt.Sprint(payload[2]) != "ok" {
		return 0, &StatusError{
			Code:    "level_out_of_range",
			Message: fmt.Sprintf("%.1f dB is outside what this fader can show; it stops at %v", db, payload[1]),
			Detail:  fmt.Sprint(payload[1]),
		}
	}
	return raw, nil
}

// SetMixerTargetRaw sets target to a raw position (0..1).
func (c *Client) SetMixerTargetRaw(ctx context.Context, target MixerTarget, raw float64) error {
	args := append(target.indexArgs(), float32(raw))
	return c.transport.Send(ctx, target.setAddress(), args...)
}

// TrackVolumesDB reads every regular track's volume in dB and raw form in one reply.
func (c *Client) TrackVolumesDB(ctx context.Context) ([]MixerLevel, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/track_volumes_db")
	if err != nil {
		return nil, mixerQueryError(err)
	}
	if len(res) < 1 {
		return nil, fmt.Errorf("unexpected mixer reply: %v", res)
	}
	count, err := osc.AsInt(res[0])
	if err != nil || len(res) < 1+2*count {
		return nil, fmt.Errorf("unexpected mixer reply: %v", res)
	}
	levels := make([]MixerLevel, 0, count)
	for i := 0; i < count; i++ {
		level, err := levelFromReply(res[1+2*i], res[2+2*i])
		if err != nil {
			return nil, err
		}
		levels = append(levels, level)
	}
	return levels, nil
}

// TrackMeterLevel reads the combined output meter level for trackIndex or MasterTrack.
func (c *Client) TrackMeterLevel(ctx context.Context, trackIndex int) (float64, error) {
	if trackIndex == MasterTrack {
		return c.queryMeter(ctx, "/live/master/get/output_meter_level")
	}
	return c.queryMeter(ctx, "/live/track/get/output_meter_level", int32(trackIndex))
}

// TrackMeter reads combined, left, and right output meters for trackIndex or MasterTrack.
func (c *Client) TrackMeter(ctx context.Context, trackIndex int) (MeterReadings, error) {
	prefix := "/live/track/get/"
	var args []any
	if trackIndex == MasterTrack {
		prefix = "/live/master/get/"
	} else {
		args = []any{int32(trackIndex)}
	}
	level, err := c.queryMeter(ctx, prefix+"output_meter_level", args...)
	if err != nil {
		return MeterReadings{}, err
	}
	left, err := c.queryMeter(ctx, prefix+"output_meter_left", args...)
	if err != nil {
		return MeterReadings{}, err
	}
	right, err := c.queryMeter(ctx, prefix+"output_meter_right", args...)
	if err != nil {
		return MeterReadings{}, err
	}
	return MeterReadings{Level: level, Left: left, Right: right}, nil
}

func (c *Client) queryMeter(ctx context.Context, address string, args ...any) (float64, error) {
	res, err := c.transport.Query(ctx, address, args...)
	if err != nil {
		return 0, err
	}
	// Track meter: [track_index, value]; master meter: [value].
	if len(res) >= 2 {
		return osc.AsFloat64(res[1])
	}
	if len(res) >= 1 {
		return osc.AsFloat64(res[0])
	}
	return 0, errors.New("empty meter response")
}
