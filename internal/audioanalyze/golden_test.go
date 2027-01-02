package audioanalyze

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/*.golden.json")

// goldenCases cover the paths of the analysis: stereo and mono, detuned
// material, several sample rates, a window, and audio longer than the part
// that tempo and key are read from.
func goldenCases() []struct {
	name string
	wav  func(t *testing.T) []byte
	opts Options
} {
	stereo := func(f songFixture) func(*testing.T) []byte {
		return func(t *testing.T) []byte {
			l, r := f.render()
			return wavBytes(t, f.sampleRate, 16, l, r)
		}
	}
	return []struct {
		name string
		wav  func(t *testing.T) []byte
		opts Options
	}{
		{"deep", stereo(defaultSong(20)), Options{Deep: true}},
		{"detuned", stereo(songFixture{sampleRate: 48000, seconds: 16, bpm: 100, cents: 30, transpose: 5, seed: 2}),
			Options{Deep: true, ProjectTempo: 100, DownbeatSet: true}},
		{"window", stereo(songFixture{sampleRate: 44100, seconds: 24, bpm: 128, cents: -20, transpose: -3, seed: 3}),
			Options{Deep: true, ProjectTempo: 128, StartSec: 3.3, EndSec: 21.7}},
		{"mono", func(t *testing.T) []byte {
			l, _ := songFixture{sampleRate: 22050, seconds: 20, bpm: 90, transpose: 2, seed: 4}.render()
			return wavBytes(t, 22050, 24, l)
		}, Options{Deep: true, ProjectTempo: 90}},
		// 2.6 million samples are 66 s at 40 kHz: past the cap on tempo and key.
		{"long", func(t *testing.T) []byte {
			l, _ := songFixture{sampleRate: 40000, seconds: 70, bpm: 140, seed: 5}.render()
			return wavBytes(t, 40000, 16, l)
		}, Options{}},
		{"short", stereo(defaultSong(0.5)), Options{}},
	}
}

func TestGoldenAnalysis(t *testing.T) {
	t.Parallel()
	for _, tc := range goldenCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := analyzeStream(bytes.NewReader(tc.wav(t)), tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			checkGolden(t, tc.name, got)
		})
	}
}

func TestGoldenFinalize(t *testing.T) {
	t.Parallel()
	l, r := songFixture{sampleRate: 48000, seconds: 6, bpm: 120, seed: 6}.render()
	// A burst at a quarter of the sample rate peaks between the samples.
	for i, v := range testSine(12000, 0.9, math.Pi/4, 48000, 4800) {
		l[100000+i], r[100000+i] = v, v/2
	}
	l, r = append(l, make([]float64, 48000)...), append(r, make([]float64, 48000)...)
	path := tempWAV(t, wavBytes(t, 48000, 24, l, r))
	got, err := Finalize(background, path, DefaultFinalizeOptions())
	if err != nil {
		t.Fatal(err)
	}
	got.OutputPath = ""
	delivered := readDelivered(t, strings.TrimSuffix(path, ".wav")+"_44k1_24b.wav")
	var probe []float64
	for i := 0; i < len(delivered.left); i += 9973 {
		probe = append(probe, delivered.left[i], delivered.right[i])
	}
	checkGolden(t, "finalize", map[string]any{"result": got, "samples": probe})
}

func checkGolden(t *testing.T, name string, got any) {
	t.Helper()
	data, err := json.MarshalIndent(got, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", name+".golden.json")
	if *updateGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var g, w any
	if err := json.Unmarshal(data, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatal(err)
	}
	for _, d := range goldenDiff(name, g, w, nil) {
		t.Error(d)
	}
}

// goldenTolerance is how far a number may move. Reported values are rounded,
// so a last-bit difference in the arithmetic can flip one rounding step.
func goldenTolerance(path string, want float64) float64 {
	switch {
	case strings.Contains(path, ".samples["):
		return 1e-6
	case strings.HasSuffix(path, "brightness_hz"):
		return 0.11
	case strings.HasPrefix(path, "finalize."):
		return 1e-6 + 1e-9*math.Abs(want)
	case strings.HasSuffix(path, "onset_count"), strings.HasSuffix(path, "bars"), strings.HasSuffix(path, "bars_analyzed"):
		return 0
	}
	return 0.0101
}

func goldenDiff(path string, got, want any, out []string) []string {
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return append(out, fmt.Sprintf("%s = %v, want an object", path, got))
		}
		keys := make([]string, 0, len(w))
		for k := range w {
			keys = append(keys, k)
		}
		for k := range g {
			if _, ok := w[k]; !ok {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			out = goldenDiff(path+"."+k, g[k], w[k], out)
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(g) != len(w) {
			return append(out, fmt.Sprintf("%s has %d entries, want %d", path, len(g), len(w)))
		}
		for i := range w {
			out = goldenDiff(fmt.Sprintf("%s[%d]", path, i), g[i], w[i], out)
		}
	case float64:
		g, ok := got.(float64)
		if !ok || math.Abs(g-w) > goldenTolerance(path, w) {
			return append(out, fmt.Sprintf("%s = %v, want %v", path, got, w))
		}
	default:
		if got != want {
			return append(out, fmt.Sprintf("%s = %v, want %v", path, got, want))
		}
	}
	return out
}
