package tools

import (
	"context"
	"errors"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type StopClipInput struct {
	TrackIndex int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex  int `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
}

type DuplicateClipToInput struct {
	TrackIndex       int  `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex        int  `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
	TargetClipIndex  int  `json:"target_clip_index" jsonschema:"Target clip slot (scene) index to duplicate to" schema:"minimum=0"`
	TargetTrackIndex *int `json:"target_track_index,omitempty" jsonschema:"Target track index; omit to duplicate within the same track" schema:"minimum=0"`
}

type HasClipOutput struct {
	HasClip bool `json:"has_clip"`
}

type FireClipSlotInput struct {
	TrackIndex int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex  int `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
}

type FiredOutput struct {
	Fired bool `json:"fired"`
}

func midiNotesFromLive(in []live.Note) []MidiNote {
	out := make([]MidiNote, 0, len(in))
	for _, n := range in {
		m := n.Mute
		out = append(out, MidiNote{
			Pitch:     n.Pitch,
			StartTime: n.StartTime,
			Duration:  n.Duration,
			Velocity:  n.Velocity,
			Mute:      &m,
		})
	}
	return out
}

func liveNotesFromMidi(in []MidiNote) []live.Note {
	out := make([]live.Note, 0, len(in))
	for _, n := range in {
		out = append(out, live.Note{
			Pitch:     n.Pitch,
			StartTime: n.StartTime,
			Duration:  n.Duration,
			Velocity:  n.Velocity,
			Mute:      n.Mute != nil && *n.Mute,
		})
	}
	return out
}

func parseClipNotesResponse(res []any) (int, int, []MidiNote, error) {
	trackIndex, clipIndex, raw, err := live.ParseClipNotes(res)
	if err != nil {
		return 0, 0, nil, err
	}
	return trackIndex, clipIndex, midiNotesFromLive(raw), nil
}

func newAbletonFireClipSlot(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[FireClipSlotInput, FiredOutput]{
		Name:        "ableton_fire_clip_slot",
		Description: "Ableton Live: fire clip slot",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input FireClipSlotInput) (FiredOutput, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
				return FiredOutput{}, err
			}
			if err := client.FireClipSlot(ctx, input.TrackIndex, input.ClipIndex); err != nil {
				return FiredOutput{}, err
			}
			return FiredOutput{Fired: true}, nil
		},
	})
}

func newAbletonStopClip(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[StopClipInput, SentOutput]{
		Name:        "ableton_stop_clip",
		Description: "Ableton Live: stop a clip",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input StopClipInput) (SentOutput, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
				return SentOutput{}, err
			}
			if err := client.StopClip(ctx, input.TrackIndex, input.ClipIndex); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func newAbletonDuplicateClipTo(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[DuplicateClipToInput, SentOutput]{
		Name:        "ableton_duplicate_clip_to",
		Description: "Ableton Live: duplicate a clip to another slot (same track by default, or cross-track when target_track_index is set)",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input DuplicateClipToInput) (SentOutput, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
				return SentOutput{}, err
			}
			if input.TargetClipIndex < 0 {
				return SentOutput{}, errors.New("target_clip_index must be >= 0")
			}
			targetTrack := input.TrackIndex
			if input.TargetTrackIndex != nil {
				if *input.TargetTrackIndex < 0 {
					return SentOutput{}, errors.New("target_track_index must be >= 0")
				}
				targetTrack = *input.TargetTrackIndex
			}
			if err := client.DuplicateClipTo(ctx, input.TrackIndex, input.ClipIndex, targetTrack, input.TargetClipIndex); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}
