package audioanalyze

import (
	"bytes"
	"fmt"
	"math"
	"reflect"
	"testing"
)

func analyzeSamples(t *testing.T, rate int, opts Options, channels ...[]float64) Result {
	t.Helper()
	got, err := analyzeStream(bytes.NewReader(wavBytes(t, rate, 24, channels...)), opts)
	if err != nil {
		t.Fatalf("%d Hz: %v", rate, err)
	}
	return got
}

func resampled(t *testing.T, x []float64, from, to int) []float64 {
	t.Helper()
	y, err := resampleRational(x, from, to)
	if err != nil {
		t.Fatal(err)
	}
	return y
}

// agreement is the share of positions two sequences have in common.
func agreement[T comparable](a, b []T) float64 {
	n := max(len(a), len(b))
	if n == 0 {
		return 1
	}
	same := 0
	for i := range min(len(a), len(b)) {
		if a[i] == b[i] {
			same++
		}
	}
	return float64(same) / float64(n)
}

func chordTimeline(r Result) []string {
	var out []string
	for at := 0.1; at < r.DurationSec-0.5; at += 0.25 {
		c := ""
		for _, s := range r.ChordProgression {
			if at >= s.StartSec && at < s.StartSec+s.DurationSec {
				c = s.Chord
				break
			}
		}
		out = append(out, c)
	}
	return out
}

func harmonyRoots(h *Harmony) []string {
	var out []string
	for _, c := range h.Chords {
		for range int(c.Beats) / harmonyBeatsPerSegment {
			out = append(out, c.Root)
		}
	}
	return out
}

func TestSameMaterialReadsTheSameAtEveryRate(t *testing.T) {
	t.Parallel()
	beat := defaultTestBeat()
	beat.bars = 6
	x := beat.render()
	// Keep the content inside what the lowest rate can carry.
	lp := lowPassBiquad(6000, beat.sampleRate)
	var s1, s2 biquadState
	for i, v := range x {
		x[i] = s2.step(&lp, s1.step(&lp, v))
	}
	opts := Options{Deep: true}
	want := analyzeSamples(t, 44100, opts, x)
	if want.Grid == nil || want.Harmony == nil || want.DrumGrid == nil || want.OnsetCount == 0 {
		t.Fatalf("incomplete reference analysis: %+v", want)
	}
	for _, rate := range []int{22050, 32000, 48000, 96000} {
		t.Run(fmt.Sprint(rate), func(t *testing.T) {
			t.Parallel()
			got := analyzeSamples(t, rate, opts, resampled(t, x, 44100, rate))
			if got.SampleRate != rate || math.Abs(got.DurationSec-want.DurationSec) > 0.001 {
				t.Errorf("reported %d Hz, %v s", got.SampleRate, got.DurationSec)
			}
			if d := got.OnsetCount - want.OnsetCount; d < -1 || d > 1 {
				t.Errorf("onset_count = %d, want %d", got.OnsetCount, want.OnsetCount)
			}
			if math.Abs(got.RhythmDensity-want.RhythmDensity) > 0.3 {
				t.Errorf("rhythm_density = %v, want %v", got.RhythmDensity, want.RhythmDensity)
			}
			if got.EstimatedBPM != want.EstimatedBPM {
				t.Errorf("estimated_bpm = %v, want %v", got.EstimatedBPM, want.EstimatedBPM)
			}
			if got.Key != want.Key || got.Scale != want.Scale {
				t.Errorf("key = %s %s, want %s %s", got.Key, got.Scale, want.Key, want.Scale)
			}
			if math.Abs(got.Tuning.Cents-want.Tuning.Cents) > 0.5 {
				t.Errorf("tuning = %v cents, want %v", got.Tuning.Cents, want.Tuning.Cents)
			}
			if math.Abs(got.BandBalance.Low-want.BandBalance.Low) > 0.02 {
				t.Errorf("band_balance = %+v, want %+v", *got.BandBalance, *want.BandBalance)
			}
			if rate >= 44100 && math.Abs(got.BrightnessHz/want.BrightnessHz-1) > 0.03 {
				t.Errorf("brightness_hz = %v, want %v", got.BrightnessHz, want.BrightnessHz)
			}
			if a := agreement(chordTimeline(got), chordTimeline(want)); a < 0.95 {
				t.Errorf("chord progressions agree %.0f%%", a*100)
			}
			if got.Grid == nil || got.Harmony == nil || got.DrumGrid == nil {
				t.Fatalf("no deep result: %s", got.DeepNote)
			}
			if math.Abs(got.Grid.BPM-want.Grid.BPM) > 0.05 || math.Abs(got.Grid.DownbeatSec-want.Grid.DownbeatSec) > 0.01 {
				t.Errorf("grid = %+v, want %+v", *got.Grid, *want.Grid)
			}
			if a := agreement(harmonyRoots(got.Harmony), harmonyRoots(want.Harmony)); a < 0.9 {
				t.Errorf("harmony roots agree %.0f%%: %s / %s", a*100, got.Harmony.Summary, want.Harmony.Summary)
			}
			for i, lane := range want.DrumGrid.Lanes {
				if a := agreement([]byte(got.DrumGrid.Lanes[i].Pattern), []byte(lane.Pattern)); a < 0.9 {
					t.Errorf("%s drums = %s, want %s", lane.Name, got.DrumGrid.Lanes[i].Pattern, lane.Pattern)
				}
			}
		})
	}
}

func TestOnsetsDoNotDependOnTheRate(t *testing.T) {
	t.Parallel()
	// A kick-like low thump: shorter envelope hops than a cycle of it count
	// every swing as an onset.
	render := func(rate int) []float64 {
		x := make([]float64, 4*rate)
		for i := range x {
			sec := float64(i) / float64(rate)
			in := math.Mod(sec, 0.5)
			x[i] = 0.7*math.Sin(2*math.Pi*50*in)*math.Exp(-in*8) + 0.02*math.Sin(2*math.Pi*330*sec)
		}
		return x
	}
	want := analyzeSamples(t, 44100, Options{}, render(44100))
	for _, rate := range []int{11025, 48000, 96000, 44101} {
		got := analyzeSamples(t, rate, Options{}, render(rate))
		if got.OnsetCount != want.OnsetCount || got.EstimatedBPM != want.EstimatedBPM || got.RhythmDensity != want.RhythmDensity {
			t.Errorf("%d Hz: %d onsets, %v BPM, density %v; want %d, %v, %v", rate,
				got.OnsetCount, got.EstimatedBPM, got.RhythmDensity, want.OnsetCount, want.EstimatedBPM, want.RhythmDensity)
		}
	}
}

func TestConverterKeepsPitchLevelAndTiming(t *testing.T) {
	t.Parallel()
	for _, rate := range []int{8000, 22050, 32000, 44101, 48000, 96000, 192000, 768000} {
		const freq = 1000.0
		x := testSine(freq, 0.5, 0, rate, rate/5)
		s := monoSignal(x).atAnalysisRate(rate)
		if want := analysisRate / 5; s.n < want || s.n > want+1 {
			t.Errorf("%d Hz: %d samples, want %d", rate, s.n, want)
		}
		whole := append([]float64(nil), s.reader().downmix(0, s.n)...)
		ref := testSine(freq, 0.5, 0, analysisRate, s.n)
		worst := 0.0
		for i := 1000; i < s.n-1000; i++ {
			worst = max(worst, math.Abs(whole[i]-ref[i]))
		}
		if worst > 0.005 {
			t.Errorf("%d Hz: off by %v", rate, worst)
		}
		if part := s.reader().downmix(3001, 5000); !reflect.DeepEqual(part, whole[3001:5000]) {
			t.Errorf("%d Hz: a stretch differs from the whole", rate)
		}
	}
	// What 44.1 kHz cannot carry is removed.
	x := testSine(30000, 0.5, 0, 96000, 24000)
	s := monoSignal(x).atAnalysisRate(96000)
	if m := absMax(s.reader().downmix(1000, s.n-1000)); m > 0.001 {
		t.Errorf("30 kHz leaks through at %v", m)
	}
}

func TestSweepMatchesSeparatePasses(t *testing.T) {
	t.Parallel()
	// Longer than one sweep segment.
	l, _ := songFixture{sampleRate: 48000, seconds: 14, bpm: 120, seed: 1}.render()
	conv := monoSignal(l).atAnalysisRate(48000)
	if conv.n <= sweepSegment {
		t.Fatal("fixture too short")
	}
	mem := monoSignal(append([]float64(nil), conv.reader().downmix(0, conv.n)...))
	run := func(s *signal) []any {
		spec, c1 := newSpectrum(s.n, analysisRate, spectrumNeeds{centroid: true, bands: true})
		env, c2 := newEnvelope(s.n)
		cs, finish := newDeepInput(s.n, analysisRate)
		if err := sweep(background, s, append(cs, c1, c2)...); err != nil {
			t.Fatal(err)
		}
		in, err := finish(background)
		if err != nil {
			t.Fatal(err)
		}
		return []any{spec, env, in}
	}
	if !reflect.DeepEqual(run(conv), run(mem)) {
		t.Error("a segmented sweep differs from one pass")
	}
}

func TestMixBandsDoNotDependOnTheRate(t *testing.T) {
	t.Parallel()
	l, r := defaultSong(3).render()
	lp := lowPassBiquad(5000, 44100)
	for _, x := range [][]float64{l, r} {
		var s biquadState
		for i, v := range x {
			x[i] = s.step(&lp, v)
		}
	}
	want := measureMix(l, r, 44100, 2)
	for _, rate := range []int{22050, 176400} {
		got := measureMix(resampled(t, l, 44100, rate), resampled(t, r, 44100, rate), rate, 2)
		for i, b := range want.Bands[:7] {
			if math.Abs(got.Bands[i].DB-b.DB) > 0.5 {
				t.Errorf("%d Hz: band %s = %v dB, want %v", rate, b.Label, got.Bands[i].DB, b.DB)
			}
		}
	}
	for rate, n := range map[int]int{22050: 4096, 44100: 8192, 48000: 8192, 96000: 16384, 192000: 32768} {
		if got := mixFrameFor(rate); got != n {
			t.Errorf("mixFrameFor(%d) = %d, want %d", rate, got, n)
		}
	}
}

func TestClipDetectionScalesWithTheRate(t *testing.T) {
	t.Parallel()
	clipped := func(x []float64, rate int) bool {
		q := make([]float64, len(x))
		for i, v := range x {
			q[i] = math.Max(-32768, math.Min(32767, math.Round(v*32768))) / 32768
		}
		_, found := hasIssue(FinalizeResult{Issues: checkSource([][]float64{q}, rate)}, "source_clipped")
		return found
	}
	for _, rate := range []int{48000, 96000, 192000} {
		if clipped(testSine(100, 1, 0.1, rate, rate/2), rate) {
			t.Errorf("%d Hz: a clean full-scale tone reads as clipped", rate)
		}
		if !clipped(testSine(1000, 1.5, 0.1, rate, rate/2), rate) {
			t.Errorf("%d Hz: clipping went unnoticed", rate)
		}
	}
}

func TestOddRatesAndLengths(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ rate, n int }{{100, 300}, {7001, 1}, {48000, 3}, {37800, 30000}, {1000003, 200000}} {
		x := testNoise(tc.n)
		for i := range x {
			x[i] *= 0.5
		}
		got := analyzeSamples(t, tc.rate, Options{Deep: true}, x, x)
		if got.SampleRate != tc.rate {
			t.Errorf("%d Hz reported as %d", tc.rate, got.SampleRate)
		}
	}
}
