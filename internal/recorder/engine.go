// Package recorder orchestrates Resampling passes on Ableton Live's master
// bus for song bounces and mix loudness/spectrum measurements.
package recorder

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

const (
	MaxBars              = 64
	recordCheckBeats     = 0.5
	recordFileSettleWait = 150 * time.Millisecond
	recordFileSettleMax  = 20
	cleanupTimeoutBudget = 15 * time.Second
)

// Span is one stretch of a recorded pass: fire a scene (or keep what is
// playing) for Bars bars. A StopClips span stops every non-recording track on
// its boundary to capture reverb/delay ring-out.
type Span struct {
	SceneIndex *int
	Bars       int
	StopClips  bool
}

// Plan describes a complete resampled recording pass.
type Plan struct {
	TrackName       string
	Spans           []Span
	StopClipsAtEnds bool
}

// Take describes what a recording pass produced and its song-time boundaries.
type Take struct {
	TrackIndex    int
	RoutingType   string
	Slots         []int
	FilePaths     []string
	TempoBPM      float64
	BeatsPerBar   float64
	RecordOnBeat  float64
	WindowStart   float64
	WindowBeats   float64
	RecordOffBeat float64
}

// Deps carries injectable timing and filesystem helpers for deterministic tests.
type Deps struct {
	Sleep    timing.Sleeper
	FileSize func(path string) (int64, error)
}

// DefaultFileSize returns os.Stat(path).Size().
func DefaultFileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (d Deps) resolved() Deps {
	out := d
	out.Sleep = timing.ResolveSleeper(out.Sleep)
	if out.FileSize == nil {
		out.FileSize = DefaultFileSize
	}
	return out
}

// RecordPass records Live's master output onto a Resampling audio track with
// armed-track + Session Record synchronization, restoring all track arm states,
// stop buttons, quantization, and selected scene on completion or cancellation.
func RecordPass(ctx context.Context, c *live.Client, deps Deps, plan Plan) (take Take, err error) {
	deps = deps.resolved()
	if len(plan.Spans) == 0 {
		return Take{}, errors.New("at least one span is required")
	}
	launched := map[int]bool{}
	stopsClips := false
	for i, span := range plan.Spans {
		if span.Bars < 1 || span.Bars > MaxBars {
			return Take{}, fmt.Errorf("bars must be between 1 and %d", MaxBars)
		}
		if span.StopClips && (i == 0 || span.SceneIndex != nil) {
			return Take{}, errors.New("a span that stops the clips follows something that plays, and fires no scene itself")
		}
		stopsClips = stopsClips || span.StopClips
		if span.SceneIndex != nil {
			if *span.SceneIndex < 0 {
				return Take{}, fmt.Errorf("invalid scene_index: %d", *span.SceneIndex)
			}
			launched[*span.SceneIndex] = true
		}
	}

	tempo, err := timing.Tempo(ctx, c)
	if err != nil {
		return Take{}, err
	}
	beatsPerBar, err := timing.BeatsPerBar(ctx, c)
	if err != nil {
		return Take{}, err
	}
	leadBeats := timing.BarLeadBeats(tempo, beatsPerBar)
	if plan.Spans[0].SceneIndex == nil {
		playing, err := timing.IsPlaying(ctx, c)
		if err != nil {
			return Take{}, err
		}
		if !playing {
			return Take{}, actionerr.New("nothing_playing",
				"nothing is playing, so there is nothing to record",
				"Pass scene_index to fire a scene for the pass, or start playback first.")
		}
	}

	numScenes, err := c.NumScenes(ctx)
	if err != nil {
		return Take{}, err
	}
	for sceneIndex := range launched {
		if sceneIndex >= numScenes {
			return Take{}, fmt.Errorf("invalid scene_index: %d (the set has %d scenes)", sceneIndex, numScenes)
		}
	}

	trackIndex, err := EnsureAudioTrack(ctx, c, plan.TrackName, deps.Sleep)
	if err != nil {
		return Take{}, err
	}
	routing, err := PickResamplingRouting(ctx, c, trackIndex)
	if err != nil {
		return Take{}, err
	}
	occupied, err := c.TrackClipSlotHasClip(ctx, trackIndex)
	if err != nil {
		return Take{}, fmt.Errorf("list clip slots: %w", err)
	}
	row := -1
	for i := len(occupied) - 1; i >= 0; i-- {
		if !launched[i] && !occupied[i] {
			row = i
			break
		}
	}
	if row < 0 {
		if err := c.CreateScene(ctx, -1); err != nil {
			return Take{}, err
		}
		if err := deps.Sleep(ctx, 200*time.Millisecond); err != nil {
			return Take{}, err
		}
		row = len(occupied)
		occupied = append(occupied, false)
	}

	prevQuant, err := timing.ClipTriggerQuantization(ctx, c)
	if err != nil {
		return Take{}, err
	}
	prevSelected := -1
	if v, err := c.SelectedScene(ctx); err == nil {
		prevSelected = v
	}

	othersArmed, err := armedTracksExcept(ctx, c, trackIndex)
	if err != nil {
		return Take{}, err
	}
	stopButtons, err := c.TrackClipSlotStopButtons(ctx, trackIndex, len(occupied))
	if err != nil {
		return Take{}, fmt.Errorf("read stop buttons: %w", err)
	}
	var stopButtonsChanged []int
	var tracksToStop []int
	if stopsClips {
		if tracksToStop, err = clipTracksExcept(ctx, c, trackIndex); err != nil {
			return Take{}, err
		}
	}

	armed, recording := false, false
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeoutBudget)
		defer cancel()
		if recording {
			_ = c.SetSessionRecord(cleanupCtx, false)
			_ = waitForRecordStatus(cleanupCtx, c, deps, 0, tempo, beatsPerBar)
		}
		if armed {
			_ = c.SetTrackArm(cleanupCtx, trackIndex, false)
		}
		for _, track := range othersArmed {
			_ = c.SetTrackArm(cleanupCtx, track, true)
		}
		for _, slot := range stopButtonsChanged {
			_ = c.SetClipSlotHasStopButton(cleanupCtx, trackIndex, slot, stopButtons[slot])
		}
		_ = c.SetClipTriggerQuantization(cleanupCtx, prevQuant)
		if prevSelected >= 0 {
			_ = c.SetSelectedScene(cleanupCtx, prevSelected)
		}
	}()

	if err := c.SetTrackInputRouting(ctx, trackIndex, routing); err != nil {
		return Take{}, err
	}
	if err := c.SetTrackMonitoring(ctx, trackIndex, 0); err != nil {
		return Take{}, err
	}
	if err := c.SetTrackMute(ctx, trackIndex, true); err != nil {
		return Take{}, err
	}
	if err := c.SetClipTriggerQuantization(ctx, timing.BarQuantization); err != nil {
		return Take{}, err
	}
	for i := range occupied {
		if want := i == row; want != stopButtons[i] {
			stopButtonsChanged = append(stopButtonsChanged, i)
			if err := c.SetClipSlotHasStopButton(ctx, trackIndex, i, want); err != nil {
				return Take{}, err
			}
		}
	}
	for _, track := range othersArmed {
		if err := c.SetTrackArm(ctx, track, false); err != nil {
			return Take{}, err
		}
	}
	if plan.StopClipsAtEnds {
		if err := c.SetBackToArranger(ctx, false); err != nil {
			return Take{}, err
		}
		if err := c.StopAllClips(ctx); err != nil {
			return Take{}, err
		}
		if err := deps.Sleep(ctx, 300*time.Millisecond); err != nil {
			return Take{}, err
		}
	}
	if plan.Spans[0].SceneIndex != nil {
		if _, err := timing.EnsurePlayback(ctx, c, false); err != nil {
			return Take{}, err
		}
	}

	if err := c.SetTrackArm(ctx, trackIndex, true); err != nil {
		return Take{}, err
	}
	armed = true
	if err := waitForArm(ctx, c, deps, trackIndex); err != nil {
		return Take{}, err
	}
	if err := c.SetSelectedScene(ctx, row); err != nil {
		return Take{}, err
	}
	recordOn, windowStart, err := timing.NextSafeBarLine(ctx, c, deps.Sleep, tempo, beatsPerBar)
	if err != nil {
		return Take{}, err
	}
	if err := c.SetSessionRecord(ctx, true); err != nil {
		return Take{}, err
	}
	recording = true

	boundary := windowStart
	for i, span := range plan.Spans {
		if span.SceneIndex != nil || span.StopClips {
			if i > 0 {
				if err := timing.WaitUntilSongTime(ctx, c, deps.Sleep, boundary-leadBeats, tempo); err != nil {
					return Take{}, err
				}
				if err := timing.EnsureStillPlaying(ctx, c); err != nil {
					return Take{}, err
				}
			}
		}
		switch {
		case span.SceneIndex != nil:
			if err := c.FireScene(ctx, *span.SceneIndex); err != nil {
				return Take{}, fmt.Errorf("fire scene %d: %w", *span.SceneIndex, err)
			}
		case span.StopClips:
			for _, track := range tracksToStop {
				if err := c.StopTrackClips(ctx, track); err != nil {
					return Take{}, fmt.Errorf("stop track %d: %w", track, err)
				}
			}
		}
		if i == 0 {
			if err := timing.WaitUntilSongTime(ctx, c, deps.Sleep, windowStart+recordCheckDelay(plan.Spans, beatsPerBar, leadBeats), tempo); err != nil {
				return Take{}, err
			}
			if status, err := c.SessionRecordStatus(ctx); err != nil {
				return Take{}, fmt.Errorf("get session record status: %w", err)
			} else if status != 1 {
				now, _ := timing.CurrentSongTime(ctx, c)
				return Take{}, recordingMissing(plan.TrackName,
					fmt.Sprintf("session record status is %d at beat %.2f; record went on at beat %.2f and should have started on beat %v", status, now, recordOn, windowStart))
			}
		}
		boundary += float64(span.Bars) * beatsPerBar
	}

	if err := timing.WaitUntilSongTime(ctx, c, deps.Sleep, boundary-leadBeats, tempo); err != nil {
		return Take{}, err
	}
	if err := c.SetSessionRecord(ctx, false); err != nil {
		return Take{}, err
	}
	if err := waitForRecordStatus(ctx, c, deps, 0, tempo, beatsPerBar); err != nil {
		return Take{}, err
	}
	recording = false
	if err := c.SetTrackArm(ctx, trackIndex, false); err != nil {
		return Take{}, err
	}
	armed = false
	if plan.StopClipsAtEnds {
		_ = c.StopAllClips(ctx)
	}

	after, err := c.TrackClipSlotHasClip(ctx, trackIndex)
	if err != nil {
		return Take{}, fmt.Errorf("list clip slots: %w", err)
	}
	take = Take{
		TrackIndex:    trackIndex,
		RoutingType:   routing,
		TempoBPM:      tempo,
		BeatsPerBar:   beatsPerBar,
		RecordOnBeat:  recordOn,
		WindowStart:   windowStart,
		WindowBeats:   boundary - windowStart,
		RecordOffBeat: boundary,
	}
	for slot, has := range after {
		if has && (slot >= len(occupied) || !occupied[slot]) {
			take.Slots = append(take.Slots, slot)
		}
	}
	if len(take.Slots) == 0 {
		return Take{}, recordingMissing(plan.TrackName, "the pass ran, but no new clip appeared on the track")
	}
	for _, slot := range take.Slots {
		_ = c.StopClip(ctx, trackIndex, slot)
		path, err := recordedFilePath(ctx, c, deps, trackIndex, slot)
		if err != nil {
			return take, err
		}
		take.FilePaths = append(take.FilePaths, path)
	}
	return take, nil
}

// EnsureAudioTrack finds an audio track named name or appends one at the end
// of the set. A group or MIDI track of the same name is left alone.
func EnsureAudioTrack(ctx context.Context, client *live.Client, name string, sleep timing.Sleeper) (int, error) {
	idx, err := client.EnsureNamedAudioTrack(ctx, name, timing.LiveSleep(sleep))
	if err != nil {
		return -1, err
	}
	return idx, nil
}

// PickResamplingRouting locates the "Resampling" input routing type on trackIndex.
func PickResamplingRouting(ctx context.Context, client *live.Client, trackIndex int) (string, error) {
	types, err := client.AvailableTrackInputRoutings(ctx, trackIndex)
	if err != nil {
		return "", err
	}
	for _, t := range types {
		if strings.EqualFold(t, "Resampling") {
			return t, nil
		}
	}
	for _, t := range types {
		if strings.Contains(strings.ToLower(t), "resampling") {
			return t, nil
		}
	}
	return "", fmt.Errorf("resampling input not available on track %d; available=%v", trackIndex, types)
}

func armedTracksExcept(ctx context.Context, c *live.Client, recordingTrack int) ([]int, error) {
	states, err := c.AllTrackArmStates(ctx)
	if err != nil {
		return nil, fmt.Errorf("read arm states: %w", err)
	}
	var armed []int
	for track, on := range states {
		if on && track != recordingTrack {
			armed = append(armed, track)
		}
	}
	return armed, nil
}

// clipTracksExcept lists the tracks that hold clips of their own, apart from
// recordingTrack. Group tracks are left out: stopping one stops every track
// inside it, which would end the take when the recording track sits in that
// group. The tracks inside a group are listed themselves.
func clipTracksExcept(ctx context.Context, c *live.Client, recordingTrack int) ([]int, error) {
	groups, err := c.AllTrackGroupFlags(ctx)
	if err != nil {
		return nil, fmt.Errorf("read group tracks: %w", err)
	}
	var tracks []int
	for track, isGroup := range groups {
		if !isGroup && track != recordingTrack {
			tracks = append(tracks, track)
		}
	}
	return tracks, nil
}

// recordCheckDelay is how far into the window the pass checks that recording
// began. When the next command is due soon, the check moves up to halfway
// there, leaving time to read the status before that command has to go out.
func recordCheckDelay(spans []Span, beatsPerBar, leadBeats float64) float64 {
	bars := spans[0].Bars
	for _, span := range spans[1:] {
		if span.SceneIndex != nil || span.StopClips {
			break
		}
		bars += span.Bars
	}
	return min(recordCheckBeats, (float64(bars)*beatsPerBar-leadBeats)/2)
}

func recordingMissing(trackName, detail string) error {
	return actionerr.New("recording_missing",
		fmt.Sprintf("Live did not record anything on the %q track (%s)", trackName, detail),
		"Check that the track is an audio track Live can arm and that its input shows Resampling, then try again.")
}

func waitForRecordStatus(ctx context.Context, c *live.Client, deps Deps, want int, tempo, beatsPerBar float64) error {
	polls := int((2*beatsPerBar*60/tempo+2)/timing.PollInterval.Seconds()) + 1
	for i := 0; i < polls; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		status, err := c.SessionRecordStatus(ctx)
		if err != nil {
			return fmt.Errorf("get session record status: %w", err)
		}
		if status == want {
			return nil
		}
		if err := deps.Sleep(ctx, timing.PollInterval); err != nil {
			return err
		}
	}
	return fmt.Errorf("timed out waiting for session record status %d", want)
}

func waitForArm(ctx context.Context, c *live.Client, deps Deps, trackIndex int) error {
	for i := 0; i < 50; i++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		on, err := c.TrackArm(ctx, trackIndex)
		if err != nil {
			return err
		}
		if on {
			return nil
		}
		if err := deps.Sleep(ctx, timing.PollInterval); err != nil {
			return err
		}
	}
	return actionerr.New("recording_missing",
		"Live would not arm the recording track",
		"Check that the track is an audio track and not frozen, then try again.")
}

func recordedFilePath(ctx context.Context, c *live.Client, deps Deps, trackIndex, slot int) (string, error) {
	unreadable := func(detail string) error {
		return actionerr.New("recorded_file_unreadable", detail,
			"Save the Live set once (an unsaved set records into a temporary folder), then try again.")
	}
	path, err := c.ClipFilePath(ctx, trackIndex, slot)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", unreadable("Live did not report a file for the recorded clip")
	}
	last := int64(-1)
	for i := 0; i < recordFileSettleMax; i++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		size, err := deps.FileSize(path)
		if err == nil && size > 0 && size == last {
			return path, nil
		}
		if err == nil {
			last = size
		}
		if err := deps.Sleep(ctx, recordFileSettleWait); err != nil {
			return "", err
		}
	}
	return "", unreadable(fmt.Sprintf("the recording at %s never finished writing", path))
}

// LocateWindow finds the measured window inside the recorded audio file.
func LocateWindow(durationSec float64, take Take) (startSec, endSec float64, err error) {
	secPerBeat := 60 / take.TempoBPM
	windowSec := take.WindowBeats * secPerBeat
	immediate := (take.RecordOffBeat - take.RecordOnBeat) * secPerBeat
	quantized := (take.RecordOffBeat - take.WindowStart) * secPerBeat

	startSec = 0
	if math.Abs(durationSec-immediate) < math.Abs(durationSec-quantized) {
		startSec = (take.WindowStart - take.RecordOnBeat) * secPerBeat
	}
	endSec = startSec + windowSec
	if endSec > durationSec+0.05 {
		return 0, 0, actionerr.New("recording_too_short",
			fmt.Sprintf("recorded %.2f s but the window needs %.2f s from %.2f s in", durationSec, windowSec, startSec),
			"Check that the Measure track stayed armed with Resampling input for the whole pass, then try again.")
	}
	if endSec > durationSec {
		endSec = durationSec
	}
	return startSec, endSec, nil
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
