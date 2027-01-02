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
func truePeakCtx(ctx context.Context, channels [][]float64) (float64, error) {
	l, err := peaksCtx(ctx, channels, false)
	return l.truePeak, err
}

type peakLevels struct {
	truePeak   float64 // dBTP
	samplePeak float64 // linear
	energy     float64 // sum of squares, when asked for
}

// peaksCtx measures the true peak and the sample peak in one scan, and the
// energy too when withEnergy is set.
func peaksCtx(ctx context.Context, channels [][]float64, withEnergy bool) (peakLevels, error) {
	var lv peakLevels
	type block struct {
		ch, from int
		bound    float64
	}
	count := 0
	for _, ch := range channels {
		count += chunkCount(len(ch), truePeakBlock)
	}
	blocks := make([]block, count)
	peak := 0.0
	offset := 0
	for c, ch := range channels {
		dst := blocks[offset : offset+chunkCount(len(ch), truePeakBlock)]
		offset += len(dst)
		const group = 256
		peaks := make([][2]float64, chunkCount(len(dst), group))
		err := parallelChunks(ctx, len(dst), group, noScratch, func(_ struct{}, g, lo, hi int) {
			top, energy := 0.0, 0.0
			for i := lo; i < hi; i++ {
				from := i * truePeakBlock
				seg := ch[from:min(len(ch), from+truePeakBlock)]
				m := absMax(seg)
				if withEnergy {
					energy += sumSquares(seg)
				}
				prev := absMax(ch[max(0, from-truePeakTapsPerPhase):from])
				top = max(top, m)
				dst[i] = block{c, from, max(m, prev) * truePeakGain}
			}
			peaks[g] = [2]float64{top, energy}
		})
		if err != nil {
			return lv, err
		}
		for _, p := range peaks {
			peak = max(peak, p[0])
			lv.energy += p[1]
		}
	}
	lv.samplePeak = peak

	// Bucket the candidates by loudness, loudest bucket first.
	const buckets = 64
	live := blocks[:0]
	for _, b := range blocks {
		if b.bound > peak {
			live = append(live, b)
		}
	}
	bucket := func(b block) int {
		return int(min(buckets-1, (b.bound/peak-1)/(truePeakGain-1)*buckets))
	}
	var start [buckets + 1]int
	for _, b := range live {
		start[buckets-bucket(b)]++
	}
	for i := range buckets {
		start[i+1] += start[i]
	}
	order := make([]block, len(live))
	for _, b := range live {
		k := buckets - 1 - bucket(b)
		order[start[k]] = b
		start[k]++
	}

	var shared atomic.Uint64
	shared.Store(math.Float64bits(peak))
	var next atomic.Int64
	work := func() {
		for {
			i := int(next.Add(1) - 1)
			if i >= len(order) || ctx.Err() != nil {
				return
			}
			b := order[i]
			cur := math.Float64frombits(shared.Load())
			if b.bound <= cur {
				continue
			}
			ch := channels[b.ch]
			from := b.from
			v := oversampledPeak(ch, from, min(len(ch), from+truePeakBlock), cur)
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
	if err := ctx.Err(); err != nil {
		return lv, err
	}
	lv.truePeak = amplitudeDB(math.Float64frombits(shared.Load()))
	return lv, nil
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
