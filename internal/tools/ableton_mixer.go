package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

type MixerLevelInput struct {
	TrackIndex int      `json:"track_index" jsonschema:"Track index (0-based regular tracks), or -1 for Master track (requires master patch)" schema:"minimum=-1"`
	SendIndex  *int     `json:"send_index,omitempty" jsonschema:"Optional return index (0=A, 1=B, …) to read/set a track send instead of track volume (regular tracks only)" schema:"minimum=0"`
	Value      *float64 `json:"value,omitempty" jsonschema:"Set raw fader/send position 0.0-1.0 (~0.85 = 0 dB). Pass at most one of value, db, delta_db; omit all three to read" schema:"minimum=0,maximum=1"`
	DB         *float64 `json:"db,omitempty" jsonschema:"Set absolute level in dB as Live displays it (e.g. -6). -70 or lower means silence/off"`
	DeltaDB    *float64 `json:"delta_db,omitempty" jsonschema:"Change from the current level in dB (e.g. -2 turns it down 2 dB)"`
}

type TrackSend struct {
	SendIndex  int     `json:"send_index"`
	ReturnName string  `json:"return_name,omitempty"`
	Value      float64 `json:"value" jsonschema:"Normalized send amount (~0..1; ~0.85 ≈ 0 dB)"`
	Display    string  `json:"display,omitempty" jsonschema:"Send level as Live shows it, e.g. -12.0 dB (needs dB mixer patch)"`
}

type MixerLevelOutput struct {
	TrackIndex   int                `json:"track_index" jsonschema:"0-based track index, or -1 for Master"`
	SendIndex    *int               `json:"send_index,omitempty"`
	Value        float64            `json:"value" jsonschema:"Raw fader/send position (0.0-1.0)"`
	Display      string             `json:"display,omitempty" jsonschema:"Level as Live shows it, e.g. -6.0 dB (needs dB mixer patch)"`
	Sends        []TrackSend        `json:"sends,omitempty" jsonschema:"Populated when reading a regular track without send_index"`
	ReturnTracks []ReturnTrackEntry `json:"return_tracks,omitempty" jsonschema:"Populated when reading a regular track without send_index (0=A, 1=B, ...)"`
}

type MeterInput struct {
	TrackIndex int `json:"track_index" jsonschema:"Track index (0-based regular tracks), or -1 for Master track (requires master patch)" schema:"minimum=-1"`
}

type MeterOutput struct {
	TrackIndex int     `json:"track_index" jsonschema:"0-based track index, or -1 for Master"`
	Level      float64 `json:"level" jsonschema:"Combined output meter level (0.0-1.0)"`
	Left       float64 `json:"left"`
	Right      float64 `json:"right"`
}

type MixTrackLevel struct {
	TrackIndex int     `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	Volume     float64 `json:"volume" jsonschema:"Track volume, raw 0.0-1.0. Restoring a snapshot uses this value"`
	VolumeDB   string  `json:"volume_db,omitempty" jsonschema:"Level as Live shows it, e.g. -6.0 dB (needs dB mixer patch). Informational; ignored when restoring"`
}

type MixSnapshotInput struct {
	Action       string          `json:"action" jsonschema:"Action: capture or restore" schema:"enum=capture,enum=restore"`
	TrackIndices []int           `json:"track_indices,omitempty" jsonschema:"For capture: tracks to include; omit to capture all regular tracks"`
	Tracks       []MixTrackLevel `json:"tracks,omitempty" jsonschema:"For restore: snapshot tracks returned by action=capture"`
}

type MixSnapshotOutput struct {
	Action string          `json:"action"`
	Tracks []MixTrackLevel `json:"tracks"`
}

type AutogainTracksInput struct {
	TrackIndices  []int    `json:"track_indices,omitempty" jsonschema:"Tracks to adjust; omit to include all regular tracks"`
	TargetLevel   *float64 `json:"target_level,omitempty" jsonschema:"Target output meter level 0-1 (default 0.45)" schema:"minimum=0.05,maximum=0.95"`
	Tolerance     *float64 `json:"tolerance,omitempty" jsonschema:"Acceptable meter error (default 0.05)" schema:"minimum=0.01,maximum=0.3"`
	MaxIterations *int     `json:"max_iterations,omitempty" jsonschema:"Max adjust loops per track (default 6)" schema:"minimum=1,maximum=20"`
	SettleMs      *int     `json:"settle_ms,omitempty" jsonschema:"Wait after each volume change in ms (default 150)" schema:"minimum=0,maximum=2000"`
}

type AutogainTrackResult struct {
	TrackIndex   int     `json:"track_index"`
	Status       string  `json:"status" jsonschema:"ok, silent, unchanged, capped, or partial"`
	VolumeBefore float64 `json:"volume_before"`
	VolumeAfter  float64 `json:"volume_after"`
	MeterBefore  float64 `json:"meter_before"`
	MeterAfter   float64 `json:"meter_after"`
	Iterations   int     `json:"iterations"`
}

type AutogainTracksOutput struct {
	TargetLevel float64               `json:"target_level"`
	Tolerance   float64               `json:"tolerance"`
	Results     []AutogainTrackResult `json:"results"`
}

func newAbletonMixerLevel(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[MixerLevelInput, MixerLevelOutput]{
		Name:        "ableton_mixer_level",
		Description: "Ableton Live: get or set volume/send levels for a regular track (track_index >= 0), a track send (with send_index 0=A, 1=B, …), or Master (track_index=-1, requires master patch). Omit value/db/delta_db to read (reading a regular track without send_index also returns all sends and return tracks); pass exactly one of db, delta_db, or value (0.0-1.0) to set.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in MixerLevelInput) (MixerLevelOutput, error) {
			return handleMixerLevel(ctx, client, in)
		},
	})
}

func handleMixerLevel(ctx context.Context, client *live.Client, in MixerLevelInput) (MixerLevelOutput, error) {
	if in.TrackIndex < live.MasterTrack {
		return MixerLevelOutput{}, errors.New("track_index must be -1 (Master) or >= 0")
	}
	if in.SendIndex != nil {
		if in.TrackIndex == live.MasterTrack {
			return MixerLevelOutput{}, errors.New("send_index is not supported on Master track (track_index=-1)")
		}
		if *in.SendIndex < 0 {
			return MixerLevelOutput{}, errors.New("send_index must be >= 0")
		}
	}

	isWrite := in.Value != nil || in.DB != nil || in.DeltaDB != nil
	if !isWrite {
		return readMixerLevel(ctx, client, in)
	}

	var target live.MixerTarget
	switch {
	case in.TrackIndex == live.MasterTrack:
		target = live.MasterVolumeTarget()
	case in.SendIndex != nil:
		target = live.TrackSendTarget(in.TrackIndex, *in.SendIndex)
	default:
		target = live.TrackVolumeTarget(in.TrackIndex)
	}

	level, err := mixer.ApplyLevelChange(ctx, client, target,
		mixer.LevelChange{Raw: in.Value, DB: in.DB, DeltaDB: in.DeltaDB}, "value")
	if err != nil {
		return MixerLevelOutput{}, err
	}
	out := MixerLevelOutput{
		TrackIndex: in.TrackIndex,
		Value:      level.Raw,
		Display:    level.Display,
	}
	if in.SendIndex != nil {
		s := *in.SendIndex
		out.SendIndex = &s
	}
	return out, nil
}

func readMixerLevel(ctx context.Context, client *live.Client, in MixerLevelInput) (MixerLevelOutput, error) {
	if in.TrackIndex == live.MasterTrack {
		v, err := client.TrackVolumeRaw(ctx, live.MasterTrack)
		if err != nil {
			return MixerLevelOutput{}, err
		}
		out := MixerLevelOutput{TrackIndex: live.MasterTrack, Value: v}
		if level, err := mixer.QueryLevel(ctx, client, live.MasterVolumeTarget()); err == nil {
			out.Display = level.Display
		}
		return out, nil
	}

	if in.SendIndex != nil {
		si := *in.SendIndex
		v, err := client.TrackSend(ctx, in.TrackIndex, si)
		if err != nil {
			return MixerLevelOutput{}, err
		}
		out := MixerLevelOutput{TrackIndex: in.TrackIndex, SendIndex: &si, Value: v}
		if level, err := mixer.QueryLevel(ctx, client, live.TrackSendTarget(in.TrackIndex, si)); err == nil {
			out.Display = level.Display
		}
		return out, nil
	}

	v, err := client.TrackVolumeRaw(ctx, in.TrackIndex)
	if err != nil {
		return MixerLevelOutput{}, err
	}
	out := MixerLevelOutput{TrackIndex: in.TrackIndex, Value: v}
	if level, err := mixer.QueryLevel(ctx, client, live.TrackVolumeTarget(in.TrackIndex)); err == nil {
		out.Display = level.Display
	}

	// Best-effort sends + return track names so callers have full routing context.
	var returns []live.ReturnTrack
	if rts, err := client.ReturnTracks(ctx); err == nil {
		returns = rts
		out.ReturnTracks = make([]ReturnTrackEntry, 0, len(rts))
		for _, r := range rts {
			out.ReturnTracks = append(out.ReturnTracks, ReturnTrackEntry{Index: r.Index, Name: r.Name})
		}
	}
	n := len(returns)
	if n == 0 {
		if _, err := client.TrackSend(ctx, in.TrackIndex, 0); err == nil {
			n = 1
		}
	}
	if n > 0 {
		sends := make([]TrackSend, 0, n)
		for i := 0; i < n; i++ {
			sv, err := client.TrackSend(ctx, in.TrackIndex, i)
			if err != nil {
				break
			}
			s := TrackSend{SendIndex: i, Value: sv}
			if i < len(returns) {
				s.ReturnName = returns[i].Name
			}
			if level, err := mixer.QueryLevel(ctx, client, live.TrackSendTarget(in.TrackIndex, i)); err == nil {
				s.Display = level.Display
			}
			sends = append(sends, s)
		}
		out.Sends = sends
	}
	return out, nil
}

func newAbletonMeter(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[MeterInput, MeterOutput]{
		Name:        "ableton_meter",
		Description: "Ableton Live: get output meter levels for a regular track (track_index >= 0) or Master (track_index=-1, requires master patch).",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, in MeterInput) (MeterOutput, error) {
			if in.TrackIndex < live.MasterTrack {
				return MeterOutput{}, errors.New("track_index must be -1 (Master) or >= 0")
			}
			m, err := client.TrackMeter(ctx, in.TrackIndex)
			if err != nil {
				return MeterOutput{}, err
			}
			return MeterOutput{TrackIndex: in.TrackIndex, Level: m.Level, Left: m.Left, Right: m.Right}, nil
		},
	})
}

func newAbletonMixSnapshot(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[MixSnapshotInput, MixSnapshotOutput]{
		Name:        "ableton_mix_snapshot",
		Description: "Ableton Live: capture current track volumes (raw and in dB) with action=capture, or restore a previously captured snapshot with action=restore. Not needed around ableton_audition, which restores faders itself.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in MixSnapshotInput) (MixSnapshotOutput, error) {
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "capture":
				tracks, err := mixer.CaptureSnapshot(ctx, client, in.TrackIndices)
				if err != nil {
					return MixSnapshotOutput{}, err
				}
				return MixSnapshotOutput{Action: "capture", Tracks: fromMixerTrackLevels(tracks)}, nil
			case "restore":
				restored, err := mixer.RestoreSnapshot(ctx, client, toMixerTrackLevels(in.Tracks))
				if err != nil {
					return MixSnapshotOutput{}, err
				}
				return MixSnapshotOutput{Action: "restore", Tracks: fromMixerTrackLevels(restored)}, nil
			default:
				return MixSnapshotOutput{}, fmt.Errorf("action must be capture or restore, got %q", in.Action)
			}
		},
	})
}

func newAbletonAutogain(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[AutogainTracksInput, AutogainTracksOutput]{
		Name:        "ableton_autogain",
		Description: "Ableton Live: iteratively adjust track volumes toward a target meter level while audio is playing.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, in AutogainTracksInput) (AutogainTracksOutput, error) {
			return autogainTracks(ctx, client, in, timing.Sleep)
		},
	})
}

func autogainTracks(ctx context.Context, client *live.Client, input AutogainTracksInput, sleep timing.Sleeper) (AutogainTracksOutput, error) {
	res, err := mixer.Autogain(ctx, client, mixer.AutogainOptions{
		TrackIndices:  input.TrackIndices,
		TargetLevel:   input.TargetLevel,
		Tolerance:     input.Tolerance,
		MaxIterations: input.MaxIterations,
		SettleMs:      input.SettleMs,
	}, sleep)
	if err != nil {
		return AutogainTracksOutput{}, err
	}
	results := make([]AutogainTrackResult, len(res.Results))
	for i, r := range res.Results {
		results[i] = AutogainTrackResult{
			TrackIndex:   r.TrackIndex,
			Status:       r.Status,
			VolumeBefore: r.VolumeBefore,
			VolumeAfter:  r.VolumeAfter,
			MeterBefore:  r.MeterBefore,
			MeterAfter:   r.MeterAfter,
			Iterations:   r.Iterations,
		}
	}
	return AutogainTracksOutput{
		TargetLevel: res.TargetLevel,
		Tolerance:   res.Tolerance,
		Results:     results,
	}, nil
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
