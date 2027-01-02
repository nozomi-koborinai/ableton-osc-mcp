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

// newLowBand low-passes and decimates n samples in stages of at most 8. It
// returns the consumer that does the first stage and the function that does
// the rest.
func newLowBand(n, sampleRate int) (*consumer, func(context.Context) (lowBand, error)) {
	factor := 1
	for float64(sampleRate)/float64(2*factor) >= lowBandMinHz && harmonyBassHopSize%(2*factor) == 0 {
		factor *= 2
	}
	if factor == 1 {
		x := make([]float64, n)
		c := &consumer{items: n, hop: 1, after: 1, run: func(_ context.Context, view *signal, from, to int) error {
			copy(x[from:to], view.reader().downmix(from, to))
			return nil
		}}
		return c, func(context.Context) (lowBand, error) { return lowBand{x: x, factor: 1}, nil }
	}
	rate := float64(sampleRate)
	d := min(factor, 8)
	x, c := decimate(n, d, lowBandPassHz/rate)
	return c, func(ctx context.Context) (lowBand, error) {
		rate, left := rate/float64(d), factor/d
		for left > 1 {
			d := min(left, 8)
			next, c := decimate(len(x), d, lowBandPassHz/rate)
			if err := sweep(ctx, memorySignal(x), c); err != nil {
				return lowBand{}, err
			}
			x = next
			rate /= float64(d)
			left /= d
		}
		return lowBand{x: x, factor: factor}, nil
	}
}

// decimate keeps every d-th sample of x after a linear-phase low-pass that is
// flat below pass (cycles per input sample) and keeps whatever would fold onto
// that band about 120 dB down.
func decimate(n, d int, pass float64) ([]float64, *consumer) {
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
	out := make([]float64, (n+d-1)/d)
	const chunk = 2048
	return out, &consumer{items: len(out), hop: d, before: half, after: half + 1,
		run: func(ctx context.Context, view *signal, first, last int) error {
			return inRange(ctx, first, last, chunk, func() *decimateScratch {
				return &decimateScratch{rd: view.reader(), x: make([]float64, chunk*d+len(h))}
			}, func(sc *decimateScratch, from, to int) {
				// The stretch this chunk reads, with zeros beyond either end.
				base := from*d - half
				x := sc.x[:(to-1-from)*d+len(h)]
				a, z := max(base, 0), min(base+len(x), n)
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
		}}
}

type decimateScratch struct {
	rd *signalReader
	x  []float64
}
