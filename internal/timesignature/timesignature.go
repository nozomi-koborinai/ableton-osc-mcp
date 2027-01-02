// Package timesignature converts an Ableton Live time signature into the
// length of one bar. It is the only place that calculation is made.
package timesignature

import "fmt"

// maxNumerator is the largest numerator Live accepts (one or two digits).
const maxNumerator = 99

// BeatsPerBar returns how many beats one bar of num/den holds. Live counts song
// and clip time in quarter notes whatever the signature says, so a bar of 6/8
// is three beats and a bar of 7/8 is three and a half.
func BeatsPerBar(num, den int) (float64, error) {
	if num < 1 || num > maxNumerator {
		return 0, fmt.Errorf("bad time signature %d/%d: the numerator must be 1 to %d", num, den, maxNumerator)
	}
	switch den {
	case 1, 2, 4, 8, 16:
		return float64(num) * 4 / float64(den), nil
	}
	return 0, fmt.Errorf("bad time signature %d/%d: the denominator must be 1, 2, 4, 8 or 16", num, den)
}
