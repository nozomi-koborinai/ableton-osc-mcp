package audioanalyze

import (
	"math"
)

// analysisRate is the sample rate every musical measurement runs at. Frame
// lengths, hops and FFT bins are counted in samples, so audio at any other
// rate is converted to this one first. Levels and the mix profile are
// measured on the samples as they are.
const analysisRate = 44100

const (
	// The conversion serves measurement, not listening. The filter is flat to
	// about 85% of the lower Nyquist frequency and keeps what would fold back
	// into that band some 60 dB down.
	convertHalfTaps = 12
	convertBeta     = 5.65
	// Ratios with more phases than this use the nearest of convertMaxPhases.
	convertMaxPhases = 512
	// Beyond this ratio one filter grows too long, and the input is divided
	// down by a whole factor first.
	convertMaxRatio = 8
)

// converter turns the downmix of a signal into another rate, any stretch on
// demand and without delay.
type converter struct {
	up, down int
	phases   int
	half     int
	table    []float64
}

// newConverter builds the filter from rate `from` to rate `to`, with its
// cutoff at cutoff (same unit) and `taps` coefficients.
func newConverter(from, to int, cutoff, taps float64) *converter {
	g := gcdInt(from, to)
	c := &converter{up: to / g, down: from / g}
	c.phases = min(c.up, convertMaxPhases)
	c.half = max(2, int(math.Ceil(taps/4))*2)
	width := 2 * c.half
	fc := cutoff / float64(from)
	c.table = make([]float64, c.phases*width)
	norm := besselI0(convertBeta)
	for p := range c.phases {
		row := c.table[p*width : (p+1)*width]
		sum := 0.0
		for m := range row {
			tau := float64(p)/float64(c.phases) + float64(c.half-1-m)
			r := tau / float64(c.half)
			row[m] = sincLowPass(tau, fc) * besselI0(convertBeta*math.Sqrt(max(0, 1-r*r))) / norm
			sum += row[m]
		}
		for m := range row {
			row[m] /= sum
		}
	}
	return c
}

func (c *converter) over(s *signal) *signal {
	n := int((int64(s.n)*int64(c.up) + int64(c.down) - 1) / int64(c.down))
	return &signal{n: n, channels: 1, conv: c, in: s, fail: s.fail}
}

// atAnalysisRate views the downmix of s, sampled at rate, at analysisRate.
func (s *signal) atAnalysisRate(rate int) *signal {
	if rate == analysisRate {
		return s
	}
	scale := 1 // `from` and `to` below are in units of 1/scale Hz
	from := rate
	if rate > convertMaxRatio*analysisRate {
		d := rate / (2 * analysisRate)
		const pass = 0.45 * analysisRate
		stop := float64(rate)/float64(d) - pass
		taps := 52 / (2.285 * 2 * math.Pi * (stop - pass) / float64(rate))
		s = newConverter(d, 1, (pass+stop)/2*float64(d)/float64(rate), taps).over(s)
		scale = d
	}
	to := analysisRate * scale
	slowdown := math.Max(1, float64(from)/float64(to))
	return newConverter(from, to, float64(min(from, to))/2, 2*convertHalfTaps*slowdown).over(s)
}

// position is the input sample at or before output sample k and the phase
// between it and the next.
func (c *converter) position(k int) (idx, phase int) {
	pos := int64(k) * int64(c.down)
	up := int64(c.up)
	idx, rem := int(pos/up), int(pos%up)
	if c.phases == c.up {
		return idx, rem
	}
	phase = int((int64(rem)*int64(c.phases) + up/2) / up)
	if phase == c.phases {
		return idx + 1, 0
	}
	return idx, phase
}

type convertReader struct {
	in  *signalReader
	buf []float64
	out []float64
}

// read converts output samples [from, to).
func (r *convertReader) read(c *converter, from, to int) []float64 {
	r.out = grow(r.out, to-from)
	if from == to {
		return r.out
	}
	taps := 2 * c.half
	first, _ := c.position(from)
	last, _ := c.position(to - 1)
	base, end := first-c.half+1, last-c.half+1+taps
	a, z := max(base, 0), min(end, r.in.s.n)
	var x []float64
	if a == base && z == end {
		x = r.in.downmix(a, z)
	} else {
		r.buf = grow(r.buf, end-base)
		x = r.buf
		clear(x)
		if a < z {
			copy(x[a-base:], r.in.downmix(a, z))
		}
	}
	out := r.out
	idx, phase := c.position(from)
	idx = idx - c.half + 1 - base
	k := 0
	if c.phases == c.up {
		step, rem := c.down/c.up, c.down%c.up
		for ; k+1 < len(out); k += 2 {
			i0, p0 := idx, phase*taps
			idx += step
			if phase += rem; phase >= c.up {
				phase -= c.up
				idx++
			}
			p1 := phase * taps
			out[k], out[k+1] = dotPair(c.table[p0:p0+taps], x[i0:i0+taps], c.table[p1:p1+taps], x[idx:idx+taps])
			idx += step
			if phase += rem; phase >= c.up {
				phase -= c.up
				idx++
			}
		}
		if k < len(out) {
			h, in := c.table[phase*taps:(phase+1)*taps], x[idx:idx+taps]
			out[k], _ = dotPair(h, in, h, in) // summed the same way as its neighbours
		}
		return out
	}
	for ; k < len(out); k++ {
		i, p := c.position(from + k)
		i = i - c.half + 1 - base
		out[k] = dot(c.table[p*taps:(p+1)*taps], x[i:i+taps])
	}
	return out
}
