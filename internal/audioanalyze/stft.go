package audioanalyze

import (
	"context"
	"math"
)

func frameCount(n, size, hop int) int {
	if n < size {
		return 0
	}
	return (n-size)/hop + 1
}

// chromaBins is the range of FFT bins a chroma of [minFreq, maxFreq] reads.
func chromaBins(sampleRate int, minFreq, maxFreq float64) (lo, hi int) {
	lo = max(1, int(math.Floor(minFreq*float64(keyFrameSize)/float64(sampleRate))))
	hi = min(keyFrameSize/2, int(math.Ceil(maxFreq*float64(keyFrameSize)/float64(sampleRate))))
	return lo, hi
}

// spectrum is the one short-time spectrum (4096-point frames every 2048
// samples) that tuning, key, chords, sections, brightness, band balance and
// the deep analysis all read. Only the bins below 2 kHz are kept per frame;
// what needs the whole frame is summed while the frame is at hand.
type spectrum struct {
	sampleRate int
	frames     int
	lo, hi     int
	mags       []float64 // frames × (hi-lo+1)
	centroid   []float64 // per frame, -1 for a silent frame
	bands      [][3]float64
}

type spectrumNeeds struct {
	centroid bool
	bands    bool
}

func (s *spectrum) frame(f int) []float64 {
	w := s.hi - s.lo + 1
	return s.mags[f*w : (f+1)*w]
}

func newSpectrum(n, sampleRate int, needs spectrumNeeds) (*spectrum, *consumer) {
	s := &spectrum{sampleRate: sampleRate}
	if sampleRate <= 0 {
		return s, nil
	}
	s.frames = frameCount(n, keyFrameSize, keyHopSize)
	s.lo, s.hi = chromaBins(sampleRate, keyMinFreq, keyMaxFreq)
	s.hi = min(keyFrameSize/2, s.hi+1) // tuning reads one neighbour beyond
	width := max(0, s.hi-s.lo+1)
	s.mags = make([]float64, s.frames*width)
	if needs.centroid {
		s.centroid = make([]float64, s.frames)
	}
	if needs.bands {
		s.bands = make([][3]float64, s.frames)
	}
	freq := make([]float64, keyFrameSize/2)
	for k := range freq {
		freq[k] = float64(k) * float64(sampleRate) / float64(keyFrameSize)
	}
	type scratch struct {
		fft *realFFT
		rd  *signalReader
	}
	return s, &consumer{items: s.frames, hop: keyHopSize, after: keyFrameSize,
		run: func(ctx context.Context, view *signal, first, last int) error {
			return inRange(ctx, first, last, 32, func() scratch { return scratch{newRealFFT(keyFrameSize), view.reader()} },
				func(sc scratch, from, to int) {
					fft := sc.fft
					base := from * keyHopSize
					samples := sc.rd.downmix(base, (to-1)*keyHopSize+keyFrameSize)
					for f := from; f < to; f++ {
						x := samples[f*keyHopSize-base:]
						full := needs.centroid || f < len(s.bands)
						var mag []float64
						if full {
							mag = fft.magnitudes(x, 1, max(s.hi, keyFrameSize/2-1))
						} else if width > 0 {
							mag = fft.magnitudes(x, s.lo, s.hi)
						} else {
							continue
						}
						if width > 0 {
							copy(s.frame(f), mag[s.lo:s.hi+1])
						}
						if needs.centroid {
							var weighted, total float64
							for k := 1; k < keyFrameSize/2; k++ {
								weighted += freq[k] * mag[k]
								total += mag[k]
							}
							s.centroid[f] = -1
							if total > 0 {
								s.centroid[f] = weighted / total
							}
						}
						if f < len(s.bands) {
							var e [3]float64
							for k := 1; k < keyFrameSize/2; k++ {
								p := mag[k] * mag[k]
								switch {
								case freq[k] < bandLowMaxHz:
									e[0] += p
								case freq[k] < bandMidMaxHz:
									e[1] += p
								default:
									e[2] += p
								}
							}
							s.bands[f] = e
						}
					}
				})
		}}
}

// framesIn is how many frames fit into the first n samples.
func (s *spectrum) framesIn(n int) int {
	return min(s.frames, frameCount(n, keyFrameSize, keyHopSize))
}

// chroma folds the first `frames` frames into 12 pitch classes, reading every
// frequency against a grid shifted by tuningCents.
func (s *spectrum) chroma(frames int, tuningCents, minFreq, maxFreq float64) [][12]float64 {
	if frames == 0 {
		return nil
	}
	out := make([][12]float64, frames)
	lo, hi := chromaBins(s.sampleRate, minFreq, maxFreq)
	if lo > hi {
		return out
	}
	class := make([]int, hi-lo+1)
	for i := range class {
		freq := float64(lo+i) * float64(s.sampleRate) / float64(keyFrameSize)
		class[i] = pitchClassOf(freq, tuningCents)
	}
	off := lo - s.lo
	for f := range out {
		c := &out[f]
		for i, m := range s.frame(f)[off : off+len(class)] {
			c[class[i]] += m
		}
	}
	return out
}
