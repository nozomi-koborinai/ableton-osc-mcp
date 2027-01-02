package audioanalyze

import (
	"context"
	"math"
)

// lowBand is the part of a signal below lowBandPassHz, decimated by factor.
// Sample j of x sits at input sample j*factor, with no delay.
type lowBand struct {
	x      []float64
	factor int
}

const (
	lowBandPassHz = 260.0 // flat up to here; the bass search reads to about 205 Hz
	lowBandMinHz  = 1300.0
)

// decimateLowBand low-passes and decimates samples in stages of at most 8.
func decimateLowBand(ctx context.Context, samples []float64, sampleRate int) (lowBand, error) {
	factor := 1
	for float64(sampleRate)/float64(2*factor) >= lowBandMinHz && harmonyBassHopSize%(2*factor) == 0 {
		factor *= 2
	}
	x, rate, left := samples, float64(sampleRate), factor
	for left > 1 {
		d := min(left, 8)
		var err error
		if x, err = decimate(ctx, x, d, lowBandPassHz/rate); err != nil {
			return lowBand{}, err
		}
		rate /= float64(d)
		left /= d
	}
	return lowBand{x: x, factor: factor}, nil
}

// decimate keeps every d-th sample of x after a linear-phase low-pass that is
// flat below pass (cycles per input sample) and keeps whatever would fold onto
// that band about 120 dB down.
func decimate(ctx context.Context, x []float64, d int, pass float64) ([]float64, error) {
	stop := 1/float64(d) - pass
	cutoff := (pass + stop) / 2
	const atten, beta = 120.0, 12.26
	half := int(math.Ceil((atten - 8) / (2.285 * 2 * math.Pi * (stop - pass)) / 2))
	h := make([]float64, 2*half+1)
	sum := 0.0
	for i := range h {
		tau := float64(i - half)
		h[i] = sincLowPass(tau, cutoff) * kaiserWindow(tau/float64(half), beta)
		sum += h[i]
	}
	for i := range h {
		h[i] /= sum
	}
	out := make([]float64, (len(x)+d-1)/d)
	err := parallelChunks(ctx, len(out), 2048, func() []float64 { return make([]float64, len(h)) },
		func(buf []float64, _, from, to int) {
			for j := from; j < to; j++ {
				first := j*d - half
				if j+1 < to && first >= 0 && first+d+len(h) <= len(x) {
					out[j], out[j+1] = dotPair(h, x[first:first+len(h)], h, x[first+d:first+d+len(h)])
					j++
					continue
				}
				if first >= 0 && first+len(h) <= len(x) {
					out[j] = dot(h, x[first:first+len(h)])
					continue
				}
				clear(buf)
				a := max(first, 0)
				copy(buf[a-first:], x[a:min(len(x), first+len(h))])
				out[j] = dot(h, buf)
			}
		})
	return out, err
}
