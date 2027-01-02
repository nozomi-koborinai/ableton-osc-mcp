package audioanalyze

import (
	"context"
	"fmt"
)

// deepMaxSec bounds the deep analysis: two minutes hold dozens of rounds of
// any loop, and the window options choose which two minutes. Over a longer
// stretch one fixed tempo drifts off the beat and changes of section hide the
// loop. Results say how much was read.
const deepMaxSec = 120

// deepInput is what the deep analysis needs before tempo and tuning are known.
type deepInput struct {
	n      int
	onsets onsetLanes
	low    lowBand
}

// newDeepInput returns the consumers that read the start of n samples and the
// function that completes their work.
func newDeepInput(n, sampleRate int) ([]*consumer, func(context.Context) (deepInput, error)) {
	n = min(n, deepMaxSec*sampleRate)
	cs, onsets := newOnsetEnvelopes(n, sampleRate) // the grid and the drum grid read the same envelopes
	c, low := newLowBand(n, sampleRate)
	return append(cs, c), func(ctx context.Context) (deepInput, error) {
		lb, err := low(ctx)
		return deepInput{n: n, onsets: onsets(), low: lb}, err
	}
}

// analyzeDeep adds the grid, the harmony and the drum grid to a result. It
// returns a note when it could not: deep is a request, not a promise.
func analyzeDeep(ctx context.Context, out *Result, spec *spectrum, tuned [][12]float64, in deepInput, sampleRate int, opts Options, estimatedBPM, tuningCents float64, key KeyResult, keyOK bool) (string, error) {
	gridOptions := beatGridOptions{BPM: estimatedBPM, DownbeatSec: opts.DownbeatSec, DownbeatSet: opts.DownbeatSet, TuningCents: tuningCents}
	if opts.ProjectTempo > 0 {
		gridOptions.BPM, gridOptions.ExactTempo = opts.ProjectTempo, true
	}
	if gridOptions.BPM <= 0 {
		return "No beat grid: no tempo could be estimated. Pass project_tempo when the tempo is known.", nil
	}
	grid, ok, err := beatGridCtx(ctx, in.onsets, in.n, sampleRate, gridOptions, func() [][12]float64 {
		return tuned[:spec.framesIn(in.n)]
	})
	if err != nil {
		return "", err
	}
	if !ok {
		return fmt.Sprintf("No beat grid: the audio holds fewer than %d bars at %.1f BPM.", beatGridMinBars, gridOptions.BPM), nil
	}
	out.Grid = &grid
	harmony, ok, err := harmonyCtx(ctx, spec, in.low, in.n, sampleRate, grid, tuningCents, key, keyOK)
	if err != nil {
		return "", err
	}
	if ok {
		out.Harmony = &harmony
	}
	if drums, ok := estimateDrumGridFrom(in.onsets, sampleRate, grid); ok {
		out.DrumGrid = &drums
	}
	note := ""
	if !gridOptions.ExactTempo {
		note = "The grid stands on an estimated tempo: if it is half or double the real one, the drum grid reads at half or double speed. Pass project_tempo to settle it."
	}
	return note, nil
}
