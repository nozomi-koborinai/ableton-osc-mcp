package live

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// TrackKind distinguishes MIDI and Audio tracks when appending a named track.
type TrackKind int

const (
	TrackKindMIDI TrackKind = iota
	TrackKindAudio
)

const (
	trackCreatePollInterval = 20 * time.Millisecond
	trackCreateMaxPolls     = 50
)

// ReturnTrack describes one return track (A, B, C...).
type ReturnTrack struct {
	Index int
	Name  string
}

// InputRouting describes a track's active and available input routing types.
type InputRouting struct {
	Current   string
	Available []string
}

// SoundingTrackData holds bulk Session state for one regular track.
type SoundingTrackData struct {
	Index             int
	Name              string
	Mute              bool
	Solo              bool
	PlayingSlotIndex  int
	ClipSlotsOccupied []int
}

// NumTracks returns the number of regular tracks in the Live set.
func (c *Client) NumTracks(ctx context.Context) (int, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/num_tracks")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsInt(res[0])
}

// TrackNames returns all regular track names in order.
func (c *Client) TrackNames(ctx context.Context) ([]string, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/track_names")
	if err != nil {
		return nil, err
	}
	return osc.ToStringSlice(res), nil
}

// TrackNamesRange returns track names for indices [minIdx, maxIdx).
func (c *Client) TrackNamesRange(ctx context.Context, minIdx, maxIdx int) ([]string, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/track_names", int32(minIdx), int32(maxIdx))
	if err != nil {
		return nil, err
	}
	return osc.ToStringSlice(res), nil
}

// TrackName returns the name of a single regular track.
func (c *Client) TrackName(ctx context.Context, trackIndex int) (string, error) {
	res, err := c.transport.Query(ctx, "/live/track/get/name", int32(trackIndex))
	if err != nil {
		return "", err
	}
	if err := ensureLen(res, 2); err != nil {
		return "", err
	}
	return fmt.Sprint(res[1]), nil
}

// SetTrackName renames a regular track.
func (c *Client) SetTrackName(ctx context.Context, trackIndex int, name string) error {
	return c.transport.Send(ctx, "/live/track/set/name", int32(trackIndex), name)
}

// CreateMidiTrack creates a MIDI track at index (-1 to append).
func (c *Client) CreateMidiTrack(ctx context.Context, index int) error {
	return c.transport.Send(ctx, "/live/song/create_midi_track", int32(index))
}

// CreateAudioTrack creates an audio track at index (-1 to append).
func (c *Client) CreateAudioTrack(ctx context.Context, index int) error {
	return c.transport.Send(ctx, "/live/song/create_audio_track", int32(index))
}

// DuplicateTrack duplicates a regular track immediately after trackIndex.
func (c *Client) DuplicateTrack(ctx context.Context, trackIndex int) error {
	return c.transport.Send(ctx, "/live/song/duplicate_track", int32(trackIndex))
}

// DeleteTrack deletes a regular track by index.
func (c *Client) DeleteTrack(ctx context.Context, trackIndex int) error {
	return c.transport.Send(ctx, "/live/song/delete_track", int32(trackIndex))
}

// AppendNamedTrack appends a new MIDI or Audio track at the end of the set,
// polls /live/song/get/num_tracks until Live registers it, names it, and
// restores the previously selected track so Live's UI focus stays put.
func (c *Client) AppendNamedTrack(ctx context.Context, kind TrackKind, name string, tracksBefore int, sleep SleepFunc) (int, error) {
	prevSelected, selectedErr := c.SelectedTrack(ctx)

	var createErr error
	if kind == TrackKindAudio {
		createErr = c.CreateAudioTrack(ctx, -1)
	} else {
		createErr = c.CreateMidiTrack(ctx, -1)
	}
	if createErr != nil {
		return 0, createErr
	}

	count := tracksBefore
	for i := 0; i < trackCreateMaxPolls && count <= tracksBefore; i++ {
		var err error
		if count, err = c.NumTracks(ctx); err != nil {
			return 0, err
		}
		if count <= tracksBefore {
			if err := sleepWithContext(ctx, sleep, trackCreatePollInterval); err != nil {
				return 0, err
			}
		}
	}
	if count <= tracksBefore {
		return 0, errors.New("ableton live did not add a track")
	}

	track := count - 1
	if err := c.SetTrackName(ctx, track, name); err != nil {
		return 0, err
	}
	if selectedErr == nil && prevSelected >= 0 {
		_ = c.SetSelectedTrack(ctx, prevSelected)
	}
	return track, nil
}

// EnsureNamedTrack locates an existing track matching match (or exact name when
// match is nil) searching from the end of the set, or appends and names a new
// track using AppendNamedTrack. It returns the track index, its current name,
// and whether a new track was created.
func (c *Client) EnsureNamedTrack(ctx context.Context, kind TrackKind, name string, match func(string) bool, sleep SleepFunc) (index int, currentName string, created bool, err error) {
	names, err := c.TrackNames(ctx)
	if err != nil {
		return 0, "", false, err
	}
	if match == nil {
		match = func(candidate string) bool { return candidate == name }
	}
	for i := len(names) - 1; i >= 0; i-- {
		if match(names[i]) {
			return i, names[i], false, nil
		}
	}
	idx, err := c.AppendNamedTrack(ctx, kind, name, len(names), sleep)
	if err != nil {
		return 0, "", false, err
	}
	return idx, name, true, nil
}

// SetTrackMute mutes or unmutes a regular track.
func (c *Client) SetTrackMute(ctx context.Context, trackIndex int, mute bool) error {
	return c.transport.Send(ctx, "/live/track/set/mute", int32(trackIndex), osc.BoolInt32(mute))
}

// SetTrackSolo solos or unsolos a regular track.
func (c *Client) SetTrackSolo(ctx context.Context, trackIndex int, solo bool) error {
	return c.transport.Send(ctx, "/live/track/set/solo", int32(trackIndex), osc.BoolInt32(solo))
}

// TrackArm reports whether a regular track is armed for recording.
func (c *Client) TrackArm(ctx context.Context, trackIndex int) (bool, error) {
	res, err := c.transport.Query(ctx, "/live/track/get/arm", int32(trackIndex))
	if err != nil {
		return false, err
	}
	if err := ensureLen(res, 2); err != nil {
		return false, err
	}
	return osc.AsBool(res[1])
}

// SetTrackArm arms or disarms a regular track.
func (c *Client) SetTrackArm(ctx context.Context, trackIndex int, armed bool) error {
	return c.transport.Send(ctx, "/live/track/set/arm", int32(trackIndex), osc.BoolInt32(armed))
}

// SetTrackMonitoring sets a track's monitoring state (0=In, 1=Auto, 2=Off).
func (c *Client) SetTrackMonitoring(ctx context.Context, trackIndex int, state int) error {
	return c.transport.Send(ctx, "/live/track/set/current_monitoring_state", int32(trackIndex), int32(state))
}

// StopTrackClips stops all playing clips on a single regular track.
func (c *Client) StopTrackClips(ctx context.Context, trackIndex int) error {
	return c.transport.Send(ctx, "/live/track/stop_all_clips", int32(trackIndex))
}

// PlayingSlotIndex returns the currently playing clip slot on a track, or -1
// when no Session clip is playing on it.
func (c *Client) PlayingSlotIndex(ctx context.Context, trackIndex int) (int, error) {
	res, err := c.transport.Query(ctx, "/live/track/get/playing_slot_index", int32(trackIndex))
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 2); err != nil {
		return 0, err
	}
	slot, err := osc.AsInt(res[1])
	if err != nil {
		return 0, err
	}
	if slot < 0 {
		slot = -1
	}
	return slot, nil
}

// TrackInputRouting reads both the current and available input routing types.
func (c *Client) TrackInputRouting(ctx context.Context, trackIndex int) (InputRouting, error) {
	cur, err := c.transport.Query(ctx, "/live/track/get/input_routing_type", int32(trackIndex))
	if err != nil {
		return InputRouting{}, err
	}
	if err := ensureLen(cur, 2); err != nil {
		return InputRouting{}, err
	}
	avail, err := c.AvailableTrackInputRoutings(ctx, trackIndex)
	if err != nil {
		return InputRouting{}, err
	}
	return InputRouting{
		Current:   fmt.Sprint(cur[1]),
		Available: avail,
	}, nil
}

// AvailableTrackInputRoutings lists input routing type display names for a track.
func (c *Client) AvailableTrackInputRoutings(ctx context.Context, trackIndex int) ([]string, error) {
	avail, err := c.transport.Query(ctx, "/live/track/get/available_input_routing_types", int32(trackIndex))
	if err != nil {
		return nil, err
	}
	if err := ensureLen(avail, 1); err != nil {
		return nil, err
	}
	return osc.ToStringSlice(avail[1:]), nil
}

// SetTrackInputRouting sets a track's input routing type by display name.
func (c *Client) SetTrackInputRouting(ctx context.Context, trackIndex int, routingType string) error {
	return c.transport.Send(ctx, "/live/track/set/input_routing_type", int32(trackIndex), routingType)
}

// ReturnTracks lists all return tracks (requires the browser patch).
func (c *Client) ReturnTracks(ctx context.Context) ([]ReturnTrack, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/return_tracks")
	if err != nil {
		return nil, err
	}
	return ParseReturnTracks(res)
}

// ParseReturnTracks unpacks a /live/song/get/return_tracks OSC reply.
func ParseReturnTracks(res []any) ([]ReturnTrack, error) {
	if err := ensureLen(res, 1); err != nil {
		return nil, err
	}
	n, err := osc.AsInt(res[0])
	if err != nil {
		return nil, fmt.Errorf("parse count: %w", err)
	}
	names := osc.ToStringSlice(res[1:])
	if n != len(names) {
		n = len(names)
	}
	out := make([]ReturnTrack, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, ReturnTrack{Index: i, Name: names[i]})
	}
	return out, nil
}

// CreateReturnTrack appends a new return track.
func (c *Client) CreateReturnTrack(ctx context.Context) error {
	return c.transport.Send(ctx, "/live/song/create_return_track")
}

// TrackSend returns the raw send amount (~0..1) for a track and send index.
func (c *Client) TrackSend(ctx context.Context, trackIndex, sendIndex int) (float64, error) {
	res, err := c.transport.Query(ctx, "/live/track/get/send", int32(trackIndex), int32(sendIndex))
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 3); err != nil {
		return 0, err
	}
	return osc.AsFloat64(res[2])
}

// EnsureNamedAudioTrack locates an audio track called name, searching from the
// end of the set, or appends and names a new one. Group and MIDI tracks that
// carry the same name are passed over.
func (c *Client) EnsureNamedAudioTrack(ctx context.Context, name string, sleep SleepFunc) (int, error) {
	names, err := c.TrackNames(ctx)
	if err != nil {
		return 0, err
	}
	for i := len(names) - 1; i >= 0; i-- {
		if names[i] != name {
			continue
		}
		res, err := c.TrackData(ctx, i, i+1, "track.has_audio_input", "track.is_foldable")
		if err != nil {
			return 0, err
		}
		flags, err := parseTrackFlags(res, 2)
		if err != nil {
			return 0, fmt.Errorf("track %d kind: %w", i, err)
		}
		if hasAudioInput, isGroup := flags[0], flags[1]; hasAudioInput && !isGroup {
			return i, nil
		}
	}
	return c.AppendNamedTrack(ctx, TrackKindAudio, name, len(names), sleep)
}

// AllTrackSoloStates returns the solo state of every regular track.
func (c *Client) AllTrackSoloStates(ctx context.Context) ([]bool, error) {
	return c.trackFlags(ctx, 0, -1, "track.solo")
}

// AllTrackGroupFlags reports, for every regular track, whether it is a group track.
func (c *Client) AllTrackGroupFlags(ctx context.Context) ([]bool, error) {
	return c.trackFlags(ctx, 0, -1, "track.is_foldable")
}

// AllTrackArmStates returns the arm state of every regular track. Tracks that
// cannot be armed, such as group tracks, read as false: Live raises an error
// when their arm state is asked for, so only the runs of armable tracks
// between them are queried.
func (c *Client) AllTrackArmStates(ctx context.Context) ([]bool, error) {
	armable, err := c.trackFlags(ctx, 0, -1, "track.can_be_armed")
	if err != nil {
		return nil, err
	}
	out := make([]bool, len(armable))
	for start := 0; start < len(armable); {
		if !armable[start] {
			start++
			continue
		}
		end := start + 1
		for end < len(armable) && armable[end] {
			end++
		}
		res, err := c.TrackData(ctx, start, end, "track.arm")
		if err != nil {
			return nil, err
		}
		states, err := parseTrackFlags(res, end-start)
		if err != nil {
			return nil, fmt.Errorf("arm states of tracks %d to %d: %w", start, end-1, err)
		}
		copy(out[start:end], states)
		start = end
	}
	return out, nil
}

// trackFlags reads one boolean track property for tracks [start, end).
func (c *Client) trackFlags(ctx context.Context, start, end int, prop string) ([]bool, error) {
	res, err := c.TrackData(ctx, start, end, prop)
	if err != nil {
		return nil, err
	}
	return parseTrackFlags(res, len(res))
}

func parseTrackFlags(res []any, want int) ([]bool, error) {
	if len(res) != want {
		return nil, fmt.Errorf("unexpected response: %d values, want %d", len(res), want)
	}
	out := make([]bool, len(res))
	var err error
	for i, v := range res {
		if out[i], err = osc.AsBool(v); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// TrackClipSlotHasClip reports, per scene, whether trackIndex holds a clip.
func (c *Client) TrackClipSlotHasClip(ctx context.Context, trackIndex int) ([]bool, error) {
	res, err := c.TrackData(ctx, trackIndex, trackIndex+1, "clip_slot.has_clip")
	if err != nil {
		return nil, err
	}
	slots := make([]bool, 0, len(res))
	for _, v := range res {
		has, err := osc.AsBool(v)
		if err != nil {
			return nil, err
		}
		slots = append(slots, has)
	}
	return slots, nil
}

// TrackClipSlotStopButtons reports, per scene, whether trackIndex's slot has a
// stop button. Rows beyond what Live reports default to true (Live's default).
func (c *Client) TrackClipSlotStopButtons(ctx context.Context, trackIndex, rows int) ([]bool, error) {
	res, err := c.TrackData(ctx, trackIndex, trackIndex+1, "clip_slot.has_stop_button")
	if err != nil {
		return nil, err
	}
	buttons := make([]bool, rows)
	for i := range buttons {
		buttons[i] = true
		if i < len(res) {
			if buttons[i], err = osc.AsBool(res[i]); err != nil {
				return nil, err
			}
		}
	}
	return buttons, nil
}

// SessionClipLengths returns every Session clip's length in beats as
// [track][scene], with 0 for empty slots.
func (c *Client) SessionClipLengths(ctx context.Context, numTracks, numScenes int) ([][]float64, error) {
	res, err := c.TrackData(ctx, 0, numTracks, "clip.length")
	if err != nil {
		return nil, err
	}
	if len(res) != numTracks*numScenes {
		return nil, fmt.Errorf("unexpected clip length listing: %d values for %d tracks of %d scenes", len(res), numTracks, numScenes)
	}
	out := make([][]float64, numTracks)
	for t := range out {
		out[t] = make([]float64, numScenes)
		for s := range out[t] {
			if v := res[t*numScenes+s]; v != nil {
				if out[t][s], err = osc.AsFloat64(v); err != nil {
					return nil, fmt.Errorf("clip length of track %d, scene %d: %w", t, s, err)
				}
			}
		}
	}
	return out, nil
}

// TracksWithClipInScene returns the indices of tracks holding a clip in scene.
func (c *Client) TracksWithClipInScene(ctx context.Context, numTracks, numScenes, scene int) ([]int, error) {
	res, err := c.TrackData(ctx, 0, numTracks, "clip_slot.has_clip")
	if err != nil {
		return nil, err
	}
	if scene < 0 || scene >= numScenes || len(res) != numTracks*numScenes {
		return nil, fmt.Errorf("unexpected clip slot listing: %d values for %d tracks of %d scenes", len(res), numTracks, numScenes)
	}
	var tracks []int
	for track := 0; track < numTracks; track++ {
		has, err := osc.AsBool(res[track*numScenes+scene])
		if err != nil {
			return nil, err
		}
		if has {
			tracks = append(tracks, track)
		}
	}
	return tracks, nil
}

// SoundingTrackGrid fetches name, mute, solo, playing_slot_index, and
// clip_slot.has_clip for all regular tracks in one bulk track_data call.
func (c *Client) SoundingTrackGrid(ctx context.Context, numTracks, numScenes int) ([]SoundingTrackData, error) {
	res, err := c.TrackData(
		ctx, 0, -1,
		"track.name", "track.mute", "track.solo", "track.playing_slot_index", "clip_slot.has_clip",
	)
	if err != nil {
		return nil, err
	}
	return ParseSoundingTrackGrid(res, numTracks, numScenes)
}

// ParseSoundingTrackGrid unpacks a flat /live/song/get/track_data reply for
// track.name, track.mute, track.solo, track.playing_slot_index, clip_slot.has_clip.
func ParseSoundingTrackGrid(values []any, numTracks, numScenes int) ([]SoundingTrackData, error) {
	need := numTracks * (4 + numScenes)
	if len(values) < need {
		return nil, fmt.Errorf("track_data too short: got %d want >= %d (tracks=%d scenes=%d)", len(values), need, numTracks, numScenes)
	}
	tracks := make([]SoundingTrackData, 0, numTracks)
	i := 0
	for t := 0; t < numTracks; t++ {
		name := fmt.Sprint(values[i])
		i++
		mute, err := osc.AsBool(values[i])
		if err != nil {
			return nil, fmt.Errorf("track %d mute: %w", t, err)
		}
		i++
		solo, err := osc.AsBool(values[i])
		if err != nil {
			return nil, fmt.Errorf("track %d solo: %w", t, err)
		}
		i++
		playing, err := osc.AsInt(values[i])
		if err != nil {
			return nil, fmt.Errorf("track %d playing_slot: %w", t, err)
		}
		i++
		occupied := make([]int, 0)
		for s := 0; s < numScenes; s++ {
			has, err := osc.AsBool(values[i])
			if err != nil {
				return nil, fmt.Errorf("track %d scene %d has_clip: %w", t, s, err)
			}
			i++
			if has {
				occupied = append(occupied, s)
			}
		}
		tracks = append(tracks, SoundingTrackData{
			Index:             t,
			Name:              name,
			Mute:              mute,
			Solo:              solo,
			PlayingSlotIndex:  playing,
			ClipSlotsOccupied: occupied,
		})
	}
	return tracks, nil
}
