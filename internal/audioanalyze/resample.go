package audioanalyze

import (
	"context"
	"fmt"
	"math"
)

const (
	// resampleHalfTaps is the half-width of the low-pass, in samples of the
	// slower of the two rates. With the window below, 48k<->44.1k is flat to
	// 20 kHz and 100 dB down from 23.8 kHz on: what cannot be represented is
	// gone before it could fold back into the audio band.
	resampleHalfTaps   = 40
	resampleKaiserBeta = 10.06 // about -100 dB of stopband
	// resampleMaxPhases bounds the filter table. Every pair of standard rates
	// needs a few hundred phases at most (48k->44.1k: 147).
	resampleMaxPhases = 2048
)

// resampleChannels converts channels of equal length between two sample rates with a polyphase
// windowed-sinc low-pass: the exact rational ratio, no drift, no delay. The
// cutoff sits at the Nyquist frequency of the slower rate.
func resampleChannels(ctx context.Context, channels [][]float64, from, to int) ([][]float64, error) {
	if from <= 0 || to <= 0 {
		return nil, fmt.Errorf("sample rates must be positive, got %d and %d", from, to)
	}
	out := make([][]float64, len(channels))
	if from == to {
		for i, x := range channels {
			out[i] = append([]float64(nil), x...)
		}
		return out, nil
	}
	g := gcdInt(from, to)
	up, down := to/g, from/g
	if up > resampleMaxPhases {
		return nil, fmt.Errorf("cannot convert %d Hz to %d Hz: the ratio %d/%d needs too large a filter", from, to, up, down)
	}

	// Going down, the filter has to be as sharp relative to the new rate as it
	// would be going up, so it gets wider in input samples.
	slowdown := math.Max(1, float64(from)/float64(to))
	half := int(math.Ceil(resampleHalfTaps * slowdown))
	cutoff := 0.5 / slowdown // cycles per input sample
	taps := 2 * half

	// One row of coefficients per position an output sample can take between
	// two input samples. Row p serves the output instants i0 + p/up.
	table := make([]float64, up*taps)
	for p := range up {
		row := table[p*taps : (p+1)*taps]
		sum := 0.0
		for m := range row {
			tau := float64(p)/float64(up) + float64(half-1-m) // output instant minus input sample, in input samples
			row[m] = sincLowPass(tau, cutoff) * kaiserWindow(tau/float64(half), resampleKaiserBeta)
			sum += row[m]
		}
		for m := range row {
			row[m] /= sum // exact gain at DC, the same in every row
		}
	}

	n := len(channels[0])
	total := (n*up + down - 1) / down
	for i := range out {
		out[i] = make([]float64, total)
	}
	// Each worker copies its stretch of input with zeros beyond either end.
	const chunk = 8192
	span := chunk*down/up + taps + 2
	err := parallelChunks(ctx, total, chunk, func() [][]float64 {
		bufs := make([][]float64, len(channels))
		for i := range bufs {
			bufs[i] = make([]float64, span)
		}
		return bufs
	}, func(bufs [][]float64, _, lo, hi int) {
		base := lo*down/up - half + 1
		end := (hi-1)*down/up - half + 1 + taps
		for c, x := range channels {
			buf := bufs[c][:end-base]
			clear(buf)
			a, z := max(base, 0), min(end, n)
			if a < z {
				copy(buf[a-base:], x[a:z])
			}
		}
		pos := lo * down
		for c := range bufs {
			idx, phase := pos/up-half+1-base, pos%up
			buf, dst := bufs[c], out[c]
			advance := func() {
				phase += down
				for phase >= up {
					phase -= up
					idx++
				}
			}
			k := lo
			for ; k+1 < hi; k += 2 {
				h0, x0 := table[phase*taps:phase*taps+taps], buf[idx:idx+taps]
				advance()
				dst[k], dst[k+1] = dotPair(h0, x0, table[phase*taps:phase*taps+taps], buf[idx:idx+taps])
				advance()
			}
			if k < hi {
				dst[k] = dot(table[phase*taps:phase*taps+taps], buf[idx:idx+taps])
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// dot keeps four partial sums so that the additions do not wait on one another.
func dot(h, x []float64) float64 {
	x = x[:len(h)]
	var s0, s1, s2, s3 float64
	i := 0
	for ; i+4 <= len(h); i += 4 {
		hh, xx := (*[4]float64)(h[i:i+4]), (*[4]float64)(x[i:i+4])
		s0 += hh[0] * xx[0]
		s1 += hh[1] * xx[1]
		s2 += hh[2] * xx[2]
		s3 += hh[3] * xx[3]
	}
	for ; i < len(h); i++ {
		s0 += h[i] * x[i]
	}
	return (s0 + s1) + (s2 + s3)
}

// dotPair interleaves two independent dot products of equal length.
func dotPair(h, x, g, y []float64) (float64, float64) {
	x, g, y = x[:len(h)], g[:len(h)], y[:len(h)]
	var s0, s1, t0, t1 float64
	i := 0
	for ; i+4 <= len(h); i += 4 {
		hh, xx := (*[4]float64)(h[i:i+4]), (*[4]float64)(x[i:i+4])
		gg, yy := (*[4]float64)(g[i:i+4]), (*[4]float64)(y[i:i+4])
		s0 += hh[0] * xx[0]
		s1 += hh[1] * xx[1]
		t0 += gg[0] * yy[0]
		t1 += gg[1] * yy[1]
		s0 += hh[2] * xx[2]
		s1 += hh[3] * xx[3]
		t0 += gg[2] * yy[2]
		t1 += gg[3] * yy[3]
	}
	for ; i < len(h); i++ {
		s0 += h[i] * x[i]
		t0 += g[i] * y[i]
	}
	return s0 + s1, t0 + t1
}

// sincLowPass is the impulse response of an ideal low-pass with the given
// cutoff (cycles per sample), at a distance of tau samples.
func sincLowPass(tau, cutoff float64) float64 {
	if tau == 0 {
		return 2 * cutoff
	}
	return math.Sin(2*math.Pi*cutoff*tau) / (math.Pi * tau)
}

// kaiserWindow is the Kaiser window at r in [-1, 1], zero outside.
func kaiserWindow(r, beta float64) float64 {
	if r < -1 || r > 1 {
		return 0
	}
	return besselI0(beta*math.Sqrt(1-r*r)) / besselI0(beta)
}

// besselI0 is the modified Bessel function of the first kind, order zero.
func besselI0(x float64) float64 {
	sum, term := 1.0, 1.0
	for k := 1; k < 200; k++ {
		term *= (x / 2) / float64(k)
		sum += term * term
		if term*term < 1e-16*sum {
			break
		}
	}
	return sum
}

func gcdInt(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}
