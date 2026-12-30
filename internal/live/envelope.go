package live

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// EnvelopeStep is one automation step to write into a Session clip envelope.
type EnvelopeStep struct {
	Time     float64
	Duration float64
	Value    float64
}

// EnvelopeSample is one sampled (time, value) point read from a clip envelope.
type EnvelopeSample struct {
	Time  float64
	Value float64
}

// EnvelopeWindow optionally bounds and sets the resolution of a sampled read.
type EnvelopeWindow struct {
	StartBeats *float64
	EndBeats   *float64
	StepBeats  *float64
}

// ClipEnvelope is the sampled automation envelope of a clip parameter.
type ClipEnvelope struct {
	TrackIndex     int
	ClipIndex      int
	DeviceIndex    int
	ParameterIndex int
	ParamName      string
	Exists         bool
	Samples        []EnvelopeSample
	Hint           string
}

// SetClipEnvelopeResult reports the result of inserting envelope steps.
type SetClipEnvelopeResult struct {
	TrackIndex     int
	ClipIndex      int
	DeviceIndex    int
	ParameterIndex int
	ParamName      string
	StepsSet       int
}

// ClearClipEnvelopeResult reports the result of clearing clip envelope(s).
type ClearClipEnvelopeResult struct {
	TrackIndex int
	ClipIndex  int
	Status     string
	ParamName  string
}

// ClipEnvelope samples a Session clip automation envelope (browser patch).
func (c *Client) ClipEnvelope(ctx context.Context, trackIndex, clipIndex, deviceIndex, parameterIndex int, win EnvelopeWindow) (ClipEnvelope, error) {
	args := []any{
		int32(trackIndex), int32(clipIndex),
		int32(deviceIndex), int32(parameterIndex),
	}
	if win.StartBeats != nil || win.EndBeats != nil {
		start := 0.0
		if win.StartBeats != nil {
			start = *win.StartBeats
		}
		end := start + 4.0
		if win.EndBeats != nil {
			end = *win.EndBeats
		}
		step := 0.25
		if win.StepBeats != nil && *win.StepBeats > 0 {
			step = *win.StepBeats
		}
		args = append(args, float32(start), float32(end), float32(step))
	}
	res, err := osc.QueryWithTimeout(ctx, c.transport, 3*time.Second, "/live/clip/envelope/get", args...)
	if err != nil {
		return ClipEnvelope{}, err
	}
	return ParseClipEnvelope(res, deviceIndex, parameterIndex)
}

// ParseClipEnvelope unpacks a /live/clip/envelope/get OSC reply.
func ParseClipEnvelope(res []any, deviceIndex, parameterIndex int) (ClipEnvelope, error) {
	if err := ensureLen(res, 3); err != nil {
		return ClipEnvelope{}, err
	}
	track, _ := osc.AsInt(res[0])
	clip, _ := osc.AsInt(res[1])
	status := fmt.Sprint(res[2])
	out := ClipEnvelope{
		TrackIndex:     track,
		ClipIndex:      clip,
		DeviceIndex:    deviceIndex,
		ParameterIndex: parameterIndex,
		Samples:        []EnvelopeSample{},
	}
	switch status {
	case "ok":
		if len(res) < 4 {
			return out, errors.New("envelope get missing param name")
		}
		out.Exists = true
		out.ParamName = fmt.Sprint(res[3])
		rest := res[4:]
		if len(rest)%2 != 0 {
			return out, fmt.Errorf("odd sample payload length: %d", len(rest))
		}
		for i := 0; i < len(rest); i += 2 {
			t, err := osc.AsFloat64(rest[i])
			if err != nil {
				return out, err
			}
			v, err := osc.AsFloat64(rest[i+1])
			if err != nil {
				return out, err
			}
			out.Samples = append(out.Samples, EnvelopeSample{Time: t, Value: v})
		}
		out.Hint = "Live 11 samples value_at_time; breakpoint lists require Live 12+."
		return out, nil
	case "missing":
		if len(res) >= 4 {
			out.ParamName = fmt.Sprint(res[3])
		}
		out.Exists = false
		out.Hint = "No envelope yet. Call ableton_clip_envelope (action=\"set_steps\") to create one."
		return out, nil
	case "no_clip":
		return out, &StatusError{Code: "no_clip", Message: "clip slot is empty"}
	case "invalid_track_index", "invalid_clip_index", "invalid_device_index",
		"invalid_parameter_index", "invalid_send_index":
		return out, &StatusError{Code: status, Message: status}
	default:
		detail := ""
		if len(res) > 3 {
			detail = fmt.Sprint(res[3])
		}
		return out, fmt.Errorf("envelope get failed: status=%s %s", status, detail)
	}
}

// SetClipEnvelopeSteps writes automation steps to a Session clip envelope
// (browser patch).
func (c *Client) SetClipEnvelopeSteps(ctx context.Context, trackIndex, clipIndex, deviceIndex, parameterIndex int, clear bool, steps []EnvelopeStep) (SetClipEnvelopeResult, error) {
	args := make([]any, 0, 5+len(steps)*3)
	args = append(args,
		int32(trackIndex), int32(clipIndex),
		int32(deviceIndex), int32(parameterIndex),
		osc.BoolInt32(clear),
	)
	for _, s := range steps {
		args = append(args, float32(s.Time), float32(s.Duration), float32(s.Value))
	}
	res, err := osc.QueryWithTimeout(ctx, c.transport, 5*time.Second, "/live/clip/envelope/set_steps", args...)
	if err != nil {
		return SetClipEnvelopeResult{}, err
	}
	out, err := ParseSetClipEnvelopeSteps(res)
	out.DeviceIndex = deviceIndex
	out.ParameterIndex = parameterIndex
	return out, err
}

// ParseSetClipEnvelopeSteps unpacks a /live/clip/envelope/set_steps OSC reply.
func ParseSetClipEnvelopeSteps(res []any) (SetClipEnvelopeResult, error) {
	if err := ensureLen(res, 3); err != nil {
		return SetClipEnvelopeResult{}, err
	}
	track, _ := osc.AsInt(res[0])
	clip, _ := osc.AsInt(res[1])
	status := fmt.Sprint(res[2])
	out := SetClipEnvelopeResult{TrackIndex: track, ClipIndex: clip}
	switch status {
	case "ok":
		if len(res) >= 5 {
			n, _ := osc.AsInt(res[3])
			out.StepsSet = n
			out.ParamName = fmt.Sprint(res[4])
		}
		return out, nil
	case "no_clip":
		return out, &StatusError{Code: "no_clip", Message: "clip slot is empty"}
	case "error":
		where, detail := "", ""
		if len(res) > 3 {
			where = fmt.Sprint(res[3])
		}
		if len(res) > 4 {
			detail = fmt.Sprint(res[4])
		}
		msg := strings.TrimSpace(where + " " + detail)
		return out, &StatusError{Code: "envelope_write_failed", Message: msg}
	default:
		return out, &StatusError{Code: status, Message: status}
	}
}

// ClearAllClipEnvelopes clears every automation envelope on a Session clip.
func (c *Client) ClearAllClipEnvelopes(ctx context.Context, trackIndex, clipIndex int) (ClearClipEnvelopeResult, error) {
	out := ClearClipEnvelopeResult{TrackIndex: trackIndex, ClipIndex: clipIndex}
	res, err := c.transport.Query(ctx, "/live/clip/envelope/clear_all", int32(trackIndex), int32(clipIndex))
	if err != nil {
		return out, err
	}
	if err := ensureLen(res, 3); err != nil {
		return out, err
	}
	out.Status = fmt.Sprint(res[2])
	if out.Status == "error" {
		return out, &StatusError{Code: "envelope_clear_failed", Message: fmt.Sprint(res)}
	}
	return out, nil
}

// ClearClipEnvelope clears one automation envelope on a Session clip.
func (c *Client) ClearClipEnvelope(ctx context.Context, trackIndex, clipIndex, deviceIndex, parameterIndex int) (ClearClipEnvelopeResult, error) {
	out := ClearClipEnvelopeResult{TrackIndex: trackIndex, ClipIndex: clipIndex}
	res, err := c.transport.Query(ctx, "/live/clip/envelope/clear",
		int32(trackIndex), int32(clipIndex), int32(deviceIndex), int32(parameterIndex))
	if err != nil {
		return out, err
	}
	if err := ensureLen(res, 3); err != nil {
		return out, err
	}
	out.Status = fmt.Sprint(res[2])
	if len(res) >= 4 {
		out.ParamName = fmt.Sprint(res[3])
	}
	if out.Status == "error" {
		return out, &StatusError{Code: "envelope_clear_failed", Message: out.ParamName}
	}
	return out, nil
}
