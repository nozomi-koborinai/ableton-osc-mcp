package audioanalyze

import "math"

const (
	// Peaks below this are too coarse on the FFT grid to read cents off them.
	tuningMinFreq = 200.0
	tuningMaxFreq = 2000.0
	// A peak counts when it reaches this share of its frame's strongest one.
	tuningPeakShare = 0.1
	// Below this the offsets are scattered, as they are for drums and noise,
	// and no correction is applied.
	tuningMinConfidence = 0.2
)

// Tuning says how far a track sits from A = 440 equal temperament. Records are
// often pitched up or down as a whole; 45 cents flat is half way to the next
// key as far as a semitone grid is concerned, and splits every note in two.
type Tuning struct {
	Cents      float64 `json:"cents" jsonschema:"Offset from A=440 equal temperament, -50 to +50. Already applied to key and chords"`
	Confidence float64 `json:"confidence" jsonschema:"0-1. Low for drums and noise, where there is no pitch to be in or out of tune; below 0.2 no correction is applied"`
	A4Hz       float64 `json:"a4_hz" jsonschema:"What A4 is in this track"`
}

// tuning reads the spectral peaks of every frame to a fraction of a bin
// and averages their offsets from the nearest semitone on a circle (so that
// +49 and -49 cents are neighbours), weighted by magnitude. The length of that
// average is the confidence: tonal material agrees with itself, noise does not.
func (s *spectrum) tuning(frames int) Tuning {
	none := Tuning{A4Hz: 440}
	if frames == 0 {
		return none
	}
	sampleRate := s.sampleRate
	minBin := max(2, int(math.Ceil(tuningMinFreq*float64(keyFrameSize)/float64(sampleRate))))
	maxBin := min(keyFrameSize/2-2, int(math.Floor(tuningMaxFreq*float64(keyFrameSize)/float64(sampleRate))))
	if minBin > maxBin {
		return none
	}

	var sumCos, sumSin, sumWeight float64
	for f := range frames {
		mags := s.frame(f)
		at := func(bin int) float64 { return mags[bin-s.lo] }
		strongest := 0.0
		for bin := minBin - 1; bin <= maxBin+1; bin++ {
			strongest = math.Max(strongest, at(bin))
		}
		if strongest <= 0 {
			continue
		}
		for bin := minBin; bin <= maxBin; bin++ {
			m, l, r := at(bin), at(bin-1), at(bin+1)
			if m < tuningPeakShare*strongest || m <= l || m < r || l <= 0 || r <= 0 {
				continue
			}
			// A parabola through the log magnitudes of the peak and its neighbours.
			a, b, c := math.Log(l), math.Log(m), math.Log(r)
			shift := 0.0
			if denominator := a - 2*b + c; denominator < 0 {
				shift = 0.5 * (a - c) / denominator
			}
			freq := (float64(bin) + shift) * float64(sampleRate) / float64(keyFrameSize)
			midi := 69 + 12*math.Log2(freq/440)
			angle := 2 * math.Pi * (midi - math.Round(midi))
			sumCos += m * math.Cos(angle)
			sumSin += m * math.Sin(angle)
			sumWeight += m
		}
	}
	if sumWeight <= 0 {
		return none
	}
	cents := math.Atan2(sumSin, sumCos) / (2 * math.Pi) * 100
	return Tuning{
		Cents:      round2(cents),
		Confidence: round2(math.Min(1, math.Hypot(sumCos, sumSin)/sumWeight)),
		A4Hz:       round2(440 * math.Pow(2, cents/1200)),
	}
}

// correction is the offset to apply: none when the estimate is not to be trusted.
func (t Tuning) correction() float64 {
	if t.Confidence < tuningMinConfidence {
		return 0
	}
	return t.Cents
}
