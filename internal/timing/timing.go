// Package timing provides context-cancellable sleeps and bar-boundary
// synchronization helpers against Ableton Live's transport clock.
package timing

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timesignature"
)

const (
	// BarQuantization is Live's clip_trigger_quantization value for 1 Bar (LOM).
	BarQuantization = 4

	// SongTimeEpsilon is the beat tolerance used when comparing song time against targets.
	SongTimeEpsilon = 1e-3

	// PollInterval is the polling delay while waiting for Live's transport clock.
	PollInterval = 20 * time.Millisecond

	// barLeadSeconds is how long before a bar line a quantized command is sent.
	// Commands need about a tenth of a second to reach Live, whatever the tempo.
	barLeadSeconds = 0.5

	// songTimeFinalStretch is the part of a wait that is slept in one shot rather
	// than polled, avoiding overshooting by a ~100 ms OSC round trip.
	songTimeFinalStretch = 300 * time.Millisecond

	// transportStallPolls is how many consecutive unchanged song-time polls occur
	// before checking whether Live playback was stopped.
	transportStallPolls = 5
)

// ErrTransportStopped is returned (wrapped in an actionable error) when Live's
// transport stops while waiting on song time or before a quantized launch.
var ErrTransportStopped = errors.New("playback was stopped in Live while waiting on song time")

// Sleeper pauses for duration d or returns early if ctx is cancelled.
type Sleeper func(ctx context.Context, d time.Duration) error

// Sleep waits for d using a stopped time.Timer, returning ctx.Err() immediately
// if ctx is cancelled before d elapses.
func Sleep(ctx context.Context, d time.Duration) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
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

// ResolveSleeper returns sleep when non-nil, or the default context-aware Sleep.
func ResolveSleeper(sleep Sleeper) Sleeper {
	if sleep != nil {
		return sleep
	}
	return Sleep
}

// LiveSleep adapts a timing.Sleeper into a live.SleepFunc.
func LiveSleep(sleep Sleeper) live.SleepFunc {
	s := ResolveSleeper(sleep)
	return live.SleepFunc(s)
}

func transportStoppedError() error {
	return &actionerr.Error{
		Code:     "transport_stopped",
		Message:  "playback was stopped in Live while the tool was waiting on song time",
		NextStep: "Start playback (or let the tool start it) and run it again.",
		Err:      ErrTransportStopped,
	}
}

// BarLeadBeats returns barLeadSeconds converted to beats: at least one beat,
// never the entire bar. Half a beat of the bar is left free, or half the bar
// when the bar is shorter than one beat (1/8, 3/16).
func BarLeadBeats(tempo, beatsPerBar float64) float64 {
	longest := max(beatsPerBar-0.5, beatsPerBar/2)
	return min(max(1, barLeadSeconds*tempo/60), longest)
}

// CeilBarBeat returns the next bar boundary strictly after songTime under
// Live's 1-bar quantization.
func CeilBarBeat(songTime, beatsPerBar float64) float64 {
	if beatsPerBar <= 0 {
		return songTime
	}
	// WaitUntilSongTime may return up to SongTimeEpsilon beats early, which is
	// more than SongTimeEpsilon bars when a bar is shorter than one beat.
	tolerance := max(SongTimeEpsilon, SongTimeEpsilon/beatsPerBar)
	return (math.Floor(songTime/beatsPerBar+tolerance) + 1) * beatsPerBar
}

// NextSafeBarLine returns the current song time and the bar line a quantized
// command sent now will land on. If that line is closer than the lead, it waits
// for it to pass first so the command does not overshoot by a whole bar.
func NextSafeBarLine(ctx context.Context, c *live.Client, sleep Sleeper, tempo, beatsPerBar float64) (float64, float64, error) {
	now, err := CurrentSongTime(ctx, c)
	if err != nil {
		return 0, 0, err
	}
	line := CeilBarBeat(now, beatsPerBar)
	if line-now < BarLeadBeats(tempo, beatsPerBar) {
		if err := WaitUntilSongTime(ctx, c, sleep, line, tempo); err != nil {
			return 0, 0, err
		}
		if now, err = CurrentSongTime(ctx, c); err != nil {
			return 0, 0, err
		}
		line = CeilBarBeat(now, beatsPerBar)
	}
	return now, line, nil
}

// EnsurePlayback starts Live playback if it is currently stopped (or when
// forceStart is true), returning whether playback was started by this call.
func EnsurePlayback(ctx context.Context, client *live.Client, forceStart bool) (bool, error) {
	playing, err := IsPlaying(ctx, client)
	if err != nil {
		return false, err
	}
	if playing && !forceStart {
		return false, nil
	}
	if err := client.StartPlaying(ctx); err != nil {
		return false, fmt.Errorf("start playback: %w", err)
	}
	return !playing, nil
}

// EnsureStillPlaying verifies playback has not been stopped right before a
// quantized launch (launching a clip or scene would restart a stopped transport).
func EnsureStillPlaying(ctx context.Context, client *live.Client) error {
	if playing, err := IsPlaying(ctx, client); err == nil && !playing {
		return transportStoppedError()
	}
	return nil
}

// Tempo reads and validates the Live set's positive tempo in BPM.
func Tempo(ctx context.Context, client *live.Client) (float64, error) {
	tempo, err := client.Tempo(ctx)
	if err != nil {
		return 0, fmt.Errorf("get tempo: %w", err)
	}
	if tempo <= 0 {
		return 0, fmt.Errorf("unexpected tempo: %v", tempo)
	}
	return tempo, nil
}

// BeatsPerBar reads the Live set's time signature and returns the length of
// one bar in beats (quarter notes).
func BeatsPerBar(ctx context.Context, client *live.Client) (float64, error) {
	num, den, err := client.TimeSignature(ctx)
	if err != nil {
		return 0, fmt.Errorf("get time signature: %w", err)
	}
	return timesignature.BeatsPerBar(num, den)
}

// IsPlaying reports whether Live's transport is currently playing.
func IsPlaying(ctx context.Context, client *live.Client) (bool, error) {
	playing, err := client.IsPlaying(ctx)
	if err != nil {
		return false, fmt.Errorf("get playback state: %w", err)
	}
	return playing, nil
}

// ClipTriggerQuantization reads Live's global clip trigger quantization enum.
func ClipTriggerQuantization(ctx context.Context, client *live.Client) (int, error) {
	quant, err := client.ClipTriggerQuantization(ctx)
	if err != nil {
		return 0, fmt.Errorf("get clip trigger quantization: %w", err)
	}
	return quant, nil
}

// CurrentSongTime reads Live's current song time in beats.
func CurrentSongTime(ctx context.Context, client *live.Client) (float64, error) {
	songTime, err := client.CurrentSongTime(ctx)
	if err != nil {
		return 0, fmt.Errorf("get current song time: %w", err)
	}
	return songTime, nil
}

// WaitUntilSongTime blocks until Live's song time reaches targetBeats, the
// transport stops (ErrTransportStopped), the wall-clock safety deadline fires,
// or ctx is cancelled.
func WaitUntilSongTime(ctx context.Context, client *live.Client, sleep Sleeper, targetBeats, tempo float64) error {
	sleep = ResolveSleeper(sleep)
	if err := ctx.Err(); err != nil {
		return err
	}

	remainingBeats := targetBeats
	if now, err := CurrentSongTime(ctx, client); err == nil {
		remainingBeats = targetBeats - now
	}
	if remainingBeats < 0 {
		remainingBeats = 0
	}
	// Wall-clock deadline guards against a stuck transport; allow 2x expected wait + 2s.
	timeout := time.Duration((remainingBeats*60/tempo)*2*float64(time.Second)) + 2*time.Second
	deadline := time.Now().Add(timeout)

	last, stalled := math.Inf(-1), 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		now, err := CurrentSongTime(ctx, client)
		if err != nil {
			return err
		}
		if now+SongTimeEpsilon >= targetBeats {
			return nil
		}
		if now != last {
			last, stalled = now, 0
		} else if stalled++; stalled >= transportStallPolls {
			if playing, err := IsPlaying(ctx, client); err == nil && !playing {
				return transportStoppedError()
			}
			stalled = 0
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for song time %.3f (last %.3f)", targetBeats, now)
		}
		// Poll round-trips take ~100ms, so sleep the final stretch in one shot.
		if remaining := time.Duration((targetBeats - now) * 60 / tempo * float64(time.Second)); remaining <= songTimeFinalStretch {
			return sleep(ctx, remaining)
		}
		if err := sleep(ctx, PollInterval); err != nil {
			return err
		}
	}
}
