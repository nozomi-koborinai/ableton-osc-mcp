package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
)

type SnapshotInput struct {
	Detail        string `json:"detail,omitempty" jsonschema:"Snapshot detail: basic (default: tempo, playback, scenes, track names, return tracks) or full (adds per-track mute/solo, dB volume, playing slot, device chain, and occupied clip slots)" schema:"enum=basic,enum=full"`
	TrackIndexMin *int   `json:"track_index_min,omitempty" jsonschema:"Optional inclusive start track index (0-based; must be paired with track_index_max)" schema:"minimum=0"`
	TrackIndexMax *int   `json:"track_index_max,omitempty" jsonschema:"Optional exclusive end track index (must be paired with track_index_min)" schema:"minimum=0"`
}

// SoundingDevice is a device in a track chain (name + class for resume anchors).
type SoundingDevice struct {
	Index     int    `json:"index"`
	Name      string `json:"name"`
	ClassName string `json:"class_name,omitempty"`
}

// SnapshotTrack represents one track at either basic or full detail.
type SnapshotTrack struct {
	Index             int              `json:"index"`
	Name              string           `json:"name"`
	Mute              *bool            `json:"mute,omitempty"`
	Solo              *bool            `json:"solo,omitempty"`
	VolumeDB          string           `json:"volume_db,omitempty" jsonschema:"Track volume as Live shows it, e.g. -6.0 dB (detail=full; needs dB mixer patch)"`
	PlayingSlotIndex  *int             `json:"playing_slot_index,omitempty" jsonschema:"-1 when nothing is playing on this track (detail=full)"`
	Devices           []SoundingDevice `json:"devices,omitempty"`
	ClipSlotsOccupied []int            `json:"clip_slots_occupied,omitempty" jsonschema:"Scene indices that currently have a clip (detail=full)"`
}

type ReturnTrackEntry struct {
	Index int    `json:"index" jsonschema:"0=A, 1=B, ... (matches send_index)"`
	Name  string `json:"name"`
}

type SnapshotOutput struct {
	Detail       string             `json:"detail"`
	TempoBPM     float64            `json:"tempo_bpm"`
	IsPlaying    bool               `json:"is_playing"`
	NumScenes    int                `json:"num_scenes"`
	Scenes       []SceneNameEntry   `json:"scenes"`
	Tracks       []SnapshotTrack    `json:"tracks"`
	ReturnTracks []ReturnTrackEntry `json:"return_tracks,omitempty"`
}

func newAbletonSnapshot(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SnapshotInput, SnapshotOutput]{
		Name:        "ableton_snapshot",
		Description: "Ableton Live: inspect the current session — tempo, playback state, scene names, indexed track names, and return tracks (detail=basic, default), or full sounding state including per-track mute/solo, dB volume, playing slot, device chain, and occupied clip slots (detail=full). Optionally filter tracks with track_index_min/track_index_max.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, in SnapshotInput) (SnapshotOutput, error) {
			return buildSnapshot(ctx, client, in)
		},
	})
}

func buildSnapshot(ctx context.Context, client *live.Client, in SnapshotInput) (SnapshotOutput, error) {
	detail := strings.ToLower(strings.TrimSpace(in.Detail))
	if detail == "" {
		detail = "basic"
	}
	if detail != "basic" && detail != "full" {
		return SnapshotOutput{}, fmt.Errorf("detail must be basic or full, got %q", in.Detail)
	}
	if (in.TrackIndexMin == nil) != (in.TrackIndexMax == nil) {
		return SnapshotOutput{}, fmt.Errorf("track_index_min and track_index_max must both be provided together")
	}
	if in.TrackIndexMin != nil {
		if *in.TrackIndexMin < 0 || *in.TrackIndexMax < 0 || *in.TrackIndexMin > *in.TrackIndexMax {
			return SnapshotOutput{}, fmt.Errorf("track_index_min (%d) and track_index_max (%d) must be >= 0 with track_index_min <= track_index_max", *in.TrackIndexMin, *in.TrackIndexMax)
		}
	}

	tempo, err := client.Tempo(ctx)
	if err != nil {
		return SnapshotOutput{}, fmt.Errorf("get tempo: %w", err)
	}
	isPlaying, err := client.IsPlaying(ctx)
	if err != nil {
		return SnapshotOutput{}, fmt.Errorf("get playback state: %w", err)
	}
	sceneNames, err := client.SceneNames(ctx)
	if err != nil {
		return SnapshotOutput{}, fmt.Errorf("get scene names: %w", err)
	}
	scenes := make([]SceneNameEntry, 0, len(sceneNames))
	for i, n := range sceneNames {
		scenes = append(scenes, SceneNameEntry{Index: i, Name: n})
	}

	out := SnapshotOutput{
		Detail:    detail,
		TempoBPM:  tempo,
		IsPlaying: isPlaying,
		NumScenes: len(scenes),
		Scenes:    scenes,
		Tracks:    []SnapshotTrack{},
	}

	// Best-effort return tracks (older patches may omit this handler).
	if rts, err := client.ReturnTracks(ctx); err == nil && len(rts) > 0 {
		returns := make([]ReturnTrackEntry, 0, len(rts))
		for _, r := range rts {
			returns = append(returns, ReturnTrackEntry{Index: r.Index, Name: r.Name})
		}
		out.ReturnTracks = returns
	}

	if detail == "basic" {
		var names []string
		startIndex := 0
		if in.TrackIndexMin != nil {
			startIndex = *in.TrackIndexMin
			names, err = client.TrackNamesRange(ctx, *in.TrackIndexMin, *in.TrackIndexMax)
		} else {
			names, err = client.TrackNames(ctx)
		}
		if err != nil {
			return SnapshotOutput{}, fmt.Errorf("get track names: %w", err)
		}
		tracks := make([]SnapshotTrack, 0, len(names))
		for i, name := range names {
			tracks = append(tracks, SnapshotTrack{
				Index: startIndex + i,
				Name:  name,
			})
		}
		out.Tracks = tracks
		return out, nil
	}

	numTracks, err := client.NumTracks(ctx)
	if err != nil {
		return SnapshotOutput{}, fmt.Errorf("get num tracks: %w", err)
	}
	if numTracks == 0 {
		return out, nil
	}

	grid, err := client.SoundingTrackGrid(ctx, numTracks, len(scenes))
	if err != nil {
		return SnapshotOutput{}, fmt.Errorf("get track_data: %w", err)
	}

	// Bonus: an old patch just leaves dB levels out.
	levels, _ := mixer.QueryTrackVolumesDB(ctx, client)

	tracks := make([]SnapshotTrack, 0, len(grid))
	for _, g := range grid {
		if in.TrackIndexMin != nil && (g.Index < *in.TrackIndexMin || g.Index >= *in.TrackIndexMax) {
			continue
		}
		rawDevs, err := client.DevicesSummary(ctx, g.Index)
		if err != nil {
			return SnapshotOutput{}, err
		}
		devs := make([]SoundingDevice, 0, len(rawDevs))
		for _, d := range rawDevs {
			devs = append(devs, SoundingDevice{
				Index:     d.Index,
				Name:      d.Name,
				ClassName: d.ClassName,
			})
		}
		mute := g.Mute
		solo := g.Solo
		playingSlot := g.PlayingSlotIndex
		occupied := g.ClipSlotsOccupied
		if occupied == nil {
			occupied = []int{}
		}
		volDB := ""
		if g.Index < len(levels) {
			volDB = levels[g.Index].Display
		}
		tracks = append(tracks, SnapshotTrack{
			Index:             g.Index,
			Name:              g.Name,
			Mute:              &mute,
			Solo:              &solo,
			VolumeDB:          volDB,
			PlayingSlotIndex:  &playingSlot,
			Devices:           devs,
			ClipSlotsOccupied: occupied,
		})
	}
	out.Tracks = tracks
	return out, nil
}
