package variation

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

type clipLengthStub struct {
	res []any
	err error
}

func (s *clipLengthStub) Query(_ context.Context, _ string, _ ...any) ([]any, error) {
	return s.res, s.err
}

func (s *clipLengthStub) Send(_ context.Context, _ string, _ ...any) error { return nil }

func TestQueryClipLength(t *testing.T) {
	tests := []struct {
		name string
		stub *clipLengthStub
		want float64
	}{
		{"normal_reply", &clipLengthStub{res: []any{0, 0, 16.0}}, 16},
		{"query_failed", &clipLengthStub{err: errors.New("no reply")}, 0},
		{"empty_reply", &clipLengthStub{res: []any{}}, 0},
		{"not_a_number", &clipLengthStub{res: []any{0, 0, "x"}}, 0},
		{"zero_length", &clipLengthStub{res: []any{0, 0, 0.0}}, 0},
		{"negative_length", &clipLengthStub{res: []any{0, 0, -4.0}}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := QueryClipLength(context.Background(), live.New(tt.stub), 0, 0); got != tt.want {
				t.Errorf("QueryClipLength() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHumanizeIsDeterministicWithSeed(t *testing.T) {
	t.Parallel()

	notes := []live.Note{
		{Pitch: 36, StartTime: 0, Duration: 0.25, Velocity: 100},
		{Pitch: 38, StartTime: 1, Duration: 0.25, Velocity: 100},
		{Pitch: 42, StartTime: 0.5, Duration: 0.125, Velocity: 80},
	}
	opts := HumanizeOptions{
		TimingAmount:   0.03,
		VelocityAmount: 12,
		Swing:          0.4,
		Strength:       0.8,
		Seed:           42,
	}

	a := Humanize(notes, opts, rand.New(rand.NewSource(opts.Seed)), 0)
	b := Humanize(notes, opts, rand.New(rand.NewSource(opts.Seed)), 0)
	if len(a) != len(b) {
		t.Fatalf("len mismatch: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("note[%d] differs: %#v vs %#v", i, a[i], b[i])
		}
	}
}

func TestHumanizeAppliesSwingAndBounds(t *testing.T) {
	t.Parallel()

	notes := []live.Note{
		{Pitch: 42, StartTime: 0.5, Duration: 0.125, Velocity: 80},
		{Pitch: 36, StartTime: 0, Duration: 0.25, Velocity: 1},
	}
	opts := HumanizeOptions{
		TimingAmount:   0,
		VelocityAmount: 40,
		Swing:          1,
		Strength:       1,
		Seed:           7,
	}
	got := Humanize(notes, opts, rand.New(rand.NewSource(opts.Seed)), 0)

	if math.Abs(got[0].StartTime-ApplyEighthSwing(0.5, 1)) > 1e-9 {
		t.Errorf("offbeat start = %v, want swung value", got[0].StartTime)
	}
	if got[1].StartTime != 0 {
		t.Errorf("onbeat start = %v, want 0", got[1].StartTime)
	}
	for _, n := range got {
		if n.Velocity < 1 || n.Velocity > 127 {
			t.Errorf("velocity out of range: %d", n.Velocity)
		}
	}
}

func TestApplyEighthSwing(t *testing.T) {
	t.Parallel()

	if got := ApplyEighthSwing(0, 1); got != 0 {
		t.Errorf("onbeat swing = %v, want 0", got)
	}
	want := 0.5 + 0.5/3
	if got := ApplyEighthSwing(0.5, 1); math.Abs(got-want) > 1e-9 {
		t.Errorf("offbeat swing = %v, want %v", got, want)
	}
}

func TestHumanizeClampsToClipLength(t *testing.T) {
	t.Parallel()

	notes := []live.Note{
		{Pitch: 42, StartTime: 3.98, Duration: 0.125, Velocity: 80},
	}
	opts := HumanizeOptions{
		TimingAmount:   0.08,
		VelocityAmount: 0,
		Strength:       1,
		Seed:           1,
	}
	got := Humanize(notes, opts, rand.New(rand.NewSource(opts.Seed)), 4.0)
	if got[0].StartTime >= 4.0 {
		t.Errorf("start = %v, want < clip length 4.0", got[0].StartTime)
	}
	if got[0].StartTime < 0 {
		t.Errorf("start = %v, want >= 0", got[0].StartTime)
	}
}
