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
func stereoWidth(left, right []float64, channels int) float64 {
	if channels < 2 || len(left) == 0 || len(right) != len(left) {
		return 0
	}
	const chunk = 1 << 16
	parts := make([][2]float64, chunkCount(len(left), chunk))
	_ = parallelChunks(background, len(left), chunk, noScratch, func(_ struct{}, c, from, to int) {
		var m, s float64
		l, r := left[from:to], right[from:to]
		for i, v := range l {
			mid := (v + r[i]) / 2
			side := (v - r[i]) / 2
			m += mid * mid
			s += side * side
		}
		parts[c] = [2]float64{m, s}
	})
	var midSq, sideSq float64
	for _, p := range parts {
		midSq += p[0]
		sideSq += p[1]
	}
	midRMS := math.Sqrt(midSq / float64(len(left)))
	sideRMS := math.Sqrt(sideSq / float64(len(left)))
	if midRMS <= 1e-9 {
		if sideRMS <= 1e-9 {
			return 0
		}
		return 1
	}
	return sideRMS / midRMS
}
