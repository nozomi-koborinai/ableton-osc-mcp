package audioanalyze

import (
	"context"
	"math"
	"sync"
	"sync/atomic"
)

const (
	truePeakOversample   = 4
	truePeakTapsPerPhase = 12
)

var truePeakFilter = buildTruePeakFilter()

// buildTruePeakFilter returns a Hann-windowed sinc interpolator split into one
// short FIR per output phase. Each phase is normalised to unity gain at DC so a
// steady level is not misread.
func buildTruePeakFilter() [truePeakOversample][truePeakTapsPerPhase]float64 {
	n := truePeakOversample * truePeakTapsPerPhase
	center := float64(n-1) / 2
	var h [truePeakOversample][truePeakTapsPerPhase]float64
	for i := 0; i < n; i++ {
		x := (float64(i) - center) / truePeakOversample
		sinc := 1.0
		if x != 0 {
			sinc = math.Sin(math.Pi*x) / (math.Pi * x)
		}
		window := 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n-1))
		h[i%truePeakOversample][i/truePeakOversample] = sinc * window
	}
	for p := range h {
		var sum float64
		for _, v := range h[p] {
			sum += v
		}
		for k := range h[p] {
			h[p][k] /= sum
		}
	}
	return h
}

// truePeakGain bounds |output| of any phase by this factor times the largest
// |input| under the filter.
var truePeakGain = func() float64 {
	g := 0.0
	for _, h := range truePeakFilter {
		sum := 0.0
		for _, c := range h {
			sum += math.Abs(c)
		}
		g = math.Max(g, sum)
	}
	return g * (1 + 1e-9)
}()

const truePeakBlock = 256

// truePeakCtx estimates the inter-sample peak by 4x oversampling (the method
// of ITU-R BS.1770-4 Annex 2). It never reads below the plain sample peak.
// It gives exactly the value of filtering every sample. Blocks are
// visited loudest first, and a block whose loudest sample cannot reach the
// peak found so far, even through the filter's largest possible gain, is
// skipped. A maximum does not depend on the order, so neither does the result.
func truePeakCtx(ctx context.Context, sig *signal) (float64, error) {
	l, err := peaksCtx(ctx, sig)
	return l.truePeak, err
}

type peakLevels struct {
	truePeak   float64 // dBTP
	samplePeak float64 // linear
}

// peaksCtx measures the true peak and the sample peak.
func peaksCtx(ctx context.Context, sig *signal) (peakLevels, error) {
	sc, err := scan(ctx, sig, false, false)
	if err != nil {
		return peakLevels{}, err
	}
	tp, err := sc.truePeak(ctx)
	return peakLevels{truePeak: tp, samplePeak: sc.channelPeak}, err
}

func (sc *scanResult) truePeak(ctx context.Context) (float64, error) {
	sig, peak := sc.sig, sc.channelPeak
	// The filter reaches back into the block before.
	bound := func(c, i int) float64 {
		m := sc.blocks[c][i]
		if i > 0 {
			m = max(m, sc.blocks[c][i-1])
		}
		return m * truePeakGain
	}

	// Bucket the candidates by loudness, loudest bucket first.
	const buckets = 64
	bucket := func(b float64) int {
		return buckets - 1 - int(min(buckets-1, (b/peak-1)/(truePeakGain-1)*buckets))
	}
	var start [buckets + 1]int
	for c := range sc.blocks {
		for i := range sc.blocks[c] {
			if b := bound(c, i); b > peak {
				start[bucket(b)+1]++
			}
		}
	}
	for i := range buckets {
		start[i+1] += start[i]
	}
	order := make([]int, start[buckets]) // block*2 + channel
	for c := range sc.blocks {
		for i := range sc.blocks[c] {
			if b := bound(c, i); b > peak {
				k := bucket(b)
				order[start[k]] = i*2 + c
				start[k]++
			}
		}
	}

	var shared atomic.Uint64
	shared.Store(math.Float64bits(peak))
	var next atomic.Int64
	work := func() {
		r := sig.reader()
		for {
			i := int(next.Add(1) - 1)
			if i >= len(order) || ctx.Err() != nil {
				return
			}
			c, blk := order[i]%2, order[i]/2
			cur := math.Float64frombits(shared.Load())
			if bound(c, blk) <= cur {
				continue
			}
			from := blk * truePeakBlock
			lead := max(0, from-truePeakTapsPerPhase)
			x := r.channel(c, lead, min(sig.n, from+truePeakBlock))
			v := oversampledPeak(x, from-lead, len(x), cur)
			for v > cur {
				if shared.CompareAndSwap(math.Float64bits(cur), math.Float64bits(v)) {
					break
				}
				cur = math.Float64frombits(shared.Load())
			}
		}
	}
	var wg sync.WaitGroup
	for w := 1; w < min(workers(), len(order)/16+1); w++ {
		wg.Go(work)
	}
	work()
	wg.Wait()
	if err := sig.done(ctx.Err()); err != nil {
		return 0, err
	}
	return amplitudeDB(math.Float64frombits(shared.Load())), nil
}

// absMax compares magnitudes as integers: for non-negative floats the bit
// patterns sort in the same order, and integer maxima are branch-free.
func absMax(x []float64) float64 {
	const mask = 1<<63 - 1
	var m0, m1, m2, m3 uint64
	for len(x) >= 4 {
		v := (*[4]float64)(x)
		m0 = max(m0, math.Float64bits(v[0])&mask)
		m1 = max(m1, math.Float64bits(v[1])&mask)
		m2 = max(m2, math.Float64bits(v[2])&mask)
		m3 = max(m3, math.Float64bits(v[3])&mask)
		x = x[4:]
	}
	for _, v := range x {
		m0 = max(m0, math.Float64bits(v)&mask)
	}
	return math.Float64frombits(max(m0, m1, m2, m3))
}

// oversampledPeak returns the largest |output| of the interpolator over
// ch[from:to], or peak when nothing exceeds it.
func oversampledPeak(ch []float64, from, to int, peak float64) float64 {
	const taps = truePeakTapsPerPhase
	h := &truePeakFilter
	i := from
	for ; i < to && i < taps-1; i++ {
		for p := range h {
			var acc float64
			for k := 0; k <= i; k++ {
				acc += h[p][k] * ch[i-k]
			}
			if a := math.Abs(acc); a > peak {
				peak = a
			}
		}
	}
	// Skip runs inside the block the same way blocks are skipped.
	const run = 32
	for i < to {
		end := min(to, i+run)
		if absMax(ch[i-taps+1:end])*truePeakGain <= peak {
			i = end
			continue
		}
		for ; i < end; i++ {
			x := (*[taps]float64)(ch[i-taps+1 : i+1])
			var a0, a1, a2, a3 float64
			for k := 0; k < taps; k++ {
				v := x[taps-1-k]
				a0 += h[0][k] * v
				a1 += h[1][k] * v
				a2 += h[2][k] * v
				a3 += h[3][k] * v
			}
			if a := math.Abs(a0); a > peak {
				peak = a
			}
			if a := math.Abs(a1); a > peak {
				peak = a
			}
			if a := math.Abs(a2); a > peak {
				peak = a
			}
			if a := math.Abs(a3); a > peak {
				peak = a
			}
		}
	}
	return peak
}
