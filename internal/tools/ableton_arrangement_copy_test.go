package tools

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestWriteArrangementDeletesNothingWhenItCannotCopy(t *testing.T) {
	t.Parallel()

	for code, setup := range map[string]func(*fakeArrangementLive){
		"arrangement_patch_missing": func(f *fakeArrangementLive) { f.copyMissing = true },
		"arrangement_copy_refused":  func(f *fakeArrangementLive) { f.refuseCheck = true },
	} {
		for _, overwrite := range []bool{false, true} {
			f := newFakeArrangementLive()
			old := []arrClip{{"old drums", 4, 8}}
			f.arrangement[0] = append([]arrClip(nil), old...)
			setup(f)

			_, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: testSong(), Overwrite: overwrite})
			var actionableErr *ActionableError
			if !errors.As(err, &actionableErr) || actionableErr.Code != code {
				t.Errorf("overwrite=%v: error = %v, want %s", overwrite, err, code)
			}
			if len(f.sent) != 0 || !reflect.DeepEqual(f.clips(0), old) {
				t.Errorf("%s overwrite=%v: Live was touched: sent %v, drums %v", code, overwrite, f.sent, f.clips(0))
			}
		}
	}
}

func TestWriteArrangementTakesBackWhenLiveRefusesACopy(t *testing.T) {
	t.Parallel()

	// The song has eight copies; the ninth is the first section marker.
	for name, after := range map[string]int{"a clip": 3, "a marker": 8} {
		f := newFakeArrangementLive()
		f.failCopyAfter = after
		_, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: testSong()})
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("%s: error = %v, want Live's reason", name, err)
		}
		for track := range f.trackNames {
			if clips := f.clips(track); len(clips) != 0 {
				t.Errorf("%s: track %d still has %v", name, track, clips)
			}
		}
		if len(f.lengths) != 3 {
			t.Errorf("%s: session clips = %v; no scratch clip may stay", name, f.lengths)
		}
	}
}

func TestWriteArrangementCopiesALongSongInSeveralRequests(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	var sections []SongSection
	for i := 0; i < 4; i++ {
		sections = append(sections, SongSection{SceneIndex: 1, Bars: 64})
	}
	got, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: sections})
	if err != nil {
		t.Fatal(err)
	}
	if got.ClipsPlaced != 256 || !got.Verified || len(f.clips(0)) != 256 {
		t.Errorf("placed %d, verified %v, %d clips on the track; want 256", got.ClipsPlaced, got.Verified, len(f.clips(0)))
	}
}

func TestWriteArrangementDeletesNothingWhenTheSectionsTrackIsFrozen(t *testing.T) {
	t.Parallel()

	f := newFakeArrangementLive()
	f.trackNames = append(f.trackNames, "Sections")
	f.frozen = map[int]bool{3: true}
	old := []arrClip{{"old drums", 4, 8}}
	f.arrangement[0] = append([]arrClip(nil), old...)

	_, err := writeArrangement(context.Background(), live.New(f), noSleep, WriteArrangementInput{Sections: testSong(), Overwrite: true})
	var actionableErr *ActionableError
	if !errors.As(err, &actionableErr) || actionableErr.Code != "arrangement_copy_refused" || !strings.Contains(actionableErr.Message, "track 3") {
		t.Fatalf("error = %v, want arrangement_copy_refused naming track 3", err)
	}
	if len(f.sent) != 0 || !reflect.DeepEqual(f.clips(0), old) {
		t.Errorf("Live was touched: sent %v, drums %v", f.sent, f.clips(0))
	}
}
