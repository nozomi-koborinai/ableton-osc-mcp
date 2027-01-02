package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

type ClipActionInput struct {
	Action           string `json:"action" jsonschema:"Clip action: fire, stop, duplicate, or delete" schema:"enum=fire,enum=stop,enum=duplicate,enum=delete"`
	TrackIndex       int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex        int    `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
	TargetClipIndex  *int   `json:"target_clip_index,omitempty" jsonschema:"For duplicate: target clip slot (scene) index" schema:"minimum=0"`
	TargetTrackIndex *int   `json:"target_track_index,omitempty" jsonschema:"For duplicate: optional target track index (defaults to track_index)" schema:"minimum=0"`
	Confirm          bool   `json:"confirm,omitempty" jsonschema:"For delete, and for duplicate onto an occupied target slot: must be true to execute when a clip is present; omit/false returns a preview without changing anything"`
}

type ClipActionOutput struct {
	Action           string `json:"action"`
	TrackIndex       int    `json:"track_index"`
	ClipIndex        int    `json:"clip_index"`
	TargetTrackIndex *int   `json:"target_track_index,omitempty"`
	TargetClipIndex  *int   `json:"target_clip_index,omitempty"`
	Fired            *bool  `json:"fired,omitempty"`
	Stopped          *bool  `json:"stopped,omitempty"`
	Duplicated       *bool  `json:"duplicated,omitempty"`
	HadClip          *bool  `json:"had_clip,omitempty"`
	Deleted          *bool  `json:"deleted,omitempty"`
}

type ClipPropertiesInput struct {
	TrackIndex  int      `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex   int      `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
	PitchCoarse *int     `json:"pitch_coarse,omitempty" jsonschema:"Audio clips: transpose in semitones (-48..48)"`
	PitchFine   *int     `json:"pitch_fine,omitempty" jsonschema:"Audio clips: detune in cents (-50..50)"`
	Warping     *bool    `json:"warping,omitempty" jsonschema:"Audio clips: enable or disable warping"`
	WarpMode    string   `json:"warp_mode,omitempty" jsonschema:"Audio clips: Beats, Tones, Texture, Re-Pitch, Complex, REX, or Complex Pro"`
	MatchTempo  bool     `json:"match_tempo,omitempty" jsonschema:"Audio clips: enable warping so the clip follows project tempo (uses warp_mode or defaults to Beats)"`
	StartMarker *float64 `json:"start_marker,omitempty" jsonschema:"Start marker in beats (>= 0)"`
	EndMarker   *float64 `json:"end_marker,omitempty" jsonschema:"End marker in beats (>= 0)"`
	LoopStart   *float64 `json:"loop_start,omitempty" jsonschema:"Loop start in beats (>= 0)"`
	LoopEnd     *float64 `json:"loop_end,omitempty" jsonschema:"Loop end in beats (>= 0)"`
	Fire        bool     `json:"fire,omitempty" jsonschema:"If true, fire the clip after applying property updates"`
}

type ClipProperties struct {
	TrackIndex        int      `json:"track_index"`
	ClipIndex         int      `json:"clip_index"`
	IsAudioClip       bool     `json:"is_audio_clip"`
	LengthBeats       float64  `json:"length_beats"`
	LengthBeatsBefore *float64 `json:"length_beats_before,omitempty"`
	TempoBPM          *float64 `json:"tempo_bpm,omitempty"`
	FilePath          string   `json:"file_path,omitempty"`
	Gain              *float64 `json:"gain,omitempty"`
	GainDisplay       string   `json:"gain_display,omitempty"`
	PitchCoarse       *int     `json:"pitch_coarse,omitempty" jsonschema:"Transpose in semitones (audio clips)"`
	PitchFine         *int     `json:"pitch_fine,omitempty" jsonschema:"Detune in cents (audio clips)"`
	WarpMode          *int     `json:"warp_mode,omitempty"`
	WarpModeName      string   `json:"warp_mode_name,omitempty"`
	Warping           *bool    `json:"warping,omitempty"`
	StartMarker       *float64 `json:"start_marker,omitempty"`
	EndMarker         *float64 `json:"end_marker,omitempty"`
	LoopStart         *float64 `json:"loop_start,omitempty"`
	LoopEnd           *float64 `json:"loop_end,omitempty"`
	Fired             *bool    `json:"fired,omitempty"`
}

type ExtractClipRegionInput struct {
	TrackIndex      int     `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	SourceClipIndex int     `json:"source_clip_index" jsonschema:"Slot holding the source audio clip" schema:"minimum=0"`
	TargetClipIndex int     `json:"target_clip_index" jsonschema:"Empty slot to place the extracted region" schema:"minimum=0"`
	StartBeats      float64 `json:"start_beats" jsonschema:"Region start within the source clip (beats)"`
	EndBeats        float64 `json:"end_beats" jsonschema:"Region end within the source clip (beats)"`
	Name            string  `json:"name,omitempty" jsonschema:"Optional name for the new clip"`
	Loop            *bool   `json:"loop,omitempty" jsonschema:"Loop the extracted region (default true)"`
}

type ExtractClipRegionOutput struct {
	TrackIndex  int     `json:"track_index"`
	ClipIndex   int     `json:"clip_index"`
	StartMarker float64 `json:"start_marker"`
	EndMarker   float64 `json:"end_marker"`
	LoopStart   float64 `json:"loop_start"`
	LoopEnd     float64 `json:"loop_end"`
	LengthBeats float64 `json:"length_beats"`
	Name        string  `json:"name,omitempty"`
}

func requireAudioClip(ctx context.Context, client *live.Client, track, clip int) error {
	isAudio, err := client.ClipIsAudio(ctx, track, clip)
	if err != nil {
		return fmt.Errorf("clip not found or slot empty: %w", err)
	}
	if !isAudio {
		return errors.New("clip is not an audio clip (pitch/warp apply to audio clips only)")
	}
	return nil
}

// describeClip names a clip for a confirmation preview.
func describeClip(ctx context.Context, client *live.Client, track, clip int) string {
	desc := fmt.Sprintf("clip on track %d slot %d", track, clip)
	if clipName, err := client.ClipName(ctx, track, clip); err == nil && clipName != "" {
		desc += fmt.Sprintf(" (%q)", clipName)
	}
	return desc
}

func newAbletonClipAction(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ClipActionInput, ClipActionOutput]{
		Name:        "ableton_clip_action",
		Description: "Ableton Live: fire, stop, duplicate (same track or cross-track), or delete a Session clip slot. Deleting an occupied slot requires confirm=true (omit/false returns a preview with the clip name without deleting; empty slots are an idempotent no-op). Duplicating onto an occupied target slot likewise requires confirm=true, because it replaces that clip.",
		Annotations: mcpserver.Destructive(),
		Handler: func(ctx context.Context, in ClipActionInput) (ClipActionOutput, error) {
			if err := validateTrackClipIndices(in.TrackIndex, in.ClipIndex); err != nil {
				return ClipActionOutput{}, err
			}
			action := strings.ToLower(strings.TrimSpace(in.Action))
			switch action {
			case "fire":
				if err := client.FireClipSlot(ctx, in.TrackIndex, in.ClipIndex); err != nil {
					return ClipActionOutput{}, err
				}
				v := true
				return ClipActionOutput{Action: "fire", TrackIndex: in.TrackIndex, ClipIndex: in.ClipIndex, Fired: &v}, nil

			case "stop":
				if err := client.StopClip(ctx, in.TrackIndex, in.ClipIndex); err != nil {
					return ClipActionOutput{}, err
				}
				v := true
				return ClipActionOutput{Action: "stop", TrackIndex: in.TrackIndex, ClipIndex: in.ClipIndex, Stopped: &v}, nil

			case "duplicate":
				if in.TargetClipIndex == nil || *in.TargetClipIndex < 0 {
					return ClipActionOutput{}, errors.New("target_clip_index (>= 0) is required for duplicate")
				}
				targetTrack := in.TrackIndex
				if in.TargetTrackIndex != nil {
					if *in.TargetTrackIndex < 0 {
						return ClipActionOutput{}, errors.New("target_track_index must be >= 0")
					}
					targetTrack = *in.TargetTrackIndex
				}
				if !in.Confirm {
					occupied, err := client.SlotHasClip(ctx, targetTrack, *in.TargetClipIndex)
					if err != nil {
						return ClipActionOutput{}, fmt.Errorf("check target has_clip: %w", err)
					}
					if occupied {
						return ClipActionOutput{}, requireConfirm(false, "overwrite_clip", describeClip(ctx, client, targetTrack, *in.TargetClipIndex))
					}
				}
				if err := client.DuplicateClipTo(ctx, in.TrackIndex, in.ClipIndex, targetTrack, *in.TargetClipIndex); err != nil {
					return ClipActionOutput{}, err
				}
				dup := true
				tc := *in.TargetClipIndex
				return ClipActionOutput{
					Action:           "duplicate",
					TrackIndex:       in.TrackIndex,
					ClipIndex:        in.ClipIndex,
					TargetTrackIndex: &targetTrack,
					TargetClipIndex:  &tc,
					Duplicated:       &dup,
				}, nil

			case "delete":
				had, err := client.SlotHasClip(ctx, in.TrackIndex, in.ClipIndex)
				if err != nil {
					return ClipActionOutput{}, fmt.Errorf("check has_clip: %w", err)
				}
				deleted := false
				out := ClipActionOutput{
					Action:     "delete",
					TrackIndex: in.TrackIndex,
					ClipIndex:  in.ClipIndex,
					HadClip:    &had,
					Deleted:    &deleted,
				}
				if !had {
					return out, nil
				}
				if !in.Confirm {
					return ClipActionOutput{}, requireConfirm(false, "delete_clip", describeClip(ctx, client, in.TrackIndex, in.ClipIndex))
				}
				if err := client.DeleteClip(ctx, in.TrackIndex, in.ClipIndex); err != nil {
					return ClipActionOutput{}, fmt.Errorf("delete clip: %w", err)
				}
				still, err := client.SlotHasClip(ctx, in.TrackIndex, in.ClipIndex)
				if err != nil {
					return ClipActionOutput{}, fmt.Errorf("verify delete: %w", err)
				}
				if still {
					return ClipActionOutput{}, errors.New("delete_clip did not clear the slot")
				}
				deleted = true
				out.Deleted = &deleted
				return out, nil

			default:
				return ClipActionOutput{}, fmt.Errorf("action must be fire, stop, duplicate, or delete, got %q", in.Action)
			}
		},
	})
}

func newAbletonClipProperties(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ClipPropertiesInput, ClipProperties]{
		Name:        "ableton_clip_properties",
		Description: "Ableton Live: get a clip's edit properties (when called with only track_index and clip_index) or update pitch (pitch_coarse/pitch_fine), warp (warping/warp_mode/match_tempo), and/or region markers (start_marker/end_marker/loop_start/loop_end), optionally firing the clip afterward.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, in ClipPropertiesInput) (ClipProperties, error) {
			return handleClipProperties(ctx, client, in)
		},
	})
}

func handleClipProperties(ctx context.Context, client *live.Client, in ClipPropertiesInput) (ClipProperties, error) {
	if err := validateTrackClipIndices(in.TrackIndex, in.ClipIndex); err != nil {
		return ClipProperties{}, err
	}

	warpModeStr := strings.TrimSpace(in.WarpMode)
	hasAudioWrite := in.PitchCoarse != nil || in.PitchFine != nil || in.Warping != nil || warpModeStr != "" || in.MatchTempo
	hasRegionWrite := in.StartMarker != nil || in.EndMarker != nil || in.LoopStart != nil || in.LoopEnd != nil
	hasWrite := hasAudioWrite || hasRegionWrite

	// Validate all parameters before mutating Live.
	if in.PitchCoarse != nil && (*in.PitchCoarse < -48 || *in.PitchCoarse > 48) {
		return ClipProperties{}, errors.New("pitch_coarse must be -48..48 semitones")
	}
	if in.PitchFine != nil && (*in.PitchFine < -50 || *in.PitchFine > 50) {
		return ClipProperties{}, errors.New("pitch_fine must be -50..50 cents")
	}
	warpModeIdx := -1
	if warpModeStr != "" {
		idx, ok := live.IndexForName(live.WarpModes, warpModeStr)
		if !ok {
			return ClipProperties{}, fmt.Errorf("invalid warp_mode %q; use one of: Beats, Tones, Texture, Re-Pitch, Complex, REX, Complex Pro", in.WarpMode)
		}
		warpModeIdx = idx
	} else if in.MatchTempo {
		warpModeIdx = 0 // Beats
	}
	for _, m := range []struct {
		name string
		val  *float64
	}{
		{"start_marker", in.StartMarker},
		{"end_marker", in.EndMarker},
		{"loop_start", in.LoopStart},
		{"loop_end", in.LoopEnd},
	} {
		if m.val != nil && *m.val < 0 {
			return ClipProperties{}, fmt.Errorf("%s must be >= 0", m.name)
		}
	}

	var lengthBefore *float64
	var tempoBPM *float64

	if hasWrite {
		if hasAudioWrite {
			if err := requireAudioClip(ctx, client, in.TrackIndex, in.ClipIndex); err != nil {
				return ClipProperties{}, err
			}
		}
		if in.MatchTempo {
			if tempo, err := timing.Tempo(ctx, client); err == nil {
				tempoBPM = &tempo
			}
			if l, err := client.ClipLength(ctx, in.TrackIndex, in.ClipIndex); err == nil && l >= 0 {
				lengthBefore = &l
			}
		}

		if in.PitchCoarse != nil {
			if err := client.SetClipPitchCoarse(ctx, in.TrackIndex, in.ClipIndex, *in.PitchCoarse); err != nil {
				return ClipProperties{}, err
			}
		}
		if in.PitchFine != nil {
			if err := client.SetClipPitchFine(ctx, in.TrackIndex, in.ClipIndex, *in.PitchFine); err != nil {
				return ClipProperties{}, err
			}
		}
		if in.MatchTempo {
			if err := client.SetClipWarping(ctx, in.TrackIndex, in.ClipIndex, true); err != nil {
				return ClipProperties{}, fmt.Errorf("enable warping: %w", err)
			}
		} else if in.Warping != nil {
			if err := client.SetClipWarping(ctx, in.TrackIndex, in.ClipIndex, *in.Warping); err != nil {
				return ClipProperties{}, err
			}
		}
		if warpModeIdx >= 0 {
			if err := client.SetClipWarpMode(ctx, in.TrackIndex, in.ClipIndex, warpModeIdx); err != nil {
				return ClipProperties{}, err
			}
		}
		for _, m := range []struct {
			prop string
			val  *float64
		}{
			{"start_marker", in.StartMarker},
			{"end_marker", in.EndMarker},
			{"loop_start", in.LoopStart},
			{"loop_end", in.LoopEnd},
		} {
			if m.val == nil {
				continue
			}
			if err := client.SetClipProperty(ctx, in.TrackIndex, in.ClipIndex, m.prop, float32(*m.val)); err != nil {
				return ClipProperties{}, err
			}
		}
	}

	props, err := client.ClipProperties(ctx, in.TrackIndex, in.ClipIndex)
	if err != nil {
		return ClipProperties{}, fmt.Errorf("get clip failed (is the slot empty?): %w", err)
	}
	out := ClipProperties{
		TrackIndex:        props.TrackIndex,
		ClipIndex:         props.ClipIndex,
		IsAudioClip:       props.IsAudioClip,
		LengthBeats:       props.LengthBeats,
		LengthBeatsBefore: lengthBefore,
		TempoBPM:          tempoBPM,
		FilePath:          props.FilePath,
		Gain:              props.Gain,
		GainDisplay:       props.GainDisplay,
		PitchCoarse:       props.PitchCoarse,
		PitchFine:         props.PitchFine,
		WarpMode:          props.WarpMode,
		WarpModeName:      props.WarpModeName,
		Warping:           props.Warping,
		StartMarker:       props.StartMarker,
		EndMarker:         props.EndMarker,
		LoopStart:         props.LoopStart,
		LoopEnd:           props.LoopEnd,
	}
	if in.Fire {
		if err := client.FireClipSlot(ctx, in.TrackIndex, in.ClipIndex); err != nil {
			return ClipProperties{}, fmt.Errorf("fire clip: %w", err)
		}
		f := true
		out.Fired = &f
	}
	return out, nil
}

func newAbletonClipExtractRegion(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ExtractClipRegionInput, ExtractClipRegionOutput]{
		Name:        "ableton_clip_extract_region",
		Description: "Ableton Live: copy a region [start_beats, end_beats] of an existing audio clip into an empty slot as a new clip (non-destructive chop). Duplicates the source, then focuses markers/loop to the region.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input ExtractClipRegionInput) (ExtractClipRegionOutput, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.SourceClipIndex); err != nil {
				return ExtractClipRegionOutput{}, err
			}
			if input.TargetClipIndex < 0 {
				return ExtractClipRegionOutput{}, errors.New("target_clip_index must be >= 0")
			}
			if input.TargetClipIndex == input.SourceClipIndex {
				return ExtractClipRegionOutput{}, errors.New("target_clip_index must differ from source_clip_index")
			}
			if input.StartBeats < 0 {
				return ExtractClipRegionOutput{}, errors.New("start_beats must be >= 0")
			}
			if input.EndBeats <= input.StartBeats {
				return ExtractClipRegionOutput{}, errors.New("end_beats must be > start_beats")
			}
			if err := requireAudioClip(ctx, client, input.TrackIndex, input.SourceClipIndex); err != nil {
				return ExtractClipRegionOutput{}, err
			}
			if srcLen, err := client.ClipLength(ctx, input.TrackIndex, input.SourceClipIndex); err == nil && input.EndBeats > srcLen+1e-6 {
				return ExtractClipRegionOutput{}, fmt.Errorf("end_beats %.3f exceeds source clip length %.3f beats", input.EndBeats, srcLen)
			}
			if has, err := client.SlotHasClip(ctx, input.TrackIndex, input.TargetClipIndex); err != nil {
				return ExtractClipRegionOutput{}, fmt.Errorf("check target slot: %w", err)
			} else if has {
				return ExtractClipRegionOutput{}, fmt.Errorf("target slot %d is not empty; choose an empty slot", input.TargetClipIndex)
			}
			if err := client.DuplicateClipTo(ctx, input.TrackIndex, input.SourceClipIndex, input.TrackIndex, input.TargetClipIndex); err != nil {
				return ExtractClipRegionOutput{}, err
			}
			has, err := client.SlotHasClip(ctx, input.TrackIndex, input.TargetClipIndex)
			if err != nil {
				return ExtractClipRegionOutput{}, err
			}
			if !has {
				return ExtractClipRegionOutput{}, errors.New("duplicate did not populate the target slot")
			}

			loopOn := true
			if input.Loop != nil {
				loopOn = *input.Loop
			}
			t, c := input.TrackIndex, input.TargetClipIndex
			if err := client.SetClipLooping(ctx, t, c, loopOn); err != nil {
				return ExtractClipRegionOutput{}, err
			}
			if err := client.SetClipProperty(ctx, t, c, "start_marker", float32(input.StartBeats)); err != nil {
				return ExtractClipRegionOutput{}, err
			}
			if err := client.SetClipProperty(ctx, t, c, "end_marker", float32(input.EndBeats)); err != nil {
				return ExtractClipRegionOutput{}, err
			}
			if loopOn {
				if err := client.SetClipProperty(ctx, t, c, "loop_start", float32(input.StartBeats)); err != nil {
					return ExtractClipRegionOutput{}, err
				}
				if err := client.SetClipProperty(ctx, t, c, "loop_end", float32(input.EndBeats)); err != nil {
					return ExtractClipRegionOutput{}, err
				}
			}
			if input.Name != "" {
				if err := client.SetClipName(ctx, t, c, input.Name); err != nil {
					return ExtractClipRegionOutput{}, err
				}
			}

			out := ExtractClipRegionOutput{TrackIndex: t, ClipIndex: c, Name: input.Name}
			if v, err := client.ClipProperty(ctx, t, c, "start_marker"); err == nil {
				out.StartMarker, _ = osc.AsFloat64(v)
			}
			if v, err := client.ClipProperty(ctx, t, c, "end_marker"); err == nil {
				out.EndMarker, _ = osc.AsFloat64(v)
			}
			if v, err := client.ClipProperty(ctx, t, c, "loop_start"); err == nil {
				out.LoopStart, _ = osc.AsFloat64(v)
			}
			if v, err := client.ClipProperty(ctx, t, c, "loop_end"); err == nil {
				out.LoopEnd, _ = osc.AsFloat64(v)
			}
			if l, err := client.ClipLength(ctx, t, c); err == nil {
				out.LengthBeats = l
			}
			return out, nil
		},
	})
}
