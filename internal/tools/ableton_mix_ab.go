package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type MixSnapshotInput struct {
	TrackIndices []int `json:"track_indices,omitempty" jsonschema:"Tracks to capture; omit to include all regular tracks"`
}

type MixTrackLevel struct {
	TrackIndex int     `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	Volume     float64 `json:"volume" jsonschema:"Track volume, raw 0.0-1.0. Restoring a snapshot uses this value"`
	VolumeDB   string  `json:"volume_db,omitempty" jsonschema:"The level as Live shows it, e.g. -6.0 dB (needs the dB mixer patch). Informational; ignored when restoring"`
}

type MixSnapshotOutput struct {
	Tracks []MixTrackLevel `json:"tracks"`
}

type RestoreMixSnapshotInput struct {
	Tracks []MixTrackLevel `json:"tracks" jsonschema:"Snapshot tracks returned by ableton_capture_mix_snapshot"`
}

func newAbletonCaptureMixSnapshot(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[MixSnapshotInput, MixSnapshotOutput]{
		Name:        "ableton_capture_mix_snapshot",
		Description: "Ableton Live: capture current track volumes (raw, and in dB as Live displays them) as a snapshot to come back to with ableton_restore_mix_snapshot. Not needed around ableton_audition, which puts faders back by itself",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input MixSnapshotInput) (MixSnapshotOutput, error) {
			return captureMixSnapshot(ctx, client, input.TrackIndices)
		},
	})
}

func newAbletonRestoreMixSnapshot(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[RestoreMixSnapshotInput, MixSnapshotOutput]{
		Name:        "ableton_restore_mix_snapshot",
		Description: "Ableton Live: restore track volumes from a snapshot taken with ableton_capture_mix_snapshot",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input RestoreMixSnapshotInput) (MixSnapshotOutput, error) {
			return restoreMixSnapshot(ctx, client, input.Tracks)
		},
	})
}

func captureMixSnapshot(ctx context.Context, client *live.Client, requested []int) (MixSnapshotOutput, error) {
	indices, err := resolveMixTracks(ctx, client, requested)
	if err != nil {
		return MixSnapshotOutput{}, err
	}
	return captureMixTracks(ctx, client, indices)
}

func restoreMixSnapshot(ctx context.Context, client *live.Client, tracks []MixTrackLevel) (MixSnapshotOutput, error) {
	if err := validateMixTracks(tracks); err != nil {
		return MixSnapshotOutput{}, err
	}
	indices := make([]int, 0, len(tracks))
	for _, track := range tracks {
		indices = append(indices, track.TrackIndex)
	}
	before, err := captureMixTracks(ctx, client, indices)
	if err != nil {
		return MixSnapshotOutput{}, err
	}
	if err := setMixTracksTransactionally(ctx, client, before.Tracks, tracks); err != nil {
		return MixSnapshotOutput{}, err
	}
	return MixSnapshotOutput{Tracks: copyMixTracks(tracks)}, nil
}

func resolveMixTracks(ctx context.Context, client *live.Client, requested []int) ([]int, error) {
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

func captureMixTracks(ctx context.Context, client *live.Client, indices []int) (MixSnapshotOutput, error) {
	tracks := make([]MixTrackLevel, 0, len(indices))
	for _, index := range indices {
		volume, err := client.TrackVolumeRaw(ctx, index)
		if err != nil {
			return MixSnapshotOutput{}, fmt.Errorf("track %d: get volume: %w", index, err)
		}
		tracks = append(tracks, MixTrackLevel{TrackIndex: index, Volume: volume})
	}
	fillVolumeDB(ctx, client, tracks)
	return MixSnapshotOutput{Tracks: tracks}, nil
}

// fillVolumeDB adds the displayed level to each track. It is a bonus: on an
// old patch, or if the reply is odd, the snapshot simply goes without it.
func fillVolumeDB(ctx context.Context, client *live.Client, tracks []MixTrackLevel) {
	levels, err := queryTrackVolumesDB(ctx, client)
	if err != nil {
		return
	}
	for i := range tracks {
		if idx := tracks[i].TrackIndex; idx >= 0 && idx < len(levels) {
			tracks[i].VolumeDB = levels[idx].Display
		}
	}
}

func setMixTracksTransactionally(ctx context.Context, client *live.Client, before, target []MixTrackLevel) error {
	if len(before) != len(target) {
		return errors.New("mix snapshot lengths differ")
	}
	changed := make([]MixTrackLevel, 0, len(target))
	for i, track := range target {
		if before[i].TrackIndex != track.TrackIndex {
			return errors.New("mix snapshot track indices differ")
		}
		if err := client.SetTrackVolumeRaw(ctx, track.TrackIndex, track.Volume); err != nil {
			for j := len(changed) - 1; j >= 0; j-- {
				original := before[j]
				_ = client.SetTrackVolumeRaw(ctx, original.TrackIndex, original.Volume)
			}
			return fmt.Errorf("set track %d volume: %w", track.TrackIndex, err)
		}
		changed = append(changed, track)
	}
	return nil
}

func validateMixTracks(tracks []MixTrackLevel) error {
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

func copyMixTracks(tracks []MixTrackLevel) []MixTrackLevel {
	out := make([]MixTrackLevel, len(tracks))
	copy(out, tracks)
	return out
}
