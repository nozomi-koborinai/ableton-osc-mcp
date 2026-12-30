package mixer

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

const (
	defaultAutogainTargetLevel  = 0.45
	defaultAutogainTolerance    = 0.05
	defaultAutogainMaxIters     = 6
	defaultAutogainSettleMs     = 150
	defaultAutogainMeterSamples = 3
	autogainSilentThreshold     = 0.01
	autogainMaxVolumeStep       = 0.12
)

// AutogainOptions configures iterative meter-based volume adjustment.
type AutogainOptions struct {
	TrackIndices  []int
	TargetLevel   *float64
	Tolerance     *float64
	MaxIterations *int
	SettleMs      *int
}

// AutogainTrackResult describes the before/after state for one adjusted track.
type AutogainTrackResult struct {
	TrackIndex   int
	Status       string
	VolumeBefore float64
	VolumeAfter  float64
	MeterBefore  float64
	MeterAfter   float64
	Iterations   int
}

// AutogainResult summarizes an autogain pass across all target tracks.
type AutogainResult struct {
	TargetLevel float64
	Tolerance   float64
	Results     []AutogainTrackResult
}

// Autogain iteratively adjusts each track's volume toward TargetLevel while
// audio is playing, honoring ctx cancellation between settle waits and polls.
func Autogain(ctx context.Context, client *live.Client, opts AutogainOptions, sleep timing.Sleeper) (AutogainResult, error) {
	target := defaultAutogainTargetLevel
	if opts.TargetLevel != nil {
		target = *opts.TargetLevel
	}
	tolerance := defaultAutogainTolerance
	if opts.Tolerance != nil {
		tolerance = *opts.Tolerance
	}
	maxIters := defaultAutogainMaxIters
	if opts.MaxIterations != nil {
		maxIters = *opts.MaxIterations
	}
	settleMs := defaultAutogainSettleMs
	if opts.SettleMs != nil {
		settleMs = *opts.SettleMs
	}

	if target < 0.05 || target > 0.95 {
		return AutogainResult{}, errors.New("target_level must be between 0.05 and 0.95")
	}
	if tolerance < 0.01 || tolerance > 0.3 {
		return AutogainResult{}, errors.New("tolerance must be between 0.01 and 0.3")
	}
	if maxIters < 1 || maxIters > 20 {
		return AutogainResult{}, errors.New("max_iterations must be between 1 and 20")
	}
	if settleMs < 0 || settleMs > 2000 {
		return AutogainResult{}, errors.New("settle_ms must be between 0 and 2000")
	}
	sleep = timing.ResolveSleeper(sleep)

	indices, err := ResolveTracks(ctx, client, opts.TrackIndices)
	if err != nil {
		return AutogainResult{}, err
	}

	results := make([]AutogainTrackResult, 0, len(indices))
	for _, trackIndex := range indices {
		if err := ctx.Err(); err != nil {
			return AutogainResult{}, err
		}
		result, err := autogainOneTrack(ctx, client, trackIndex, target, tolerance, maxIters, settleMs, sleep)
		if err != nil {
			return AutogainResult{}, fmt.Errorf("track %d: %w", trackIndex, err)
		}
		results = append(results, result)
	}

	return AutogainResult{
		TargetLevel: target,
		Tolerance:   tolerance,
		Results:     results,
	}, nil
}

func autogainOneTrack(
	ctx context.Context,
	client *live.Client,
	trackIndex int,
	target, tolerance float64,
	maxIters, settleMs int,
	sleep timing.Sleeper,
) (AutogainTrackResult, error) {
	volume, err := client.TrackVolumeRaw(ctx, trackIndex)
	if err != nil {
		return AutogainTrackResult{}, fmt.Errorf("get volume: %w", err)
	}
	meterBefore, err := sampleTrackMeter(ctx, client, trackIndex, defaultAutogainMeterSamples)
	if err != nil {
		return AutogainTrackResult{}, err
	}

	result := AutogainTrackResult{
		TrackIndex:   trackIndex,
		VolumeBefore: volume,
		MeterBefore:  meterBefore,
		VolumeAfter:  volume,
		MeterAfter:   meterBefore,
	}

	if meterBefore < autogainSilentThreshold {
		result.Status = "silent"
		return result, nil
	}
	if math.Abs(meterBefore-target) <= tolerance {
		result.Status = "unchanged"
		return result, nil
	}

	currentVol := volume
	currentMeter := meterBefore
	capped := false
	for i := 0; i < maxIters; i++ {
		if err := ctx.Err(); err != nil {
			return AutogainTrackResult{}, err
		}
		nextVol, hitCap := NextVolume(currentVol, currentMeter, target, autogainMaxVolumeStep)
		capped = capped || hitCap
		if math.Abs(nextVol-currentVol) < 1e-4 {
			break
		}
		if err := client.SetTrackVolumeRaw(ctx, trackIndex, nextVol); err != nil {
			return AutogainTrackResult{}, fmt.Errorf("set volume: %w", err)
		}
		currentVol = nextVol
		result.Iterations++
		if settleMs > 0 {
			if err := sleep(ctx, time.Duration(settleMs)*time.Millisecond); err != nil {
				return AutogainTrackResult{}, err
			}
		}
		currentMeter, err = sampleTrackMeter(ctx, client, trackIndex, defaultAutogainMeterSamples)
		if err != nil {
			return AutogainTrackResult{}, err
		}
		if currentMeter < autogainSilentThreshold {
			break
		}
		if math.Abs(currentMeter-target) <= tolerance {
			break
		}
	}

	result.VolumeAfter = currentVol
	result.MeterAfter = currentMeter
	switch {
	case math.Abs(currentMeter-target) <= tolerance:
		result.Status = "ok"
	case capped:
		result.Status = "capped"
	default:
		result.Status = "partial"
	}
	return result, nil
}

func sampleTrackMeter(ctx context.Context, client *live.Client, trackIndex, samples int) (float64, error) {
	if samples < 1 {
		samples = 1
	}
	peak := 0.0
	for i := 0; i < samples; i++ {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		level, err := client.TrackMeterLevel(ctx, trackIndex)
		if err != nil {
			return 0, fmt.Errorf("get meter: %w", err)
		}
		if level > peak {
			peak = level
		}
	}
	return peak, nil
}

// NextVolume scales volume toward the target meter reading, limiting one-step
// change to maxStep. Returns the next volume and whether a step or range cap was hit.
func NextVolume(currentVol, meterLevel, target, maxStep float64) (float64, bool) {
	if meterLevel <= 0 || currentVol <= 0 {
		return currentVol, false
	}
	desired := currentVol * (target / meterLevel)
	delta := desired - currentVol
	hitCap := false
	if delta > maxStep {
		delta = maxStep
		hitCap = true
	} else if delta < -maxStep {
		delta = -maxStep
		hitCap = true
	}
	next := currentVol + delta
	if next < 0 {
		next = 0
		hitCap = true
	}
	if next > 1 {
		next = 1
		hitCap = true
	}
	return next, hitCap
}
