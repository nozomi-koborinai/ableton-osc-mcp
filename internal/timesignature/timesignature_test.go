package timesignature

import "testing"

func TestBeatsPerBar(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		num, den int
		want     float64
	}{
		{4, 4, 4},
		{3, 4, 3},
		{6, 8, 3},
		{7, 8, 3.5},
		{2, 2, 4},
		{1, 1, 4},
		{5, 16, 1.25},
		{1, 16, 0.25},
		{17, 16, 4.25},
		{99, 8, 49.5},
	} {
		got, err := BeatsPerBar(tc.num, tc.den)
		if err != nil {
			t.Errorf("BeatsPerBar(%d, %d) error = %v", tc.num, tc.den, err)
			continue
		}
		if got != tc.want {
			t.Errorf("BeatsPerBar(%d, %d) = %v, want %v", tc.num, tc.den, got, tc.want)
		}
	}
}

func TestBeatsPerBarRejectsWhatLiveCannotHold(t *testing.T) {
	t.Parallel()

	for _, bad := range [][2]int{{0, 4}, {-1, 4}, {100, 4}, {4, 0}, {4, -4}, {4, 3}, {4, 32}} {
		if got, err := BeatsPerBar(bad[0], bad[1]); err == nil {
			t.Errorf("BeatsPerBar(%d, %d) = %v, want an error", bad[0], bad[1], got)
		}
	}
}
