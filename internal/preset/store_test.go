package preset

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreSaveLoadList(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "slice-presets")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	names, err := store.List()
	if err != nil || len(names) != 0 {
		t.Fatalf("List(empty) = (%v, %v), want ([], nil)", names, err)
	}

	savedAt := time.Date(2026, time.July, 18, 12, 0, 0, 0, time.UTC)
	path, err := store.Save(SlicePreset{
		Name:                "chop",
		SampleRate:          44100,
		SampleLength:        88200,
		PlaybackMode:        2,
		SlicingStyle:        3,
		SlicingBeatDivision: -1,
		Slices:              []int{0, 22050, 44100},
		SavedAt:             savedAt,
	})
	if err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if filepath.Dir(path) != dir {
		t.Errorf("saved path %q not in %q", path, dir)
	}

	got, err := store.Load("chop")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Version != currentVersion || got.SampleLength != 88200 || len(got.Slices) != 3 || got.Slices[2] != 44100 {
		t.Errorf("Load() mismatch: %+v", got)
	}
	if got.PlaybackMode != 2 || got.SlicingStyle != 3 || !got.SavedAt.Equal(savedAt) {
		t.Errorf("Load() metadata mismatch: %+v", got)
	}

	if _, err := store.Save(SlicePreset{Name: "alpha", Slices: []int{0}}); err != nil {
		t.Fatal(err)
	}
	names, err = store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(names) != 2 || names[0] != "alpha" || names[1] != "chop" {
		t.Errorf("List() = %v, want [alpha chop]", names)
	}
}

func TestStoreErrors(t *testing.T) {
	t.Parallel()

	if _, err := NewStore(""); err == nil {
		t.Error("NewStore(\"\") should fail")
	}

	dir := t.TempDir()
	store, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.Load("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Load(missing) error = %v, want ErrNotFound", err)
	}
	if _, err := store.Path("   "); err == nil {
		t.Error("Path(blank) should fail")
	}
	if _, err := store.Path(".."); err == nil {
		t.Error("Path(..) should fail")
	}

	badPath := filepath.Join(dir, "old.json")
	if err := os.WriteFile(badPath, []byte(`{"version":999,"name":"old","slices":[0]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load("old"); err == nil {
		t.Error("Load(bad version) should fail")
	}
}
