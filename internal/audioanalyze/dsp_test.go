package audioanalyze

import (
	"math"
	"math/cmplx"
	"testing"
)

func naiveDFT(x []float64) []complex128 {
	n := len(x)
	out := make([]complex128, n)
	for k := range out {
		for i, v := range x {
			out[k] += complex(v, 0) * cmplx.Exp(complex(0, -2*math.Pi*float64(k*i%n)/float64(n)))
		}
	}
	return out
}

func TestRealFFTMatchesDFT(t *testing.T) {
	t.Parallel()
	for _, n := range []int{8, 16, 64, 128, 256, 512} {
		x := testNoise(n)
		f := newRealFFT(n)
		windowed := make([]float64, n)
		for i, w := range hannWindow(n) {
			windowed[i] = x[i] * w
		}
		want := naiveDFT(windowed)
		h := n / 2
		for _, r := range [][2]int{{0, h}, {1, h - 1}, {1, h / 3}, {h / 3, h}, {h / 3, h - 1}, {h/2 + 1, h}, {h / 2, h / 2}} {
			clear(f.mag)
			got := f.magnitudes(x, r[0], r[1])
			for k := r[0]; k <= r[1]; k++ {
				if d := math.Abs(got[k] - cmplx.Abs(want[k])); d > 1e-10 {
					t.Fatalf("n=%d range %v: |X[%d]| = %v, want %v", n, r, k, got[k], cmplx.Abs(want[k]))
				}
			}
		}
	}
}

func TestFFTPlanMatchesDFT(t *testing.T) {
	t.Parallel()
	for _, n := range []int{2, 4, 8, 32, 64} {
		x := testNoise(n)
		p := newFFTPlan(n)
		re, im := fftBuffers(n)
		copy(re, x)
		p.transform(re, im)
		for k, want := range naiveDFT(x) {
			if got := complex(re[p.rev[k]], im[p.rev[k]]); cmplx.Abs(got-want) > 1e-10 {
				t.Fatalf("n=%d: X[%d] = %v, want %v", n, k, got, want)
			}
		}
	}
}

// exhaustiveTruePeak filters every sample, the way truePeakCtx did before it
// learned to skip.
func exhaustiveTruePeak(channels [][]float64) float64 {
	peak := 0.0
	for _, ch := range channels {
		for i := range ch {
			peak = math.Max(peak, math.Abs(ch[i]))
			for p := range truePeakFilter {
				var acc float64
				for k := 0; k < truePeakTapsPerPhase && i-k >= 0; k++ {
					acc += truePeakFilter[p][k] * ch[i-k]
				}
				peak = math.Max(peak, math.Abs(acc))
			}
		}
	}
	return amplitudeDB(peak)
}

func TestTruePeakPruningIsExact(t *testing.T) {
	t.Parallel()
	l, r := defaultSong(2).render()
	squashed := make([]float64, len(l))
	for i, v := range l {
		squashed[i] = math.Max(-0.5, math.Min(0.5, 8*v))
	}
	// An inter-sample peak right at the start and one straddling a block edge.
	edges := make([]float64, 100000)
	burst := testSine(11025, 0.8, math.Pi/4, 44100, 64)
	copy(edges, burst)
	copy(edges[truePeakBlock*100-30:], testSine(11025, 0.81, math.Pi/4, 44100, 64))
	for name, chans := range map[string][][]float64{
		"song": {l, r}, "squashed": {squashed}, "edges": {edges},
		"noise": {testNoise(200000)}, "tiny": {{0.5, -0.5, 0.9}}, "silence": {make([]float64, 1000)},
	} {
		if got, want := truePeakDBTP(chans), exhaustiveTruePeak(chans); got != want {
			t.Errorf("%s: true peak = %v, want %v", name, got, want)
		}
	}
}

// exhaustiveLUFS filters the whole signal and sums every block on its own.
func exhaustiveLUFS(x []float64, rate int) float64 {
	f, g := kWeightingFilters(rate)
	y := make([]float64, len(x))
	var x1, x2, y1, y2, z1, z2 float64
	for i, v := range x {
		a := f.b0*v + f.b1*x1 + f.b2*x2 - f.a1*y1 - f.a2*y2
		b := g.b0*a + g.b1*y1 + g.b2*y2 - g.a1*z1 - g.a2*z2
		x2, x1, y2, y1, z2, z1 = x1, v, y1, a, z1, b
		y[i] = b
	}
	block, step := int(0.4*float64(rate)), int(0.1*float64(rate))
	var powers []float64
	for s := 0; s+block <= len(y); s += step {
		powers = append(powers, sumSquares(y[s:s+block])/float64(block))
	}
	lufs := func(p float64) float64 { return -0.691 + 10*math.Log10(p) }
	mean := func(gate float64) float64 {
		sum, n := 0.0, 0
		for _, p := range powers {
			if lufs(p) > gate {
				sum += p
				n++
			}
		}
		return lufs(sum / float64(n))
	}
	return mean(math.Max(-70, mean(-70)-10))
}

func TestLUFSAtOddSampleRates(t *testing.T) {
	t.Parallel()
	// At 11025 and 22254 Hz a block is not a whole number of steps.
	for _, rate := range []int{11025, 22254, 44100} {
		x, _ := songFixture{sampleRate: rate, seconds: 5, bpm: 120, seed: 1}.render()
		if got, want := integratedLUFS([][]float64{x}, rate), exhaustiveLUFS(x, rate); math.Abs(got-want) > 1e-9 {
			t.Errorf("%d Hz: %v LUFS, want %v", rate, got, want)
		}
	}
}

func TestLowBandKeepsTheBassVotes(t *testing.T) {
	t.Parallel()
	for _, rate := range []int{22050, 44100, 48000} {
		x, _ := songFixture{sampleRate: rate, seconds: 4, bpm: 110, cents: 17, transpose: 3, seed: 9}.render()
		for i, v := range testNoise(len(x)) {
			x[i] += 0.05 * v
		}
		low, err := decimateLowBand(background, monoSignal(x), rate)
		if err != nil || low.factor == 1 {
			t.Fatalf("%d Hz: factor %d, err %v", rate, low.factor, err)
		}
		// One segment per frame, so that every single vote is compared.
		segment := func(sec float64) int { return int(sec * 100) }
		full, _ := bassVotes(background, lowBand{x: x, factor: 1}, len(x), rate, 0, 700, segment)
		got, _ := bassVotes(background, low, len(x), rate, 0, 700, segment)
		votes := 0
		for s := range full {
			for pc, want := range full[s] {
				if want > 0 {
					votes++
				}
				if math.Abs(got[s][pc]-want) > 1e-4*want {
					t.Fatalf("%d Hz segment %d class %d: vote %v, want %v", rate, s, pc, got[s][pc], want)
				}
			}
		}
		if votes < 10 {
			t.Fatalf("%d Hz: only %d votes", rate, votes)
		}
	}
}

func TestSpectrumAtUnusualSampleRates(t *testing.T) {
	t.Parallel()
	for _, rate := range []int{1000, 3000, 4000, 8000, 96000} {
		x := testSine(math.Min(440, float64(rate)/4), 0.5, 0, rate, max(rate*5, 40000))
		s, err := computeSpectrum(background, monoSignal(x), rate, spectrumNeeds{centroid: true, bands: true})
		if err != nil {
			t.Fatal(err)
		}
		s.tuning(s.frames)
		s.chroma(s.frames, 10, harmonyUpperMinFreq, harmonyUpperMaxFreq)
		s.bandBalance()
		in, err := prepareDeep(background, monoSignal(x), rate)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := analyzeDeep(background, &Result{}, s, s.chroma(s.frames, 0, keyMinFreq, keyMaxFreq), in, rate, Options{ProjectTempo: 120}, 0, 0, KeyResult{}, false); err != nil {
			t.Fatal(err)
		}
		measureMix(x, x, rate, 2)
	}
}
