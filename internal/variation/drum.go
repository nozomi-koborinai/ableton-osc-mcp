package variation

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand"
	"strings"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

const (
	defaultDrumStrength = 0.6
	defaultDrumHatPitch = 42
	defaultDrumSnare    = 38

	drumPitchKick  = 36 // C1
	drumPitchSnare = 38 // D1
	drumPitchHat   = 42 // F#1
)

// DrumRequest configures a single-axis drum variation into an empty target clip slot.
type DrumRequest struct {
	TrackIndex      int
	SourceClipIndex int
	TargetClipIndex int
	Variation       string
	Strength        *float64
	HatPitch        *int
	SnarePitch      *int
	Seed            *int64
	Fire            bool
}

// DrumResult summarizes the created drum variation clip.
type DrumResult struct {
	TrackIndex      int
	SourceClipIndex int
	TargetClipIndex int
	Variation       string
	Strength        float64
	NotesChanged    int
	NotesAdded      int
	Seed            int64
	Fired           bool
}

// IsDrumVariation reports whether variation is a supported drum variation axis.
func IsDrumVariation(variation string) bool {
	switch variation {
	case "groove", "density", "fill":
		return true
	default:
		return false
	}
}

type drumOptions struct {
	Strength   float64
	HatPitch   int
	SnarePitch int
	Seed       int64
}

func resolveDrumOptions(req DrumRequest) (drumOptions, error) {
	opts := drumOptions{
		Strength:   defaultDrumStrength,
		HatPitch:   defaultDrumHatPitch,
		SnarePitch: defaultDrumSnare,
		Seed:       time.Now().UnixNano(),
	}
	if req.Strength != nil {
		opts.Strength = *req.Strength
	}
	if req.HatPitch != nil {
		opts.HatPitch = *req.HatPitch
	}
	if req.SnarePitch != nil {
		opts.SnarePitch = *req.SnarePitch
	}
	if req.Seed != nil {
		opts.Seed = *req.Seed
	}
	if opts.Strength < 0 || opts.Strength > 1 {
		return drumOptions{}, errors.New("strength must be between 0 and 1")
	}
	if opts.HatPitch < 0 || opts.HatPitch > 127 {
		return drumOptions{}, errors.New("hat_pitch must be 0..127")
	}
	if opts.SnarePitch < 0 || opts.SnarePitch > 127 {
		return drumOptions{}, errors.New("snare_pitch must be 0..127")
	}
	return opts, nil
}

// CreateDrum duplicates a source drum clip into an empty target slot and
// applies a single-axis variation (groove, density, or fill).
func CreateDrum(ctx context.Context, client *live.Client, req DrumRequest) (DrumResult, error) {
	if req.TrackIndex < 0 || req.SourceClipIndex < 0 {
		return DrumResult{}, errors.New("track_index and clip_index must be >= 0")
	}
	if req.TargetClipIndex < 0 {
		return DrumResult{}, errors.New("target_clip_index must be >= 0")
	}
	if req.SourceClipIndex == req.TargetClipIndex {
		return DrumResult{}, errors.New("source_clip_index and target_clip_index must differ")
	}

	variation := strings.ToLower(strings.TrimSpace(req.Variation))
	if !IsDrumVariation(variation) {
		return DrumResult{}, errors.New("variation must be groove, density, or fill")
	}
	opts, err := resolveDrumOptions(req)
	if err != nil {
		return DrumResult{}, err
	}

	targetHasClip, err := client.SlotHasClip(ctx, req.TrackIndex, req.TargetClipIndex)
	if err != nil {
		return DrumResult{}, fmt.Errorf("check target slot: %w", err)
	}
	if targetHasClip {
		return DrumResult{}, errors.New("target_clip_index must be an empty slot to preserve A/B comparison")
	}

	sourceNotes, err := client.ClipNotes(ctx, req.TrackIndex, req.SourceClipIndex)
	if err != nil {
		return DrumResult{}, fmt.Errorf("get source notes: %w", err)
	}
	if len(sourceNotes) == 0 {
		return DrumResult{}, errors.New("source clip has no notes to vary")
	}

	clipLength := QueryClipLength(ctx, client, req.TrackIndex, req.SourceClipIndex)
	if clipLength <= 0 {
		clipLength = InferredClipLength(sourceNotes)
	}

	rng := rand.New(rand.NewSource(opts.Seed))
	var notes []live.Note
	var notesChanged, notesAdded int
	switch variation {
	case "groove":
		notes = Humanize(sourceNotes, HumanizeOptions{
			TimingAmount:   0.025,
			VelocityAmount: 12,
			Swing:          0.15,
			Strength:       opts.Strength,
			Seed:           opts.Seed,
		}, rng, clipLength)
		notesChanged = CountChangedNotes(sourceNotes, notes)
	case "density":
		additions := densityNotes(sourceNotes, clipLength, opts.HatPitch, opts.Strength, rng)
		notes = append(CopyNotes(sourceNotes), additions...)
		notesAdded = len(additions)
	case "fill":
		additions := fillNotes(sourceNotes, clipLength, opts.SnarePitch, opts.Strength)
		notes = append(CopyNotes(sourceNotes), additions...)
		notesAdded = len(additions)
	}
	if notesChanged == 0 && notesAdded == 0 {
		return DrumResult{}, errors.New("variation would not change the source clip")
	}

	if err := client.DuplicateClipTo(ctx, req.TrackIndex, req.SourceClipIndex, req.TrackIndex, req.TargetClipIndex); err != nil {
		return DrumResult{}, fmt.Errorf("duplicate source clip: %w", err)
	}

	if variation == "groove" {
		if err := ReplaceClipNotes(ctx, client, req.TrackIndex, req.TargetClipIndex, sourceNotes, notes); err != nil {
			return DrumResult{}, err
		}
	} else {
		if err := client.AddClipNotes(ctx, req.TrackIndex, req.TargetClipIndex, notes[len(sourceNotes):]); err != nil {
			return DrumResult{}, fmt.Errorf("add variation notes: %w", err)
		}
	}

	if err := client.SetClipName(ctx, req.TrackIndex, req.TargetClipIndex, "Variation: "+variation); err != nil {
		return DrumResult{}, fmt.Errorf("set variation clip name: %w", err)
	}

	fired := false
	if req.Fire {
		if err := client.FireClipSlot(ctx, req.TrackIndex, req.TargetClipIndex); err != nil {
			return DrumResult{}, fmt.Errorf("fire variation clip: %w", err)
		}
		fired = true
	}

	return DrumResult{
		TrackIndex:      req.TrackIndex,
		SourceClipIndex: req.SourceClipIndex,
		TargetClipIndex: req.TargetClipIndex,
		Variation:       variation,
		Strength:        opts.Strength,
		NotesChanged:    notesChanged,
		NotesAdded:      notesAdded,
		Seed:            opts.Seed,
		Fired:           fired,
	}, nil
}

func densityNotes(notes []live.Note, clipLength float64, hatPitch int, strength float64, rng *rand.Rand) []live.Note {
	additions := make([]live.Note, 0)
	for start := 0.25; start < clipLength; start += 0.5 {
		if HasNoteAt(notes, hatPitch, start) || rng.Float64() > strength {
			continue
		}
		additions = append(additions, live.Note{
			Pitch:     hatPitch,
			StartTime: start,
			Duration:  0.1,
			Velocity:  55 + int(rng.Float64()*25),
		})
	}
	return additions
}

func fillNotes(notes []live.Note, clipLength float64, snarePitch int, strength float64) []live.Note {
	if clipLength < 1 || strength == 0 {
		return []live.Note{}
	}
	candidates := []float64{clipLength - 0.75, clipLength - 0.5, clipLength - 0.25}
	count := int(math.Ceil(float64(len(candidates)) * strength))
	additions := make([]live.Note, 0, count)
	for i, start := range candidates {
		if i >= count || start < 0 || HasNoteAt(notes, snarePitch, start) {
			continue
		}
		additions = append(additions, live.Note{
			Pitch:     snarePitch,
			StartTime: start,
			Duration:  0.12,
			Velocity:  70 + i*12,
		})
	}
	return additions
}

// BuildDrumPattern builds a preset drum MIDI pattern for lengthBeats beats.
func BuildDrumPattern(pattern string, lengthBeats float64) ([]live.Note, error) {
	bars := int(lengthBeats / 4)
	if bars < 1 {
		bars = 1
	}
	end := lengthBeats

	switch strings.ToLower(pattern) {
	case "basic_backbeat":
		return drumNotesForBars(bars, end, []float64{0, 2}, []float64{1, 3}, 0.5), nil
	case "four_on_floor":
		return drumNotesForBars(bars, end, []float64{0, 1, 2, 3}, []float64{1, 3}, 0.5), nil
	case "kick_only":
		return drumNotesForBars(bars, end, []float64{0, 1, 2, 3}, nil, 0), nil
	default:
		return nil, fmt.Errorf("unsupported pattern %q (use basic_backbeat, four_on_floor, or kick_only)", pattern)
	}
}

func drumNotesForBars(bars int, end float64, kickBeats, snareBeats []float64, hatStep float64) []live.Note {
	notes := make([]live.Note, 0, bars*32)
	for bar := 0; bar < bars; bar++ {
		base := float64(bar * 4)
		for _, beat := range kickBeats {
			start := base + beat
			if start >= end {
				continue
			}
			notes = append(notes, live.Note{Pitch: drumPitchKick, StartTime: start, Duration: 0.25, Velocity: 110})
		}
		for _, beat := range snareBeats {
			start := base + beat
			if start >= end {
				continue
			}
			notes = append(notes, live.Note{Pitch: drumPitchSnare, StartTime: start, Duration: 0.25, Velocity: 100})
		}
		if hatStep > 0 {
			for t := base; t < base+4 && t < end; t += hatStep {
				notes = append(notes, live.Note{Pitch: drumPitchHat, StartTime: t, Duration: 0.125, Velocity: 80})
			}
		}
	}
	return notes
}
