package audioanalyze

import (
	"context"
	"math"
)

// silenceFloorDB stands in for -Inf, which JSON cannot carry.
const silenceFloorDB = -120.0

type biquad struct{ b0, b1, b2, a1, a2 float64 }

// kWeightingFilters returns the two ITU-R BS.1770-4 stages (high shelf, then
// high-pass) for sampleRate. At 48 kHz they equal the coefficients printed in
// the standard.
func kWeightingFilters(sampleRate int) (biquad, biquad) {
	const (
		shelfHz = 1681.974450955533
		shelfDB = 3.999843853973347
		shelfQ  = 0.7071752369554196
		hpHz    = 38.13547087602444
		hpQ     = 0.5003270373238773
	)
	fs := float64(sampleRate)

	k := math.Tan(math.Pi * shelfHz / fs)
	vh := math.Pow(10, shelfDB/20)
	vb := math.Pow(vh, 0.4996667741545416)
	a0 := 1 + k/shelfQ + k*k
	shelf := biquad{
		b0: (vh + vb*k/shelfQ + k*k) / a0,
		b1: 2 * (k*k - vh) / a0,
		b2: (vh - vb*k/shelfQ + k*k) / a0,
		a1: 2 * (k*k - 1) / a0,
		a2: (1 - k/shelfQ + k*k) / a0,
	}

	k = math.Tan(math.Pi * hpHz / fs)
	a0 = 1 + k/hpQ + k*k
	highPass := biquad{b0: 1, b1: -2, b2: 1, a1: 2 * (k*k - 1) / a0, a2: (1 - k/hpQ + k*k) / a0}
	return shelf, highPass
}

// integratedLUFSCtx measures programme loudness per ITU-R BS.1770-4: K-weighting,
// 400 ms blocks with 75% overlap, a -70 LUFS absolute gate and a -10 LU
// relative gate. channels holds left and right (or one mono channel).
func integratedLUFSCtx(ctx context.Context, sig *signal, sampleRate int) (float64, error) {
	if sig.channels == 0 || sampleRate <= 0 {
		return silenceFloorDB, nil
	}
	block := int(0.4 * float64(sampleRate))
	step := int(0.1 * float64(sampleRate))
	n := sig.n
	if block == 0 || step == 0 || n < block {
		return silenceFloorDB, nil
	}

	shelf, highPass := kWeightingFilters(sampleRate)
	blocks := (n-block)/step + 1

	// Energy is gathered in pieces cut wherever a block starts or ends, so
	// that every sample is filtered and summed once.
	edges := make([]int, 0, 2*blocks)
	first, last := make([]int, blocks), make([]int, blocks)
	for i, j := 0, 0; j < blocks; {
		start, end := i*step, j*step+block
		at := end
		if i < blocks && start <= end {
			at = start
			first[i] = len(edges)
			i++
		}
		if at == end {
			last[j] = len(edges)
			j++
		}
		edges = append(edges, at)
	}
	energy := make([][]float64, sig.measured())
	tasks := make([]func(), len(energy))
	for c := range energy {
		energy[c] = make([]float64, len(edges))
		tasks[c] = func() { kWeightedEnergy(ctx, sig.reader(), c, shelf, highPass, edges, energy[c]) }
	}
	concurrently(tasks...)
	if err := sig.done(ctx.Err()); err != nil {
		return 0, err
	}

	// Per block: mean square summed over channels (channel weights are 1).
	powers := make([]float64, blocks)
	for i := range powers {
		var sum float64
		for _, e := range energy {
			var sq float64
			for _, v := range e[first[i]:last[i]] {
				sq += v
			}
			sum += sq / float64(block)
		}
		powers[i] = sum
	}

	loudness := func(p float64) float64 { return -0.691 + 10*math.Log10(p) }
	meanOf := func(keep func(float64) bool) (float64, bool) {
		var sum float64
		var count int
		for _, p := range powers {
			if p > 0 && keep(p) {
				sum += p
				count++
			}
		}
		if count == 0 {
			return 0, false
		}
		return sum / float64(count), true
	}

	aboveAbsolute := func(p float64) bool { return loudness(p) > -70 }
	mean, ok := meanOf(aboveAbsolute)
	if !ok {
		return silenceFloorDB, nil
	}
	relativeGate := loudness(mean) - 10
	mean, ok = meanOf(func(p float64) bool { return aboveAbsolute(p) && loudness(p) > relativeGate })
	if !ok {
		return silenceFloorDB, nil
	}
	return math.Max(loudness(mean), silenceFloorDB), nil
}

// kWeightedEnergy runs both K-weighting stages over channel c in one pass and stores
// in out[i] the summed squares from edges[i] up to the next edge.
func kWeightedEnergy(ctx context.Context, r *signalReader, c int, f, g biquad, edges []int, out []float64) {
	var x1, x2, y1, y2, z1, z2 float64
	var x []float64
	base := 0
	for i := 0; i+1 < len(edges); i++ {
		if i%256 == 0 && ctx.Err() != nil {
			return
		}
		sq := 0.0
		for at := edges[i]; at < edges[i+1]; {
			if at >= base+len(x) {
				base = at
				x = r.channel(c, at, min(r.s.n, at+readPiece))
			}
			end := min(edges[i+1], base+len(x))
			for _, v := range x[at-base : end-base] {
				// The newest feedback term is added last to shorten the dependency chain.
				y := (f.b0*v + (f.b1*x1 + f.b2*x2 - f.a2*y2)) - f.a1*y1
				z := (g.b0*y + (g.b1*y1 + g.b2*y2 - g.a2*z2)) - g.a1*z1
				x2, x1 = x1, v
				y2, y1 = y1, y
				z2, z1 = z1, z
				sq += z * z
			}
			at = end
		}
		out[i] = sq
	}
}
