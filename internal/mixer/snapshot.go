package mixer

import (
	"context"
	"errors"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

// TrackLevel holds one track's captured raw volume and optional dB display.
type TrackLevel struct {
	TrackIndex int
	Volume     float64
	VolumeDB   string
}

// ResolveTracks validates and deduplicates requested track indices, or lists
// every regular track in the set when requested is empty.
func ResolveTracks(ctx context.Context, client *live.Client, requested []int) ([]int, error) {
	if len(requested) > 0 {
		seen := make(map[int]bool, len(requested))
		indices := make([]int, 0, len(requested))
		for _, index := range requested {
			if index < 0 {
				return nil, errors.New("track_indices must be >= 0")
			}
			if seen[index] {
				continue
			}
			seen[index] = true
			indices = append(indices, index)
		}
		return indices, nil
	}

	names, err := client.TrackNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("list tracks: %w", err)
	}
	if len(names) == 0 {
		return nil, errors.New("no tracks available")
	}
	indices := make([]int, len(names))
	for i := range names {
		indices[i] = i
	}
	return indices, nil
}

// CaptureSnapshot reads the current raw volumes (and dB displays when the patch
// is available) for requested tracks (or all regular tracks if omitted).
func CaptureSnapshot(ctx context.Context, client *live.Client, requested []int) ([]TrackLevel, error) {
	indices, err := ResolveTracks(ctx, client, requested)
	if err != nil {
		return nil, err
	}
	return captureTracks(ctx, client, indices)
}

// RestoreSnapshot applies tracks transactionally: if setting any track fails,
// previously written tracks are rolled back to their pre-restore volumes.
func RestoreSnapshot(ctx context.Context, client *live.Client, tracks []TrackLevel) ([]TrackLevel, error) {
	if err := validateTrackLevels(tracks); err != nil {
		return nil, err
	}
	indices := make([]int, 0, len(tracks))
	for _, track := range tracks {
		indices = append(indices, track.TrackIndex)
	}
	before, err := captureTracks(ctx, client, indices)
	if err != nil {
		return nil, err
	}
	if err := setTracksTransactionally(ctx, client, before, tracks); err != nil {
		return nil, err
	}
	out := make([]TrackLevel, len(tracks))
	copy(out, tracks)
	return out, nil
}

func captureTracks(ctx context.Context, client *live.Client, indices []int) ([]TrackLevel, error) {
	tracks := make([]TrackLevel, 0, len(indices))
	for _, index := range indices {
		volume, err := client.TrackVolumeRaw(ctx, index)
		if err != nil {
			return nil, fmt.Errorf("track %d: get volume: %w", index, err)
		}
		tracks = append(tracks, TrackLevel{TrackIndex: index, Volume: volume})
	}
	fillVolumeDB(ctx, client, tracks)
	return tracks, nil
}

func fillVolumeDB(ctx context.Context, client *live.Client, tracks []TrackLevel) {
	levels, err := QueryTrackVolumesDB(ctx, client)
	if err != nil {
		return
	}
	for i := range tracks {
		if idx := tracks[i].TrackIndex; idx >= 0 && idx < len(levels) {
			tracks[i].VolumeDB = levels[idx].Display
		}
	}
}

func setTracksTransactionally(ctx context.Context, client *live.Client, before, target []TrackLevel) error {
	if len(before) != len(target) {
		return errors.New("mix snapshot lengths differ")
	}
	changed := make([]TrackLevel, 0, len(target))
	for i, track := range target {
		if before[i].TrackIndex != track.TrackIndex {
			return errors.New("mix snapshot track indices differ")
		}
		if err := client.SetTrackVolumeRaw(ctx, track.TrackIndex, track.Volume); err != nil {
			cleanupCtx := context.WithoutCancel(ctx)
			for j := len(changed) - 1; j >= 0; j-- {
				original := before[j]
				_ = client.SetTrackVolumeRaw(cleanupCtx, original.TrackIndex, original.Volume)
			}
			return fmt.Errorf("set track %d volume: %w", track.TrackIndex, err)
		}
		changed = append(changed, track)
	}
	return nil
}

func validateTrackLevels(tracks []TrackLevel) error {
	if len(tracks) == 0 {
		return errors.New("tracks must not be empty")
	}
	seen := make(map[int]bool, len(tracks))
	for _, track := range tracks {
		if track.TrackIndex < 0 {
			return errors.New("tracks track_index must be >= 0")
		}
		if track.Volume < 0 || track.Volume > 1 {
			return errors.New("tracks volume must be 0.0 to 1.0")
		}
		if seen[track.TrackIndex] {
			return fmt.Errorf("duplicate track_index in tracks: %d", track.TrackIndex)
		}
		seen[track.TrackIndex] = true
	}
	return nil
}
