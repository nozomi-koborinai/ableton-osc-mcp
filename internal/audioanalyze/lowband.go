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
func decimateLowBand(ctx context.Context, sig *signal, sampleRate int) (lowBand, error) {
	factor := 1
	for float64(sampleRate)/float64(2*factor) >= lowBandMinHz && harmonyBassHopSize%(2*factor) == 0 {
		factor *= 2
	}
	if factor == 1 {
		x := append([]float64(nil), sig.reader().downmix(0, sig.n)...)
		return lowBand{x: x, factor: 1}, sig.done(ctx.Err())
	}
	rate, left := float64(sampleRate), factor
	for left > 1 {
		d := min(left, 8)
		x, err := decimate(ctx, sig, d, lowBandPassHz/rate)
		if err != nil {
			return lowBand{}, err
		}
		sig = memorySignal(x)
		rate /= float64(d)
		left /= d
	}
	return lowBand{x: sig.mono, factor: factor}, nil
}

// decimate keeps every d-th sample of x after a linear-phase low-pass that is
// flat below pass (cycles per input sample) and keeps whatever would fold onto
// that band about 120 dB down.
func decimate(ctx context.Context, sig *signal, d int, pass float64) ([]float64, error) {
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
	out := make([]float64, (sig.n+d-1)/d)
	const chunk = 2048
	err := parallelChunks(ctx, len(out), chunk, func() *decimateScratch {
		return &decimateScratch{rd: sig.reader(), x: make([]float64, chunk*d+len(h))}
	}, func(sc *decimateScratch, _, from, to int) {
		// The stretch this chunk reads, with zeros beyond either end.
		base := from*d - half
		x := sc.x[:(to-1-from)*d+len(h)]
		a, z := max(base, 0), min(base+len(x), sig.n)
		clear(x[:a-base])
		clear(x[z-base:])
		copy(x[a-base:], sc.rd.downmix(a, z))
		j := from
		for ; j+1 < to; j += 2 {
			i := (j - from) * d
			out[j], out[j+1] = dotPair(h, x[i:i+len(h)], h, x[i+d:i+d+len(h)])
		}
		if j < to {
			i := (j - from) * d
			out[j] = dot(h, x[i:i+len(h)])
		}
	})
	return out, sig.done(err)
}

type decimateScratch struct {
	rd *signalReader
	x  []float64
}
