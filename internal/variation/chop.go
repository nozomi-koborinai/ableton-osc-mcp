package variation

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/notation"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timesignature"
)

// The draft is generated without asking Live, so it is written in 4/4 and says so.
const chopSigNum, chopSigDen = 4, 4

func chopGridBeats(grid string) (float64, bool) {
	switch grid {
	case "1/4":
		return 1.0, true
	case "1/8":
		return 0.5, true
	case "1/16":
		return 0.25, true
	case "1/32":
		return 0.125, true
	default:
		return 0, false
	}
}

// ChopRequest configures rhythmic slice-rearrangement MIDI draft generation.
type ChopRequest struct {
	NumSlices int
	BaseNote  *int
	Bars      *int
	Grid      string
	Density   *float64
	AvoidCopy *bool
	Seed      *int64
}

// ChopResult is the generated chop draft in both clip notation and structured notes.
type ChopResult struct {
	Notation    string
	Notes       []live.Note
	Grid        string
	Bars        int
	StepBeats   float64
	LengthBeats float64
	Seed        int64
	Note        string
	NextStep    string
}

// GenerateChopDraft builds a rhythmic rearrangement of slice triggers without
// reproducing the source's sequential slice order when AvoidCopy is enabled.
func GenerateChopDraft(req ChopRequest) (ChopResult, error) {
	if req.NumSlices < 1 || req.NumSlices > 128 {
		return ChopResult{}, errors.New("num_slices must be 1..128")
	}
	baseNote := 36
	if req.BaseNote != nil {
		baseNote = *req.BaseNote
	}
	if baseNote < 0 || baseNote > 127 {
		return ChopResult{}, errors.New("base_note must be 0..127")
	}
	if baseNote+req.NumSlices-1 > 127 {
		return ChopResult{}, fmt.Errorf("base_note %d + %d slices exceeds MIDI note 127; lower base_note or reduce num_slices", baseNote, req.NumSlices)
	}

	bars := 1
	if req.Bars != nil {
		bars = *req.Bars
	}
	if bars < 1 || bars > 16 {
		return ChopResult{}, errors.New("bars must be 1..16")
	}

	grid := req.Grid
	if grid == "" {
		grid = "1/16"
	}
	stepBeats, ok := chopGridBeats(grid)
	if !ok {
		return ChopResult{}, fmt.Errorf("invalid grid %q; use 1/4, 1/8, 1/16, or 1/32", grid)
	}

	density := 0.5
	if req.Density != nil {
		density = *req.Density
	}
	if density < 0.05 {
		density = 0.05
	}
	if density > 1 {
		density = 1
	}

	avoidCopy := true
	if req.AvoidCopy != nil {
		avoidCopy = *req.AvoidCopy
	}

	seed := time.Now().UnixNano()
	if req.Seed != nil {
		seed = *req.Seed
	}
	rng := rand.New(rand.NewSource(seed)) //nolint:gosec // musical draft, not security-sensitive

	beatsPerBar, err := timesignature.BeatsPerBar(chopSigNum, chopSigDen)
	if err != nil {
		return ChopResult{}, err
	}
	lengthBeats := float64(bars) * beatsPerBar
	steps := int(math.Round(lengthBeats / stepBeats))
	stepsPerBeat := int(math.Round(1.0 / stepBeats))
	if stepsPerBeat < 1 {
		stepsPerBeat = 1
	}

	notes := make([]live.Note, 0, steps)
	prevSlice := -1
	for step := 0; step < steps; step++ {
		if rng.Float64() > density {
			continue
		}
		slice := pickChopSlice(rng, req.NumSlices, avoidCopy, prevSlice)
		start := round4(float64(step) * stepBeats)
		notes = append(notes, live.Note{
			Pitch:     baseNote + slice,
			StartTime: start,
			Duration:  stepBeats,
			Velocity:  chopVelocity(rng, step, stepsPerBeat),
		})
		prevSlice = slice
	}

	if len(notes) == 0 {
		slice := rng.Intn(req.NumSlices)
		notes = append(notes, live.Note{
			Pitch:     baseNote + slice,
			StartTime: 0,
			Duration:  stepBeats,
			Velocity:  chopVelocity(rng, 0, stepsPerBeat),
		})
	}

	draft := notation.Clip{
		Name:   fmt.Sprintf("Chop %s %dbar", grid, bars),
		Bars:   bars,
		SigNum: chopSigNum,
		SigDen: chopSigDen,
		Notes:  make([]notation.Note, 0, len(notes)),
	}
	for _, n := range notes {
		draft.Notes = append(draft.Notes, notation.Note{
			Pitch:     n.Pitch,
			StartTime: n.StartTime,
			Duration:  n.Duration,
			Velocity:  n.Velocity,
			Mute:      n.Mute,
		})
	}
	draftText, err := notation.Format(draft)
	if err != nil {
		return ChopResult{}, err
	}

	return ChopResult{
		Notation:    draftText,
		Notes:       notes,
		Grid:        grid,
		Bars:        bars,
		StepBeats:   stepBeats,
		LengthBeats: lengthBeats,
		Seed:        seed,
		Note:        "Placement suggestion only: a rearrangement of slice triggers, not a transcription of the source. Review/edit before applying.",
		NextStep:    fmt.Sprintf("Pass `notation` to ableton_clip_write with an empty rev to create a %.0f-beat clip from this draft. Reuse the same seed to reproduce it.", lengthBeats),
	}, nil
}

func pickChopSlice(rng *rand.Rand, n int, avoidCopy bool, prev int) int {
	if n == 1 {
		return 0
	}
	if !avoidCopy {
		return rng.Intn(n)
	}
	for tries := 0; tries < 8; tries++ {
		s := rng.Intn(n)
		if s == prev {
			continue
		}
		if prev >= 0 && s == prev+1 {
			continue
		}
		return s
	}
	s := rng.Intn(n)
	if s == prev {
		s = (s + 1) % n
	}
	return s
}

func chopVelocity(rng *rand.Rand, step, stepsPerBeat int) int {
	v := 92 + rng.Intn(16)
	if stepsPerBeat > 0 && step%stepsPerBeat == 0 {
		v += 12
	}
	if v > 127 {
		v = 127
	}
	return v
}

func round4(v float64) float64 {
	return math.Round(v*10000) / 10000
}
