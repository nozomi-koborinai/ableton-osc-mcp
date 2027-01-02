package audioanalyze

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// sparseWAV writes the header of a silent 16-bit file and stretches the file
// to its length without filling it.
func sparseWAV(t *testing.T, rate, channels, seconds int) string {
	t.Helper()
	size := uint32(rate * channels * 2 * seconds)
	head := riffFile(riffChunk("fmt ", wavFmt(1, uint16(channels), 16, uint32(rate))), riffChunk("data", nil))
	binary.LittleEndian.PutUint32(head[4:], 36+size)
	binary.LittleEndian.PutUint32(head[40:], size)
	path := filepath.Join(t.TempDir(), "long.wav")
	if err := os.WriteFile(path, head, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, 44+int64(size)); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLengthLimitAppliesToTheWindow(t *testing.T) {
	t.Parallel()
	// 25 minutes of CD audio: about 250 MiB.
	path := sparseWAV(t, 44100, 2, 25*60)
	if d, err := ProbeDuration(path); err != nil || d != 25*60 {
		t.Errorf("ProbeDuration() = %v, %v; want the whole 1500 s", d, err)
	}
	if _, err := AnalyzeFile(background, path, Options{}); !errors.Is(err, ErrTooLong) || !strings.Contains(err.Error(), "at most 1200 s") {
		t.Errorf("whole file: err = %v, want ErrTooLong naming 1200 s", err)
	}
	if _, err := AnalyzeFile(background, path, Options{StartSec: 60}); !errors.Is(err, ErrTooLong) {
		t.Errorf("open-ended window: err = %v, want ErrTooLong", err)
	}
	if _, err := MeasureMixFile(background, path, 0, 0); !errors.Is(err, ErrTooLong) {
		t.Errorf("MeasureMixFile: err = %v, want ErrTooLong", err)
	}
	got, err := AnalyzeFile(background, path, Options{StartSec: 1400, EndSec: 1402})
	if err != nil || got.DurationSec != 2 || got.RangeStartSec != 1400 {
		t.Errorf("window late in the file: %v s from %v, err %v", got.DurationSec, got.RangeStartSec, err)
	}
}

func TestLengthLimitCoversWhatEightyMiBHeld(t *testing.T) {
	t.Parallel()
	for _, rate := range []int{44100, 48000, 88200, 96000, 192000, 384000} {
		for _, bytesPerFrame := range []int{2, 4, 6, 8} {
			old := (80 << 20) / (rate * bytesPerFrame)
			if got := maxAnalyzeSec(rate); got < old {
				t.Errorf("%d Hz, %d bytes per frame: limit %d s, was %d s", rate, bytesPerFrame, got, old)
			}
		}
	}
	src := &audioSource{sampleRate: 1000, frames: MaxAnalyzeSec * 1000}
	if _, _, _, err := analysisFrames(src, Options{}); err != nil {
		t.Errorf("exactly the limit: %v", err)
	}
	src.frames++
	if _, _, _, err := analysisFrames(src, Options{}); !errors.Is(err, ErrTooLong) {
		t.Errorf("one sample over the limit: err = %v", err)
	}
}

func clicks(rate, seconds int, every float64) []float64 {
	x := make([]float64, rate*seconds)
	for at := 0.0; int(at*float64(rate))+rate/50 < len(x); at += every {
		i := int(at * float64(rate))
		for j := range rate / 50 {
			x[i+j] = 0.8 * math.Sin(float64(j))
		}
	}
	return x
}

func TestAggregatesCoverTheWholeAudio(t *testing.T) {
	t.Parallel()
	const rate = 11025
	analyze := func(seconds int) Result {
		got, err := analyzeStream(bytes.NewReader(wavBytes(t, rate, 16, clicks(rate, seconds, 0.125))), Options{})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	short, long := analyze(20), analyze(80)
	if long.OnsetCount < 600 {
		t.Fatalf("onset_count = %d, want about 640", long.OnsetCount)
	}
	if math.Abs(long.RhythmDensity-short.RhythmDensity) > 0.1 {
		t.Errorf("rhythm_density = %v over 80 s, %v over 20 s of the same clicks", long.RhythmDensity, short.RhythmDensity)
	}
	if len(short.Truncated) != 0 || short.RMSBeatsPerPoint != 0 {
		t.Errorf("short audio: truncated %v, rms_beats_per_point %d", short.Truncated, short.RMSBeatsPerPoint)
	}
	if len(long.Onsets) != maxOnsets || len(long.Truncated) == 0 {
		t.Fatalf("%d onsets listed, truncated %v", len(long.Onsets), long.Truncated)
	}
	cut := long.Truncated[0]
	if cut.Field != "onsets" || cut.Shown != maxOnsets || cut.Total != long.OnsetCount || cut.UntilSec <= long.Onsets[maxOnsets-1].Sec {
		t.Errorf("truncated = %+v", cut)
	}
	covered := float64(len(long.RMSPerBeat)*long.RMSBeatsPerPoint) * 60 / long.EstimatedBPM
	if len(long.RMSPerBeat) > maxRMSPoints || long.RMSBeatsPerPoint < 2 || covered < 79 {
		t.Errorf("rms_per_beat: %d values of %d beats cover %.0f s of 80", len(long.RMSPerBeat), long.RMSBeatsPerPoint, covered)
	}
}

func TestBandBalanceHearsPastTheIntro(t *testing.T) {
	t.Parallel()
	const rate = 16000
	x := append(testSine(1000, 0.3, 0, rate, 30*rate), testSine(80, 0.6, 0, rate, 60*rate)...)
	got, ok := estimateBandBalance(x, rate)
	if !ok || got.Low < 0.8 {
		t.Errorf("band balance = %+v, want mostly low", got)
	}
}

func TestSectionsReachPastFifteenMinutes(t *testing.T) {
	t.Parallel()
	const rate = 44100
	perSec := 1 / frameDurationSec(rate)
	frames := make([][12]float64, int(1000*perSec))
	for i := range frames {
		frames[i][int(float64(i)/perSec/100)%2*5] = 1
	}
	got, ok := sectionsOf(frames, rate)
	if !ok {
		t.Fatal("no sections")
	}
	if last := got[len(got)-1]; last.StartSec+last.DurationSec < 990 {
		t.Errorf("sections end at %.0f s of 1000", last.StartSec+last.DurationSec)
	}
}

func TestCapList(t *testing.T) {
	t.Parallel()
	at := func(v float64) float64 { return v }
	if got, cuts := capList(nil, "x", []float64{1, 2}, 2, at); len(got) != 2 || cuts != nil {
		t.Errorf("got %v, %v", got, cuts)
	}
	got, cuts := capList(nil, "x", []float64{1, 2, 3}, 2, at)
	if len(got) != 2 || !reflect.DeepEqual(cuts, []Truncation{{"x", 2, 3, 3}}) {
		t.Errorf("got %v, %v", got, cuts)
	}
}

func TestDeepAnalysisSaysWhatItRead(t *testing.T) {
	t.Parallel()
	const rate = analysisRate
	x := clicks(rate, 125, 0.5)
	for i, v := range testNoise(len(x)) {
		x[i] += 0.01 * v
	}
	got, err := analyzeStream(bytes.NewReader(wavBytes(t, rate, 16, x)), Options{Deep: true, ProjectTempo: 120, DownbeatSet: true})
	if err != nil {
		t.Fatal(err)
	}
	if got.DeepAnalyzedSec != deepMaxSec || got.Grid == nil || got.Grid.Bars != 60 || !strings.Contains(got.DeepNote, "first 120 s of 125 s") {
		t.Errorf("deep_analyzed_sec = %v, grid = %+v, note = %q", got.DeepAnalyzedSec, got.Grid, got.DeepNote)
	}
}

func TestStreamedStagesMatchDecodedSamples(t *testing.T) {
	t.Parallel()
	l, r := defaultSong(5).render()
	for _, bits := range []int{16, 24} {
		for _, chans := range [][][]float64{{l}, {l, r}} {
			src, err := openBytesSource(wavBytes(t, 44100, bits, chans...))
			if err != nil {
				t.Fatal(err)
			}
			const from, to = 1000, 210000
			a, err := decodeRange(src, from, to)
			if err != nil {
				t.Fatal(err)
			}
			streamed, mem := src.signal(from, to), memorySignal(a.left)
			if len(chans) == 2 {
				mem = memorySignal(a.left, a.right)
				mem.mono = a.mono
			}
			run := func(s *signal) []any {
				sc := scanOf(s)
				mix, _ := measureMixCtx(background, s, 44100, nil)
				spec, _ := computeSpectrum(background, s, 44100, spectrumNeeds{centroid: true, bands: true})
				in, _ := prepareDeep(background, s, 44100)
				env, _, _ := rmsEnvelope(background, s, 44100, 120)
				return []any{sc.blocks, sc.envelope, sc.peak, sc.energy, sc.mid, sc.side, mix, spec, in, env}
			}
			if !reflect.DeepEqual(run(streamed), run(mem)) {
				t.Errorf("%d bit, %d channels: streamed and decoded results differ", bits, len(chans))
			}
		}
	}
}

type failingReader struct{ *bytes.Reader }

func (f failingReader) ReadAt(p []byte, off int64) (int, error) {
	if off > 100000 {
		return 0, errors.New("disk gone")
	}
	return f.Reader.ReadAt(p, off)
}

func TestReadErrorsSurface(t *testing.T) {
	t.Parallel()
	l, r := defaultSong(4).render()
	file := wavBytes(t, 44100, 16, l, r)
	src, err := openSource(failingReader{bytes.NewReader(file)}, int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analyzeSource(background, src, Options{Deep: true}); err == nil || !strings.Contains(err.Error(), "disk gone") {
		t.Errorf("analyzeSource: err = %v", err)
	}
	if _, err := measureMixCtx(background, src.signal(0, src.frames), 44100, nil); err == nil {
		t.Error("measureMixCtx hid a read error")
	}
	if _, err := src.decodeAll(background); err == nil {
		t.Error("decodeAll hid a read error")
	}
}

func TestNotesKeepFractionsOfASecond(t *testing.T) {
	t.Parallel()
	note := urlNote(Result{SourceTruncated: true, RangeStartSec: 10.25, RangeEndSec: 1210.25})
	if !strings.Contains(note, "10.25 s to 1210.25 s") || !strings.Contains(note, "start_sec=1210.25 ") {
		t.Errorf("note = %q", note)
	}
	for in, want := range map[float64]string{120.0001: "120.1", 120.3: "120.3", 130: "130"} {
		if got := secondsUp(in); got != want {
			t.Errorf("secondsUp(%v) = %s, want %s", in, got, want)
		}
	}
}
