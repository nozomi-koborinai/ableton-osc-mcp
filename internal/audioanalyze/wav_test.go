package audioanalyze

import (
	"bytes"
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"sync"
	"testing"
)

func riffChunk(id string, body []byte) []byte {
	out := binary.LittleEndian.AppendUint32([]byte(id), uint32(len(body)))
	out = append(out, body...)
	if len(body)%2 == 1 {
		out = append(out, 0)
	}
	return out
}

func riffFile(chunks ...[]byte) []byte {
	return riffChunk("RIFF", append([]byte("WAVE"), bytes.Join(chunks, nil)...))
}

func wavFmt(format, channels, bits uint16, rate uint32) []byte {
	le := binary.LittleEndian
	align := channels * bits / 8
	b := le.AppendUint16(nil, format)
	b = le.AppendUint16(b, channels)
	b = le.AppendUint32(b, rate)
	b = le.AppendUint32(b, rate*uint32(align))
	b = le.AppendUint16(b, align)
	return le.AppendUint16(b, bits)
}

// wavExtensibleFmt is the 40-byte fmt chunk ffmpeg writes for 24-bit audio.
func wavExtensibleFmt(subformat, channels, bits uint16, rate uint32) []byte {
	le := binary.LittleEndian
	b := le.AppendUint16(wavFmt(0xFFFE, channels, bits, rate), 22)
	b = le.AppendUint16(b, bits)
	b = le.AppendUint32(b, 3)
	b = le.AppendUint16(b, subformat)
	return append(b, 0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71)
}

func TestWAVExtensibleFormat(t *testing.T) {
	t.Parallel()
	pcm24 := []byte{0x00, 0x00, 0x40, 0x00, 0x00, 0xc0} // +0.5, -0.5
	f32 := binary.LittleEndian.AppendUint32(nil, math.Float32bits(0.5))
	f32 = binary.LittleEndian.AppendUint32(f32, math.Float32bits(-0.5))
	for name, file := range map[string][]byte{
		"pcm 24":   riffFile(riffChunk("fmt ", wavExtensibleFmt(1, 1, 24, 48000)), riffChunk("data", pcm24)),
		"float 32": riffFile(riffChunk("fmt ", wavExtensibleFmt(3, 1, 32, 48000)), riffChunk("data", f32)),
	} {
		got, _, err := loadAudio(bytes.NewReader(file))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.sampleRate != 48000 || !slices.Equal(got.mono, []float64{0.5, -0.5}) {
			t.Errorf("%s: got %d Hz %v", name, got.sampleRate, got.mono)
		}
	}

	foreign := wavExtensibleFmt(1, 1, 24, 48000)
	foreign[39] ^= 0xff
	for name, f := range map[string][]byte{
		"compressed subformat": wavExtensibleFmt(2, 1, 24, 48000),
		"foreign GUID":         foreign,
		"missing extension":    wavFmt(0xFFFE, 1, 24, 48000),
	} {
		_, err := openBytesSource(riffFile(riffChunk("fmt ", f), riffChunk("data", pcm24)))
		if err == nil || !strings.Contains(err.Error(), "unsupported wav format") {
			t.Errorf("%s: err = %v, want unsupported wav format", name, err)
		}
	}
}

func TestWAVDataChunkSize(t *testing.T) {
	t.Parallel()
	data := make([]byte, 400)
	trailer := riffChunk("LIST", bytes.Repeat([]byte{0x55}, 100))
	for _, tc := range []struct {
		name     string
		declared uint32
		after    []byte
		frames   int
	}{
		{"exact", 400, nil, 100},
		{"metadata after the data", 400, trailer, 100},
		{"zero placeholder", 0, nil, 100},
		{"pipe placeholder", math.MaxUint32, nil, 100},
		{"cut-off recording", 4000, nil, 100},
	} {
		chunk := riffChunk("data", data)
		binary.LittleEndian.PutUint32(chunk[4:], tc.declared)
		file := riffFile(riffChunk("fmt ", wavFmt(1, 2, 16, 44100)), chunk, tc.after)
		src, err := openBytesSource(file)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if src.frames != tc.frames {
			t.Errorf("%s: %d frames, want %d", tc.name, src.frames, tc.frames)
		}
	}
}

func TestWAVSkipsLargeChunksBeforeTheData(t *testing.T) {
	t.Parallel()
	file := riffFile(riffChunk("JUNK", make([]byte, 3<<20+1)), riffChunk("fmt ", wavFmt(1, 1, 16, 44100)), riffChunk("data", make([]byte, 20)))
	r := &countingReader{r: bytes.NewReader(file)}
	src, err := openSource(r, int64(len(file)))
	if err != nil || src.frames != 10 {
		t.Fatalf("openSource() = %+v, %v", src, err)
	}
	if r.read > 1024 {
		t.Errorf("reading the headers took %d bytes", r.read)
	}
}

type countingReader struct {
	r        *bytes.Reader
	mu       sync.Mutex
	read     int
	low, end int64
}

func (c *countingReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := c.r.ReadAt(p, off)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.read == 0 || off < c.low {
		c.low = off
	}
	c.end = max(c.end, off+int64(n))
	c.read += n
	return n, err
}

func TestDecodeReadsOnlyTheRangeAskedFor(t *testing.T) {
	t.Parallel()
	l, r := defaultSong(4).render()
	for _, bits := range []int{16, 24} {
		file := wavBytes(t, 44100, bits, l, r)
		whole, _, err := loadAudio(bytes.NewReader(file))
		if err != nil {
			t.Fatal(err)
		}
		c := &countingReader{r: bytes.NewReader(file)}
		src, err := openSource(c, int64(len(file)))
		if err != nil {
			t.Fatal(err)
		}
		if c.read > 1024 {
			t.Errorf("reading the headers took %d bytes", c.read)
		}
		c.read, c.end = 0, 0
		const from, to = 50000, 130000
		part, err := src.decode(background, from, to, true)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(part.left, whole.left[from:to]) || !slices.Equal(part.right, whole.right[from:to]) || !slices.Equal(part.mono, whole.mono[from:to]) {
			t.Errorf("%d bit: the range differs from the same stretch of the whole file", bits)
		}
		fb := int64(2 * bits / 8)
		if c.low != 44+from*fb || c.end != 44+to*fb {
			t.Errorf("%d bit: read bytes [%d, %d), want [%d, %d)", bits, c.low, c.end, 44+from*fb, 44+to*fb)
		}
	}
}

func TestDecodeDownmixesEveryChannel(t *testing.T) {
	t.Parallel()
	var data []byte
	for _, v := range []int16{16384, 8192, 0, 8192} {
		data = binary.LittleEndian.AppendUint16(data, uint16(v))
	}
	got := decodeTest(data, 4)
	if got.left[0] != 0.5 || got.right[0] != 0.25 || got.mono[0] != 0.25 {
		t.Errorf("got L %v R %v mono %v", got.left, got.right, got.mono)
	}
}
