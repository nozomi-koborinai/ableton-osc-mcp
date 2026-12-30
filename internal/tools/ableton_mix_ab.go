package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/abletonosc"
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

type mixABClient interface {
	Send(address string, args ...interface{}) error
	Query(address string, args ...interface{}) ([]interface{}, error)
}

func NewAbletonCaptureMixSnapshot(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[MixSnapshotInput, MixSnapshotOutput]{
		Name:        "ableton_capture_mix_snapshot",
		Description: "Ableton Live: capture current track volumes (raw, and in dB as Live displays them) as a snapshot to come back to with ableton_restore_mix_snapshot. Not needed around ableton_audition, which puts faders back by itself",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input MixSnapshotInput) (MixSnapshotOutput, error) {
			return captureMixSnapshot(client, input.TrackIndices)
		},
	})
}

func NewAbletonRestoreMixSnapshot(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[RestoreMixSnapshotInput, MixSnapshotOutput]{
		Name:        "ableton_restore_mix_snapshot",
		Description: "Ableton Live: restore track volumes from a snapshot taken with ableton_capture_mix_snapshot",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input RestoreMixSnapshotInput) (MixSnapshotOutput, error) {
			return restoreMixSnapshot(client, input.Tracks)
		},
	})
}

func captureMixSnapshot(client mixABClient, requested []int) (MixSnapshotOutput, error) {
	indices, err := resolveMixTracks(client, requested)
	if err != nil {
		return MixSnapshotOutput{}, err
	}
	return captureMixTracks(client, indices)
}

func restoreMixSnapshot(client mixABClient, tracks []MixTrackLevel) (MixSnapshotOutput, error) {
	if err := validateMixTracks(tracks); err != nil {
		return MixSnapshotOutput{}, err
	}
	indices := make([]int, 0, len(tracks))
	for _, track := range tracks {
		indices = append(indices, track.TrackIndex)
	}
	before, err := captureMixTracks(client, indices)
	if err != nil {
		return MixSnapshotOutput{}, err
	}
	if err := setMixTracksTransactionally(client, before.Tracks, tracks); err != nil {
		return MixSnapshotOutput{}, err
	}
	return MixSnapshotOutput{Tracks: copyMixTracks(tracks)}, nil
}

func resolveMixTracks(client mixABClient, requested []int) ([]int, error) {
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

	namesRes, err := client.Query("/live/song/get/track_names")
	if err != nil {
		return nil, fmt.Errorf("list tracks: %w", err)
	}
	if len(namesRes) == 0 {
		return nil, errors.New("no tracks available")
	}
	indices := make([]int, len(namesRes))
	for i := range namesRes {
		indices[i] = i
	}
	return indices, nil
}

func captureMixTracks(client mixABClient, indices []int) (MixSnapshotOutput, error) {
	tracks := make([]MixTrackLevel, 0, len(indices))
	for _, index := range indices {
		volume, err := queryMixTrackVolume(client, index)
		if err != nil {
			return MixSnapshotOutput{}, fmt.Errorf("track %d: %w", index, err)
		}
		tracks = append(tracks, MixTrackLevel{TrackIndex: index, Volume: volume})
	}
	fillVolumeDB(client, tracks)
	return MixSnapshotOutput{Tracks: tracks}, nil
}

// fillVolumeDB adds the displayed level to each track. It is a bonus: on an
// old patch, or if the reply is odd, the snapshot simply goes without it.
func fillVolumeDB(client oscQuerier, tracks []MixTrackLevel) {
	levels, err := queryTrackVolumesDB(client)
	if err != nil {
		return
	}
	for i := range tracks {
		if idx := tracks[i].TrackIndex; idx >= 0 && idx < len(levels) {
			tracks[i].VolumeDB = levels[idx].Display
		}
	}
}

func queryMixTrackVolume(client mixABClient, trackIndex int) (float64, error) {
	res, err := client.Query("/live/track/get/volume", int32(trackIndex))
	if err != nil {
		return 0, fmt.Errorf("get volume: %w", err)
	}
	if err := ensureResponseLen(res, 2); err != nil {
		return 0, fmt.Errorf("get volume: %w", err)
	}
	return abletonosc.AsFloat64(res[1])
}

func setMixTracksTransactionally(client mixABClient, before, target []MixTrackLevel) error {
	if len(before) != len(target) {
		return errors.New("mix snapshot lengths differ")
	}
	changed := make([]MixTrackLevel, 0, len(target))
	for i, track := range target {
		if before[i].TrackIndex != track.TrackIndex {
			return errors.New("mix snapshot track indices differ")
		}
		if err := client.Send("/live/track/set/volume", int32(track.TrackIndex), float32(track.Volume)); err != nil {
			for j := len(changed) - 1; j >= 0; j-- {
				original := before[j]
				_ = client.Send("/live/track/set/volume", int32(original.TrackIndex), float32(original.Volume))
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
