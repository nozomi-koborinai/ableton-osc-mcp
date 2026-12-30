package tools

import (
	"context"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
)

// SoundingDevice is a device in the track chain (name + class for resume anchors).
type SoundingDevice struct {
	Index     int    `json:"index"`
	Name      string `json:"name"`
	ClassName string `json:"class_name,omitempty"`
}

// SoundingTrack is one track's mute/solo/playing state, device chain, and clip presence.
type SoundingTrack struct {
	Index             int              `json:"index"`
	Name              string           `json:"name"`
	Mute              bool             `json:"mute"`
	Solo              bool             `json:"solo"`
	VolumeDB          string           `json:"volume_db,omitempty" jsonschema:"Track volume as Live shows it, e.g. -6.0 dB (needs the dB mixer patch)"`
	PlayingSlotIndex  int              `json:"playing_slot_index" jsonschema:"-1 when nothing is playing on this track"`
	Devices           []SoundingDevice `json:"devices"`
	ClipSlotsOccupied []int            `json:"clip_slots_occupied" jsonschema:"Scene indices that currently have a clip"`
}

type SoundingSnapshotOutput struct {
	TempoBPM  float64          `json:"tempo_bpm"`
	IsPlaying bool             `json:"is_playing"`
	Scenes    []SceneNameEntry `json:"scenes"`
	Tracks    []SoundingTrack  `json:"tracks"`
}

func parseTrackDataBlock(values []any, numTracks, numScenes int) ([]SoundingTrack, error) {
	grid, err := live.ParseSoundingTrackGrid(values, numTracks, numScenes)
	if err != nil {
		return nil, err
	}
	tracks := make([]SoundingTrack, 0, len(grid))
	for _, g := range grid {
		tracks = append(tracks, SoundingTrack{
			Index:             g.Index,
			Name:              g.Name,
			Mute:              g.Mute,
			Solo:              g.Solo,
			PlayingSlotIndex:  g.PlayingSlotIndex,
			Devices:           []SoundingDevice{},
			ClipSlotsOccupied: g.ClipSlotsOccupied,
		})
	}
	return tracks, nil
}

func getSoundingSnapshot(ctx context.Context, client *live.Client) (SoundingSnapshotOutput, error) {
	tempo, err := client.Tempo(ctx)
	if err != nil {
		return SoundingSnapshotOutput{}, fmt.Errorf("get tempo: %w", err)
	}
	isPlaying, err := client.IsPlaying(ctx)
	if err != nil {
		return SoundingSnapshotOutput{}, fmt.Errorf("get is_playing: %w", err)
	}
	numTracks, err := client.NumTracks(ctx)
	if err != nil {
		return SoundingSnapshotOutput{}, fmt.Errorf("get num tracks: %w", err)
	}
	numScenes, err := client.NumScenes(ctx)
	if err != nil {
		return SoundingSnapshotOutput{}, fmt.Errorf("get num scenes: %w", err)
	}
	sceneNames, err := client.SceneNames(ctx)
	if err != nil {
		return SoundingSnapshotOutput{}, fmt.Errorf("get scene names: %w", err)
	}
	scenes := make([]SceneNameEntry, 0, len(sceneNames))
	for i, n := range sceneNames {
		scenes = append(scenes, SceneNameEntry{Index: i, Name: n})
	}

	out := SoundingSnapshotOutput{
		TempoBPM:  tempo,
		IsPlaying: isPlaying,
		Scenes:    scenes,
		Tracks:    []SoundingTrack{},
	}
	if numTracks == 0 {
		return out, nil
	}

	grid, err := client.SoundingTrackGrid(ctx, numTracks, numScenes)
	if err != nil {
		return SoundingSnapshotOutput{}, fmt.Errorf("get track_data: %w", err)
	}
	tracks := make([]SoundingTrack, 0, len(grid))
	for _, g := range grid {
		tracks = append(tracks, SoundingTrack{
			Index:             g.Index,
			Name:              g.Name,
			Mute:              g.Mute,
			Solo:              g.Solo,
			PlayingSlotIndex:  g.PlayingSlotIndex,
			Devices:           []SoundingDevice{},
			ClipSlotsOccupied: g.ClipSlotsOccupied,
		})
	}

	for t := range tracks {
		rawDevs, err := client.DevicesSummary(ctx, t)
		if err != nil {
			return SoundingSnapshotOutput{}, err
		}
		devs := make([]SoundingDevice, 0, len(rawDevs))
		for _, d := range rawDevs {
			devs = append(devs, SoundingDevice{
				Index:     d.Index,
				Name:      d.Name,
				ClassName: d.ClassName,
			})
		}
		tracks[t].Devices = devs
	}

	// Bonus: an old patch just leaves the levels out.
	if levels, err := mixer.QueryTrackVolumesDB(ctx, client); err == nil {
		for t := range tracks {
			if t < len(levels) {
				tracks[t].VolumeDB = levels[t].Display
			}
		}
	}
	out.Tracks = tracks
	return out, nil
}

func newAbletonGetSoundingSnapshot(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[struct{}, SoundingSnapshotOutput]{
		Name:        "ableton_get_sounding_snapshot",
		Description: "Ableton Live: full picture of what is currently set up to sound — tempo, playback, scene names, and per-track mute/solo/volume in dB/playing slot, device chain, and which scenes currently have clips. Use when resuming a session or when the request depends on the current arrangement; skip it for a single targeted change. Covers more than ableton_get_session_snapshot.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (SoundingSnapshotOutput, error) {
			return getSoundingSnapshot(ctx, client)
		},
	})
}
