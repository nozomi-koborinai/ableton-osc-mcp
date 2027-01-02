package audioanalyze

import (
	"fmt"
	"math"
	"testing"
)

func BenchmarkAnalyze(b *testing.B) {
	benchSong(b)
	path := tempWAV(b, benchWAV)
	for _, bc := range []struct {
		name string
		opts Options
	}{
		{"plain", Options{}},
		{"deep", Options{Deep: true}},
		{"deep-known-tempo", Options{Deep: true, ProjectTempo: 120}},
		{"window", Options{StartSec: 10, EndSec: 14}},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := AnalyzeFile(background, path, bc.opts); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkAnalyze48k(b *testing.B) {
	benchSong(b)
	path := tempWAV(b, benchDelivery)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := AnalyzeFile(background, path, Options{}); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFinalize(b *testing.B) {
	benchSong(b)
	path := tempWAV(b, benchDelivery)
	opts := DefaultFinalizeOptions()
	opts.Overwrite = true
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Finalize(background, path, opts); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkProbeDuration(b *testing.B) {
	benchSong(b)
	path := tempWAV(b, benchWAV)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := ProbeDuration(path); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkStages(b *testing.B) {
	benchSong(b)
	stereo := [][]float64{benchL, benchR}
	grid := BeatGrid{BPM: 120, DownbeatConfidence: 1, Bars: 15}
	for _, bc := range []struct {
		name string
		run  func()
	}{
		{"decode", func() {
			src, _ := openBytesSource(benchWAV)
			_, _ = src.decodeAll(background)
		}},
		{"tempo", func() { estimateBPM(benchMono, 44100) }},
		{"tuning", func() { estimateTuning(benchMono, 44100) }},
		{"key", func() { estimateKey(benchMono, 44100, 0) }},
		{"mix", func() { measureMix(benchL, benchR, 44100, 2) }},
		{"lufs", func() { integratedLUFS(stereo, 44100) }},
		{"truepeak", func() { truePeakDBTP(stereo) }},
		{"onsets", func() { onsetEnvelopes(benchMono, 44100) }},
		{"grid", func() { buildBeatGrid(benchMono, 44100, beatGridOptions{BPM: 120}) }},
		{"harmony", func() { estimateHarmony(benchMono, 44100, grid, 0, KeyResult{}, false) }},
		{"resample", func() { _, _ = resampleRational(benchMono, 48000, 44100) }},
	} {
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				bc.run()
			}
		})
	}
}

func BenchmarkFFT(b *testing.B) {
	for _, n := range []int{1024, 4096, 8192} {
		in := testNoise(n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			f := newRealFFT(n)
			b.ReportAllocs()
			for b.Loop() {
				f.magnitudes(in, 0, n/2)
			}
			// The usual count for a real transform: half of 5 n log2 n.
			b.ReportMetric(2.5*float64(n)*math.Log2(float64(n))/float64(b.Elapsed().Nanoseconds())*float64(b.N), "GFLOP/s")
		})
	}
}

func BenchmarkMeasureMixFile(b *testing.B) {
	benchSong(b)
	path := tempWAV(b, benchWAV)
	b.ReportAllocs()
	for b.Loop() {
		if _, err := MeasureMixFile(background, path, 10, 14); err != nil {
			b.Fatal(err)
		}
	}
}
