package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

const (
	recordMaxBars        = 64
	recordCheckBeats     = 0.5 // how far into the window to check that Live really is recording
	recordFileSettleWait = 150 * time.Millisecond
	recordFileSettleMax  = 20
)

// recordSpan is one stretch of a pass: fire a scene (or keep what is playing)
// and let it run for Bars. A StopClips span is how a song ends: on its
// boundary every track but the recording one is told to stop, and the span
// records what rings out.
type recordSpan struct {
	SceneIndex *int
	Bars       int
	StopClips  bool
}

type recordPlan struct {
	TrackName       string
	Spans           []recordSpan
	StopClipsAtEnds bool // bounce: Back to Arrangement and stop all clips before the pass, stop all clips after
}

// recordedTake describes what a pass produced and when, in song time.
type recordedTake struct {
	TrackIndex    int
	RoutingType   string
	Slots         []int
	FilePaths     []string
	TempoBPM      float64
	BeatsPerBar   int
	RecordOnBeat  float64 // song time when Session Record was switched on
	WindowStart   float64 // first bar boundary after RecordOnBeat
	WindowBeats   float64 // length of all spans together
	RecordOffBeat float64 // song time when Session Record was switched off
}

type recordDeps struct {
	sleep    auditionSleeper
	fileSize func(path string) (int64, error)
}

// recordResampledPass records Live's master output onto an audio track whose
// input is Resampling, with the armed-track + Session Record mechanism.
//
// What Live 11.0.12 was observed to do, and what this therefore relies on:
//   - Session Record records into the armed track's slot in the *selected*
//     scene, and only if that slot has a stop button.
//   - Launching a scene reaches the armed track too: a stop button in the
//     launched row cancels the recording, and so does launching the recording
//     row itself. So the take lives in a row that is never launched, which
//     keeps its stop button, while the track's other rows give theirs up.
//   - Recording starts on the bar after Session Record goes on and ends on the
//     bar after it goes off, so the file is exactly the window, bar to bar.
//     Disarming before that last bar cuts the take short.
//   - Session Record records on every armed track, and Live arms a MIDI track by
//     itself when it is selected. Left alone, the listener's armed tracks would
//     get stray clips and stop playing, so they are disarmed for the pass and
//     re-armed afterwards.
func recordResampledPass(ctx context.Context, c *live.Client, deps recordDeps, plan recordPlan) (take recordedTake, err error) {
	if len(plan.Spans) == 0 {
		return recordedTake{}, errors.New("at least one span is required")
	}
	launched := map[int]bool{}
	for i, span := range plan.Spans {
		if span.Bars < 1 || span.Bars > recordMaxBars {
			return recordedTake{}, fmt.Errorf("bars must be between 1 and %d", recordMaxBars)
		}
		if span.StopClips && (i == 0 || span.SceneIndex != nil) {
			return recordedTake{}, errors.New("a span that stops the clips follows something that plays, and fires no scene itself")
		}
		if span.SceneIndex != nil {
			if *span.SceneIndex < 0 {
				return recordedTake{}, fmt.Errorf("invalid scene_index: %d", *span.SceneIndex)
			}
			launched[*span.SceneIndex] = true
		}
	}

	tempo, err := queryAuditionTempo(ctx, c)
	if err != nil {
		return recordedTake{}, err
	}
	beatsPerBar, err := queryAuditionBeatsPerBar(ctx, c)
	if err != nil {
		return recordedTake{}, err
	}
	leadBeats := barLeadBeats(tempo, beatsPerBar)
	if plan.Spans[0].SceneIndex == nil {
		playing, err := queryAuditionIsPlaying(ctx, c)
		if err != nil {
			return recordedTake{}, err
		}
		if !playing {
			return recordedTake{}, actionable("nothing_playing",
				"nothing is playing, so there is nothing to record",
				"Pass scene_index to fire a scene for the pass, or start playback first.")
		}
	}

	// Refuse a scene that does not exist before anything in the set is touched.
	numScenes, err := c.NumScenes(ctx)
	if err != nil {
		return recordedTake{}, err
	}
	for sceneIndex := range launched {
		if sceneIndex >= numScenes {
			return recordedTake{}, fmt.Errorf("invalid scene_index: %d (the set has %d scenes)", sceneIndex, numScenes)
		}
	}

	trackIndex, err := ensureNamedAudioTrack(ctx, c, plan.TrackName, deps.sleep)
	if err != nil {
		return recordedTake{}, err
	}
	routing, err := pickResamplingRouting(ctx, c, trackIndex)
	if err != nil {
		return recordedTake{}, err
	}
	occupied, err := c.TrackClipSlotHasClip(ctx, trackIndex)
	if err != nil {
		return recordedTake{}, fmt.Errorf("list clip slots: %w", err)
	}
	// The last row that is neither launched nor taken; a new scene if there is none.
	row := -1
	for i := len(occupied) - 1; i >= 0; i-- {
		if !launched[i] && !occupied[i] {
			row = i
			break
		}
	}
	if row < 0 {
		if err := c.CreateScene(ctx, -1); err != nil {
			return recordedTake{}, err
		}
		deps.sleep(200 * time.Millisecond)
		row = len(occupied)
		occupied = append(occupied, false)
	}

	prevQuant, err := queryClipTriggerQuantization(ctx, c)
	if err != nil {
		return recordedTake{}, err
	}
	prevSelected := -1
	if v, err := c.SelectedScene(ctx); err == nil {
		prevSelected = v
	}

	othersArmed, err := armedTracksExcept(ctx, c, trackIndex)
	if err != nil {
		return recordedTake{}, err
	}
	stopButtons, err := c.TrackClipSlotStopButtons(ctx, trackIndex, len(occupied))
	if err != nil {
		return recordedTake{}, fmt.Errorf("read stop buttons: %w", err)
	}
	var stopButtonsChanged []int

	armed, recording := false, false
	defer func() {
		cleanupCtx := context.WithoutCancel(ctx)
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
		// The track goes back to how scene launches treated it before the pass:
		// a take that is kept must stop again when another scene is launched.
		for _, slot := range stopButtonsChanged {
			_ = c.SetClipSlotHasStopButton(cleanupCtx, trackIndex, slot, stopButtons[slot])
		}
		_ = c.SetClipTriggerQuantization(cleanupCtx, prevQuant)
		if prevSelected >= 0 {
			_ = c.SetSelectedScene(cleanupCtx, prevSelected)
		}
	}()

	// Monitoring In and muted: Resampling carries the master without feeding back.
	if err := c.SetTrackInputRouting(ctx, trackIndex, routing); err != nil {
		return recordedTake{}, err
	}
	if err := c.SetTrackMonitoring(ctx, trackIndex, 0); err != nil {
		return recordedTake{}, err
	}
	if err := c.SetTrackMute(ctx, trackIndex, true); err != nil {
		return recordedTake{}, err
	}
	if err := c.SetClipTriggerQuantization(ctx, auditionBarQuantization); err != nil {
		return recordedTake{}, err
	}
	for i := range occupied {
		if want := i == row; want != stopButtons[i] {
			stopButtonsChanged = append(stopButtonsChanged, i)
			if err := c.SetClipSlotHasStopButton(ctx, trackIndex, i, want); err != nil {
				return recordedTake{}, err
			}
		}
	}
	for _, track := range othersArmed {
		if err := c.SetTrackArm(ctx, track, false); err != nil {
			return recordedTake{}, err
		}
	}
	if plan.StopClipsAtEnds {
		// A bounce starts from a clean slate. Setting back_to_arranger presses
		// Live's "Back to Arrangement" button, which stops every Session clip, so
		// it has no place in a pass that records what is already playing.
		if err := c.SetBackToArranger(ctx, false); err != nil {
			return recordedTake{}, err
		}
		if err := c.StopAllClips(ctx); err != nil {
			return recordedTake{}, err
		}
		deps.sleep(300 * time.Millisecond)
	}
	if plan.Spans[0].SceneIndex != nil {
		if _, err := ensureAuditionPlayback(ctx, c, false); err != nil {
			return recordedTake{}, err
		}
	}

	if err := c.SetTrackArm(ctx, trackIndex, true); err != nil {
		return recordedTake{}, err
	}
	armed = true
	if err := waitForArm(ctx, c, deps, trackIndex); err != nil {
		return recordedTake{}, err
	}
	if err := c.SetSelectedScene(ctx, row); err != nil {
		return recordedTake{}, err
	}
	// Commands take a moment to reach Live. Sent just before a bar line they
	// land after it and wait a whole bar more, so let a close bar line go by.
	recordOn, windowStart, err := nextSafeBarLine(ctx, c, deps.sleep, tempo, beatsPerBar)
	if err != nil {
		return recordedTake{}, err
	}
	if err := c.SetSessionRecord(ctx, true); err != nil {
		return recordedTake{}, err
	}
	recording = true

	// Session Record and the first scene wait for the same bar line.
	boundary := windowStart
	for i, span := range plan.Spans {
		if span.SceneIndex != nil || span.StopClips {
			if i > 0 {
				if err := waitUntilSongTime(ctx, c, deps.sleep, boundary-leadBeats, tempo); err != nil {
					return recordedTake{}, err
				}
				if err := ensureStillPlaying(ctx, c); err != nil {
					return recordedTake{}, err
				}
			}
		}
		switch {
		case span.SceneIndex != nil:
			if err := c.FireScene(ctx, *span.SceneIndex); err != nil {
				return recordedTake{}, fmt.Errorf("fire scene %d: %w", *span.SceneIndex, err)
			}
		case span.StopClips:
			// Track by track, and never the recording one: "stop all clips" would
			// stop the take as well. A track stop waits for the bar line like a launch.
			numTracks, err := c.NumTracks(ctx)
			if err != nil {
				return recordedTake{}, err
			}
			for track := 0; track < numTracks; track++ {
				if track == trackIndex {
					continue
				}
				if err := c.StopTrackClips(ctx, track); err != nil {
					return recordedTake{}, fmt.Errorf("stop track %d: %w", track, err)
				}
			}
		}
		if i == 0 {
			// Fail now rather than after the whole pass if Live did not start recording.
			if err := waitUntilSongTime(ctx, c, deps.sleep, windowStart+recordCheckBeats, tempo); err != nil {
				return recordedTake{}, err
			}
			if status, err := c.SessionRecordStatus(ctx); err != nil {
				return recordedTake{}, fmt.Errorf("get session record status: %w", err)
			} else if status != 1 {
				now, _ := queryCurrentSongTime(ctx, c)
				return recordedTake{}, recordingMissing(plan.TrackName,
					fmt.Sprintf("session record status is %d at beat %.2f; record went on at beat %.2f and should have started on beat %.0f", status, now, recordOn, windowStart))
			}
		}
		boundary += float64(span.Bars * beatsPerBar)
	}

	// Switch off inside the last bar: the recording then ends on the window's end.
	if err := waitUntilSongTime(ctx, c, deps.sleep, boundary-leadBeats, tempo); err != nil {
		return recordedTake{}, err
	}
	if err := c.SetSessionRecord(ctx, false); err != nil {
		return recordedTake{}, err
	}
	if err := waitForRecordStatus(ctx, c, deps, 0, tempo, beatsPerBar); err != nil {
		return recordedTake{}, err
	}
	recording = false
	if err := c.SetTrackArm(ctx, trackIndex, false); err != nil {
		return recordedTake{}, err
	}
	armed = false
	if plan.StopClipsAtEnds {
		_ = c.StopAllClips(ctx)
	}

	after, err := c.TrackClipSlotHasClip(ctx, trackIndex)
	if err != nil {
		return recordedTake{}, fmt.Errorf("list clip slots: %w", err)
	}
	take = recordedTake{
		TrackIndex: trackIndex, RoutingType: routing, TempoBPM: tempo, BeatsPerBar: beatsPerBar,
		RecordOnBeat: recordOn, WindowStart: windowStart, WindowBeats: boundary - windowStart, RecordOffBeat: boundary,
	}
	for slot, has := range after {
		if has && (slot >= len(occupied) || !occupied[slot]) {
			take.Slots = append(take.Slots, slot)
		}
	}
	if len(take.Slots) == 0 {
		return recordedTake{}, recordingMissing(plan.TrackName, "the pass ran, but no new clip appeared on the track")
	}
	for _, slot := range take.Slots {
		// Once recording ends the new clip starts looping; it is muted, but stop it anyway.
		_ = c.StopClip(ctx, trackIndex, slot)
		path, err := recordedFilePath(ctx, c, deps, trackIndex, slot)
		if err != nil {
			return take, err
		}
		take.FilePaths = append(take.FilePaths, path)
	}
	return take, nil
}

// armedTracksExcept lists the armed tracks other than the recording track.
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

func recordingMissing(trackName, detail string) error {
	return actionable("recording_missing",
		fmt.Sprintf("Live did not record anything on the %q track (%s)", trackName, detail),
		"Check that the track is an audio track Live can arm and that its input shows Resampling, then try again.")
}

// waitForRecordStatus polls until Session Record reports want. Switching it off
// only takes effect on the next bar line, so allow two bars and a little more.
func waitForRecordStatus(ctx context.Context, c *live.Client, deps recordDeps, want int, tempo float64, beatsPerBar int) error {
	polls := int((2*float64(beatsPerBar)*60/tempo+2)/auditionPollInterval.Seconds()) + 1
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
		deps.sleep(auditionPollInterval)
	}
	return fmt.Errorf("timed out waiting for session record status %d", want)
}

// waitForArm waits until Live reports the track as armed; Session Record
// switched on before that records nothing.
func waitForArm(ctx context.Context, c *live.Client, deps recordDeps, trackIndex int) error {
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
		deps.sleep(auditionPollInterval)
	}
	return actionable("recording_missing",
		"Live would not arm the recording track",
		"Check that the track is an audio track and not frozen, then try again.")
}

func recordedFilePath(ctx context.Context, c *live.Client, deps recordDeps, trackIndex, slot int) (string, error) {
	unreadable := func(detail string) error {
		return actionable("recorded_file_unreadable", detail,
			"Save the Live set once (an unsaved set records into a temporary folder), then try again.")
	}
	path, err := c.ClipFilePath(ctx, trackIndex, slot)
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", unreadable("Live did not report a file for the recorded clip")
	}
	// Live may still be flushing the file: wait until its size stops changing.
	last := int64(-1)
	for i := 0; i < recordFileSettleMax; i++ {
		size, err := deps.fileSize(path)
		if err == nil && size > 0 && size == last {
			return path, nil
		}
		if err == nil {
			last = size
		}
		deps.sleep(recordFileSettleWait)
	}
	return "", unreadable(fmt.Sprintf("the recording at %s never finished writing", path))
}

// locateWindow finds the measured window inside the recorded file. Whether Live
// starts recording the moment Session Record goes on, or waits for the next bar,
// is not documented; the file's length tells which one happened.
func locateWindow(durationSec float64, take recordedTake) (startSec, endSec float64, err error) {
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
		return 0, 0, actionable("recording_too_short",
			fmt.Sprintf("recorded %.2f s but the window needs %.2f s from %.2f s in", durationSec, windowSec, startSec),
			"Check that the Measure track stayed armed with Resampling input for the whole pass, then try again.")
	}
	if endSec > durationSec {
		endSec = durationSec
	}
	return startSec, endSec, nil
}
