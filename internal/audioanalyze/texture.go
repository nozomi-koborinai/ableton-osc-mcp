package audioanalyze

import "math"

// meanCentroid is the magnitude-weighted mean frequency (Hz) averaged over
// frames — a common "brightness" proxy.
func (s *spectrum) meanCentroid() float64 {
	var sum float64
	var frames int
	for _, c := range s.centroid {
		if c >= 0 {
			sum += c
			frames++
		}
	}
	if frames == 0 {
		return 0
	}
	return sum / float64(frames)
}

// crestOf is the crest factor, 20*log10(peak/rms): higher means more transient/dynamic,
// lower means more compressed/limited.
func crestOf(peak, rms float64) float64 {
	if rms <= 1e-9 || peak <= 0 {
		return 0
	}
	return 20 * math.Log10(peak/rms)
}

// stereoWidth is the ratio of side energy to mid energy, where mid=(L+R)/2 and
// side=(L-R)/2. 0 = mono/centered; larger = wider.
func (s *scanResult) stereoWidth() float64 {
	n := s.sig.n
	if s.sig.channels < 2 || n == 0 {
		return 0
	}
	midSq, sideSq := s.mid, s.side
	midRMS := math.Sqrt(midSq / float64(n))
	sideRMS := math.Sqrt(sideSq / float64(n))
	if midRMS <= 1e-9 {
		if sideRMS <= 1e-9 {
			return 0
		}
		return 1
	}
	return sideRMS / midRMS
}

func midSideEnergy(left, right []float64) (m, s float64) {
	right = right[:len(left)]
	for i, v := range left {
		mid := (v + right[i]) / 2
		side := (v - right[i]) / 2
		m += mid * mid
		s += side * side
	}
	return m, s
}
