package live

import (
	"context"
	"errors"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// WarpModes indexes the Live Object Model Clip.warp_mode enum.
var WarpModes = []string{"Beats", "Tones", "Texture", "Re-Pitch", "Complex", "REX", "Complex Pro"}

// Note is one MIDI note in a Live clip.
type Note struct {
	Pitch     int
	StartTime float64
	Duration  float64
	Velocity  int
	Mute      bool
}

// ClipProperties holds the editable state of a Session clip.
type ClipProperties struct {
	TrackIndex   int
	ClipIndex    int
	IsAudioClip  bool
	LengthBeats  float64
	FilePath     string
	Gain         *float64
	GainDisplay  string
	PitchCoarse  *int
	PitchFine    *int
	WarpMode     *int
	WarpModeName string
	Warping      *bool
	StartMarker  *float64
	EndMarker    *float64
	LoopStart    *float64
	LoopEnd      *float64
}

// SlotHasClip reports whether the given clip slot currently contains a clip.
func (c *Client) SlotHasClip(ctx context.Context, trackIndex, clipIndex int) (bool, error) {
	res, err := c.transport.Query(ctx, "/live/clip_slot/get/has_clip", int32(trackIndex), int32(clipIndex))
	if err != nil {
		return false, err
	}
	if err := ensureLen(res, 3); err != nil {
		return false, err
	}
	return osc.AsBool(res[2])
}

// CreateClip creates an empty MIDI clip of lengthBeats in an empty slot.
func (c *Client) CreateClip(ctx context.Context, trackIndex, clipIndex int, lengthBeats float64) error {
	return c.transport.Send(ctx, "/live/clip_slot/create_clip", int32(trackIndex), int32(clipIndex), float32(lengthBeats))
}

// CreateAudioClip loads a local audio file into an empty audio track clip slot
// (requires Live 12.0.5+ and the browser patch).
func (c *Client) CreateAudioClip(ctx context.Context, trackIndex, clipIndex int, filePath string) error {
	res, err := c.transport.Query(ctx, "/live/clip_slot/create_audio_clip", int32(trackIndex), int32(clipIndex), filePath)
	if err != nil {
		return err
	}
	return ParseCreateAudioClipResponse(res, trackIndex, clipIndex)
}

// ParseCreateAudioClipResponse validates a /live/clip_slot/create_audio_clip reply.
func ParseCreateAudioClipResponse(res []any, trackIndex, clipIndex int) error {
	if len(res) == 0 {
		return errors.New("empty create_audio_clip reply")
	}
	if status, ok := res[0].(string); ok && status == "error" {
		return fmt.Errorf("create_audio_clip failed: %v", res)
	}
	if len(res) < 3 {
		return fmt.Errorf("unexpected create_audio_clip reply: %v", res)
	}
	status, err := osc.AsString(res[2])
	if err != nil {
		return fmt.Errorf("unexpected create_audio_clip reply: %v", res)
	}
	switch status {
	case "created":
		return nil
	case "unsupported":
		detail := "create_audio_clip requires Ableton Live 12.0.5+"
		if len(res) > 3 {
			if msg, msgErr := osc.AsString(res[3]); msgErr == nil && msg != "" {
				detail = msg
			}
		}
		return errors.New(detail)
	case "not_audio_track":
		return fmt.Errorf("track %d is not an audio track", trackIndex)
	case "invalid_track_index":
		return fmt.Errorf("invalid track_index %d", trackIndex)
	case "invalid_clip_index":
		return fmt.Errorf("invalid clip_index %d", clipIndex)
	case "error":
		detail := "create_audio_clip failed"
		if len(res) > 3 {
			if msg, msgErr := osc.AsString(res[3]); msgErr == nil && msg != "" {
				detail = msg
			}
		}
		return errors.New(detail)
	default:
		return fmt.Errorf("create_audio_clip failed: status=%s reply=%v", status, res)
	}
}

// DeleteClip deletes the clip in the specified slot.
func (c *Client) DeleteClip(ctx context.Context, trackIndex, clipIndex int) error {
	return c.transport.Send(ctx, "/live/clip_slot/delete_clip", int32(trackIndex), int32(clipIndex))
}

// FireClipSlot launches a clip slot.
func (c *Client) FireClipSlot(ctx context.Context, trackIndex, clipIndex int) error {
	return c.transport.Send(ctx, "/live/clip_slot/fire", int32(trackIndex), int32(clipIndex))
}

// StopClip stops a clip.
func (c *Client) StopClip(ctx context.Context, trackIndex, clipIndex int) error {
	return c.transport.Send(ctx, "/live/clip/stop", int32(trackIndex), int32(clipIndex))
}

// DuplicateClipTo copies a Session clip from [srcTrack, srcClip] to [dstTrack, dstClip].
func (c *Client) DuplicateClipTo(ctx context.Context, srcTrack, srcClip, dstTrack, dstClip int) error {
	return c.transport.Send(ctx, "/live/clip_slot/duplicate_clip_to",
		int32(srcTrack), int32(srcClip), int32(dstTrack), int32(dstClip))
}

// DuplicateClipToArrangement places a copy of a Session clip in the Arrangement at startBeat.
func (c *Client) DuplicateClipToArrangement(ctx context.Context, trackIndex, clipIndex int, startBeat float64) error {
	return c.transport.Send(ctx, "/live/clip_slot/duplicate_clip_to_arrangement",
		int32(trackIndex), int32(clipIndex), float32(startBeat))
}

// SetClipSlotHasStopButton enables or disables the stop button on a clip slot.
func (c *Client) SetClipSlotHasStopButton(ctx context.Context, trackIndex, clipIndex int, hasStop bool) error {
	return c.transport.Send(ctx, "/live/clip_slot/set/has_stop_button",
		int32(trackIndex), int32(clipIndex), osc.BoolInt32(hasStop))
}

// ClipNotes reads all MIDI notes in a clip.
func (c *Client) ClipNotes(ctx context.Context, trackIndex, clipIndex int) ([]Note, error) {
	res, err := c.transport.Query(ctx, "/live/clip/get/notes", int32(trackIndex), int32(clipIndex))
	if err != nil {
		return nil, err
	}
	_, _, notes, err := ParseClipNotes(res)
	return notes, err
}

// ParseClipNotes unpacks a /live/clip/get/notes OSC reply.
func ParseClipNotes(res []any) (int, int, []Note, error) {
	if err := ensureLen(res, 2); err != nil {
		return 0, 0, nil, err
	}
	trackIndex, err := osc.AsInt(res[0])
	if err != nil {
		return 0, 0, nil, err
	}
	clipIndex, err := osc.AsInt(res[1])
	if err != nil {
		return 0, 0, nil, err
	}
	payload := res[2:]
	if len(payload)%5 != 0 {
		return 0, 0, nil, fmt.Errorf("unexpected notes payload: %v", payload)
	}
	notes := make([]Note, 0, len(payload)/5)
	for i := 0; i < len(payload); i += 5 {
		pitch, err := osc.AsInt(payload[i])
		if err != nil {
			return 0, 0, nil, err
		}
		startTime, err := osc.AsFloat64(payload[i+1])
		if err != nil {
			return 0, 0, nil, err
		}
		duration, err := osc.AsFloat64(payload[i+2])
		if err != nil {
			return 0, 0, nil, err
		}
		velocity, err := osc.AsInt(payload[i+3])
		if err != nil {
			return 0, 0, nil, err
		}
		mute, err := osc.AsBool(payload[i+4])
		if err != nil {
			return 0, 0, nil, err
		}
		notes = append(notes, Note{
			Pitch:     pitch,
			StartTime: startTime,
			Duration:  duration,
			Velocity:  velocity,
			Mute:      mute,
		})
	}
	return trackIndex, clipIndex, notes, nil
}

// AddClipNotes appends MIDI notes to a clip.
func (c *Client) AddClipNotes(ctx context.Context, trackIndex, clipIndex int, notes []Note) error {
	args := make([]any, 0, 2+len(notes)*5)
	args = append(args, int32(trackIndex), int32(clipIndex))
	for _, n := range notes {
		args = append(args,
			int32(n.Pitch),
			float32(n.StartTime),
			float32(n.Duration),
			int32(n.Velocity),
			n.Mute,
		)
	}
	return c.transport.Send(ctx, "/live/clip/add/notes", args...)
}

// RemoveClipNotes clears all MIDI notes in a clip.
func (c *Client) RemoveClipNotes(ctx context.Context, trackIndex, clipIndex int) error {
	return c.transport.Send(ctx, "/live/clip/remove/notes", int32(trackIndex), int32(clipIndex))
}

// ClipProperty queries a single /live/clip/get/<prop> value.
func (c *Client) ClipProperty(ctx context.Context, trackIndex, clipIndex int, prop string) (any, error) {
	res, err := c.transport.Query(ctx, "/live/clip/get/"+prop, int32(trackIndex), int32(clipIndex))
	if err != nil {
		return nil, err
	}
	if err := ensureLen(res, 3); err != nil {
		return nil, err
	}
	return res[2], nil
}

// SetClipProperty sets a single /live/clip/set/<prop> value.
func (c *Client) SetClipProperty(ctx context.Context, trackIndex, clipIndex int, prop string, value any) error {
	return c.transport.Send(ctx, "/live/clip/set/"+prop, int32(trackIndex), int32(clipIndex), value)
}

// ClipName returns a clip's name.
func (c *Client) ClipName(ctx context.Context, trackIndex, clipIndex int) (string, error) {
	v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "name")
	if err != nil {
		return "", err
	}
	return fmt.Sprint(v), nil
}

// SetClipName renames a clip.
func (c *Client) SetClipName(ctx context.Context, trackIndex, clipIndex int, name string) error {
	return c.SetClipProperty(ctx, trackIndex, clipIndex, "name", name)
}

// ClipLength returns a clip's length in beats.
func (c *Client) ClipLength(ctx context.Context, trackIndex, clipIndex int) (float64, error) {
	res, err := c.transport.Query(ctx, "/live/clip/get/length", int32(trackIndex), int32(clipIndex))
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	// Stock reply is [track, clip, length]; tolerate a single-element reply as well.
	return osc.AsFloat64(res[len(res)-1])
}

// ClipIsAudio reports whether a clip is an audio clip (as opposed to MIDI).
func (c *Client) ClipIsAudio(ctx context.Context, trackIndex, clipIndex int) (bool, error) {
	v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "is_audio_clip")
	if err != nil {
		return false, err
	}
	return osc.AsBool(v)
}

// ClipFilePath returns the audio file path backing an audio clip.
func (c *Client) ClipFilePath(ctx context.Context, trackIndex, clipIndex int) (string, error) {
	v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "file_path")
	if err != nil {
		return "", err
	}
	return fmt.Sprint(v), nil
}

// ClipWarping reports whether warping is enabled on an audio clip.
func (c *Client) ClipWarping(ctx context.Context, trackIndex, clipIndex int) (bool, error) {
	v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "warping")
	if err != nil {
		return false, err
	}
	return osc.AsBool(v)
}

// SetClipWarping enables or disables warping on an audio clip.
func (c *Client) SetClipWarping(ctx context.Context, trackIndex, clipIndex int, warping bool) error {
	return c.SetClipProperty(ctx, trackIndex, clipIndex, "warping", osc.BoolInt32(warping))
}

// SetClipWarpMode sets the LOM warp_mode enum index on an audio clip.
func (c *Client) SetClipWarpMode(ctx context.Context, trackIndex, clipIndex int, mode int) error {
	return c.SetClipProperty(ctx, trackIndex, clipIndex, "warp_mode", int32(mode))
}

// SetClipPitchCoarse sets an audio clip's transpose in semitones.
func (c *Client) SetClipPitchCoarse(ctx context.Context, trackIndex, clipIndex int, semitones int) error {
	return c.SetClipProperty(ctx, trackIndex, clipIndex, "pitch_coarse", int32(semitones))
}

// SetClipPitchFine sets an audio clip's detune in cents.
func (c *Client) SetClipPitchFine(ctx context.Context, trackIndex, clipIndex int, cents int) error {
	return c.SetClipProperty(ctx, trackIndex, clipIndex, "pitch_fine", int32(cents))
}

// SetClipLooping enables or disables looping on a clip.
func (c *Client) SetClipLooping(ctx context.Context, trackIndex, clipIndex int, looping bool) error {
	return c.SetClipProperty(ctx, trackIndex, clipIndex, "looping", osc.BoolInt32(looping))
}

// ClipProperties reads the full editable property snapshot of a clip.
func (c *Client) ClipProperties(ctx context.Context, trackIndex, clipIndex int) (ClipProperties, error) {
	out := ClipProperties{TrackIndex: trackIndex, ClipIndex: clipIndex}

	isAudio, err := c.ClipIsAudio(ctx, trackIndex, clipIndex)
	if err != nil {
		return ClipProperties{}, err
	}
	out.IsAudioClip = isAudio

	if v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "length"); err == nil {
		out.LengthBeats, _ = osc.AsFloat64(v)
	}
	for _, m := range []struct {
		prop string
		dst  **float64
	}{
		{"start_marker", &out.StartMarker},
		{"end_marker", &out.EndMarker},
		{"loop_start", &out.LoopStart},
		{"loop_end", &out.LoopEnd},
	} {
		if v, err := c.ClipProperty(ctx, trackIndex, clipIndex, m.prop); err == nil {
			if f, e := osc.AsFloat64(v); e == nil {
				val := f
				*m.dst = &val
			}
		}
	}

	if out.IsAudioClip {
		if v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "file_path"); err == nil {
			out.FilePath = fmt.Sprint(v)
		}
		if v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "gain"); err == nil {
			if f, e := osc.AsFloat64(v); e == nil {
				val := f
				out.Gain = &val
			}
		}
		if v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "gain_display_string"); err == nil {
			out.GainDisplay = fmt.Sprint(v)
		}
		if v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "pitch_coarse"); err == nil {
			if n, e := osc.AsInt(v); e == nil {
				val := n
				out.PitchCoarse = &val
			}
		}
		if v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "pitch_fine"); err == nil {
			if n, e := osc.AsInt(v); e == nil {
				val := n
				out.PitchFine = &val
			}
		}
		if v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "warping"); err == nil {
			if b, e := osc.AsBool(v); e == nil {
				val := b
				out.Warping = &val
			}
		}
		if v, err := c.ClipProperty(ctx, trackIndex, clipIndex, "warp_mode"); err == nil {
			if n, e := osc.AsInt(v); e == nil {
				val := n
				out.WarpMode = &val
				out.WarpModeName = NameForIndex(WarpModes, n)
			}
		}
	}
	return out, nil
}
