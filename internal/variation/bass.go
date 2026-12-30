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

const defaultBassStrength = 0.6

// BassRequest configures a single-axis bass variation into an empty clip slot.
type BassRequest struct {
	TrackIndex      int
	SourceClipIndex int
	TargetClipIndex int
	Variation       string
	Strength        *float64
	Seed            *int64
	Fire            bool
}

// BassResult summarizes the created bass variation clip.
type BassResult struct {
	TrackIndex      int
	SourceClipIndex int
	TargetClipIndex int
	Variation       string
	Strength        float64
	NotesChanged    int
	NotesSkipped    int
	Seed            int64
	Fired           bool
}

// IsBassVariation reports whether variation is a supported bass variation axis.
func IsBassVariation(variation string) bool {
	switch variation {
	case "octave_up", "octave_down", "staccato", "groove":
		return true
	default:
		return false
	}
}

type bassOptions struct {
	Strength float64
	Seed     int64
}

func resolveBassOptions(req BassRequest) (bassOptions, error) {
	opts := bassOptions{
		Strength: defaultBassStrength,
		Seed:     time.Now().UnixNano(),
	}
	if req.Strength != nil {
		opts.Strength = *req.Strength
	}
	if req.Seed != nil {
		opts.Seed = *req.Seed
	}
	if opts.Strength < 0 || opts.Strength > 1 {
		return bassOptions{}, errors.New("strength must be between 0 and 1")
	}
	return opts, nil
}

// CreateBass duplicates a source bass clip into an empty target slot and
// applies one variation (octave_up, octave_down, staccato, or groove).
func CreateBass(ctx context.Context, client *live.Client, req BassRequest) (BassResult, error) {
	if req.TrackIndex < 0 || req.SourceClipIndex < 0 {
		return BassResult{}, errors.New("track_index and clip_index must be >= 0")
	}
	if req.TargetClipIndex < 0 {
		return BassResult{}, errors.New("target_clip_index must be >= 0")
	}
	if req.SourceClipIndex == req.TargetClipIndex {
		return BassResult{}, errors.New("source_clip_index and target_clip_index must differ")
	}

	variation := strings.ToLower(strings.TrimSpace(req.Variation))
	if !IsBassVariation(variation) {
		return BassResult{}, errors.New("variation must be octave_up, octave_down, staccato, or groove")
	}
	opts, err := resolveBassOptions(req)
	if err != nil {
		return BassResult{}, err
	}

	targetHasClip, err := client.SlotHasClip(ctx, req.TrackIndex, req.TargetClipIndex)
	if err != nil {
		return BassResult{}, fmt.Errorf("check target slot: %w", err)
	}
	if targetHasClip {
		return BassResult{}, errors.New("target_clip_index must be an empty slot to preserve A/B comparison")
	}

	sourceNotes, err := client.ClipNotes(ctx, req.TrackIndex, req.SourceClipIndex)
	if err != nil {
		return BassResult{}, fmt.Errorf("get source notes: %w", err)
	}
	if len(sourceNotes) == 0 {
		return BassResult{}, errors.New("source clip has no notes to vary")
	}

	clipLength := QueryClipLength(ctx, client, req.TrackIndex, req.SourceClipIndex)
	if clipLength <= 0 {
		clipLength = InferredClipLength(sourceNotes)
	}
	varied, changed, skipped := VaryBassNotes(
		sourceNotes,
		clipLength,
		variation,
		opts.Strength,
		opts.Seed,
		rand.New(rand.NewSource(opts.Seed)),
	)
	if changed == 0 {
		return BassResult{}, errors.New("variation would not change the source clip")
	}

	if err := client.DuplicateClipTo(ctx, req.TrackIndex, req.SourceClipIndex, req.TrackIndex, req.TargetClipIndex); err != nil {
		return BassResult{}, fmt.Errorf("duplicate source clip: %w", err)
	}
	if err := ReplaceClipNotes(ctx, client, req.TrackIndex, req.TargetClipIndex, sourceNotes, varied); err != nil {
		return BassResult{}, err
	}
	if err := client.SetClipName(ctx, req.TrackIndex, req.TargetClipIndex, "Variation: bass "+variation); err != nil {
		return BassResult{}, fmt.Errorf("set variation clip name: %w", err)
	}

	fired := false
	if req.Fire {
		if err := client.FireClipSlot(ctx, req.TrackIndex, req.TargetClipIndex); err != nil {
			return BassResult{}, fmt.Errorf("fire variation clip: %w", err)
		}
		fired = true
	}

	return BassResult{
		TrackIndex:      req.TrackIndex,
		SourceClipIndex: req.SourceClipIndex,
		TargetClipIndex: req.TargetClipIndex,
		Variation:       variation,
		Strength:        opts.Strength,
		NotesChanged:    changed,
		NotesSkipped:    skipped,
		Seed:            opts.Seed,
		Fired:           fired,
	}, nil
}

// VaryBassNotes computes a pure bass variation without contacting Live.
func VaryBassNotes(notes []live.Note, clipLength float64, variation string, strength float64, seed int64, rng *rand.Rand) ([]live.Note, int, int) {
	switch variation {
	case "octave_up":
		return shiftOctave(notes, 12)
	case "octave_down":
		return shiftOctave(notes, -12)
	case "staccato":
		return shortenNotes(notes, strength)
	case "groove":
		return Humanize(notes, HumanizeOptions{
			TimingAmount:   0.018,
			VelocityAmount: 7,
			Swing:          0.08,
			Strength:       strength,
			Seed:           seed,
		}, rng, clipLength), len(notes), 0
	default:
		return CopyNotes(notes), 0, 0
	}
}

func shiftOctave(notes []live.Note, semitones int) ([]live.Note, int, int) {
	out := CopyNotes(notes)
	changed, skipped := 0, 0
	for i := range out {
		pitch := out[i].Pitch + semitones
		if pitch < 0 || pitch > 127 {
			skipped++
			continue
		}
		out[i].Pitch = pitch
		changed++
	}
	return out, changed, skipped
}

func shortenNotes(notes []live.Note, strength float64) ([]live.Note, int, int) {
	out := CopyNotes(notes)
	changed := 0
	for i := range out {
		original := out[i].Duration
		shortened := math.Max(0.05, original*(1-0.65*strength))
		if shortened < original {
			out[i].Duration = shortened
			changed++
		}
	}
	return out, changed, 0
}
