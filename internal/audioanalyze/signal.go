package audioanalyze

import (
	"encoding/binary"
	"fmt"
	"sync"
)

// signal is a stretch of audio that is read a piece at a time. Backed by a
// file, it is decoded as it is read, so the memory an analysis takes does not
// grow with the samples it covers. Backed by decoded slices, reads are free.
type signal struct {
	n        int
	channels int // channels of the source; at most two are told apart

	src   *audioSource
	start int

	left, right, mono []float64 // decoded samples, when src is nil
	offset            int       // where mono begins when it holds only part of the signal

	conv *converter // when set, the samples are in converted to another rate
	in   *signal

	fail *signalError
}

type signalError struct {
	mu  sync.Mutex
	err error
}

// signal views frames [from, to) of a source.
func (s *audioSource) signal(from, to int) *signal {
	return &signal{n: to - from, channels: s.channels, src: s, start: from, fail: &signalError{}}
}

// memorySignal views decoded channels (one or two).
func memorySignal(channels ...[]float64) *signal {
	s := &signal{channels: len(channels), fail: &signalError{}}
	if len(channels) == 0 {
		return s
	}
	s.n, s.left, s.right, s.mono = len(channels[0]), channels[0], channels[0], channels[0]
	if len(channels) > 1 {
		s.right = channels[1]
	}
	return s
}

func (s *signal) measured() int { return min(s.channels, 2) }

// err is the first read that failed. Stages check it when they are done.
func (s *signal) err() error {
	s.fail.mu.Lock()
	defer s.fail.mu.Unlock()
	return s.fail.err
}

func (s *signal) failed(err error) {
	s.fail.mu.Lock()
	defer s.fail.mu.Unlock()
	if s.fail.err == nil {
		s.fail.err = err
	}
}

// done combines the error of a stage with that of its reads.
func (s *signal) done(err error) error {
	if err != nil {
		return err
	}
	return s.err()
}

// signalReader holds the scratch space of one goroutine reading a signal.
// What it returns is valid until its next read.
type signalReader struct {
	s                 *signal
	raw               []byte
	left, right, mono []float64
	extra             []float64
	conv              *convertReader
}

func (s *signal) reader() *signalReader {
	if s.conv != nil {
		return &signalReader{s: s, conv: &convertReader{in: s.in.reader()}}
	}
	return &signalReader{s: s}
}

func grow[T any](buf []T, n int) []T {
	if cap(buf) < n {
		return make([]T, n)
	}
	return buf[:n]
}

func (r *signalReader) load(from, to int) []byte {
	src := r.s.src
	fb := src.frameBytes()
	r.raw = grow(r.raw, (to-from)*fb)
	if len(r.raw) == 0 {
		return r.raw
	}
	if _, err := src.r.ReadAt(r.raw, src.offset+int64(r.s.start+from)*int64(fb)); err != nil {
		r.s.failed(fmt.Errorf("read audio data: %w", err))
		clear(r.raw)
	}
	return r.raw
}

// channel reads one channel, 0 or 1.
func (r *signalReader) channel(c, from, to int) []float64 {
	if r.conv != nil {
		return r.conv.read(r.s.conv, from, to)
	}
	if r.s.src == nil {
		if c == 0 {
			return r.s.left[from:to]
		}
		return r.s.right[from:to]
	}
	raw := r.load(from, to)
	r.left = grow(r.left, to-from)
	src := r.s.src
	decodeChannel(src.enc, raw, c, src.frameBytes(), r.left)
	return r.left
}

// stereo reads left and right; a mono source gives the same samples twice.
func (r *signalReader) stereo(from, to int) (left, right []float64) {
	if r.conv != nil {
		x := r.conv.read(r.s.conv, from, to)
		return x, x
	}
	if r.s.src == nil {
		return r.s.left[from:to], r.s.right[from:to]
	}
	r.decodeStereo(r.load(from, to), to-from)
	return r.left, r.right
}

func (r *signalReader) decodeStereo(raw []byte, n int) {
	src := r.s.src
	fb := src.frameBytes()
	r.left = grow(r.left, n)
	if src.channels == 2 {
		r.right = grow(r.right, n)
		decodeStereo(src.enc, raw, r.left, r.right)
		return
	}
	decodeChannel(src.enc, raw, 0, fb, r.left)
	if src.channels == 1 {
		r.right = r.left
		return
	}
	r.right = grow(r.right, n)
	decodeChannel(src.enc, raw, 1, fb, r.right)
}

// downmix reads the average of all channels.
func (r *signalReader) downmix(from, to int) []float64 {
	if r.s.src == nil && r.conv == nil {
		return r.s.mono[from-r.s.offset : to-r.s.offset]
	}
	if src := r.s.src; src != nil && src.channels == 2 && src.enc == encS16LE {
		raw := r.load(from, to)
		r.mono = grow(r.mono, to-from)
		for i := range r.mono {
			u := binary.LittleEndian.Uint32(raw[4*i : 4*i+4])
			r.mono[i] = float64(int32(int16(u))+int32(int16(u>>16))) * (1.0 / 65536)
		}
		return r.mono
	}
	_, _, mono := r.all(from, to)
	return mono
}

// all reads left, right and the average of all channels.
func (r *signalReader) all(from, to int) (left, right, mono []float64) {
	if r.conv != nil {
		x := r.conv.read(r.s.conv, from, to)
		return x, x, x
	}
	if r.s.src == nil {
		return r.s.left[from:to], r.s.right[from:to], r.s.mono[from:to]
	}
	n := to - from
	raw := r.load(from, to)
	r.decodeStereo(raw, n)
	src := r.s.src
	if src.channels == 1 {
		return r.left, r.right, r.left
	}
	r.mono = grow(r.mono, n)
	left, right, mono = r.left, r.right[:n], r.mono[:n]
	if src.channels == 2 {
		for i, l := range left {
			mono[i] = (l + right[i]) * 0.5
		}
		return left, right, mono
	}
	for i, l := range left {
		mono[i] = l + right[i]
	}
	r.extra = grow(r.extra, n)
	for c := 2; c < src.channels; c++ {
		decodeChannel(src.enc, raw, c, src.frameBytes(), r.extra)
		for i, v := range r.extra {
			mono[i] += v
		}
	}
	for i := range mono {
		mono[i] /= float64(src.channels)
	}
	return left, right, mono
}

// readPiece is how many samples a sequential read takes at a time.
const readPiece = 1 << 14
