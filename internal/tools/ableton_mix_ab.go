package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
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
	tracks, err := mixer.CaptureSnapshot(ctx, client, requested)
	if err != nil {
		return MixSnapshotOutput{}, err
	}
	return MixSnapshotOutput{Tracks: fromMixerTrackLevels(tracks)}, nil
}

func restoreMixSnapshot(ctx context.Context, client *live.Client, tracks []MixTrackLevel) (MixSnapshotOutput, error) {
	restored, err := mixer.RestoreSnapshot(ctx, client, toMixerTrackLevels(tracks))
	if err != nil {
		return MixSnapshotOutput{}, err
	}
	return MixSnapshotOutput{Tracks: fromMixerTrackLevels(restored)}, nil
}

func toMixerTrackLevels(in []MixTrackLevel) []mixer.TrackLevel {
	out := make([]mixer.TrackLevel, len(in))
	for i, t := range in {
		out[i] = mixer.TrackLevel{TrackIndex: t.TrackIndex, Volume: t.Volume, VolumeDB: t.VolumeDB}
	}
	return out
}

func fromMixerTrackLevels(in []mixer.TrackLevel) []MixTrackLevel {
	out := make([]MixTrackLevel, len(in))
	for i, t := range in {
		out[i] = MixTrackLevel{TrackIndex: t.TrackIndex, Volume: t.Volume, VolumeDB: t.VolumeDB}
	}
	return out
}
