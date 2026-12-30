package audition

import (
	"fmt"
	"reflect"
	"testing"
)

func describeCommands(cmds []Command) []string {
	out := make([]string, 0, len(cmds))
	for _, c := range cmds {
		when := "just before the line"
		if c.Quantized {
			when = "ahead"
		}
		var desc string
		switch c.Kind {
		case CmdStopTrack:
			desc = fmt.Sprintf("stop_track [%d]", c.TrackIndex)
		case CmdFireClip:
			desc = fmt.Sprintf("fire_clip [%d %d]", c.TrackIndex, c.SlotIndex)
		case CmdSetVolume:
			desc = fmt.Sprintf("set_volume [%d %g]", c.TrackIndex, c.Volume)
		case CmdSetDeviceActive:
			v := 0
			if c.Active {
				v = 1
			}
			desc = fmt.Sprintf("set_device_active [%d %d %d]", c.TrackIndex, c.DeviceIndex, v)
		}
		out = append(out, fmt.Sprintf("%s (%s)", desc, when))
	}
	return out
}

func testBaseline() State {
	return State{
		Clips:   map[int]int{2: 0, 5: -1},         // track 2 plays slot 0; track 5 is silent
		Volumes: map[int]float64{2: 0.7, 3: 0.85}, // raw fader positions
		Devices: map[[2]int]bool{{3, 1}: true},    // track 3, device 1 is on
	}
}

func TestStateForOverlaysOnlyWhatTheVariantNames(t *testing.T) {
	t.Parallel()

	b := VariantState{Label: "B", Clips: map[int]int{2: 1}, Volumes: map[int]float64{3: 0.6}}
	got := StateFor(testBaseline(), b)

	want := State{
		Clips:   map[int]int{2: 1, 5: -1},
		Volumes: map[int]float64{2: 0.7, 3: 0.6},
		Devices: map[[2]int]bool{{3, 1}: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("StateFor() = %+v, want %+v", got, want)
	}
	// The baseline itself must not be touched: every variant starts from it.
	if !reflect.DeepEqual(testBaseline(), State{
		Clips: map[int]int{2: 0, 5: -1}, Volumes: map[int]float64{2: 0.7, 3: 0.85}, Devices: map[[2]int]bool{{3, 1}: true},
	}) {
		t.Error("testBaseline changed")
	}
}

func TestCommandsBetweenSendsOnlyWhatDiffers(t *testing.T) {
	t.Parallel()

	base := testBaseline()
	b := StateFor(base, VariantState{Clips: map[int]int{2: 1}, Volumes: map[int]float64{3: 0.6}})
	c := StateFor(base, VariantState{Clips: map[int]int{5: 2}, Devices: map[[2]int]bool{{3, 1}: false}})

	// X -> B: one clip and one fader.
	if got, want := describeCommands(CommandsBetween(base, b)), []string{
		"fire_clip [2 1] (ahead)",
		"set_volume [3 0.6] (just before the line)",
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("X -> B = %v, want %v", got, want)
	}

	// B -> C: B's clip and fader go back to the baseline, C's own changes come in.
	if got, want := describeCommands(CommandsBetween(b, c)), []string{
		"fire_clip [2 0] (ahead)",
		"fire_clip [5 2] (ahead)",
		"set_volume [3 0.85] (just before the line)",
		"set_device_active [3 1 0] (just before the line)",
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("B -> C = %v, want %v", got, want)
	}

	// C -> X: track 5 was silent before the audition, so it is stopped rather than fired.
	if got, want := describeCommands(CommandsBetween(c, base)), []string{
		"stop_track [5] (ahead)",
		"set_device_active [3 1 1] (just before the line)",
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("C -> X = %v, want %v", got, want)
	}

	if got := CommandsBetween(b, b); len(got) != 0 {
		t.Errorf("B -> B = %v, want nothing to send", describeCommands(got))
	}
}
