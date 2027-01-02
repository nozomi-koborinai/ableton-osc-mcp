package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/audioanalyze"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/recorder"
)

// Live counts in quarter notes whatever the signature says. Every engine that
// works in bars has to measure a bar the same way.
var testSignatures = []struct {
	num, den int
	beats    float64
}{
	{6, 8, 3},
	{7, 8, 3.5},
	{3, 2, 6},
	{5, 16, 1.25},
	{17, 16, 4.25},
}

func TestRecordPassFollowsTheTimeSignature(t *testing.T) {
	t.Parallel()

	for _, sig := range testSignatures {
		t.Run(fmt.Sprintf("%d/%d", sig.num, sig.den), func(t *testing.T) {
			t.Parallel()
			f := newFakeRecorder()
			f.signature, f.denominator = sig.num, sig.den
			take, err := recorder.RecordPass(context.Background(), live.New(f), f.deps(), recorder.Plan{
				TrackName: "Measure",
				Spans:     []recorder.Span{{SceneIndex: scene(0), Bars: 1}, {SceneIndex: scene(1), Bars: 2}, {StopClips: true, Bars: 1}},
			})
			if err != nil {
				t.Fatalf("recorder.RecordPass() error = %v", err)
			}
			if take.BeatsPerBar != sig.beats || take.WindowBeats != 4*sig.beats {
				t.Errorf("take = %+v, want %v beats to the bar and a window of four bars", take, sig.beats)
			}
			if bars := take.WindowStart / sig.beats; bars != float64(int(bars)) {
				t.Errorf("window starts at beat %v, off the bar grid", take.WindowStart)
			}
			if !reflect.DeepEqual(f.takeBeats, []float64{4 * sig.beats}) || f.truncated {
				t.Errorf("takes = %v truncated = %v, want one take of %v beats", f.takeBeats, f.truncated, 4*sig.beats)
			}
		})
	}
}

func TestBounceReportsSecondsInTheTimeSignature(t *testing.T) {
	t.Parallel()

	f := newFakeRecorder()
	f.trackNames[2] = "Bounce"
	f.signature, f.denominator = 7, 8 // 3.5 beats, 1.75 s at 120 BPM
	got, err := bounceSessionPass(context.Background(), live.New(f), f.deps(), BounceSessionPassInput{
		Sections: []SongSection{{SceneIndex: 0, Bars: 1}, {SceneIndex: 1, Bars: 2}},
	})
	if err != nil {
		t.Fatalf("bounceSessionPass() error = %v", err)
	}
	if got.DurationSec != 8.75 || got.TailSec != 3.5 || len(got.Sections) != 2 || got.Sections[1].StartSec != 1.75 {
		t.Errorf("got = %+v, want 8.75 s with a 3.5 s tail and the second section at 1.75 s", got)
	}
}

func TestMeasureMixSizesItsWindowByTheTimeSignature(t *testing.T) {
	t.Parallel()

	f := newFakeRecorder()
	f.signature, f.denominator = 3, 8 // 1.5 beats, 0.75 s at 120 BPM
	script := &scriptedMeasureDeps{mixes: []audioanalyze.MixProfile{testMix(-10, 9, -6)}}
	_, err := measureMixTool(context.Background(), live.New(f), script.deps(f, nil), MeasureMixInput{Bars: 1})
	var actionableErr *ActionableError
	if !errors.As(err, &actionableErr) || actionableErr.Code != "window_too_short" {
		t.Fatalf("error = %v, want window_too_short", err)
	}
	if !strings.Contains(actionableErr.Message, "1.5 beats to the bar") {
		t.Errorf("message = %q, want it to give 1.5 beats to the bar", actionableErr.Message)
	}
	if _, err := measureMixTool(context.Background(), live.New(f), script.deps(f, nil), MeasureMixInput{Bars: 2}); err != nil {
		t.Fatalf("two bars: %v", err)
	}
	if w := script.windows[0]; w.EndSec-w.StartSec != 1.5 {
		t.Errorf("window length = %v s, want 1.5", w.EndSec-w.StartSec)
	}
}

func TestAuditionFollowsTheTimeSignature(t *testing.T) {
	t.Parallel()

	f := newFakeAuditionLive()
	f.signature, f.denominator = 7, 8 // from beat 1.5 the first bar line is 3.5
	got, err := runAudition(context.Background(), live.New(f), f.sleeper(), AuditionInput{Variants: testVariants(), BarsPerVariant: 2})
	if err != nil {
		t.Fatalf("runAudition() error = %v", err)
	}
	var bars []int
	for _, p := range got.Played {
		bars = append(bars, p.StartBar)
	}
	if !reflect.DeepEqual(bars, []int{2, 4, 6}) || got.DurationSec != 10.5 {
		t.Errorf("played at bars %v for %v s, want [2 4 6] and 10.5 s", bars, got.DurationSec)
	}
	// B starts on beat 10.5: the clip has to be launched inside the bar before it.
	if fires := f.events("/live/clip_slot/fire"); len(fires) == 0 || fires[0].at < 7 || fires[0].at > 10.5-commandLatencyBeats {
		t.Errorf("clip fires = %+v, want the first ahead of beat 10.5", fires)
	}
}

func TestArrangementFollowsTheTimeSignature(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	f.sigNum, f.sigDen = 7, 8
	f.lengths = map[[2]int]float64{{0, 1}: 3.5}
	c := live.New(f)
	written, err := writeArrangement(context.Background(), c, noSleep, WriteArrangementInput{Sections: []SongSection{{SceneIndex: 1, Bars: 2}}, StartBar: 3})
	if err != nil {
		t.Fatalf("writeArrangement() error = %v", err)
	}
	if want := []arrClip{{"Drums intro", 7, 10.5}, {"Drums intro", 10.5, 14}}; !reflect.DeepEqual(f.clips(0), want) || written.DurationSec != 3.5 {
		t.Errorf("clips = %v, duration = %v s; want %v and 3.5 s", f.clips(0), written.DurationSec, want)
	}

	got, err := getArrangement(context.Background(), c, GetArrangementInput{})
	if err != nil {
		t.Fatalf("getArrangement() error = %v", err)
	}
	if got.BeatsPerBar != 3.5 || got.EndBar != 4 {
		t.Errorf("%v beats per bar, end bar %v; want 3.5 and 4", got.BeatsPerBar, got.EndBar)
	}
	if want := []ArrangementSpan{{Name: "Intro", StartBar: 3, Bars: 2}}; !reflect.DeepEqual(got.Sections, want) {
		t.Errorf("sections = %+v, want %+v", got.Sections, want)
	}
}

func TestRecordPassWorksInASetWithGroupTracks(t *testing.T) {
	t.Parallel()

	f := newFakeRecorder()
	f.trackNames = []string{"Band", "Bass", "Measure"}
	f.groups = map[int][]int{0: {1}}
	f.userArmed[1] = true
	if _, err := recorder.RecordPass(context.Background(), live.New(f), f.deps(), recorder.Plan{TrackName: "Measure", Spans: []recorder.Span{{Bars: 1}}}); err != nil {
		t.Fatalf("recorder.RecordPass() error = %v", err)
	}
	if f.strayTakes != 0 || !f.userArmed[1] {
		t.Errorf("stray takes = %d, armed after = %v; want Bass disarmed for the pass and armed again after", f.strayTakes, f.userArmed)
	}
	for _, call := range f.calls {
		if call.address == "/live/track/set/arm" && call.args[0] == int32(0) {
			t.Errorf("the group track's arm state was written: %v", call.args)
		}
	}
}

func TestRecordPassTailKeepsRecordingInsideAGroup(t *testing.T) {
	t.Parallel()

	f := newFakeRecorder()
	f.trackNames = []string{"Band", "Bass", "Measure"}
	f.groups = map[int][]int{0: {1, 2}}
	if _, err := recorder.RecordPass(context.Background(), live.New(f), f.deps(), recorder.Plan{
		TrackName: "Measure",
		Spans:     []recorder.Span{{SceneIndex: scene(0), Bars: 2}, {StopClips: true, Bars: 1}},
	}); err != nil {
		t.Fatalf("recorder.RecordPass() error = %v", err)
	}
	var stopped []any
	for _, call := range f.calls {
		if call.address == "/live/track/stop_all_clips" {
			stopped = append(stopped, call.args[0])
		}
	}
	if !reflect.DeepEqual(stopped, []any{int32(1)}) {
		t.Errorf("tracks told to stop = %v, want only Bass", stopped)
	}
	if !reflect.DeepEqual(f.takeBeats, []float64{12}) {
		t.Errorf("takes = %v, want one take of 12 beats, tail included", f.takeBeats)
	}
}

func TestRecordPassDoesNotRecordOntoAGroupOfTheSameName(t *testing.T) {
	t.Parallel()

	f := newFakeRecorder()
	f.trackNames = []string{"Measure", "Bass", "Keys"}
	f.groups = map[int][]int{0: {1, 2}}
	take, err := recorder.RecordPass(context.Background(), live.New(f), f.deps(), recorder.Plan{TrackName: "Measure", Spans: []recorder.Span{{Bars: 1}}})
	if err != nil {
		t.Fatalf("recorder.RecordPass() error = %v", err)
	}
	if take.TrackIndex != 3 || f.trackNames[3] != "Measure" {
		t.Errorf("recorded on track %d of %v, want a new audio track at 3", take.TrackIndex, f.trackNames)
	}
}

func TestAuditionMovesFadersOnTimeInAVeryShortBar(t *testing.T) {
	t.Parallel()

	// 1/16 at 120 BPM: a bar is 0.25 beats, the launch lead 0.125 and the
	// 150 ms settle time 0.3 beats. From beat 0.05 the first line is 0.25.
	f := newFakeAuditionLive()
	f.signature, f.denominator, f.songTime = 1, 16, 0.05
	variants := []AuditionVariant{
		{Label: "X", Description: "as it is"},
		{Label: "B", Description: "chords -6", Mix: []AuditionMix{{TrackIndex: 1, DeltaDB: -6}}},
	}
	got, err := runAudition(context.Background(), live.New(f), f.sleeper(), AuditionInput{Variants: variants, BarsPerVariant: 8})
	if err != nil {
		t.Fatalf("runAudition() error = %v", err)
	}
	line := float64(got.Played[1].StartBar-1) * 0.25
	if moves := f.events("/live/track/set/volume"); len(moves) == 0 || math.Abs(line-moves[0].at-0.3) > 0.01 {
		t.Errorf("fader moves = %+v, want the first 0.3 beats before beat %v", moves, line)
	}
}
