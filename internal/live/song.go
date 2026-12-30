package live

import (
	"context"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// CuePoint is an Arrangement locator reported by /live/song/get/cue_points.
type CuePoint struct {
	Name string
	Beat float64
}

// Test probes stock AbletonOSC reachability via /live/test.
func (c *Client) Test(ctx context.Context) (string, error) {
	res, err := c.transport.Query(ctx, "/live/test")
	if err != nil {
		return "", err
	}
	if len(res) > 0 {
		return fmt.Sprint(res[0]), nil
	}
	return "ok", nil
}

// Tempo returns the song tempo in BPM.
func (c *Client) Tempo(ctx context.Context) (float64, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/tempo")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsFloat64(res[0])
}

// SetTempo updates the song tempo and reads the effective BPM back from Live.
func (c *Client) SetTempo(ctx context.Context, bpm float64) (float64, error) {
	if err := c.transport.Send(ctx, "/live/song/set/tempo", float32(bpm)); err != nil {
		return 0, err
	}
	return c.Tempo(ctx)
}

// IsPlaying reports whether Live's transport is currently playing.
func (c *Client) IsPlaying(ctx context.Context) (bool, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/is_playing")
	if err != nil {
		return false, err
	}
	if err := ensureLen(res, 1); err != nil {
		return false, err
	}
	return osc.AsBool(res[0])
}

// StartPlaying starts Live's transport.
func (c *Client) StartPlaying(ctx context.Context) error {
	return c.transport.Send(ctx, "/live/song/start_playing")
}

// StopPlaying stops Live's transport.
func (c *Client) StopPlaying(ctx context.Context) error {
	return c.transport.Send(ctx, "/live/song/stop_playing")
}

// StopAllClips stops all playing Session clips.
func (c *Client) StopAllClips(ctx context.Context) error {
	return c.transport.Send(ctx, "/live/song/stop_all_clips")
}

// SetSongKey sets Live's song root note (0=C..11=B) and scale name.
func (c *Client) SetSongKey(ctx context.Context, rootNote int, scaleName string) error {
	if err := c.transport.Send(ctx, "/live/song/set/root_note", int32(rootNote)); err != nil {
		return err
	}
	return c.transport.Send(ctx, "/live/song/set/scale_name", scaleName)
}

// SetMetronome enables or disables Live's metronome.
func (c *Client) SetMetronome(ctx context.Context, enabled bool) error {
	return c.transport.Send(ctx, "/live/song/set/metronome", osc.BoolInt32(enabled))
}

// SignatureNumerator returns the song's time signature numerator.
func (c *Client) SignatureNumerator(ctx context.Context) (int, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/signature_numerator")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsInt(res[0])
}

// SignatureDenominator returns the song's time signature denominator.
func (c *Client) SignatureDenominator(ctx context.Context) (int, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/signature_denominator")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsInt(res[0])
}

// TimeSignature returns both numerator and denominator of the song's signature.
func (c *Client) TimeSignature(ctx context.Context) (num, den int, err error) {
	num, err = c.SignatureNumerator(ctx)
	if err != nil {
		return 0, 0, err
	}
	den, err = c.SignatureDenominator(ctx)
	if err != nil {
		return 0, 0, err
	}
	return num, den, nil
}

// CurrentSongTime returns Live's current transport position in beats.
func (c *Client) CurrentSongTime(ctx context.Context) (float64, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/current_song_time")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsFloat64(res[0])
}

// ClipTriggerQuantization returns Live's global clip launch quantization enum.
func (c *Client) ClipTriggerQuantization(ctx context.Context) (int, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/clip_trigger_quantization")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsInt(res[0])
}

// SetClipTriggerQuantization sets Live's global clip launch quantization enum.
func (c *Client) SetClipTriggerQuantization(ctx context.Context, quant int) error {
	return c.transport.Send(ctx, "/live/song/set/clip_trigger_quantization", int32(quant))
}

// SessionRecord returns whether Session Record is enabled.
func (c *Client) SessionRecord(ctx context.Context) (bool, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/session_record")
	if err != nil {
		return false, err
	}
	if err := ensureLen(res, 1); err != nil {
		return false, err
	}
	return osc.AsBool(res[0])
}

// SetSessionRecord enables or disables Session Record.
func (c *Client) SetSessionRecord(ctx context.Context, enabled bool) error {
	return c.transport.Send(ctx, "/live/song/set/session_record", osc.BoolInt32(enabled))
}

// SessionRecordStatus returns Live's session_record_status enum (0=off, 1=on, 2=transition).
func (c *Client) SessionRecordStatus(ctx context.Context) (int, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/session_record_status")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsInt(res[0])
}

// SetBackToArranger sets Live's back_to_arranger flag.
func (c *Client) SetBackToArranger(ctx context.Context, enabled bool) error {
	return c.transport.Send(ctx, "/live/song/set/back_to_arranger", osc.BoolInt32(enabled))
}

// SelectedTrack returns the currently selected track index in Live's view.
func (c *Client) SelectedTrack(ctx context.Context) (int, error) {
	res, err := c.transport.Query(ctx, "/live/view/get/selected_track")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsInt(res[0])
}

// SetSelectedTrack selects a track in Live's view.
func (c *Client) SetSelectedTrack(ctx context.Context, trackIndex int) error {
	return c.transport.Send(ctx, "/live/view/set/selected_track", int32(trackIndex))
}

// SelectedScene returns the currently selected scene index in Live's view.
func (c *Client) SelectedScene(ctx context.Context) (int, error) {
	res, err := c.transport.Query(ctx, "/live/view/get/selected_scene")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsInt(res[0])
}

// SetSelectedScene selects a scene in Live's view.
func (c *Client) SetSelectedScene(ctx context.Context, sceneIndex int) error {
	return c.transport.Send(ctx, "/live/view/set/selected_scene", int32(sceneIndex))
}

// CuePoints lists Arrangement cue points (locators) with their beat positions.
func (c *Client) CuePoints(ctx context.Context) ([]CuePoint, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/cue_points")
	if err != nil {
		return nil, err
	}
	out := make([]CuePoint, 0, len(res)/2)
	for i := 0; i+1 < len(res); i += 2 {
		beat, err := osc.AsFloat64(res[i+1])
		if err != nil {
			continue
		}
		out = append(out, CuePoint{Name: fmt.Sprint(res[i]), Beat: beat})
	}
	return out, nil
}

// TrackData executes a bulk /live/song/get/track_data query.
func (c *Client) TrackData(ctx context.Context, startTrack, endTrack int, props ...string) ([]any, error) {
	args := make([]any, 0, 2+len(props))
	args = append(args, int32(startTrack), int32(endTrack))
	for _, p := range props {
		args = append(args, p)
	}
	return c.transport.Query(ctx, "/live/song/get/track_data", args...)
}
