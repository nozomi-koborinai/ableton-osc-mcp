package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/abletonosc"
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

func parseClipNotesResponse(res []interface{}) (int, int, []MidiNote, error) {
	if err := ensureResponseLen(res, 2); err != nil {
		return 0, 0, nil, err
	}
	trackIndex, err := abletonosc.AsInt(res[0])
	if err != nil {
		return 0, 0, nil, err
	}
	clipIndex, err := abletonosc.AsInt(res[1])
	if err != nil {
		return 0, 0, nil, err
	}

	payload := res[2:]
	if len(payload)%5 != 0 {
		return 0, 0, nil, fmt.Errorf("unexpected notes payload: %v", payload)
	}

	notes := make([]MidiNote, 0, len(payload)/5)
	for i := 0; i < len(payload); i += 5 {
		pitch, err := abletonosc.AsInt(payload[i])
		if err != nil {
			return 0, 0, nil, err
		}
		startTime, err := abletonosc.AsFloat64(payload[i+1])
		if err != nil {
			return 0, 0, nil, err
		}
		duration, err := abletonosc.AsFloat64(payload[i+2])
		if err != nil {
			return 0, 0, nil, err
		}
		velocity, err := abletonosc.AsInt(payload[i+3])
		if err != nil {
			return 0, 0, nil, err
		}
		mute, err := abletonosc.AsBool(payload[i+4])
		if err != nil {
			return 0, 0, nil, err
		}
		m := mute
		notes = append(notes, MidiNote{
			Pitch:     pitch,
			StartTime: startTime,
			Duration:  duration,
			Velocity:  velocity,
			Mute:      &m,
		})
	}
	return trackIndex, clipIndex, notes, nil
}

func NewAbletonFireClipSlot(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[FireClipSlotInput, FiredOutput]{
		Name:        "ableton_fire_clip_slot",
		Description: "Ableton Live: fire clip slot",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input FireClipSlotInput) (FiredOutput, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
				return FiredOutput{}, err
			}
			if err := client.Send("/live/clip_slot/fire", int32(input.TrackIndex), int32(input.ClipIndex)); err != nil {
				return FiredOutput{}, err
			}
			return FiredOutput{Fired: true}, nil
		},
	})
}

func NewAbletonStopClip(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[StopClipInput, SentOutput]{
		Name:        "ableton_stop_clip",
		Description: "Ableton Live: stop a clip",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input StopClipInput) (SentOutput, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
				return SentOutput{}, err
			}
			if err := client.Send("/live/clip/stop", int32(input.TrackIndex), int32(input.ClipIndex)); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func NewAbletonDuplicateClipTo(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[DuplicateClipToInput, SentOutput]{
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
			if err := client.Send("/live/clip_slot/duplicate_clip_to",
				int32(input.TrackIndex),
				int32(input.ClipIndex),
				int32(targetTrack),
				int32(input.TargetClipIndex),
			); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}
