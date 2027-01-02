package tools

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/arrangement"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

type arrClip struct {
	name       string
	start, end float64
}

// fakeArrangementLive is a Live set with Session clips of known lengths and an
// Arrangement, behaving the way Live 11 was seen to (2026-09-21):
//   - a copy into the Arrangement is as long as the clip's loop and carries its
//     name; it replaces only the part of older clips that it covers
//   - the patch lists the clips that overlap a range and deletes only those
//     wholly inside one
//   - a new track is appended and becomes the selected track
type fakeArrangementLive struct {
	trackNames    []string
	sceneNames    []string
	lengths       map[[2]int]float64 // {track, scene} -> beats; absent: empty slot
	clipNames     map[[2]int]string
	arrangement   map[int][]arrClip
	cues          []arrClip // name and start only
	selectedTrack int
	patchMissing  bool
	copyMissing   bool // an older patch: it reads and deletes, but cannot copy
	refuseCheck   bool
	frozen        map[int]bool
	failCopyAfter int // copies made before Live refuses the next one; 0: never
	copiesMade    int
	dropCopies    int // copies Live silently does not make (to test the read-back)
	failSend      map[string]error
	sent          []string

	sigNum, sigDen int
}

func newFakeArrangementLive() *fakeArrangementLive {
	return &fakeArrangementLive{
		trackNames: []string{"Drums", "808", "Vox"},
		sceneNames: []string{"Hook", "Intro", ""},
		lengths: map[[2]int]float64{
			{0, 0}: 8, {1, 0}: 16, // Hook: two-bar drums, four-bar 808
			{0, 1}: 4, // Intro: one-bar drums only
		},
		clipNames:   map[[2]int]string{{0, 0}: "Drums A", {1, 0}: "808 A", {0, 1}: "Drums intro"},
		arrangement: map[int][]arrClip{},

		sigNum: 4, sigDen: 4,
	}
}

func (f *fakeArrangementLive) touching(track int, from, to float64) []arrClip {
	var out []arrClip
	for _, c := range f.arrangement[track] {
		if c.start < to-1e-4 && c.end > from+1e-4 {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start < out[j].start })
	return out
}

func (f *fakeArrangementLive) Query(_ context.Context, address string, args ...any) ([]any, error) {
	intArg := func(i int) int { v, _ := asTestInt(args[i]); return v }
	floatArg := func(i int) float64 { return float64(args[i].(float32)) }
	switch address {
	case "/live/song/get/tempo":
		return []any{float32(120)}, nil
	case "/live/song/get/signature_numerator":
		return []any{int32(f.sigNum)}, nil
	case "/live/song/get/signature_denominator":
		return []any{int32(f.sigDen)}, nil
	case "/live/song/get/scenes/name":
		out := make([]any, len(f.sceneNames))
		for i, n := range f.sceneNames {
			out[i] = n
		}
		return out, nil
	case "/live/song/get/num_tracks":
		return []any{int32(len(f.trackNames))}, nil
	case "/live/song/get/num_scenes":
		return []any{int32(len(f.sceneNames))}, nil
	case "/live/song/get/track_names":
		out := make([]any, len(f.trackNames))
		for i, n := range f.trackNames {
			out[i] = n
		}
		return out, nil
	case "/live/song/get/track_data":
		var out []any
		for t := intArg(0); t < intArg(1); t++ {
			for s := range f.sceneNames {
				if length, ok := f.lengths[[2]int{t, s}]; ok {
					out = append(out, float32(length))
				} else {
					out = append(out, nil)
				}
			}
		}
		return out, nil
	case "/live/view/get/selected_track":
		return []any{int32(f.selectedTrack)}, nil
	case "/live/clip_slot/get/has_clip":
		_, has := f.lengths[[2]int{intArg(0), intArg(1)}]
		return []any{int32(intArg(0)), int32(intArg(1)), has}, nil
	case "/live/clip/get/name":
		return []any{int32(intArg(0)), int32(intArg(1)), f.clipNames[[2]int{intArg(0), intArg(1)}]}, nil
	case "/live/song/get/cue_points":
		var out []any
		for _, cue := range f.cues {
			out = append(out, cue.name, float32(cue.start))
		}
		return out, nil
	case "/live/track/get/arrangement_clips":
		if f.patchMissing {
			return nil, fmt.Errorf("%w: %s", osc.ErrQueryTimeout, address)
		}
		from, to := 0.0, 1e12
		if len(args) >= 3 {
			from, to = floatArg(1), floatArg(2)
		}
		clips := f.touching(intArg(0), from, to)
		out := []any{int32(intArg(0)), int32(len(clips))}
		for _, c := range clips {
			out = append(out, c.name, float32(c.start), float32(c.end))
		}
		return out, nil
	case "/live/track/delete_arrangement_clips":
		if f.patchMissing {
			return nil, fmt.Errorf("%w: %s", osc.ErrQueryTimeout, address)
		}
		f.sent = append(f.sent, fmt.Sprintf("delete %d %v-%v", intArg(0), floatArg(1), floatArg(2)))
		track, from, to := intArg(0), floatArg(1), floatArg(2)
		var kept []arrClip
		deleted := 0
		for _, c := range f.arrangement[track] {
			if c.start >= from-1e-4 && c.end <= to+1e-4 {
				deleted++
			} else {
				kept = append(kept, c)
			}
		}
		f.arrangement[track] = kept
		return []any{int32(track), "ok", int32(deleted), int32(len(f.touching(track, from, to)))}, nil
	case "/live/song/duplicate_clips_to_arrangement":
		if f.patchMissing || f.copyMissing {
			return nil, fmt.Errorf("%w: %s", osc.ErrQueryTimeout, address)
		}
		mode := args[0].(string)
		count := (len(args) - 1) / 3
		if mode == "check" {
			if f.refuseCheck {
				return []any{"error", mode, int32(0), args[1], args[2], "track_frozen"}, nil
			}
			for i := 0; i < count; i++ {
				if f.frozen[intArg(1+3*i)] {
					return []any{"error", mode, int32(0), args[1+3*i], args[2+3*i], "track_frozen"}, nil
				}
			}
			return []any{"ok", mode, int32(count)}, nil
		}
		f.sent = append(f.sent, address)
		for i := 0; i < count; i++ {
			key := [2]int{intArg(1 + 3*i), intArg(2 + 3*i)}
			if f.failCopyAfter > 0 && f.copiesMade == f.failCopyAfter {
				return []any{"error", mode, int32(i), int32(key[0]), int32(key[1]), "boom"}, nil
			}
			f.copiesMade++
			if f.dropCopies > 0 {
				f.dropCopies--
				continue
			}
			start := floatArg(3 + 3*i)
			end := start + f.lengths[key]
			var kept []arrClip
			for _, c := range f.arrangement[key[0]] { // a copy replaces what it covers, and only that
				if c.start < start {
					kept = append(kept, arrClip{c.name, c.start, min(c.end, start)})
				}
				if c.end > end {
					kept = append(kept, arrClip{c.name, max(c.start, end), c.end})
				}
			}
			f.arrangement[key[0]] = append(kept, arrClip{f.clipNames[key], start, end})
		}
		return []any{"ok", mode, int32(count)}, nil
	}
	return nil, errors.New("unexpected query: " + address)
}

func (f *fakeArrangementLive) Send(_ context.Context, address string, args ...any) error {
	if err := f.failSend[address]; err != nil {
		return err
	}
	intArg := func(i int) int { v, _ := asTestInt(args[i]); return v }
	f.sent = append(f.sent, address)
	switch address {
	case "/live/song/create_midi_track":
		f.trackNames = append(f.trackNames, fmt.Sprintf("%d-MIDI", len(f.trackNames)+1))
		f.selectedTrack = len(f.trackNames) - 1
	case "/live/track/set/name":
		f.trackNames[intArg(0)] = args[1].(string)
	case "/live/view/set/selected_track":
		f.selectedTrack = intArg(0)
	case "/live/clip_slot/create_clip":
		f.lengths[[2]int{intArg(0), intArg(1)}] = float64(args[2].(float32))
	case "/live/clip/set/name":
		f.clipNames[[2]int{intArg(0), intArg(1)}] = args[2].(string)
	case "/live/clip_slot/delete_clip":
		delete(f.lengths, [2]int{intArg(0), intArg(1)})
		delete(f.clipNames, [2]int{intArg(0), intArg(1)})
	default:
		return errors.New("unexpected send: " + address)
	}
	return nil
}

func (f *fakeArrangementLive) clips(track int) []arrClip { return f.touching(track, 0, 1e12) }

func noSleep(context.Context, time.Duration) error { return nil }

// Intro for two bars, then the Hook for eight.
func testSong() []SongSection {
	return []SongSection{{SceneIndex: 1, Bars: 2}, {SceneIndex: 0, Bars: 8, Name: "Hook 1"}}
}

func TestWriteArrangementFillsEverySectionWithItsClips(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	f.selectedTrack = 1
	got, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: testSong()})
	if err != nil {
		t.Fatalf("writeArrangement() error = %v", err)
	}
	// Drums: two one-bar intro clips, then four two-bar hook clips. 808: two four-bar clips from bar 3.
	wantDrums := []arrClip{{"Drums intro", 0, 4}, {"Drums intro", 4, 8}, {"Drums A", 8, 16}, {"Drums A", 16, 24}, {"Drums A", 24, 32}, {"Drums A", 32, 40}}
	if !reflect.DeepEqual(f.clips(0), wantDrums) {
		t.Errorf("drums = %v, want %v", f.clips(0), wantDrums)
	}
	if want := []arrClip{{"808 A", 8, 24}, {"808 A", 24, 40}}; !reflect.DeepEqual(f.clips(1), want) {
		t.Errorf("808 = %v, want %v", f.clips(1), want)
	}
	if len(f.clips(2)) != 0 {
		t.Errorf("vox = %v; the song has nothing for that track", f.clips(2))
	}
	// The sections show on a track of their own, named after the scene unless named.
	if len(f.trackNames) != 4 || f.trackNames[3] != "Sections" || f.selectedTrack != 1 {
		t.Fatalf("tracks = %v, selected = %d; want a Sections track at the end and the selection back on 1", f.trackNames, f.selectedTrack)
	}
	if want := []arrClip{{"Intro", 0, 8}, {"Hook 1", 8, 40}}; !reflect.DeepEqual(f.clips(3), want) {
		t.Errorf("sections = %v, want %v", f.clips(3), want)
	}
	if len(f.lengths) != 3 {
		t.Errorf("session clips = %v; the scratch clips of the Sections track should be gone", f.lengths)
	}

	if got.StartBar != 1 || got.EndBar != 10 || got.TotalBars != 10 || got.DurationSec != 20 || got.ClipsPlaced != 8 || !got.Verified {
		t.Errorf("got = %+v, want bars 1-10, 20 s, 8 clips placed, verified", got)
	}
	wantSections := []WrittenSection{{Name: "Intro", SceneIndex: 1, StartBar: 1, Bars: 2, ClipsPlaced: 2}, {Name: "Hook 1", SceneIndex: 0, StartBar: 3, Bars: 8, ClipsPlaced: 6}}
	if !reflect.DeepEqual(got.Sections, wantSections) || !reflect.DeepEqual(got.TracksWritten, []int{0, 1}) {
		t.Errorf("sections = %+v, tracks = %v", got.Sections, got.TracksWritten)
	}
}

func TestWriteArrangementRefusesASectionItsClipsDoNotFill(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	_, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: []SongSection{{SceneIndex: 0, Bars: 6}}})
	var actionableErr *ActionableError
	if !errors.As(err, &actionableErr) || actionableErr.Code != "section_not_multiple_of_clip" {
		t.Fatalf("error = %v, want section_not_multiple_of_clip", err)
	}
	// Six bars hold three two-bar drum clips, but not a whole number of four-bar 808 clips.
	if !strings.Contains(actionableErr.Message, "808 A") || strings.Contains(actionableErr.Message, "Drums A") {
		t.Errorf("message = %q; it should name the 808 clip and only that", actionableErr.Message)
	}
	if len(f.sent) != 0 {
		t.Errorf("Live was touched: %v", f.sent)
	}
}

func TestWriteArrangementNeverWritesOverWhatIsThereUnlessTold(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	f.arrangement[0] = []arrClip{{"old drums", 4, 8}}
	f.arrangement[2] = []arrClip{{"Vocal take", 0, 64}} // a track the song does not use
	_, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: testSong()})
	var actionableErr *ActionableError
	if !errors.As(err, &actionableErr) || actionableErr.Code != "arrangement_occupied" || !strings.Contains(actionableErr.Message, "old drums") {
		t.Fatalf("error = %v, want arrangement_occupied naming the clip in the way", err)
	}
	if len(f.sent) != 0 {
		t.Errorf("Live was touched: %v", f.sent)
	}

	got, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: testSong(), Overwrite: true})
	if err != nil {
		t.Fatalf("with overwrite: error = %v", err)
	}
	if clips := f.clips(0); len(clips) != 6 || clips[1].name != "Drums intro" {
		t.Errorf("drums = %v; the old clip should have made way", clips)
	}
	if !reflect.DeepEqual(f.clips(2), []arrClip{{"Vocal take", 0, 64}}) {
		t.Errorf("vox = %v; the song does not use that track, so nothing on it may go", f.clips(2))
	}
	if got.ClipsReplaced != 1 {
		t.Errorf("clips_replaced = %d, want 1", got.ClipsReplaced)
	}
}

func TestWriteArrangementRewritesASongWithoutLeavingTheOldOneBehind(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	c := live.New(f)
	if _, err := writeArrangement(context.Background(), c, noSleep, WriteArrangementInput{Sections: testSong()}); err != nil {
		t.Fatal(err)
	}
	// The same ten bars, now Intro all the way: the 808 has nothing to play any more.
	if _, err := writeArrangement(context.Background(), c, noSleep, WriteArrangementInput{Sections: []SongSection{{SceneIndex: 1, Bars: 10}}, Overwrite: true}); err != nil {
		t.Fatalf("rewrite: error = %v", err)
	}
	if len(f.clips(1)) != 0 {
		t.Errorf("808 = %v; the first version's clips should be gone", f.clips(1))
	}
	if want := []arrClip{{"Intro", 0, 40}}; !reflect.DeepEqual(f.clips(3), want) || len(f.trackNames) != 4 {
		t.Errorf("sections = %v on tracks %v; want one Intro on the one Sections track", f.clips(3), f.trackNames)
	}
}

func TestWriteArrangementStartsWhereItIsTold(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	got, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: []SongSection{{SceneIndex: 1, Bars: 1}}, StartBar: 9})
	if err != nil {
		t.Fatal(err)
	}
	if want := []arrClip{{"Drums intro", 32, 36}}; !reflect.DeepEqual(f.clips(0), want) || got.StartBar != 9 || got.EndBar != 9 {
		t.Errorf("drums = %v, bars %d-%d; want one clip on bar 9", f.clips(0), got.StartBar, got.EndBar)
	}
}

func TestWriteArrangementTakesBackWhatItPlacedWhenItFails(t *testing.T) {
	t.Parallel()

	// Live drops two copies without a word. Only reading back can tell.
	f := newFakeArrangementLive()
	f.dropCopies = 2
	_, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: testSong()})
	var actionableErr *ActionableError
	if !errors.As(err, &actionableErr) || actionableErr.Code != "arrangement_not_as_planned" {
		t.Fatalf("error = %v, want arrangement_not_as_planned", err)
	}
	for track := range f.trackNames {
		if clips := f.clips(track); len(clips) != 0 {
			t.Errorf("track %d still has %v; the range was empty before and should be again", track, clips)
		}
	}

	f = newFakeArrangementLive()
	f.failSend = map[string]error{"/live/clip_slot/create_clip": errors.New("boom")}
	if _, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: testSong()}); err == nil {
		t.Fatal("expected the failed send to surface")
	}
	if len(f.clips(0)) != 0 || len(f.clips(1)) != 0 {
		t.Errorf("drums = %v, 808 = %v; want them taken back", f.clips(0), f.clips(1))
	}
}

func TestArrangementToolsNeedThePatch(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	f.patchMissing = true
	c := live.New(f)
	_, err := writeArrangement(context.Background(), c, noSleep, WriteArrangementInput{Sections: testSong()})
	var actionableErr *ActionableError
	if !errors.As(err, &actionableErr) || actionableErr.Code != "arrangement_patch_missing" || len(f.sent) != 0 {
		t.Errorf("write: error = %v, sent = %v; want arrangement_patch_missing and nothing sent", err, f.sent)
	}
	if _, err := getArrangement(context.Background(), c, GetArrangementInput{}); !errors.As(err, &actionableErr) || actionableErr.Code != "arrangement_patch_missing" {
		t.Errorf("read: error = %v, want arrangement_patch_missing", err)
	}
}

func TestGetArrangementReadsTheSongBack(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	c := live.New(f)
	if _, err := writeArrangement(context.Background(), c, noSleep, WriteArrangementInput{Sections: testSong()}); err != nil {
		t.Fatal(err)
	}
	f.arrangement[2] = []arrClip{{"Vocal take", 10, 30}}
	f.cues = []arrClip{{name: "2", start: 32}, {name: "1", start: 8}} // in the order they were made

	got, err := getArrangement(context.Background(), c, GetArrangementInput{})
	if err != nil {
		t.Fatalf("getArrangement() error = %v", err)
	}
	if got.TempoBPM != 120 || got.BeatsPerBar != 4 || got.EndBar != 10 {
		t.Errorf("tempo %v, %v beats per bar, end bar %v; want 120, 4, 10", got.TempoBPM, got.BeatsPerBar, got.EndBar)
	}
	wantSections := []ArrangementSpan{{Name: "Intro", StartBar: 1, Bars: 2}, {Name: "Hook 1", StartBar: 3, Bars: 8}}
	if !reflect.DeepEqual(got.Sections, wantSections) {
		t.Errorf("sections = %+v, want %+v", got.Sections, wantSections)
	}
	if want := []ArrangementLocator{{Name: "1", Bar: 3}, {Name: "2", Bar: 9}}; !reflect.DeepEqual(got.Locators, want) {
		t.Errorf("locators = %+v, want them in time order: %+v", got.Locators, want)
	}
	// Four hook clips in a row read as one line. The Sections track is not listed among the tracks.
	wantTracks := []ArrangementTrack{
		{TrackIndex: 0, Name: "Drums", Clips: []ArrangementSpan{{Name: "Drums intro", StartBar: 1, Bars: 1, Repeats: 2}, {Name: "Drums A", StartBar: 3, Bars: 2, Repeats: 4}}},
		{TrackIndex: 1, Name: "808", Clips: []ArrangementSpan{{Name: "808 A", StartBar: 3, Bars: 4, Repeats: 2}}},
		{TrackIndex: 2, Name: "Vox", Clips: []ArrangementSpan{{Name: "Vocal take", StartBar: 3.5, Bars: 5}}},
	}
	if !reflect.DeepEqual(got.Tracks, wantTracks) {
		t.Errorf("tracks = %+v\nwant     %+v", got.Tracks, wantTracks)
	}

	narrowed, err := getArrangement(context.Background(), c, GetArrangementInput{FromBar: 3, ToBar: 4, TrackIndices: []int{0}})
	if err != nil {
		t.Fatal(err)
	}
	if len(narrowed.Tracks) != 1 || len(narrowed.Tracks[0].Clips) != 1 || narrowed.Tracks[0].Clips[0].Name != "Drums A" || narrowed.Tracks[0].Clips[0].Repeats != 0 {
		t.Errorf("bars 3-4 of the drums = %+v, want the one hook clip that sits there", narrowed.Tracks)
	}
}

// Found on a real Live: a song rewritten shorter left the end of the longer
// version playing on behind it. The Sections track says how far that version went.
func TestWriteArrangementRewrittenShorterLeavesNoOldEnding(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	c := live.New(f)
	if _, err := writeArrangement(context.Background(), c, noSleep, WriteArrangementInput{Sections: testSong()}); err != nil {
		t.Fatal(err)
	}
	f.arrangement[0] = append(f.arrangement[0], arrClip{"Another sketch", 400, 408}) // far away, not part of the song

	// Without overwrite, the refusal already counts the old ending among what is in the way.
	_, err := writeArrangement(context.Background(), c, noSleep, WriteArrangementInput{Sections: testSong()[:1]})
	var actionableErr *ActionableError
	if !errors.As(err, &actionableErr) || actionableErr.Code != "arrangement_occupied" || !strings.Contains(actionableErr.Message, "808 A") {
		t.Fatalf("error = %v; want arrangement_occupied that lists the old version's 808 too", err)
	}

	got, err := writeArrangement(context.Background(), c, noSleep, WriteArrangementInput{Sections: testSong()[:1], Overwrite: true})
	if err != nil {
		t.Fatalf("rewrite: error = %v", err)
	}
	if want := []arrClip{{"Drums intro", 0, 4}, {"Drums intro", 4, 8}, {"Another sketch", 400, 408}}; !reflect.DeepEqual(f.clips(0), want) {
		t.Errorf("drums = %v, want %v", f.clips(0), want)
	}
	if len(f.clips(1)) != 0 || !reflect.DeepEqual(f.clips(3), []arrClip{{"Intro", 0, 8}}) {
		t.Errorf("808 = %v, sections = %v; want nothing left of the longer version", f.clips(1), f.clips(3))
	}
	if got.ClipsReplaced != 10 || !got.Verified {
		t.Errorf("clips_replaced = %d, verified = %v; want the 8 clips and 2 markers of the first version", got.ClipsReplaced, got.Verified)
	}
}

// Live 11 cannot cut an Arrangement clip, and deleting takes the whole clip. A
// clip that lies across the first or the last bar line of the song can therefore
// be neither kept nor removed: what the new copies do not cover would play on.
// That is refused before anything is touched, overwrite or not.
func TestWriteArrangementRefusesAClipThatLiesAcrossItsEdges(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		before   func(*fakeArrangementLive)
		input    WriteArrangementInput
		mentions string
	}{
		// Reported on the pull request: an eight-bar hook written from bar 1, the song rewritten from bar 2.
		"an old long clip across the new start": {
			before: func(f *fakeArrangementLive) {
				f.lengths[[2]int{1, 0}] = 32
				if _, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: []SongSection{{SceneIndex: 0, Bars: 8}}}); err != nil {
					t.Fatal(err)
				}
			},
			input:    WriteArrangementInput{Sections: []SongSection{{SceneIndex: 1, Bars: 1}}, StartBar: 2, Overwrite: true},
			mentions: "808 A",
		},
		"a clip that runs out over the end": {
			before:   func(f *fakeArrangementLive) { f.arrangement[0] = []arrClip{{"long take", 36, 48}} },
			input:    WriteArrangementInput{Sections: testSong(), Overwrite: true},
			mentions: "long take",
		},
	} {
		f := newFakeArrangementLive()
		tc.before(f)
		snapshot := fmt.Sprint(f.arrangement)
		f.sent = nil

		_, err := writeArrangement(context.Background(), live.New(f), noSleep, tc.input)
		var actionableErr *ActionableError
		if !errors.As(err, &actionableErr) || actionableErr.Code != "arrangement_clip_crosses_range" || !strings.Contains(actionableErr.Message, tc.mentions) {
			t.Errorf("%s: error = %v, want arrangement_clip_crosses_range naming %q", name, err, tc.mentions)
		}
		if len(f.sent) != 0 || fmt.Sprint(f.arrangement) != snapshot {
			t.Errorf("%s: Live was touched: %v", name, f.sent)
		}
	}
}

// What is read back has to be the plan and nothing else: a leftover piece of an
// older clip inside the song's stretch must not pass as verified.
func TestWriteArrangementVerifiesThatNothingElseIsLeftInItsStretch(t *testing.T) {
	t.Parallel()

	got := arrangement.Compare(
		[]live.ArrangementClip{{Name: "Drums A", Start: 0, End: 8}, {Name: "left over", Start: 8, End: 12}},
		[]live.ArrangementClip{{Start: 0, End: 8}})
	if got == "" {
		t.Error("a clip that is not in the plan went unnoticed")
	}
	if got := arrangement.Compare([]live.ArrangementClip{{Name: "Drums A", Start: 0, End: 8}}, []live.ArrangementClip{{Start: 0, End: 8}}); got != "" {
		t.Errorf("the plan itself is reported as a problem: %s", got)
	}
}
