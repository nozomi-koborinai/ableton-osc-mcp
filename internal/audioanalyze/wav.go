package audioanalyze

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
)

const (
	wavPCM        = 1
	wavFloat      = 3
	wavExtensible = 0xFFFE
)

// wavSubformatTail is the fixed rest of the KSDATAFORMAT_SUBTYPE GUID whose
// first two bytes carry the plain format code.
var wavSubformatTail = []byte{0x00, 0x00, 0x00, 0x00, 0x10, 0x00, 0x80, 0x00, 0x00, 0xaa, 0x00, 0x38, 0x9b, 0x71}

func parseWAV(c chunkReader) (*audioSource, error) {
	var (
		format, channels, bits uint16
		rate                   uint32
		offset, size           int64
	)
	for {
		id, declared, ok, err := c.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		if id == "data" {
			offset, size = c.pos, declared
			// Encoders writing to a pipe (ffmpeg) cannot seek back to fill in
			// the size and leave a placeholder; a cut-off recording declares
			// more than is there. Both run to the end of the file. Otherwise
			// what follows the data is metadata.
			if declared == 0 || declared == math.MaxUint32 || declared > c.remaining() {
				size = c.remaining()
			}
			break
		}
		if id == "fmt " {
			payload, err := c.body(id, declared, 40)
			if err != nil {
				return nil, err
			}
			if len(payload) < 16 {
				return nil, errors.New("invalid fmt chunk")
			}
			format = binary.LittleEndian.Uint16(payload[0:2])
			channels = binary.LittleEndian.Uint16(payload[2:4])
			rate = binary.LittleEndian.Uint32(payload[4:8])
			bits = binary.LittleEndian.Uint16(payload[14:16])
			if format == wavExtensible && len(payload) >= 40 && bytes.Equal(payload[26:40], wavSubformatTail) {
				format = binary.LittleEndian.Uint16(payload[24:26])
			}
		}
		c.skip(declared)
	}
	if size == 0 || channels == 0 || rate == 0 {
		return nil, errors.New("wav missing fmt/data")
	}
	if format != wavPCM && format != wavFloat {
		return nil, fmt.Errorf("unsupported wav format code %d (need PCM or IEEE float)", format)
	}
	src := &audioSource{r: c.r, format: "wav", channels: int(channels), sampleRate: int(rate)}
	switch {
	case format == wavPCM && bits == 16:
		src.enc = encS16LE
	case format == wavPCM && bits == 24:
		src.enc = encS24LE
	case format == wavFloat && bits == 32:
		src.enc = encF32LE
	default:
		return nil, fmt.Errorf("unsupported wav encoding: format=%d bits=%d", format, bits)
	}
	return src, src.setData(offset, size)
}
