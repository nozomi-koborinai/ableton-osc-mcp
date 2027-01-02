package audioanalyze

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

// wavAudio holds decoded audio: a mono downmix plus the first two channels
// (left/right) when the source is multi-channel. For mono sources left/right
// alias the mono signal.
type wavAudio struct {
	mono       []float64
	left       []float64
	right      []float64
	sampleRate int
	channels   int
}

// audioSource is what the headers of a WAV or AIFF file say: where the
// samples are and how they are encoded. Nothing is decoded until asked for.
type audioSource struct {
	r          io.ReaderAt
	format     string // "wav" or "aiff"
	enc        encoding
	channels   int
	sampleRate int
	offset     int64 // first sample byte
	frames     int
}

type encoding int

const (
	encS8 encoding = iota
	encS16LE
	encS16BE
	encS24LE
	encS24BE
	encS32LE
	encS32BE
	encF32LE
	encF32BE
)

func (e encoding) width() int {
	return [...]int{encS8: 1, encS16LE: 2, encS16BE: 2, encS24LE: 3, encS24BE: 3, encS32LE: 4, encS32BE: 4, encF32LE: 4, encF32BE: 4}[e]
}

func (s *audioSource) frameBytes() int { return s.enc.width() * s.channels }

// setData records where the samples lie and checks that there are any.
func (s *audioSource) setData(offset, size int64) error {
	if s.channels < 1 {
		return errors.New("invalid channel count")
	}
	s.offset = offset
	s.frames = int(size / int64(s.frameBytes()))
	if s.frames == 0 {
		return errors.New("audio data too short")
	}
	return nil
}

// readAt fills buf from off, returning how much was there.
func readAt(r io.ReaderAt, buf []byte, off int64) (int, error) {
	n, err := r.ReadAt(buf, off)
	if err == io.EOF {
		err = nil
	}
	return n, err
}

// openSource sniffs the container from its magic bytes and reads its headers.
// File extensions are not trusted. Only the first size bytes are visible.
func openSource(r io.ReaderAt, size int64) (*audioSource, error) {
	var head [12]byte
	n, err := readAt(r, head[:], 0)
	if err == nil && (n < 12 || size < 12) {
		err = io.ErrUnexpectedEOF
		if n == 0 {
			err = io.EOF
		}
	}
	if err != nil {
		return nil, fmt.Errorf("read audio header: %w", err)
	}
	c := chunkReader{r: r, size: size, pos: 12}
	switch {
	case string(head[0:4]) == "RIFF" && string(head[8:12]) == "WAVE":
		c.order = binary.LittleEndian
		return parseWAV(c)
	case string(head[0:4]) == "FORM" && (string(head[8:12]) == "AIFF" || string(head[8:12]) == "AIFC"):
		c.order = binary.BigEndian
		return parseAIFF(c, string(head[8:12]))
	default:
		return nil, fmt.Errorf("%w: not a WAV or AIFF file", ErrUnsupportedFormat)
	}
}

func openFileSource(f *os.File, limit int64) (*audioSource, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat audio file: %w", err)
	}
	return openSource(f, min(info.Size(), limit))
}

func openBytesSource(b []byte) (*audioSource, error) {
	return openSource(bytes.NewReader(b), int64(len(b)))
}

type chunkReader struct {
	r     io.ReaderAt
	size  int64
	pos   int64
	order binary.ByteOrder
}

// next returns the id and declared size of the next chunk and moves past its
// header. ok is false at the end of the file.
func (c *chunkReader) next() (id string, size int64, ok bool, err error) {
	var h [8]byte
	if c.pos+8 > c.size {
		return "", 0, false, nil
	}
	n, err := readAt(c.r, h[:], c.pos)
	if err != nil || n < 8 {
		return "", 0, false, err
	}
	c.pos += 8
	return string(h[:4]), int64(c.order.Uint32(h[4:])), true, nil
}

func (c *chunkReader) remaining() int64 { return max(0, c.size-c.pos) }

// body reads up to limit bytes of a chunk body that must be wholly present.
func (c *chunkReader) body(id string, size, limit int64) ([]byte, error) {
	if size > c.remaining() {
		return nil, fmt.Errorf("read %s chunk: %w", id, io.ErrUnexpectedEOF)
	}
	buf := make([]byte, min(size, limit))
	if _, err := readAt(c.r, buf, c.pos); err != nil {
		return nil, fmt.Errorf("read %s chunk: %w", id, err)
	}
	return buf, nil
}

func (c *chunkReader) skip(size int64) { c.pos += size + size%2 } // chunks are word-aligned

// decode returns frames [from, to). Without withMono, mono stays empty.
func (s *audioSource) decode(ctx context.Context, from, to int, withMono bool) (wavAudio, error) {
	n := to - from
	audio := wavAudio{sampleRate: s.sampleRate, channels: s.channels, left: make([]float64, n)}
	audio.right = audio.left
	audio.mono = audio.left
	if s.channels >= 2 {
		audio.right = make([]float64, n)
		if withMono {
			audio.mono = make([]float64, n)
		}
	}
	if !withMono {
		audio.mono = nil
	}
	fb := s.frameBytes()
	const chunk = 1 << 15
	errs := make([]error, chunkCount(n, chunk))
	err := parallelChunks(ctx, n, chunk, func() []byte { return make([]byte, min(n, chunk)*fb) },
		func(buf []byte, c, lo, hi int) {
			raw := buf[:(hi-lo)*fb]
			if _, err := s.r.ReadAt(raw, s.offset+int64(from+lo)*int64(fb)); err != nil {
				errs[c] = fmt.Errorf("read audio data: %w", err)
				return
			}
			s.decodeInto(raw, audio.left[lo:hi], audio.right[lo:hi], audio.mono, lo)
		})
	if err == nil {
		err = errors.Join(errs...)
	}
	if err != nil {
		return wavAudio{}, err
	}
	return audio, nil
}

func (s *audioSource) decodeInto(raw []byte, left, right, mono []float64, at int) {
	fb, w := s.frameBytes(), s.enc.width()
	decodeChannel(s.enc, raw, fb, left)
	if s.channels == 1 {
		return
	}
	decodeChannel(s.enc, raw[w:], fb, right)
	if mono == nil {
		return
	}
	mono = mono[at : at+len(left)]
	if s.channels == 2 {
		for i, l := range left {
			mono[i] = (l + right[i]) / 2
		}
		return
	}
	copy(mono, left)
	for i, r := range right {
		mono[i] += r
	}
	extra := make([]float64, len(left))
	for c := 2; c < s.channels; c++ {
		decodeChannel(s.enc, raw[c*w:], fb, extra)
		for i, v := range extra {
			mono[i] += v
		}
	}
	for i := range mono {
		mono[i] /= float64(s.channels)
	}
}

// decodeChannel reads one channel out of interleaved frames of `stride` bytes.
func decodeChannel(enc encoding, b []byte, stride int, out []float64) {
	switch enc {
	case encS8:
		for i := range out {
			out[i] = float64(int8(b[i*stride])) / 128
		}
	case encS16LE:
		for i := range out {
			out[i] = float64(int16(binary.LittleEndian.Uint16(b[i*stride:]))) / 32768
		}
	case encS16BE:
		for i := range out {
			out[i] = float64(int16(binary.BigEndian.Uint16(b[i*stride:]))) / 32768
		}
	case encS24LE:
		for i := range out {
			p := b[i*stride : i*stride+3]
			out[i] = float64(int32(uint32(p[0])<<8|uint32(p[1])<<16|uint32(p[2])<<24)>>8) / 8388608
		}
	case encS24BE:
		for i := range out {
			p := b[i*stride : i*stride+3]
			out[i] = float64(int32(uint32(p[2])<<8|uint32(p[1])<<16|uint32(p[0])<<24)>>8) / 8388608
		}
	case encS32LE:
		for i := range out {
			out[i] = float64(int32(binary.LittleEndian.Uint32(b[i*stride:]))) / 2147483648
		}
	case encS32BE:
		for i := range out {
			out[i] = float64(int32(binary.BigEndian.Uint32(b[i*stride:]))) / 2147483648
		}
	case encF32LE:
		for i := range out {
			out[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(b[i*stride:])))
		}
	case encF32BE:
		for i := range out {
			out[i] = float64(math.Float32frombits(binary.BigEndian.Uint32(b[i*stride:])))
		}
	}
}
