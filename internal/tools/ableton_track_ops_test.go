package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

// fakeTrackClient simulates the OSC calls used by duplicateTrackForProcessing.
type fakeTrackClient struct {
	trackName          string
	tracks             int
	duplicateAddsTrack bool
	sentNames          map[int]string
	duplicatedFrom     int
}

func newFakeTrackClient(name string, tracks int) *fakeTrackClient {
	return &fakeTrackClient{
		trackName:          name,
		tracks:             tracks,
		duplicateAddsTrack: true,
		sentNames:          map[int]string{},
		duplicatedFrom:     -1,
	}
}

func (f *fakeTrackClient) Send(_ context.Context, address string, args ...any) error {
	switch address {
	case "/live/song/duplicate_track":
		f.duplicatedFrom = int(args[0].(int32))
		if f.duplicateAddsTrack {
			f.tracks++
		}
	case "/live/track/set/name":
		f.sentNames[int(args[0].(int32))] = args[1].(string)
	}
	return nil
}

func (f *fakeTrackClient) Query(_ context.Context, address string, args ...any) ([]any, error) {
	switch address {
	case "/live/track/get/name":
		return []any{args[0], f.trackName}, nil
	case "/live/song/get/num_tracks":
		return []any{int32(f.tracks)}, nil
	}
	return nil, nil
}

func TestDuplicateTrackDefaults(t *testing.T) {
	f := newFakeTrackClient("Piano", 7)
	out, err := duplicateTrackForProcessing(context.Background(), live.New(f), TrackManageInput{
		Action:     "duplicate_for_processing",
		TrackIndex: 3,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.DryIndex == nil || *out.DryIndex != 3 || out.WetIndex == nil || *out.WetIndex != 4 {
		t.Errorf("indices = dry %v / wet %v, want 3/4", out.DryIndex, out.WetIndex)
	}
	if out.WetName != "Piano wet" {
		t.Errorf("wet name = %q, want 'Piano wet'", out.WetName)
	}
	if out.DryName != "Piano" {
		t.Errorf("dry name = %q, want unchanged 'Piano'", out.DryName)
	}
	if f.sentNames[4] != "Piano wet" {
		t.Errorf("wet track not renamed: %v", f.sentNames)
	}
	if _, renamed := f.sentNames[3]; renamed {
		t.Error("dry track should not be renamed without dry_suffix")
	}
}

func TestDuplicateTrackWithDrySuffixAndCustomWet(t *testing.T) {
	f := newFakeTrackClient("Chop", 5)
	out, err := duplicateTrackForProcessing(context.Background(), live.New(f), TrackManageInput{
		Action:     "duplicate_for_processing",
		TrackIndex: 1,
		Name:       "Chop FX",
		DrySuffix:  " dry",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.WetName != "Chop FX" || f.sentNames[2] != "Chop FX" {
		t.Errorf("custom wet name not applied: out=%q sent=%v", out.WetName, f.sentNames)
	}
	if out.DryName != "Chop dry" || f.sentNames[1] != "Chop dry" {
		t.Errorf("dry suffix not applied: out=%q sent=%v", out.DryName, f.sentNames)
	}
}

func TestDuplicateTrackNoAddFails(t *testing.T) {
	f := newFakeTrackClient("Piano", 7)
	f.duplicateAddsTrack = false
	_, err := duplicateTrackForProcessing(context.Background(), live.New(f), TrackManageInput{
		Action:     "duplicate_for_processing",
		TrackIndex: 3,
	})
	if err == nil {
		t.Fatal("expected error when duplicate does not add a track")
	}
	if !strings.Contains(err.Error(), "did not add") {
		t.Errorf("error should explain the failure: %v", err)
	}
}

func TestDuplicateTrackOutOfRange(t *testing.T) {
	f := newFakeTrackClient("Piano", 4)
	if _, err := duplicateTrackForProcessing(context.Background(), live.New(f), TrackManageInput{
		Action:     "duplicate_for_processing",
		TrackIndex: 9,
	}); err == nil {
		t.Fatal("expected out-of-range error")
	}
}
