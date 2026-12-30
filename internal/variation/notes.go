// Package variation implements MIDI clip and scene variations (drums, bass,
// scene energy), humanization, chop draft generation, drum recipe patterns,
// and A/B variation audition comparisons.
package variation

import (
	"context"
	"fmt"
	"math"
	"math/rand"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

// HumanizeOptions configures groove humanization on a slice of MIDI notes.
type HumanizeOptions struct {
	TimingAmount   float64
	VelocityAmount int
	Swing          float64
	Strength       float64
	Seed           int64
}

// Humanize applies swing, micro-timing, and velocity jitter to notes while
// keeping every note inside the clip loop and within MIDI bounds.
func Humanize(notes []live.Note, opts HumanizeOptions, rng *rand.Rand, clipLength float64) []live.Note {
	timingMax := opts.TimingAmount * opts.Strength
	velocityMax := float64(opts.VelocityAmount) * opts.Strength
	swing := opts.Swing * opts.Strength

	out := make([]live.Note, 0, len(notes))
	for _, n := range notes {
		start := n.StartTime
		if swing > 0 {
			start = ApplyEighthSwing(start, swing)
		}
		if timingMax > 0 {
			start += (rng.Float64()*2 - 1) * timingMax
		}
		if start < 0 {
			start = 0
		}
		if clipLength > 0 && start >= clipLength {
			start = math.Max(n.StartTime, clipLength-timingMax)
			if start < 0 {
				start = 0
			}
		}

		velocity := n.Velocity
		if velocityMax > 0 {
			delta := int(math.Round((rng.Float64()*2 - 1) * velocityMax))
			velocity += delta
		}
		if velocity < 1 {
			velocity = 1
		}
		if velocity > 127 {
			velocity = 127
		}

		duration := n.Duration
		if duration < 0.01 {
			duration = 0.01
		}

		out = append(out, live.Note{
			Pitch:     n.Pitch,
			StartTime: start,
			Duration:  duration,
			Velocity:  velocity,
			Mute:      n.Mute,
		})
	}
	return out
}

// ApplyEighthSwing delays offbeat eighth notes toward the next onbeat.
// swing=0 keeps even 8ths; swing=1 delays by one third of an 8th (triplet feel).
func ApplyEighthSwing(start, swing float64) float64 {
	const unit = 0.5
	slot := math.Floor((start + 1e-9) / unit)
	if int(slot)%2 == 0 {
		return start
	}
	return start + swing*unit/3
}

// QueryClipLength returns the clip loop length in beats, or 0 when unavailable.
func QueryClipLength(ctx context.Context, client *live.Client, trackIndex, clipIndex int) float64 {
	length, err := client.ClipLength(ctx, trackIndex, clipIndex)
	if err != nil || length <= 0 {
		return 0
	}
	return length
}

// InferredClipLength rounds the latest note end up to a whole number of beats.
func InferredClipLength(notes []live.Note) float64 {
	end := 0.0
	for _, note := range notes {
		end = math.Max(end, note.StartTime+note.Duration)
	}
	if end <= 0 {
		return 1
	}
	return math.Ceil(end)
}

// CopyNotes returns a shallow clone of notes.
func CopyNotes(notes []live.Note) []live.Note {
	out := make([]live.Note, len(notes))
	copy(out, notes)
	return out
}

// HasNoteAt reports whether notes already contains a note with pitch at start.
func HasNoteAt(notes []live.Note, pitch int, start float64) bool {
	for _, note := range notes {
		if note.Pitch == pitch && math.Abs(note.StartTime-start) < 0.001 {
			return true
		}
	}
	return false
}

// CountChangedNotes returns how many note positions differ between original and varied.
func CountChangedNotes(original, varied []live.Note) int {
	if len(original) != len(varied) {
		return max(len(original), len(varied))
	}
	changed := 0
	for i := range original {
		if !notesEqual(original[i], varied[i]) {
			changed++
		}
	}
	return changed
}

func notesEqual(a, b live.Note) bool {
	if a.Pitch != b.Pitch || a.Velocity != b.Velocity || a.Mute != b.Mute {
		return false
	}
	return math.Abs(a.StartTime-b.StartTime) <= 1e-6 && math.Abs(a.Duration-b.Duration) <= 1e-6
}

// ShiftVelocities clamps every note's velocity by delta into 1..127 and
// returns the shifted slice plus how many notes actually changed.
func ShiftVelocities(notes []live.Note, delta int) ([]live.Note, int) {
	out := CopyNotes(notes)
	changed := 0
	for i := range out {
		velocity := out[i].Velocity + delta
		if velocity < 1 {
			velocity = 1
		}
		if velocity > 127 {
			velocity = 127
		}
		if velocity != out[i].Velocity {
			out[i].Velocity = velocity
			changed++
		}
	}
	return out, changed
}

// ReplaceClipNotes replaces a duplicated clip's notes and attempts to restore
// original notes if writing replacement fails.
func ReplaceClipNotes(ctx context.Context, client *live.Client, trackIndex, clipIndex int, original, replacement []live.Note) error {
	if err := client.RemoveClipNotes(ctx, trackIndex, clipIndex); err != nil {
		return fmt.Errorf("clear duplicated clip: %w", err)
	}
	if err := client.AddClipNotes(ctx, trackIndex, clipIndex, replacement); err != nil {
		if restoreErr := client.AddClipNotes(context.WithoutCancel(ctx), trackIndex, clipIndex, original); restoreErr != nil {
			return fmt.Errorf("add groove variation: %w; restore duplicate also failed: %v", err, restoreErr)
		}
		return fmt.Errorf("add groove variation: %w (duplicate restored)", err)
	}
	return nil
}
