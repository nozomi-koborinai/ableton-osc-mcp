package audioanalyze

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync/atomic"
	"testing"
)

func TestMeasureMixFileMatchesTheFullAnalysis(t *testing.T) {
	t.Parallel()
	l, r := defaultSong(4).render()
	for _, file := range [][]byte{wavBytes(t, 44100, 16, l, r), wavBytes(t, 44100, 24, l)} {
		path := tempWAV(t, file)
		for _, w := range [][2]float64{{0, 0}, {0.7, 3.1}} {
			full, err := AnalyzeFile(background, path, Options{StartSec: w[0], EndSec: w[1]})
			if err != nil {
				t.Fatal(err)
			}
			got, err := MeasureMixFile(background, path, w[0], w[1])
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, *full.MixProfile) {
				t.Errorf("window %v: %+v, want %+v", w, got, *full.MixProfile)
			}
		}
		if _, err := MeasureMixFile(background, path, 3, 2); err == nil {
			t.Error("a backwards window was accepted")
		}
	}
	if _, err := MeasureMixFile(background, "relative.wav", 0, 0); err == nil {
		t.Error("a relative path was accepted")
	}
}

// Not parallel: it changes GOMAXPROCS.
func TestResultsDoNotDependOnTheNumberOfCores(t *testing.T) {
	l, r := songFixture{sampleRate: 48000, seconds: 12, bpm: 124, cents: 20, seed: 8}.render()
	path := tempWAV(t, wavBytes(t, 48000, 24, l, r))
	run := func(procs int) []byte {
		defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(procs))
		res, err := AnalyzeFile(background, path, Options{Deep: true})
		if err != nil {
			t.Fatal(err)
		}
		opts := DefaultFinalizeOptions()
		opts.Overwrite = true
		fin, err := Finalize(background, path, opts)
		if err != nil {
			t.Fatal(err)
		}
		out, _ := json.Marshal([]any{res, fin})
		delivered, err := os.ReadFile(fin.OutputPath)
		if err != nil {
			t.Fatal(err)
		}
		return append(out, delivered...)
	}
	one := run(1)
	for _, procs := range []int{4, 4} {
		if !bytes.Equal(run(procs), one) {
			t.Errorf("results on %d cores differ from those on one", procs)
		}
	}
}

// countdownCtx is cancelled after its state has been asked for n times.
type countdownCtx struct {
	context.Context
	left atomic.Int64
}

func (c *countdownCtx) Err() error {
	if c.left.Add(-1) < 0 {
		return context.Canceled
	}
	return nil
}

func countdown(n int64) *countdownCtx {
	c := &countdownCtx{Context: context.Background()}
	c.left.Store(n)
	return c
}

func TestCancellationStopsTheWork(t *testing.T) {
	t.Parallel()
	l, r := songFixture{sampleRate: 48000, seconds: 6, bpm: 140, seed: 3}.render()
	path := tempWAV(t, wavBytes(t, 48000, 16, l, r))
	for name, run := range map[string]func(context.Context) error{
		"AnalyzeFile": func(ctx context.Context) error {
			_, err := AnalyzeFile(ctx, path, Options{Deep: true})
			return err
		},
		"MeasureMixFile": func(ctx context.Context) error {
			_, err := MeasureMixFile(ctx, path, 1, 5)
			return err
		},
		"Finalize": func(ctx context.Context) error {
			opts := DefaultFinalizeOptions()
			opts.OutputPath = filepath.Join(t.TempDir(), "out.wav")
			_, err := Finalize(ctx, path, opts)
			return err
		},
	} {
		const plenty = 1 << 40
		probe := countdown(plenty)
		if err := run(probe); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		checks := plenty - probe.left.Load()
		if checks < 10 {
			t.Errorf("%s looked at its context only %d times", name, checks)
		}
		for _, n := range []int64{0, checks / 3, checks * 2 / 3} {
			if err := run(countdown(n)); !errors.Is(err, context.Canceled) {
				t.Errorf("%s cancelled after %d of %d checks: err = %v", name, n, checks, err)
			}
		}
	}
	if files, _ := os.ReadDir(filepath.Dir(path)); len(files) != 1 {
		t.Errorf("a cancelled Finalize left %d files behind", len(files)-1)
	}
}

func TestEveryStageHonoursCancellation(t *testing.T) {
	t.Parallel()
	l, r := defaultSong(8).render()
	ctx, cancel := context.WithCancel(background)
	cancel()
	m, st := monoSignal(l), memorySignal(l, r)
	in, err := prepareDeep(background, m, 44100)
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := computeSpectrum(background, m, 44100, spectrumNeeds{})
	chans := [][]float64{l, r}
	for name, stage := range map[string]func() error{
		"spectrum": func() error { _, err := computeSpectrum(ctx, m, 44100, spectrumNeeds{}); return err },
		"mix":      func() error { _, err := accumulateMixSpectra(ctx, st, 44100); return err },
		"loudness": func() error { _, err := integratedLUFSCtx(ctx, st, 44100); return err },
		"peak":     func() error { _, err := truePeakCtx(ctx, st); return err },
		"scan":     func() error { _, err := scan(ctx, st, true, true); return err },
		"resample": func() error { _, err := resampleChannels(ctx, chans, 48000, 44100); return err },
		"onsets":   func() error { _, err := onsetEnvelopesCtx(ctx, m, 44100); return err },
		"low band": func() error { _, err := decimateLowBand(ctx, m, 44100); return err },
		"grid": func() error {
			_, _, err := beatGridCtx(ctx, in.onsets, len(l), 44100, beatGridOptions{BPM: 120}, nil)
			return err
		},
		"harmony": func() error {
			_, _, err := harmonyCtx(ctx, spec, in.low, len(l), 44100, BeatGrid{BPM: 120, Bars: 4}, 0, KeyResult{}, false)
			return err
		},
	} {
		if err := stage(); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: err = %v, want context.Canceled", name, err)
		}
	}
}
