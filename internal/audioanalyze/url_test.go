package audioanalyze

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestValidateAudioURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"https", "https://youtu.be/abc123", false},
		{"http", "http://example.com/track.mp3", false},
		{"empty", "   ", true},
		{"scheme", "ftp://example.com/a.wav", true},
		{"relative", "example.com/a.wav", true},
		{"nohost", "https://", true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := validateAudioURL(tc.in)
			if tc.wantErr && err == nil {
				t.Fatalf("validateAudioURL(%q) expected error", tc.in)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("validateAudioURL(%q) unexpected error: %v", tc.in, err)
			}
		})
	}
}

func TestAnalyzeURLRejectsBadURL(t *testing.T) {
	t.Parallel()

	if _, err := AnalyzeURL(context.Background(), "not-a-url", Options{}); err == nil {
		t.Fatal("expected error for invalid URL")
	}
}

func TestFfmpegArgsStreamMono(t *testing.T) {
	t.Parallel()

	args := ffmpegArgs()
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-ac 2") || !strings.Contains(joined, "-ar 44100") {
		t.Errorf("ffmpeg args missing stereo/44.1k output: %v", args)
	}
	if !strings.Contains(joined, "pipe:1") {
		t.Errorf("ffmpeg args must stream to stdout, not a file: %v", args)
	}
}

func TestYtDlpArgsStreamToStdout(t *testing.T) {
	t.Parallel()

	args := ytDlpArgs("https://example.com/a")
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "-o -") {
		t.Errorf("yt-dlp must write to stdout (-o -), not disk: %v", args)
	}
	if args[len(args)-1] != "https://example.com/a" {
		t.Errorf("url must be the final arg: %v", args)
	}
}

func TestAnalyzeWAVStreamReader(t *testing.T) {
	t.Parallel()

	buf := clickWAVBytes(t, 44100, 120, 4)
	got, err := analyzeStream(bytes.NewReader(buf), Options{ProjectTempo: 120})
	if err != nil {
		t.Fatalf("analyzeStream() error = %v", err)
	}
	if got.SampleRate != 44100 || got.Channels != 1 {
		t.Errorf("format = %#v", got)
	}
	if math.Abs(got.EstimatedBPM-120) > 3 {
		t.Errorf("estimated_bpm = %v, want ~120", got.EstimatedBPM)
	}
	if got.Path != "" || got.Note != "" {
		t.Errorf("core analysis should not set Path/Note: %#v", got)
	}
}

// clickWAVBytes builds an in-memory mono 16-bit click track for reader tests.
func clickWAVBytes(t *testing.T, sampleRate, bpm, seconds int) []byte {
	t.Helper()
	samples := sampleRate * seconds
	pcm := make([]int16, samples)
	interval := int(float64(sampleRate) * 60 / float64(bpm))
	for i := 0; i < samples; i += interval {
		end := i + sampleRate/200
		if end > samples {
			end = samples
		}
		for j := i; j < end; j++ {
			pcm[j] = 20000
		}
	}

	var b bytes.Buffer
	dataBytes := len(pcm) * 2
	write := func(v interface{}) {
		if err := binary.Write(&b, binary.LittleEndian, v); err != nil {
			t.Fatal(err)
		}
	}
	b.WriteString("RIFF")
	write(uint32(36 + dataBytes))
	b.WriteString("WAVE")
	b.WriteString("fmt ")
	write(uint32(16))
	write(uint16(1))
	write(uint16(1))
	write(uint32(sampleRate))
	write(uint32(sampleRate * 2))
	write(uint16(2))
	write(uint16(16))
	b.WriteString("data")
	write(uint32(dataBytes))
	for _, s := range pcm {
		write(s)
	}
	return b.Bytes()
}

func TestReadStreamKeepsOnlyTheWindow(t *testing.T) {
	t.Parallel()
	pcm := clickWAVBytes(t, urlSampleRate, 120, 20)[44:] // 10 s read as stereo
	const limit = 6
	for _, tc := range []struct {
		name       string
		opts       Options
		start, end float64
		dur        float64
		cut        bool
	}{
		{"whole, too long", Options{}, 0, 6, 6, true},
		{"window", Options{StartSec: 2, EndSec: 5}, 2, 5, 3, false},
		{"window to the end", Options{StartSec: 7}, 7, 10, 3, false},
		{"window past the end", Options{StartSec: 7, EndSec: 50}, 7, 10, 3, false},
		{"open window, too long", Options{StartSec: 1}, 1, 7, 6, true},
		{"long window", Options{StartSec: 1, EndSec: 9}, 1, 7, 6, true},
		{"exactly the limit", Options{StartSec: 4}, 4, 10, 6, false},
	} {
		s, err := readStream(bytes.NewReader(pcm), tc.opts, limit)
		if err != nil {
			t.Fatal(err)
		}
		got, err := s.analyze(context.Background(), tc.opts)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.RangeStartSec != tc.start || got.RangeEndSec != tc.end || got.DurationSec != tc.dur || got.SourceTruncated != tc.cut {
			t.Errorf("%s: [%v, %v] %v s cut=%v", tc.name, got.RangeStartSec, got.RangeEndSec, got.DurationSec, got.SourceTruncated)
		}
		if tc.name != "open window, too long" {
			continue
		}
		// The same samples as reading the whole stream.
		whole := &audioSource{r: bytes.NewReader(pcm), format: "wav", enc: encS16LE, channels: 2, sampleRate: urlSampleRate, frames: len(pcm) / 4}
		want, err := analyzeSource(context.Background(), whole, Options{StartSec: tc.start, EndSec: tc.end})
		if err != nil {
			t.Fatal(err)
		}
		if got.RMSLevel != want.RMSLevel || got.OnsetCount != want.OnsetCount {
			t.Errorf("%s: streamed audio differs from the same window of the whole", tc.name)
		}
	}

	opts := Options{StartSec: 30}
	s, err := readStream(bytes.NewReader(pcm), opts, limit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.analyze(context.Background(), opts); err == nil || !strings.Contains(err.Error(), "past the end") {
		t.Errorf("start past the end: err = %v", err)
	}
	if s, err := readStream(bytes.NewReader(nil), Options{}, limit); err != nil || s.total != 0 {
		t.Errorf("empty stream: %+v, %v", s, err)
	}
}

// TestAnalyzeURLEndToEnd runs the real pipeline with stand-ins for yt-dlp and
// ffmpeg. Not parallel: it changes PATH.
func TestAnalyzeURLEndToEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	dir := t.TempDir()
	pcm := filepath.Join(dir, "pcm")
	if err := os.WriteFile(pcm, clickWAVBytes(t, urlSampleRate, 120, 8)[44:], 0o600); err != nil {
		t.Fatal(err)
	}
	for name, script := range map[string]string{"yt-dlp": "#!/bin/sh\nexit 0\n", "ffmpeg": "#!/bin/sh\nexec /bin/cat '" + pcm + "'\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
	got, err := AnalyzeURL(context.Background(), "https://example.com/a", Options{StartSec: 1, EndSec: 3})
	if err != nil {
		t.Fatal(err)
	}
	if got.Path != "https://example.com/a" || got.Channels != 2 || got.DurationSec != 2 || got.RangeStartSec != 1 || got.SourceTruncated {
		t.Errorf("got %+v", got)
	}
	if _, err := AnalyzeURL(context.Background(), "https://example.com/a", Options{StartSec: 3, EndSec: 1}); err == nil {
		t.Error("a backwards window was accepted")
	}
}

// Not parallel: it changes PATH.
func TestAnalyzeURLReportsABrokenStream(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	dir := t.TempDir()
	pcm := filepath.Join(dir, "pcm")
	if err := os.WriteFile(pcm, clickWAVBytes(t, urlSampleRate, 120, 8)[44:], 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	emit := "/bin/cat '" + pcm + "'\n"
	for _, tc := range []struct {
		name, dl, ff string
		opts         Options
		want         string
	}{
		{"whole", "exit 0", emit, Options{}, ""},
		{"download broke", "echo connection reset >&2; exit 1", emit, Options{}, "broke off after 4 s: yt-dlp: connection reset"},
		{"broke before the window", "exit 1", emit, Options{StartSec: 10}, "yt-dlp: exit status 1"},
		{"decode broke", "exec /bin/sleep 30", emit + "echo bad data >&2; exit 1", Options{}, "ffmpeg: bad data"},
		{"unread tail", "exec /bin/cat '" + pcm + "' '" + pcm + "'", emit, Options{}, ""},
		{"window was complete", "exit 1", "exec " + emit, Options{EndSec: 2}, ""},
	} {
		for name, script := range map[string]string{"yt-dlp": tc.dl, "ffmpeg": tc.ff} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		_, err := AnalyzeURL(context.Background(), "https://example.com/a", tc.opts)
		if tc.want == "" && err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
}
