package tools

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/preset"
)

func TestSlicePresetStoreRoundTripAndErrors(t *testing.T) {
	store, err := preset.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	in := preset.SlicePreset{
		Name:                "chop",
		SampleRate:          44100,
		SampleLength:        88200,
		PlaybackMode:        2,
		SlicingStyle:        3,
		SlicingBeatDivision: -1,
		Slices:              []int{0, 22050, 44100},
		SavedAt:             time.Now().UTC().Truncate(time.Second),
	}
	if _, err := store.Save(in); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Load("chop")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.SampleLength != in.SampleLength || len(got.Slices) != 3 || got.Slices[2] != 44100 {
		t.Errorf("round trip mismatch: %+v", got)
	}
	if got.PlaybackMode != 2 || got.SlicingStyle != 3 {
		t.Errorf("modes mismatch: playback=%d style=%d", got.PlaybackMode, got.SlicingStyle)
	}
	if _, err := store.Load("nope"); err == nil {
		t.Fatal("expected error for missing preset")
	}
	badPath := filepath.Join(store.Dir(), "old.json")
	if err := os.WriteFile(badPath, []byte(`{"version":999,"slices":[0]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load("old"); err == nil {
		t.Fatal("expected unsupported version error")
	}
}

func TestSliceStartSamples(t *testing.T) {
	slices := []SimplerSlice{{StartSample: 0}, {StartSample: 100}, {StartSample: 250}}
	got := sliceStartSamples(slices)
	if len(got) != 3 || got[1] != 100 || got[2] != 250 {
		t.Errorf("sliceStartSamples = %v", got)
	}
}

func TestDerefIntOr(t *testing.T) {
	v := 7
	if got := derefIntOr(&v, 3); got != 7 {
		t.Errorf("derefIntOr(&7,3) = %d, want 7", got)
	}
	if got := derefIntOr(nil, 3); got != 3 {
		t.Errorf("derefIntOr(nil,3) = %d, want 3", got)
	}
}
