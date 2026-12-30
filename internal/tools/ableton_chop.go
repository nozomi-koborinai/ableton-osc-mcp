package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/variation"
)

type ChopDraftInput struct {
	NumSlices int      `json:"num_slices" jsonschema:"Number of available slices/pads to arrange" schema:"minimum=1,maximum=128"`
	BaseNote  *int     `json:"base_note,omitempty" jsonschema:"MIDI note for slice 0 (default 36 = C1)" schema:"minimum=0,maximum=127"`
	Bars      *int     `json:"bars,omitempty" jsonschema:"Pattern length in bars (default 1)" schema:"minimum=1,maximum=16"`
	Grid      string   `json:"grid,omitempty" jsonschema:"Step grid: 1/4, 1/8, 1/16 (default), or 1/32"`
	Density   *float64 `json:"density,omitempty" jsonschema:"Fraction of steps that get a hit, 0..1 (default 0.5)"`
	AvoidCopy *bool    `json:"avoid_copy,omitempty" jsonschema:"Avoid reproducing the source's original slice order (default true)"`
	Seed      *int64   `json:"seed,omitempty" jsonschema:"Random seed for a reproducible draft"`
}

type ChopDraftOutput struct {
	// Notation is the draft as clip notation, ready to hand to ableton_clip_write.
	// Notes carries the same thing as structured values for anything that would
	// rather read fields than parse text.
	Notation    string     `json:"notation"`
	Notes       []MidiNote `json:"notes"`
	Grid        string     `json:"grid"`
	Bars        int        `json:"bars"`
	StepBeats   float64    `json:"step_beats"`
	LengthBeats float64    `json:"length_beats"`
	Seed        int64      `json:"seed"`
	Note        string     `json:"note"`
	NextStep    string     `json:"next_step"`
}

func newAbletonChopDraft() mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ChopDraftInput, ChopDraftOutput]{
		Name:        "ableton_chop_draft",
		Description: "Generate a MIDI draft that arranges chop slices into a rhythmic pattern WITHOUT reproducing the source's original order (avoid_copy). This is a placement suggestion for slices/pads (e.g. a Simpler in Slice mode or a Drum Rack), not a transcription of any melody. Returns the draft as clip notation to review, then apply with ableton_clip_write.",
		Annotations: mcpserver.ReadOnly().WithOpenWorld(false),
		Handler: func(ctx context.Context, input ChopDraftInput) (ChopDraftOutput, error) {
			return generateChopDraft(input)
		},
	})
}

func generateChopDraft(input ChopDraftInput) (ChopDraftOutput, error) {
	res, err := variation.GenerateChopDraft(variation.ChopRequest{
		NumSlices: input.NumSlices,
		BaseNote:  input.BaseNote,
		Bars:      input.Bars,
		Grid:      input.Grid,
		Density:   input.Density,
		AvoidCopy: input.AvoidCopy,
		Seed:      input.Seed,
	})
	if err != nil {
		return ChopDraftOutput{}, err
	}
	notes := make([]MidiNote, len(res.Notes))
	for i, n := range res.Notes {
		notes[i] = MidiNote{
			Pitch:     n.Pitch,
			StartTime: n.StartTime,
			Duration:  n.Duration,
			Velocity:  n.Velocity,
		}
		if n.Mute {
			m := true
			notes[i].Mute = &m
		}
	}
	return ChopDraftOutput{
		Notation:    res.Notation,
		Notes:       notes,
		Grid:        res.Grid,
		Bars:        res.Bars,
		StepBeats:   res.StepBeats,
		LengthBeats: res.LengthBeats,
		Seed:        res.Seed,
		Note:        res.Note,
		NextStep:    res.NextStep,
	}, nil
}
