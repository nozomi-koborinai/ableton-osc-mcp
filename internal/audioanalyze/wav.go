package audioanalyze

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

const maxChunkBytes = 1 << 20 // cap non-data chunk allocation (guards bogus sizes)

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

func loadWAV(f io.Reader) (wavAudio, error) {
	var header [12]byte
	if _, err := io.ReadFull(f, header[:]); err != nil {
		return wavAudio{}, fmt.Errorf("read wav header: %w", err)
	}
	if string(header[0:4]) != "RIFF" || string(header[8:12]) != "WAVE" {
		return wavAudio{}, errors.New("not a RIFF/WAVE file")
	}

	var (
		audioFormat   uint16
		channels      uint16
		sampleRate    uint32
		bitsPerSample uint16
		data          []byte
	)

	for {
		var chunkHeader [8]byte
		if _, err := io.ReadFull(f, chunkHeader[:]); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				break
			}
			return wavAudio{}, err
		}
		chunkID := string(chunkHeader[0:4])
		chunkSize := binary.LittleEndian.Uint32(chunkHeader[4:8])

		// Streaming encoders (e.g. ffmpeg writing to a pipe) cannot seek back to
		// patch the data chunk size, so it holds a placeholder. Read the data
		// chunk to EOF instead of trusting the declared size.
		if chunkID == "data" {
			payload, err := io.ReadAll(f)
			if err != nil {
				return wavAudio{}, fmt.Errorf("read data chunk: %w", err)
			}
			data = payload
			break
		}

		if chunkSize > maxChunkBytes {
			return wavAudio{}, fmt.Errorf("%s chunk too large (%d bytes)", chunkID, chunkSize)
		}
		payload := make([]byte, chunkSize)
		if _, err := io.ReadFull(f, payload); err != nil {
			return wavAudio{}, fmt.Errorf("read %s chunk: %w", chunkID, err)
		}
		// Chunks are word-aligned.
		if chunkSize%2 == 1 {
			var pad [1]byte
			_, _ = f.Read(pad[:])
		}
		if chunkID == "fmt " {
			if len(payload) < 16 {
				return wavAudio{}, errors.New("invalid fmt chunk")
			}
			audioFormat = binary.LittleEndian.Uint16(payload[0:2])
			channels = binary.LittleEndian.Uint16(payload[2:4])
			sampleRate = binary.LittleEndian.Uint32(payload[4:8])
			bitsPerSample = binary.LittleEndian.Uint16(payload[14:16])
		}
	}
	if len(data) == 0 || channels == 0 || sampleRate == 0 {
		return wavAudio{}, errors.New("wav missing fmt/data")
	}
	if audioFormat != 1 && audioFormat != 3 {
		return wavAudio{}, fmt.Errorf("unsupported wav format code %d (need PCM or IEEE float)", audioFormat)
	}

	chans, err := decodeChannels(data, int(channels), int(bitsPerSample), audioFormat)
	if err != nil {
		return wavAudio{}, err
	}
	if len(chans) == 0 || len(chans[0]) == 0 {
		return wavAudio{}, errors.New("no audio samples decoded")
	}

	audio := wavAudio{
		mono:       downmix(chans),
		left:       chans[0],
		sampleRate: int(sampleRate),
		channels:   int(channels),
	}
	if len(chans) >= 2 {
		audio.right = chans[1]
	} else {
		audio.right = chans[0]
	}
	return audio, nil
}

func downmix(chans [][]float64) []float64 {
	n := len(chans[0])
	out := make([]float64, n)
	for i := 0; i < n; i++ {
		var sum float64
		for ch := range chans {
			sum += chans[ch][i]
		}
		out[i] = sum / float64(len(chans))
	}
	return out
}

// decodeChannels splits interleaved PCM/float WAV data into per-channel float64
// samples in [-1, 1].
func decodeChannels(data []byte, channels, bitsPerSample int, audioFormat uint16) ([][]float64, error) {
	bytesPerSample, decode, err := sampleDecoder(bitsPerSample, audioFormat)
	if err != nil {
		return nil, err
	}
	return deinterleave(data, channels, bytesPerSample, decode)
}

// deinterleave splits interleaved sample bytes into per-channel float64
// samples using decode for one sample.
func deinterleave(data []byte, channels, bytesPerSample int, decode func([]byte) float64) ([][]float64, error) {
	if channels < 1 {
		return nil, errors.New("invalid channel count")
	}
	frame := bytesPerSample * channels
	if len(data) < frame {
		return nil, errors.New("audio data too short")
	}
	n := len(data) / frame
	out := make([][]float64, channels)
	for ch := 0; ch < channels; ch++ {
		out[ch] = make([]float64, n)
	}
	for i := 0; i < n; i++ {
		for ch := 0; ch < channels; ch++ {
			off := i*frame + ch*bytesPerSample
			out[ch][i] = decode(data[off:])
		}
	}
	return out, nil
}

// sampleDecoder returns the byte width and a decode function for a WAV sample
// format.
func sampleDecoder(bitsPerSample int, audioFormat uint16) (int, func([]byte) float64, error) {
	switch {
	case audioFormat == 1 && bitsPerSample == 16:
		return 2, func(b []byte) float64 {
			return float64(int16(binary.LittleEndian.Uint16(b[0:2]))) / 32768.0
		}, nil
	case audioFormat == 1 && bitsPerSample == 24:
		return 3, func(b []byte) float64 {
			v := int32(b[0]) | int32(b[1])<<8 | int32(b[2])<<16
			if v&0x800000 != 0 {
				v |= ^0xFFFFFF
			}
			return float64(v) / 8388608.0
		}, nil
	case audioFormat == 3 && bitsPerSample == 32:
		return 4, func(b []byte) float64 {
			return float64(math.Float32frombits(binary.LittleEndian.Uint32(b[0:4])))
		}, nil
	default:
		return 0, nil, fmt.Errorf("unsupported wav encoding: format=%d bits=%d", audioFormat, bitsPerSample)
	}
}
