package tools

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

const (
	// Live clip_trigger_quantization: 4 = 1 Bar (see Live Object Model).
	auditionBarQuantization = 4
	auditionSongTimeEpsilon = 1e-3
	auditionPollInterval    = 20 * time.Millisecond
)

type auditionSleeper func(time.Duration)

// barLeadSeconds is how long before a bar line a quantized command is sent.
// Commands need about a tenth of a second to reach Live, whatever the tempo.
const barLeadSeconds = 0.5

// barLeadBeats is barLeadSeconds in beats: at least a beat, never the whole bar.
func barLeadBeats(tempo float64, beatsPerBar int) float64 {
	return math.Min(math.Max(1, barLeadSeconds*tempo/60), float64(beatsPerBar)-0.5)
}

// nextSafeBarLine returns the current song time and the bar line a quantized
// command sent now will land on. If that line is closer than the lead, it waits
// for it to pass first: a command sent just before a bar line arrives after it
// and would wait a whole bar more.
func nextSafeBarLine(ctx context.Context, c *live.Client, sleep auditionSleeper, tempo float64, beatsPerBar int) (float64, float64, error) {
	now, err := queryCurrentSongTime(ctx, c)
	if err != nil {
		return 0, 0, err
	}
	line := ceilBarBeat(now, beatsPerBar)
	if line-now < barLeadBeats(tempo, beatsPerBar) {
		if err := waitUntilSongTime(ctx, c, sleep, line, tempo); err != nil {
			return 0, 0, err
		}
		if now, err = queryCurrentSongTime(ctx, c); err != nil {
			return 0, 0, err
		}
		line = ceilBarBeat(now, beatsPerBar)
	}
	return now, line, nil
}

func ensureAuditionPlayback(ctx context.Context, client *live.Client, forceStart bool) (bool, error) {
	playing, err := queryAuditionIsPlaying(ctx, client)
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

func queryAuditionTempo(ctx context.Context, client *live.Client) (float64, error) {
	tempo, err := client.Tempo(ctx)
	if err != nil {
		return 0, fmt.Errorf("get tempo: %w", err)
	}
	if tempo <= 0 {
		return 0, fmt.Errorf("unexpected tempo: %v", tempo)
	}
	return tempo, nil
}

func queryAuditionBeatsPerBar(ctx context.Context, client *live.Client) (int, error) {
	beats, err := client.SignatureNumerator(ctx)
	if err != nil {
		return 0, fmt.Errorf("get signature numerator: %w", err)
	}
	if beats < 1 || beats > 16 {
		return 0, fmt.Errorf("unexpected signature numerator: %v", beats)
	}
	return beats, nil
}

func queryAuditionIsPlaying(ctx context.Context, client *live.Client) (bool, error) {
	playing, err := client.IsPlaying(ctx)
	if err != nil {
		return false, fmt.Errorf("get playback state: %w", err)
	}
	return playing, nil
}

func queryClipTriggerQuantization(ctx context.Context, client *live.Client) (int, error) {
	quant, err := client.ClipTriggerQuantization(ctx)
	if err != nil {
		return 0, fmt.Errorf("get clip trigger quantization: %w", err)
	}
	return quant, nil
}

func queryCurrentSongTime(ctx context.Context, client *live.Client) (float64, error) {
	songTime, err := client.CurrentSongTime(ctx)
	if err != nil {
		return 0, fmt.Errorf("get current song time: %w", err)
	}
	return songTime, nil
}

// songTimeFinalStretch is the part of a wait that is slept, not polled.
const songTimeFinalStretch = 300 * time.Millisecond

// errTransportStopped says song time will not get anywhere: playback is off.
var errTransportStopped = &ActionableError{
	Code:     "transport_stopped",
	Message:  "playback was stopped in Live while the tool was waiting on song time",
	NextStep: "Start playback (or let the tool start it) and run it again.",
}

// transportStallPolls is how many polls in a row song time may stand still
// before the wait asks whether playback is still on. A poll is a round trip to
// Live, which answers on a timer of about a tenth of a second, so this is
// roughly half a second: long enough for a transport that has only just been
// told to start (measured on Live 11: 25 polls took 2.9 s).
const transportStallPolls = 5

func waitUntilSongTime(ctx context.Context, client *live.Client, sleep auditionSleeper, targetBeats, tempo float64) error {
	remainingBeats := targetBeats
	if now, err := queryCurrentSongTime(ctx, client); err == nil {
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
		now, err := queryCurrentSongTime(ctx, client)
		if err != nil {
			return err
		}
		if now+auditionSongTimeEpsilon >= targetBeats {
			return nil
		}
		if now != last {
			last, stalled = now, 0
		} else if stalled++; stalled >= transportStallPolls {
			// Someone pressed stop. Waiting out the deadline would only keep them waiting.
			if playing, err := queryAuditionIsPlaying(ctx, client); err == nil && !playing {
				return errTransportStopped
			}
			stalled = 0
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out waiting for song time %.3f (last %.3f)", targetBeats, now)
		}
		// A poll is a round trip of about a tenth of a second, so polling up to the
		// target overshoots it by as much (measured: a fader sent "150 ms ahead" of
		// a bar line arrived 50 ms after it). The last stretch is slept in one go.
		if remaining := time.Duration((targetBeats - now) * 60 / tempo * float64(time.Second)); remaining <= songTimeFinalStretch {
			sleep(remaining)
			return nil
		}
		sleep(auditionPollInterval)
	}
}

// ensureStillPlaying guards a launch. The last stretch of a wait is slept, not
// polled, so a stop in that stretch goes unnoticed by the wait. Launching a clip
// or a scene starts a stopped transport: it would undo what the listener has
// just done, and the tool would carry on as if nothing had happened.
func ensureStillPlaying(ctx context.Context, client *live.Client) error {
	if playing, err := queryAuditionIsPlaying(ctx, client); err == nil && !playing {
		return errTransportStopped
	}
	return nil
}

// ceilBarBeat returns the next bar boundary strictly after songTime when quantized to 1 bar.
// Firing exactly on a downbeat still waits for the following bar under Live's 1-bar quantization.
func ceilBarBeat(songTime float64, beatsPerBar int) float64 {
	bpb := float64(beatsPerBar)
	if bpb <= 0 {
		return songTime
	}
	return (math.Floor(songTime/bpb+auditionSongTimeEpsilon) + 1) * bpb
}
