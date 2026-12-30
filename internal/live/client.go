package live

import (
	"context"
	"fmt"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

const (
	// MasterTrack selects Ableton Live's Master track in methods that accept a
	// track index alongside regular 0-based tracks.
	MasterTrack = -1

	// DeviceOnParameter is the index of "Device On", the first parameter of
	// every Live device and the only way to bypass or enable one over OSC.
	DeviceOnParameter = 0
)

// SleepFunc pauses during polling loops (injectable for deterministic tests)
// and returns ctx.Err() if the context is cancelled before the wait elapses.
type SleepFunc func(context.Context, time.Duration) error

// Client is a typed Ableton Live Object Model facade over osc.Transport.
// All raw "/live/..." OSC addresses and reply parsers live in this package.
type Client struct {
	transport osc.Transport
}

// New wraps an osc.Transport in a typed Live domain client.
func New(transport osc.Transport) *Client {
	return &Client{transport: transport}
}

// Transport returns the underlying OSC transport.
func (c *Client) Transport() osc.Transport {
	return c.transport
}

// StatusError reports a structured non-OK status returned by a Live patch OSC
// handler (for example "no_clip", "unsupported", "invalid_track_index", or
// "level_out_of_range").
type StatusError struct {
	Code    string
	Message string
	Detail  string
	Options []string
}

func (e *StatusError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Detail)
	}
	return e.Code
}

func ensureLen(res []any, min int) error {
	if len(res) < min {
		return fmt.Errorf("unexpected response: %v", res)
	}
	return nil
}

// payloadAfterIndexEcho drops echoed leading integer index arguments. Error
// replies may echo fewer indices, so it stops at the first non-integer value.
func payloadAfterIndexEcho(res []any, indexCount int) []any {
	i := 0
	for i < indexCount && i < len(res) {
		switch res[i].(type) {
		case int32, int64, int:
			i++
			continue
		}
		break
	}
	return res[i:]
}

func skipLeadingIndex(res []any) []any {
	if len(res) == 0 {
		return res
	}
	return res[1:]
}

func sleepWithContext(ctx context.Context, sleep SleepFunc, d time.Duration) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if sleep != nil {
		return sleep(ctx, d)
	}
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	if ctx == nil {
		<-timer.C
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
