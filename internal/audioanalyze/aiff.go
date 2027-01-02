package audioanalyze

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

// ErrUnsupportedFormat marks audio this package cannot decode: an unknown
// container, or a compressed AIFF-C payload.
var ErrUnsupportedFormat = errors.New("unsupported audio format")

// parseAIFF reads the headers of AIFF and AIFF-C audio. Live on macOS records
// AIFF (24-bit big-endian) by default, so anything bounced inside Live arrives
// like this.
func parseAIFF(c chunkReader, form string) (*audioSource, error) {
	var (
		channels, bits int
		rate           float64
		compression    = "NONE"
		offset, size   int64
	)
	for {
		id, declared, ok, err := c.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		switch id {
		case "SSND":
			// Trust the declared size so chunks after the sound data (markers,
			// ID3) are not decoded as audio; a zero size means "to the end".
			body := c.remaining()
			if declared > 0 {
				body = min(body, declared)
			}
			if body < 8 {
				return nil, errors.New("invalid SSND chunk")
			}
			head, err := c.body(id, body, 8)
			if err != nil {
				return nil, err
			}
			skip := 8 + int64(binary.BigEndian.Uint32(head[0:4]))
			if skip > body {
				return nil, errors.New("invalid SSND offset")
			}
			offset, size = c.pos+skip, body-skip
		case "COMM":
			payload, err := c.body(id, declared, 22)
			if err != nil {
				return nil, err
			}
			if len(payload) < 18 {
				return nil, errors.New("invalid COMM chunk")
			}
			channels = int(binary.BigEndian.Uint16(payload[0:2]))
			bits = int(binary.BigEndian.Uint16(payload[6:8]))
			rate = extendedToFloat64([10]byte(payload[8:18]))
			if form == "AIFC" && len(payload) >= 22 {
				compression = string(payload[18:22])
			}
		}
		c.skip(declared)
	}
	if size == 0 || channels == 0 || rate <= 0 {
		return nil, errors.New("aiff missing COMM/SSND")
	}
	enc, err := aiffEncoding(bits, compression)
	if err != nil {
		return nil, err
	}
	src := &audioSource{r: c.r, format: "aiff", enc: enc, channels: channels, sampleRate: int(math.Round(rate))}
	return src, src.setData(offset, size)
}

// aiffEncoding names the sample format. Plain AIFF is big-endian PCM; AIFF-C
// adds "sowt" (little-endian PCM) and "fl32" (big-endian float).
func aiffEncoding(bits int, compression string) (encoding, error) {
	var table map[int]encoding
	switch compression {
	case "NONE", "twos":
		table = map[int]encoding{8: encS8, 16: encS16BE, 24: encS24BE, 32: encS32BE}
	case "sowt":
		table = map[int]encoding{16: encS16LE, 24: encS24LE, 32: encS32LE}
	case "fl32", "FL32":
		table = map[int]encoding{32: encF32BE}
	}
	if enc, ok := table[bits]; ok {
		return enc, nil
	}
	return 0, fmt.Errorf("%w: aiff compression=%q bits=%d (use WAV or uncompressed AIFF)", ErrUnsupportedFormat, compression, bits)
}

// extendedToFloat64 converts the 80-bit IEEE 754 extended float AIFF uses for
// the sample rate.
func extendedToFloat64(b [10]byte) float64 {
	sign := 1.0
	if b[0]&0x80 != 0 {
		sign = -1
	}
	exp := int(b[0]&0x7f)<<8 | int(b[1])
	var mant uint64
	for i := 2; i < 10; i++ {
		mant = mant<<8 | uint64(b[i])
	}
	if exp == 0 && mant == 0 {
		return 0
	}
	return sign * math.Ldexp(float64(mant), exp-16383-63)
}
