package variation

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

const defaultSceneEnergyVelocityDelta = 12

// SceneEnergyRequest configures a lift/pullback scene energy variation.
type SceneEnergyRequest struct {
	SourceSceneIndex int
	TrackIndices     []int
	Variation        string
	VelocityDelta    *int
	Fire             bool
}

// SceneEnergyResult summarizes the duplicated and varied scene.
type SceneEnergyResult struct {
	SourceSceneIndex int
	TargetSceneIndex int
	Variation        string
	VelocityDelta    int
	TracksChanged    []int
	TracksSkipped    []int
	NotesChanged     int
	Fired            bool
	PreferencePrompt string
}

// IsSceneVariation reports whether variation is a supported scene variation axis.
func IsSceneVariation(variation string) bool {
	return variation == "lift" || variation == "pullback"
}

type sceneTrack struct {
	Index int
	Notes []live.Note
}

// CreateSceneEnergy duplicates SourceSceneIndex and shifts MIDI note velocities
// up (lift) or down (pullback) on the selected tracks.
func CreateSceneEnergy(ctx context.Context, client *live.Client, req SceneEnergyRequest) (SceneEnergyResult, error) {
	if req.SourceSceneIndex < 0 {
		return SceneEnergyResult{}, errors.New("source_scene_index must be >= 0")
	}
	variation := strings.ToLower(strings.TrimSpace(req.Variation))
	if !IsSceneVariation(variation) {
		return SceneEnergyResult{}, errors.New("variation must be lift or pullback")
	}
	velocityDelta := defaultSceneEnergyVelocityDelta
	if req.VelocityDelta != nil {
		velocityDelta = *req.VelocityDelta
	}
	if velocityDelta < 1 || velocityDelta > 30 {
		return SceneEnergyResult{}, errors.New("velocity_delta must be between 1 and 30")
	}

	numScenes, err := client.NumScenes(ctx)
	if err != nil {
		return SceneEnergyResult{}, fmt.Errorf("get scene count: %w", err)
	}
	if req.SourceSceneIndex >= numScenes {
		return SceneEnergyResult{}, fmt.Errorf("source_scene_index %d is outside %d scenes", req.SourceSceneIndex, numScenes)
	}
	trackIndices, err := validateSceneTracks(req.TrackIndices)
	if err != nil {
		return SceneEnergyResult{}, err
	}

	sourceTracks := make([]sceneTrack, 0, len(trackIndices))
	skipped := make([]int, 0)
	for _, trackIndex := range trackIndices {
		hasClip, err := client.SlotHasClip(ctx, trackIndex, req.SourceSceneIndex)
		if err != nil {
			return SceneEnergyResult{}, fmt.Errorf("track %d source clip: %w", trackIndex, err)
		}
		if !hasClip {
			skipped = append(skipped, trackIndex)
			continue
		}
		notes, err := client.ClipNotes(ctx, trackIndex, req.SourceSceneIndex)
		if err != nil {
			return SceneEnergyResult{}, fmt.Errorf("track %d must contain a MIDI clip: %w", trackIndex, err)
		}
		if len(notes) == 0 {
			skipped = append(skipped, trackIndex)
			continue
		}
		sourceTracks = append(sourceTracks, sceneTrack{Index: trackIndex, Notes: notes})
	}
	if len(sourceTracks) == 0 {
		return SceneEnergyResult{}, errors.New("no selected tracks contain MIDI notes in the source scene")
	}

	delta := velocityDelta
	if variation == "pullback" {
		delta = -velocityDelta
	}
	changedNotes := 0
	variedTracks := make([]sceneTrack, 0, len(sourceTracks))
	for _, track := range sourceTracks {
		varied, changed := ShiftVelocities(track.Notes, delta)
		if changed == 0 {
			skipped = append(skipped, track.Index)
			continue
		}
		variedTracks = append(variedTracks, sceneTrack{Index: track.Index, Notes: varied})
		changedNotes += changed
	}
	if len(variedTracks) == 0 {
		return SceneEnergyResult{}, errors.New("variation would not change any selected MIDI notes")
	}

	if err := client.DuplicateScene(ctx, req.SourceSceneIndex); err != nil {
		return SceneEnergyResult{}, fmt.Errorf("duplicate source scene: %w", err)
	}
	afterNumScenes, err := client.NumScenes(ctx)
	if err != nil {
		return SceneEnergyResult{}, fmt.Errorf("verify duplicated scene: %w", err)
	}
	if afterNumScenes != numScenes+1 {
		return SceneEnergyResult{}, fmt.Errorf("scene count after duplicate = %d, want %d", afterNumScenes, numScenes+1)
	}
	targetSceneIndex := req.SourceSceneIndex + 1

	for _, track := range variedTracks {
		original := sourceNotesForTrack(sourceTracks, track.Index)
		if err := ReplaceClipNotes(ctx, client, track.Index, targetSceneIndex, original, track.Notes); err != nil {
			return SceneEnergyResult{}, discardScene(ctx, client, targetSceneIndex, fmt.Errorf("track %d update failed: %w", track.Index, err))
		}
	}
	if err := client.SetSceneName(ctx, targetSceneIndex, "Variation: energy "+variation); err != nil {
		return SceneEnergyResult{}, discardScene(ctx, client, targetSceneIndex, fmt.Errorf("set name failed: %w", err))
	}

	fired := false
	if req.Fire {
		if err := client.FireScene(ctx, targetSceneIndex); err != nil {
			return SceneEnergyResult{}, fmt.Errorf(
				"fire target scene %d failed: %w (variation scene kept for A/B comparison)",
				targetSceneIndex, err,
			)
		}
		fired = true
	}

	changedTracks := make([]int, 0, len(variedTracks))
	for _, track := range variedTracks {
		changedTracks = append(changedTracks, track.Index)
	}
	return SceneEnergyResult{
		SourceSceneIndex: req.SourceSceneIndex,
		TargetSceneIndex: targetSceneIndex,
		Variation:        variation,
		VelocityDelta:    velocityDelta,
		TracksChanged:    changedTracks,
		TracksSkipped:    skipped,
		NotesChanged:     changedNotes,
		Fired:            fired,
		PreferencePrompt: PreferencePrompt("scene", "scene", variation),
	}, nil
}

func discardScene(ctx context.Context, client *live.Client, sceneIndex int, cause error) error {
	if err := client.DeleteScene(context.WithoutCancel(ctx), sceneIndex); err != nil {
		return fmt.Errorf("scene variation failed: %w; cleanup of scene %d also failed: %v", cause, sceneIndex, err)
	}
	return fmt.Errorf("scene variation failed: %w; duplicated scene %d removed", cause, sceneIndex)
}

func validateSceneTracks(trackIndices []int) ([]int, error) {
	if len(trackIndices) == 0 {
		return nil, errors.New("track_indices must not be empty")
	}
	seen := make(map[int]bool, len(trackIndices))
	out := make([]int, 0, len(trackIndices))
	for _, trackIndex := range trackIndices {
		if trackIndex < 0 {
			return nil, errors.New("track_indices must be >= 0")
		}
		if seen[trackIndex] {
			return nil, fmt.Errorf("duplicate track_index: %d", trackIndex)
		}
		seen[trackIndex] = true
		out = append(out, trackIndex)
	}
	return out, nil
}

func sourceNotesForTrack(tracks []sceneTrack, trackIndex int) []live.Note {
	for _, track := range tracks {
		if track.Index == trackIndex {
			return track.Notes
		}
	}
	return nil
}
