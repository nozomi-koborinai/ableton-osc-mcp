package audioanalyze

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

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

func openFileSource(f *os.File) (*audioSource, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat audio file: %w", err)
	}
	if info.IsDir() {
		return nil, errors.New("path must be a file")
	}
	return openSource(f, info.Size())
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

// decodeAll decodes the whole source into one slice per channel (one or two).
func (s *audioSource) decodeAll(ctx context.Context) ([][]float64, error) {
	sig := s.signal(0, s.frames)
	out := make([][]float64, sig.measured())
	for c := range out {
		out[c] = make([]float64, s.frames)
	}
	err := parallelChunks(ctx, s.frames, 1<<15, sig.reader, func(r *signalReader, _, lo, hi int) {
		raw := r.load(lo, hi)
		if s.channels == 2 {
			decodeStereo(s.enc, raw, out[0][lo:hi], out[1][lo:hi])
			return
		}
		for c := range out {
			decodeChannel(s.enc, raw, c, s.frameBytes(), out[c][lo:hi])
		}
	})
	if err := sig.done(err); err != nil {
		return nil, err
	}
	return out, nil
}

// decodeStereo reads both channels of interleaved stereo frames.
func decodeStereo(enc encoding, b []byte, left, right []float64) {
	right = right[:len(left)]
	const s16, s24 = 1.0 / 32768, 1.0 / 8388608
	switch enc {
	case encS16LE:
		for i := range left {
			u := binary.LittleEndian.Uint32(b[4*i : 4*i+4])
			left[i] = float64(int16(u)) * s16
			right[i] = float64(int16(u>>16)) * s16
		}
	case encS24LE:
		for i := range left {
			p := b[6*i : 6*i+6]
			left[i] = float64(int32(uint32(p[0])<<8|uint32(p[1])<<16|uint32(p[2])<<24)>>8) * s24
			right[i] = float64(int32(uint32(p[3])<<8|uint32(p[4])<<16|uint32(p[5])<<24)>>8) * s24
		}
	case encS24BE:
		for i := range left {
			p := b[6*i : 6*i+6]
			left[i] = float64(int32(uint32(p[2])<<8|uint32(p[1])<<16|uint32(p[0])<<24)>>8) * s24
			right[i] = float64(int32(uint32(p[5])<<8|uint32(p[4])<<16|uint32(p[3])<<24)>>8) * s24
		}
	default:
		decodeChannel(enc, b, 0, 2*enc.width(), left)
		decodeChannel(enc, b, 1, 2*enc.width(), right)
	}
}

// decodeChannel reads channel c out of interleaved frames of `stride` bytes.
func decodeChannel(enc encoding, b []byte, c, stride int, out []float64) {
	if len(out) == 0 {
		return
	}
	b = b[c*enc.width():]
	switch enc {
	case encS8:
		for i := range out {
			out[i] = float64(int8(b[i*stride])) * (1.0 / 128)
		}
	case encS16LE:
		for i := range out {
			out[i] = float64(int16(binary.LittleEndian.Uint16(b[i*stride:]))) * (1.0 / 32768)
		}
	case encS16BE:
		for i := range out {
			out[i] = float64(int16(binary.BigEndian.Uint16(b[i*stride:]))) * (1.0 / 32768)
		}
	case encS24LE:
		for i := range out {
			p := b[i*stride : i*stride+3]
			out[i] = float64(int32(uint32(p[0])<<8|uint32(p[1])<<16|uint32(p[2])<<24)>>8) * (1.0 / 8388608)
		}
	case encS24BE:
		for i := range out {
			p := b[i*stride : i*stride+3]
			out[i] = float64(int32(uint32(p[2])<<8|uint32(p[1])<<16|uint32(p[0])<<24)>>8) * (1.0 / 8388608)
		}
	case encS32LE:
		for i := range out {
			out[i] = float64(int32(binary.LittleEndian.Uint32(b[i*stride:]))) * (1.0 / 2147483648)
		}
	case encS32BE:
		for i := range out {
			out[i] = float64(int32(binary.BigEndian.Uint32(b[i*stride:]))) * (1.0 / 2147483648)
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
