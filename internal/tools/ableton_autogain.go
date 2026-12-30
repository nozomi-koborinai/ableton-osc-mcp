package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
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

type AutogainTracksInput struct {
	TrackIndices  []int    `json:"track_indices,omitempty" jsonschema:"Tracks to adjust; omit to include all regular tracks"`
	TargetLevel   *float64 `json:"target_level,omitempty" jsonschema:"Target output meter level 0-1 (default 0.45)" schema:"minimum=0.05,maximum=0.95"`
	Tolerance     *float64 `json:"tolerance,omitempty" jsonschema:"Acceptable meter error (default 0.05)" schema:"minimum=0.01,maximum=0.3"`
	MaxIterations *int     `json:"max_iterations,omitempty" jsonschema:"Max adjust loops per track (default 6)" schema:"minimum=1,maximum=20"`
	SettleMs      *int     `json:"settle_ms,omitempty" jsonschema:"Wait after each volume change in ms (default 150)" schema:"minimum=0,maximum=2000"`
}

type AutogainTrackResult struct {
	TrackIndex   int     `json:"track_index"`
	Status       string  `json:"status" jsonschema:"ok, silent, unchanged, capped, or partial"`
	VolumeBefore float64 `json:"volume_before"`
	VolumeAfter  float64 `json:"volume_after"`
	MeterBefore  float64 `json:"meter_before"`
	MeterAfter   float64 `json:"meter_after"`
	Iterations   int     `json:"iterations"`
}

type AutogainTracksOutput struct {
	TargetLevel float64               `json:"target_level"`
	Tolerance   float64               `json:"tolerance"`
	Results     []AutogainTrackResult `json:"results"`
}

type sleeperFunc func(time.Duration)

func newAbletonAutogainTracks(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[AutogainTracksInput, AutogainTracksOutput]{
		Name:        "ableton_autogain_tracks",
		Description: "Ableton Live: iteratively adjust track volumes toward a target meter level while audio is playing",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input AutogainTracksInput) (AutogainTracksOutput, error) {
			return autogainTracks(ctx, client, input, time.Sleep)
		},
	})
}

func autogainTracks(ctx context.Context, client *live.Client, input AutogainTracksInput, sleep sleeperFunc) (AutogainTracksOutput, error) {
	target := defaultAutogainTargetLevel
	if input.TargetLevel != nil {
		target = *input.TargetLevel
	}
	tolerance := defaultAutogainTolerance
	if input.Tolerance != nil {
		tolerance = *input.Tolerance
	}
	maxIters := defaultAutogainMaxIters
	if input.MaxIterations != nil {
		maxIters = *input.MaxIterations
	}
	settleMs := defaultAutogainSettleMs
	if input.SettleMs != nil {
		settleMs = *input.SettleMs
	}

	if target < 0.05 || target > 0.95 {
		return AutogainTracksOutput{}, errors.New("target_level must be between 0.05 and 0.95")
	}
	if tolerance < 0.01 || tolerance > 0.3 {
		return AutogainTracksOutput{}, errors.New("tolerance must be between 0.01 and 0.3")
	}
	if maxIters < 1 || maxIters > 20 {
		return AutogainTracksOutput{}, errors.New("max_iterations must be between 1 and 20")
	}
	if settleMs < 0 || settleMs > 2000 {
		return AutogainTracksOutput{}, errors.New("settle_ms must be between 0 and 2000")
	}
	if sleep == nil {
		sleep = time.Sleep
	}

	indices, err := resolveMixTracks(ctx, client, input.TrackIndices)
	if err != nil {
		return AutogainTracksOutput{}, err
	}

	results := make([]AutogainTrackResult, 0, len(indices))
	for _, trackIndex := range indices {
		result, err := autogainOneTrack(ctx, client, trackIndex, target, tolerance, maxIters, settleMs, sleep)
		if err != nil {
			return AutogainTracksOutput{}, fmt.Errorf("track %d: %w", trackIndex, err)
		}
		results = append(results, result)
	}

	return AutogainTracksOutput{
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
	sleep sleeperFunc,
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
		nextVol, hitCap := nextAutogainVolume(currentVol, currentMeter, target, autogainMaxVolumeStep)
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
			sleep(time.Duration(settleMs) * time.Millisecond)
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

// nextAutogainVolume scales volume toward the target meter reading, limiting one-step change.
// Returns the next volume and whether the step limit was hit.
func nextAutogainVolume(currentVol, meterLevel, target, maxStep float64) (float64, bool) {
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
