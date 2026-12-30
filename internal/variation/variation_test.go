package variation

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestHumanizeAndSwing(t *testing.T) {
	t.Parallel()

	notes := []live.Note{
		{Pitch: 36, StartTime: 0.0, Duration: 0.25, Velocity: 100},
		{Pitch: 42, StartTime: 0.5, Duration: 0.25, Velocity: 90},
	}
	rng := rand.New(rand.NewSource(42))
	got := Humanize(notes, HumanizeOptions{
		TimingAmount:   0.02,
		VelocityAmount: 10,
		Swing:          0.3,
		Strength:       1.0,
		Seed:           42,
	}, rng, 4.0)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[1].StartTime <= 0.5 {
		t.Errorf("offbeat eighth did not swing forward: %v", got[1].StartTime)
	}
	if CountChangedNotes(notes, got) == 0 {
		t.Error("expected humanize to modify notes")
	}
}

func TestVaryBassNotes(t *testing.T) {
	t.Parallel()

	notes := []live.Note{
		{Pitch: 36, StartTime: 0, Duration: 1.0, Velocity: 100},
		{Pitch: 120, StartTime: 1, Duration: 0.5, Velocity: 100},
	}
	up, changed, skipped := VaryBassNotes(notes, 4, "octave_up", 0.6, 1, rand.New(rand.NewSource(1)))
	if changed != 1 || skipped != 1 || up[0].Pitch != 48 || up[1].Pitch != 120 {
		t.Errorf("octave_up = (%+v, changed=%d, skipped=%d)", up, changed, skipped)
	}

	stac, changed, _ := VaryBassNotes(notes, 4, "staccato", 1.0, 1, rand.New(rand.NewSource(1)))
	if changed != 2 || stac[0].Duration >= 1.0 {
		t.Errorf("staccato = (%+v, changed=%d)", stac, changed)
	}
}

func TestShiftVelocities(t *testing.T) {
	t.Parallel()

	notes := []live.Note{{Pitch: 60, Velocity: 120}, {Pitch: 64, Velocity: 10}}
	lifted, changed := ShiftVelocities(notes, 15)
	if changed != 2 || lifted[0].Velocity != 127 || lifted[1].Velocity != 25 {
		t.Errorf("lifted = (%+v, %d)", lifted, changed)
	}
}

func TestGenerateChopDraftAndDrumPattern(t *testing.T) {
	t.Parallel()

	seed := int64(7)
	bars := 2
	draft, err := GenerateChopDraft(ChopRequest{NumSlices: 8, Bars: &bars, Grid: "1/16", Seed: &seed})
	if err != nil {
		t.Fatalf("GenerateChopDraft() error = %v", err)
	}
	if len(draft.Notes) == 0 || !strings.Contains(draft.Notation, "Chop 1/16 2bar") {
		t.Errorf("unexpected draft: %+v", draft)
	}

	pat, err := BuildDrumPattern("basic_backbeat", 16)
	if err != nil || len(pat) == 0 {
		t.Fatalf("BuildDrumPattern() = (%d notes, %v)", len(pat), err)
	}
	if _, err := BuildDrumPattern("unknown", 16); err == nil {
		t.Error("expected error for unknown drum pattern")
	}
}
