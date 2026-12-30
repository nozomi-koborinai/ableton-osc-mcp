package intent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveParamIndex(t *testing.T) {
	t.Parallel()

	names := []string{"Device On", "Frequency", "Filter Type", "Dry/Wet"}
	cases := []struct {
		q      string
		want   int
		wantOK bool
	}{
		{"Frequency", 1, true},
		{"frequency", 1, true},
		{"freq", 1, true},
		{"filter", 2, true},
		{"2", 2, true},
		{"dry/wet", 3, true},
		{"nonexistent", 0, false},
		{"9", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, ok := ResolveParamIndex(names, c.q)
		if ok != c.wantOK || (ok && got != c.want) {
			t.Errorf("ResolveParamIndex(%q) = (%d,%v), want (%d,%v)", c.q, got, ok, c.want, c.wantOK)
		}
	}
}

func TestStoreSaveLoadList(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "intents")
	store, err := NewStore(dir)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}

	// Empty / missing dir lists cleanly.
	names, err := store.List()
	if err != nil || len(names) != 0 {
		t.Fatalf("List(empty) = (%v, %v), want ([], nil)", names, err)
	}

	path, err := store.Save(Intent{
		Name: "hp-clean",
		Settings: []Setting{
			{Param: "Filter Type", Value: "HP"},
			{Param: "Frequency", Value: "180 Hz"},
		},
	})
	if err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if filepath.Dir(path) != dir {
		t.Errorf("saved path %q not in %q", path, dir)
	}

	got, err := store.Load("hp-clean")
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got.Name != "hp-clean" || got.Version != currentVersion || len(got.Settings) != 2 || got.SavedAt.IsZero() {
		t.Fatalf("Load() = %+v", got)
	}
	if got.Settings[1].Param != "Frequency" || got.Settings[1].Value != "180 Hz" {
		t.Errorf("settings not preserved: %+v", got.Settings)
	}

	if _, err := store.Save(Intent{Name: "alpha", Settings: []Setting{{Param: "0", Value: "On"}}}); err != nil {
		t.Fatalf("Save(alpha) error = %v", err)
	}
	names, err = store.List()
	if err != nil {
		t.Fatalf("List() error = %v", err)
	}
	if len(names) != 2 || names[0] != "alpha" || names[1] != "hp-clean" {
		t.Errorf("List() = %v, want [alpha hp-clean]", names)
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

	if _, err := store.Load("missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Load(missing) error = %v, want ErrNotFound", err)
	}
	if _, err := store.Path("   "); err == nil {
		t.Error("Path(blank) should fail")
	}
	if _, err := store.Path(".."); err == nil {
		t.Error("Path(..) should fail")
	}

	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"version":99,"name":"bad","settings":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load("bad"); err == nil {
		t.Error("Load(bad version) should fail")
	}
}
