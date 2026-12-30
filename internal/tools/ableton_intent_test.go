package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/intent"
)

func TestResolveParamIndex(t *testing.T) {
	names := []string{"Device On", "Frequency", "Filter Type", "Dry/Wet"}
	cases := []struct {
		q      string
		want   int
		wantOK bool
	}{
		{"Frequency", 1, true},    // exact
		{"frequency", 1, true},    // case-insensitive
		{"freq", 1, true},         // substring
		{"filter", 2, true},       // substring
		{"2", 2, true},            // numeric index
		{"dry/wet", 3, true},      // ci with slash
		{"nonexistent", 0, false}, // no match
		{"9", 0, false},           // out of range index
		{"", 0, false},            // empty
	}
	for _, c := range cases {
		got, ok := intent.ResolveParamIndex(names, c.q)
		if ok != c.wantOK || (ok && got != c.want) {
			t.Errorf("ResolveParamIndex(%q) = (%d,%v), want (%d,%v)", c.q, got, ok, c.want, c.wantOK)
		}
	}
}

func TestIntentStoreRoundTripAndErrors(t *testing.T) {
	store, err := intent.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	path, err := store.Save(intent.Intent{
		Name: "hp-clean",
		Settings: []intent.Setting{
			{Param: "Filter Type", Value: "HP"},
			{Param: "Frequency", Value: "180 Hz"},
		},
	})
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if filepath.Base(path) != "hp-clean.json" {
		t.Errorf("saved base = %q", filepath.Base(path))
	}
	got, err := store.Load("hp-clean")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Name != "hp-clean" || len(got.Settings) != 2 {
		t.Fatalf("round trip = %+v", got)
	}
	if got.Settings[1].Param != "Frequency" || got.Settings[1].Value != "180 Hz" {
		t.Errorf("settings not preserved: %+v", got.Settings)
	}
	if _, err := store.Load("nope"); err == nil {
		t.Fatal("expected error for missing intent")
	}
	badPath := filepath.Join(store.Dir(), "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"version":99,"name":"x","settings":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load("bad"); err == nil {
		t.Fatal("expected error for unsupported version")
	}
}
