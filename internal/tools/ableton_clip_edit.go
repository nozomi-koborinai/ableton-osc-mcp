package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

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

type ClipPropertiesInput struct {
	TrackIndex int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex  int `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
}

type ClipProperties struct {
	TrackIndex   int      `json:"track_index"`
	ClipIndex    int      `json:"clip_index"`
	IsAudioClip  bool     `json:"is_audio_clip"`
	LengthBeats  float64  `json:"length_beats"`
	FilePath     string   `json:"file_path,omitempty"`
	Gain         *float64 `json:"gain,omitempty"`
	GainDisplay  string   `json:"gain_display,omitempty"`
	PitchCoarse  *int     `json:"pitch_coarse,omitempty" jsonschema:"Transpose in semitones (audio clips)"`
	PitchFine    *int     `json:"pitch_fine,omitempty" jsonschema:"Detune in cents (audio clips)"`
	WarpMode     *int     `json:"warp_mode,omitempty"`
	WarpModeName string   `json:"warp_mode_name,omitempty"`
	Warping      *bool    `json:"warping,omitempty"`
	StartMarker  *float64 `json:"start_marker,omitempty"`
	EndMarker    *float64 `json:"end_marker,omitempty"`
	LoopStart    *float64 `json:"loop_start,omitempty"`
	LoopEnd      *float64 `json:"loop_end,omitempty"`
}

func newAbletonGetClipProperties(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ClipPropertiesInput, ClipProperties]{
		Name:        "ableton_get_clip_properties",
		Description: "Ableton Live: get a clip's edit state. Audio clips: pitch_coarse (transpose semitones), pitch_fine (detune cents), warp_mode/warping, gain, file_path. Both: length, start/end markers, loop. Uses stock AbletonOSC",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input ClipPropertiesInput) (ClipProperties, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
				return ClipProperties{}, err
			}
			props, err := client.ClipProperties(ctx, input.TrackIndex, input.ClipIndex)
			if err != nil {
				return ClipProperties{}, fmt.Errorf("get clip failed (is the slot empty?): %w", err)
			}
			return ClipProperties{
				TrackIndex:   props.TrackIndex,
				ClipIndex:    props.ClipIndex,
				IsAudioClip:  props.IsAudioClip,
				LengthBeats:  props.LengthBeats,
				FilePath:     props.FilePath,
				Gain:         props.Gain,
				GainDisplay:  props.GainDisplay,
				PitchCoarse:  props.PitchCoarse,
				PitchFine:    props.PitchFine,
				WarpMode:     props.WarpMode,
				WarpModeName: props.WarpModeName,
				Warping:      props.Warping,
				StartMarker:  props.StartMarker,
				EndMarker:    props.EndMarker,
				LoopStart:    props.LoopStart,
				LoopEnd:      props.LoopEnd,
			}, nil
		},
	})
}

type SetClipPitchInput struct {
	TrackIndex int  `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex  int  `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
	Coarse     *int `json:"coarse,omitempty" jsonschema:"Transpose in semitones (-48..48)"`
	Fine       *int `json:"fine,omitempty" jsonschema:"Detune in cents (-50..50)"`
}

type ClipPitchOutput struct {
	TrackIndex  int `json:"track_index"`
	ClipIndex   int `json:"clip_index"`
	PitchCoarse int `json:"pitch_coarse"`
	PitchFine   int `json:"pitch_fine"`
}

func newAbletonSetClipPitch(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetClipPitchInput, ClipPitchOutput]{
		Name:        "ableton_set_clip_pitch",
		Description: "Ableton Live: transpose (coarse semitones) and/or detune (fine cents) an audio clip. Key-matching by sample edit, not project tempo. Uses stock AbletonOSC",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetClipPitchInput) (ClipPitchOutput, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
				return ClipPitchOutput{}, err
			}
			if input.Coarse == nil && input.Fine == nil {
				return ClipPitchOutput{}, errors.New("provide coarse and/or fine")
			}
			if err := requireAudioClip(ctx, client, input.TrackIndex, input.ClipIndex); err != nil {
				return ClipPitchOutput{}, err
			}
			if input.Coarse != nil {
				if *input.Coarse < -48 || *input.Coarse > 48 {
					return ClipPitchOutput{}, errors.New("coarse must be -48..48 semitones")
				}
				if err := client.SetClipPitchCoarse(ctx, input.TrackIndex, input.ClipIndex, *input.Coarse); err != nil {
					return ClipPitchOutput{}, err
				}
			}
			if input.Fine != nil {
				if *input.Fine < -50 || *input.Fine > 50 {
					return ClipPitchOutput{}, errors.New("fine must be -50..50 cents")
				}
				if err := client.SetClipPitchFine(ctx, input.TrackIndex, input.ClipIndex, *input.Fine); err != nil {
					return ClipPitchOutput{}, err
				}
			}
			out := ClipPitchOutput{TrackIndex: input.TrackIndex, ClipIndex: input.ClipIndex}
			if v, err := client.ClipProperty(ctx, input.TrackIndex, input.ClipIndex, "pitch_coarse"); err == nil {
				out.PitchCoarse, _ = osc.AsInt(v)
			}
			if v, err := client.ClipProperty(ctx, input.TrackIndex, input.ClipIndex, "pitch_fine"); err == nil {
				out.PitchFine, _ = osc.AsInt(v)
			}
			return out, nil
		},
	})
}

type SetClipWarpInput struct {
	TrackIndex int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex  int    `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
	Warping    *bool  `json:"warping,omitempty" jsonschema:"Enable/disable warping"`
	WarpMode   string `json:"warp_mode,omitempty" jsonschema:"Beats, Tones, Texture, Re-Pitch, Complex, REX, or Complex Pro"`
}

type ClipWarpOutput struct {
	TrackIndex   int    `json:"track_index"`
	ClipIndex    int    `json:"clip_index"`
	Warping      bool   `json:"warping"`
	WarpMode     int    `json:"warp_mode"`
	WarpModeName string `json:"warp_mode_name"`
}

func newAbletonSetClipWarp(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetClipWarpInput, ClipWarpOutput]{
		Name:        "ableton_set_clip_warp",
		Description: "Ableton Live: set an audio clip's warping on/off and/or warp mode (Beats/Tones/Texture/Re-Pitch/Complex/REX/Complex Pro). Uses stock AbletonOSC",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetClipWarpInput) (ClipWarpOutput, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
				return ClipWarpOutput{}, err
			}
			if input.Warping == nil && input.WarpMode == "" {
				return ClipWarpOutput{}, errors.New("provide warping and/or warp_mode")
			}
			if err := requireAudioClip(ctx, client, input.TrackIndex, input.ClipIndex); err != nil {
				return ClipWarpOutput{}, err
			}
			if input.Warping != nil {
				if err := client.SetClipWarping(ctx, input.TrackIndex, input.ClipIndex, *input.Warping); err != nil {
					return ClipWarpOutput{}, err
				}
			}
			if input.WarpMode != "" {
				idx, ok := live.IndexForName(live.WarpModes, input.WarpMode)
				if !ok {
					return ClipWarpOutput{}, fmt.Errorf("invalid warp_mode %q; use one of: Beats, Tones, Texture, Re-Pitch, Complex, REX, Complex Pro", input.WarpMode)
				}
				if err := client.SetClipWarpMode(ctx, input.TrackIndex, input.ClipIndex, idx); err != nil {
					return ClipWarpOutput{}, err
				}
			}
			out := ClipWarpOutput{TrackIndex: input.TrackIndex, ClipIndex: input.ClipIndex}
			if w, err := client.ClipWarping(ctx, input.TrackIndex, input.ClipIndex); err == nil {
				out.Warping = w
			}
			if v, err := client.ClipProperty(ctx, input.TrackIndex, input.ClipIndex, "warp_mode"); err == nil {
				out.WarpMode, _ = osc.AsInt(v)
				out.WarpModeName = live.NameForIndex(live.WarpModes, out.WarpMode)
			}
			return out, nil
		},
	})
}

type SetClipRegionInput struct {
	TrackIndex  int      `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex   int      `json:"clip_index" jsonschema:"Clip slot index (0-based; same row as the scene)" schema:"minimum=0"`
	StartMarker *float64 `json:"start_marker,omitempty" jsonschema:"Start marker in beats"`
	EndMarker   *float64 `json:"end_marker,omitempty" jsonschema:"End marker in beats"`
	LoopStart   *float64 `json:"loop_start,omitempty" jsonschema:"Loop start in beats"`
	LoopEnd     *float64 `json:"loop_end,omitempty" jsonschema:"Loop end in beats"`
}

type ClipRegionOutput struct {
	TrackIndex  int     `json:"track_index"`
	ClipIndex   int     `json:"clip_index"`
	StartMarker float64 `json:"start_marker"`
	EndMarker   float64 `json:"end_marker"`
	LoopStart   float64 `json:"loop_start"`
	LoopEnd     float64 `json:"loop_end"`
}

func newAbletonSetClipRegion(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetClipRegionInput, ClipRegionOutput]{
		Name:        "ableton_set_clip_region",
		Description: "Ableton Live: set a clip's start/end markers and loop points (in beats). Non-destructive way to focus a region before cropping. Uses stock AbletonOSC",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetClipRegionInput) (ClipRegionOutput, error) {
			if err := validateTrackClipIndices(input.TrackIndex, input.ClipIndex); err != nil {
				return ClipRegionOutput{}, err
			}
			if input.StartMarker == nil && input.EndMarker == nil && input.LoopStart == nil && input.LoopEnd == nil {
				return ClipRegionOutput{}, errors.New("provide at least one of start_marker, end_marker, loop_start, loop_end")
			}
			for _, m := range []struct {
				prop string
				val  *float64
			}{
				{"start_marker", input.StartMarker},
				{"end_marker", input.EndMarker},
				{"loop_start", input.LoopStart},
				{"loop_end", input.LoopEnd},
			} {
				if m.val == nil {
					continue
				}
				if *m.val < 0 {
					return ClipRegionOutput{}, fmt.Errorf("%s must be >= 0", m.prop)
				}
				if err := client.SetClipProperty(ctx, input.TrackIndex, input.ClipIndex, m.prop, float32(*m.val)); err != nil {
					return ClipRegionOutput{}, err
				}
			}
			out := ClipRegionOutput{TrackIndex: input.TrackIndex, ClipIndex: input.ClipIndex}
			if v, err := client.ClipProperty(ctx, input.TrackIndex, input.ClipIndex, "start_marker"); err == nil {
				out.StartMarker, _ = osc.AsFloat64(v)
			}
			if v, err := client.ClipProperty(ctx, input.TrackIndex, input.ClipIndex, "end_marker"); err == nil {
				out.EndMarker, _ = osc.AsFloat64(v)
			}
			if v, err := client.ClipProperty(ctx, input.TrackIndex, input.ClipIndex, "loop_start"); err == nil {
				out.LoopStart, _ = osc.AsFloat64(v)
			}
			if v, err := client.ClipProperty(ctx, input.TrackIndex, input.ClipIndex, "loop_end"); err == nil {
				out.LoopEnd, _ = osc.AsFloat64(v)
			}
			return out, nil
		},
	})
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

func newAbletonExtractClipRegion(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ExtractClipRegionInput, ExtractClipRegionOutput]{
		Name:        "ableton_extract_clip_region",
		Description: "Ableton Live: copy a region [start_beats, end_beats] of an existing audio clip into an empty slot as a new clip (non-destructive chop). Duplicates the source, then focuses markers/loop to the region. Turns one long sample into per-hit clips. Uses stock AbletonOSC",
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
			// Focus the duplicated (full-length) clip down to the region. Order is
			// safe because the region is a sub-range of the existing [0, length].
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
