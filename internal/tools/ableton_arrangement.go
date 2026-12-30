package tools

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

const (
	// arrangementSectionsTrack shows the song's sections in the Arrangement: one
	// empty clip per section, named after it. Live 11 can set a locator but not
	// name it, and a nameless locator says nothing.
	arrangementSectionsTrack = "Sections"
	arrangementBatch         = 200 // copies sent before giving Live a moment
	arrangementBatchPause    = 50 * time.Millisecond
	arrangementBeatSlack     = 1e-3
)

type WriteArrangementInput struct {
	Sections  []SongSection `json:"sections" jsonschema:"The song as a list of sections, each a scene for so many bars (1-64 sections, 400 bars in all). A section has to be a whole number of times as long as every clip in its scene"`
	StartBar  int           `json:"start_bar,omitempty" jsonschema:"Bar of the Arrangement where the song starts (default 1)" schema:"minimum=1"`
	Overwrite bool          `json:"overwrite,omitempty" jsonschema:"Delete the Arrangement clips that are in the way, on the tracks that hold Session clips and on the Sections track. Only after the person has agreed: what is deleted does not come back"`
}

type WrittenSection struct {
	Name        string `json:"name"`
	SceneIndex  int    `json:"scene_index"`
	StartBar    int    `json:"start_bar"`
	Bars        int    `json:"bars"`
	ClipsPlaced int    `json:"clips_placed"`
}

type WriteArrangementOutput struct {
	StartBar           int              `json:"start_bar"`
	EndBar             int              `json:"end_bar" jsonschema:"Last bar of the song"`
	TotalBars          int              `json:"total_bars"`
	DurationSec        float64          `json:"duration_sec"`
	TempoBPM           float64          `json:"tempo_bpm"`
	Sections           []WrittenSection `json:"sections"`
	TracksWritten      []int            `json:"tracks_written"`
	ClipsPlaced        int              `json:"clips_placed"`
	ClipsReplaced      int              `json:"clips_replaced"`
	SectionsTrackIndex int              `json:"sections_track_index"`
	Verified           bool             `json:"verified" jsonschema:"The Arrangement was read back and holds what was planned"`
	Note               string           `json:"note"`
}

type GetArrangementInput struct {
	FromBar      int   `json:"from_bar,omitempty" jsonschema:"First bar to read (default 1)" schema:"minimum=1"`
	ToBar        int   `json:"to_bar,omitempty" jsonschema:"Last bar to read (default: to the end)" schema:"minimum=1"`
	TrackIndices []int `json:"track_indices,omitempty" jsonschema:"Tracks to read (default all)"`
}

// ArrangementSpan is a clip in the Arrangement, or several copies of it in a row.
type ArrangementSpan struct {
	Name     string  `json:"name"`
	StartBar float64 `json:"start_bar"`
	Bars     float64 `json:"bars"`
	Repeats  int     `json:"repeats,omitempty" jsonschema:"How many copies follow one another without a gap (omitted for one)"`
}

type ArrangementLocator struct {
	Name string  `json:"name"`
	Bar  float64 `json:"bar"`
}

type ArrangementTrack struct {
	TrackIndex int               `json:"track_index"`
	Name       string            `json:"name"`
	Clips      []ArrangementSpan `json:"clips"`
}

type GetArrangementOutput struct {
	TempoBPM    float64              `json:"tempo_bpm"`
	BeatsPerBar int                  `json:"beats_per_bar"`
	EndBar      float64              `json:"end_bar" jsonschema:"Bar in which the last clip ends"`
	Sections    []ArrangementSpan    `json:"sections" jsonschema:"What the Sections track shows: the song as ableton_write_arrangement wrote it"`
	Locators    []ArrangementLocator `json:"locators"`
	Tracks      []ArrangementTrack   `json:"tracks" jsonschema:"Tracks that have Arrangement clips in the range"`
}

func newAbletonWriteArrangement(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[WriteArrangementInput, WriteArrangementOutput]{
		Name:        "ableton_write_arrangement",
		Description: "Ableton Live: lay a song out in the Arrangement from `sections` (each a scene for so many bars): every clip of a section's scene is copied end to end until the section is full, and a MIDI track named 'Sections', added at the end of the set if missing, gets one empty clip per section with the section's name, so the shape of the song shows on the timeline. Playback is not stopped and the playhead is not moved. Refuses when Arrangement clips are in the way, on any track that holds Session clips or on the Sections track (an earlier version of the song may have used other tracks than this one); overwrite=true deletes those first, for good, so pass it only after the person has agreed. It deletes whole clips only: a clip that lies across the first or the last bar line of the song is refused either way, because Live 11 cannot cut one. A track without Session clips (a recorded vocal) is never touched. Reads the Arrangement back and reports whether it holds what was planned. A track that is playing a Session clip keeps playing that until Back to Arrangement is pressed in Live. The bounce (ableton_bounce_session_pass) records from the scenes, not from this: edits made on the timeline by hand are not in it.",
		Annotations: mcpserver.DestructiveIdempotent(),
		Handler: func(ctx context.Context, input WriteArrangementInput) (WriteArrangementOutput, error) {
			return writeArrangement(ctx, client, time.Sleep, input)
		},
	})
}

func newAbletonGetArrangement(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[GetArrangementInput, GetArrangementOutput]{
		Name:        "ableton_get_arrangement",
		Description: "Ableton Live: read the Arrangement in bars — the sections shown on the 'Sections' track, locators, and for each track its clips, with copies that follow one another folded into one line. Use when the person asks what is on the timeline, or to pick up a song's structure again in a later session; not needed right after ableton_write_arrangement, which reports what it wrote.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input GetArrangementInput) (GetArrangementOutput, error) {
			return getArrangement(ctx, client, input)
		},
	})
}

var errArrangementPatchMissing = &ActionableError{
	Code:     "arrangement_patch_missing",
	Message:  "this AbletonOSC install cannot read the Arrangement",
	NextStep: "Copy remote-script/abletonosc/browser.py into AbletonOSC again, then restart Live (or send /live/api/reload).",
	Err:      live.ErrArrangementPatchMissing,
}

// queryArrangementClips lists the clips of a track that overlap [from, to) beats.
func queryArrangementClips(ctx context.Context, c *live.Client, track int, from, to float64) ([]live.ArrangementClip, error) {
	clips, err := c.ArrangementClips(ctx, track, from, to)
	if err != nil {
		if errors.Is(err, live.ErrArrangementPatchMissing) {
			return nil, errArrangementPatchMissing
		}
		return nil, err
	}
	return clips, nil
}

type arrangementPlacement struct {
	track, scene int
	at           float64
}

func writeArrangement(ctx context.Context, c *live.Client, sleep auditionSleeper, input WriteArrangementInput) (WriteArrangementOutput, error) {
	if err := validateSongSections(input.Sections); err != nil {
		return WriteArrangementOutput{}, err
	}
	startBar := input.StartBar
	if startBar == 0 {
		startBar = 1
	}
	if startBar < 1 {
		return WriteArrangementOutput{}, invalidSongPlan("start_bar must be 1 or more, got %d", input.StartBar)
	}
	sections, err := resolveSongSections(ctx, c, input.Sections)
	if err != nil {
		return WriteArrangementOutput{}, err
	}
	tempo, err := queryAuditionTempo(ctx, c)
	if err != nil {
		return WriteArrangementOutput{}, err
	}
	beatsPerBar, err := queryAuditionBeatsPerBar(ctx, c)
	if err != nil {
		return WriteArrangementOutput{}, err
	}
	trackNames, err := c.TrackNames(ctx)
	if err != nil {
		return WriteArrangementOutput{}, fmt.Errorf("get track names: %w", err)
	}
	numScenes, err := c.NumScenes(ctx)
	if err != nil {
		return WriteArrangementOutput{}, err
	}
	lengths, err := c.SessionClipLengths(ctx, len(trackNames), numScenes)
	if err != nil {
		return WriteArrangementOutput{}, fmt.Errorf("read clip lengths: %w", err)
	}

	// Work the whole song out before anything is touched.
	bar := float64(beatsPerBar)
	from := float64(startBar-1) * bar
	out := WriteArrangementOutput{StartBar: startBar, TempoBPM: tempo, SectionsTrackIndex: -1}
	var placements []arrangementPlacement
	expected := map[int][]live.ArrangementClip{}
	at := from
	for _, section := range sections {
		beats := float64(section.Bars) * bar
		written := WrittenSection{Name: section.Name, SceneIndex: section.SceneIndex, StartBar: startBar + out.TotalBars, Bars: section.Bars}
		for track := range trackNames {
			length := lengths[track][section.SceneIndex]
			if length <= 0 || trackNames[track] == arrangementSectionsTrack {
				continue
			}
			copies := math.Round(beats / length)
			if copies < 1 || math.Abs(copies*length-beats) > arrangementBeatSlack {
				return WriteArrangementOutput{}, actionable("section_not_multiple_of_clip",
					fmt.Sprintf("section %q is %d bars, but the clip of track %d (%s) in scene %d is %s bars long and does not fill it a whole number of times",
						section.Name, section.Bars, track, clipLabel(ctx, c, track, section.SceneIndex), section.SceneIndex, trimFloat(length/bar)),
					"Change the section's bars to a multiple of that clip, or put a shorter version of the clip into a scene of its own. Nothing in Live was touched.")
			}
			for i := 0; i < int(copies); i++ {
				start := at + float64(i)*length
				placements = append(placements, arrangementPlacement{track, section.SceneIndex, start})
				expected[track] = append(expected[track], live.ArrangementClip{Start: start, End: start + length})
			}
			written.ClipsPlaced += int(copies)
		}
		out.Sections = append(out.Sections, written)
		out.ClipsPlaced += written.ClipsPlaced
		out.TotalBars += section.Bars
		at += beats
	}
	to := at
	if len(placements) == 0 {
		return WriteArrangementOutput{}, actionable("song_target_missing",
			"none of the sections' scenes has a clip, so there is nothing to lay out",
			"Call ableton_get_sounding_snapshot to see which scenes hold clips. Nothing in Live was touched.")
	}
	for track := range expected {
		out.TracksWritten = append(out.TracksWritten, track)
	}
	sort.Ints(out.TracksWritten)
	out.EndBar = startBar + out.TotalBars - 1
	out.DurationSec = round2((to - from) * 60 / tempo)

	// What is in the way? The song owns its range on every track that holds
	// Session clips, not only on those this version uses: an earlier version may
	// have used others, and its clips must not play on under the new one. A track
	// without Session clips (a recorded vocal) is never the song's.
	sectionsTrack := -1
	var owned []int
	for track, name := range trackNames {
		if name == arrangementSectionsTrack {
			sectionsTrack = track
			owned = append(owned, track)
			continue
		}
		for _, length := range lengths[track] {
			if length > 0 {
				owned = append(owned, track)
				break
			}
		}
	}
	// A version of the song written here before may have been longer. The
	// Sections track tells how far it went: its markers follow one another from
	// the start bar. The song owns that stretch too, or the old ending would
	// play on behind a shorter rewrite (seen on a real Live).
	clearTo := to
	if sectionsTrack >= 0 {
		markers, err := queryArrangementClips(ctx, c, sectionsTrack, from, 1e9)
		if err != nil {
			return WriteArrangementOutput{}, err
		}
		// Followed from the marker that covers the start bar, which need not begin
		// on it: the song may be written again from a later bar than before.
		reach := from
		for _, marker := range markers {
			if marker.Start > reach+arrangementBeatSlack {
				break // a gap: what comes after belongs to something else
			}
			reach = math.Max(reach, marker.End)
		}
		clearTo = math.Max(to, reach)
	}

	var inTheWay, crossing []string
	blocked := 0
	for _, track := range owned {
		clips, err := queryArrangementClips(ctx, c, track, from, clearTo)
		if err != nil {
			return WriteArrangementOutput{}, err
		}
		blocked += len(clips)
		for _, clip := range clips {
			if clip.Start < from-arrangementBeatSlack || clip.End > clearTo+arrangementBeatSlack {
				crossing = append(crossing, fmt.Sprintf("%q on track %d (%s), bars %s-%s", clip.Name, track, trackNames[track], trimFloat(clip.Start/bar+1), trimFloat(clip.End/bar)))
			}
		}
		for _, span := range foldArrangementClips(clips, bar) { // copies in a row read as one entry
			copies := max(span.Repeats, 1)
			entry := fmt.Sprintf("%q on track %d (%s), bars %s-%s", span.Name, track, trackNames[track],
				trimFloat(span.StartBar), trimFloat(span.StartBar+span.Bars*float64(copies)-1))
			if copies > 1 {
				entry += fmt.Sprintf(" (%d clips)", copies)
			}
			inTheWay = append(inTheWay, entry)
		}
	}
	if len(crossing) > 0 {
		// Live 11 cannot cut an Arrangement clip, and deleting takes the whole clip.
		// One that lies across the song's first or last bar line can be neither kept
		// nor removed: whatever the new copies left uncovered would play on.
		return WriteArrangementOutput{}, actionable("arrangement_clip_crosses_range",
			fmt.Sprintf("the song would run from bar %s to bar %s, and these clips lie across one of those bar lines: %s",
				trimFloat(from/bar+1), trimFloat(clearTo/bar), strings.Join(crossing, "; ")),
			"Start the song where such a clip starts (start_bar) or after it ends, or have the person remove or split that clip in Live. overwrite cannot help: it deletes whole clips only. Nothing in Live was touched.")
	}
	if len(inTheWay) > 0 && !input.Overwrite {
		shown := inTheWay
		if len(shown) > 8 {
			shown = append(shown[:8:8], fmt.Sprintf("and %d more entries", len(inTheWay)-8))
		}
		return WriteArrangementOutput{}, actionable("arrangement_occupied",
			fmt.Sprintf("the Arrangement already has %d clips where the song would go: %s", blocked, strings.Join(shown, "; ")),
			"Ask the person whether those may be replaced, then pass overwrite=true; or write the song further along with start_bar. Nothing in Live was touched.")
	}

	// From here on Live changes. If the range was empty, everything in it afterwards is ours to take back.
	wasEmpty := len(inTheWay) == 0
	takeBack := func(cause error) (WriteArrangementOutput, error) {
		if wasEmpty {
			cleanupCtx := context.WithoutCancel(ctx)
			for _, track := range owned {
				_, _ = c.DeleteArrangementClips(cleanupCtx, track, from, clearTo)
			}
			return WriteArrangementOutput{}, cause
		}
		return WriteArrangementOutput{}, fmt.Errorf("%w (the clips that overwrite deleted are gone; what was placed so far stays)", cause)
	}
	for _, track := range owned {
		if !input.Overwrite {
			break
		}
		deleted, err := c.DeleteArrangementClips(ctx, track, from, clearTo)
		if err != nil {
			return takeBack(fmt.Errorf("clear track %d: %w", track, err))
		}
		out.ClipsReplaced += deleted
	}

	for i, p := range placements {
		if err := c.DuplicateClipToArrangement(ctx, p.track, p.scene, p.at); err != nil {
			return takeBack(fmt.Errorf("copy the clip of track %d, scene %d to beat %v: %w", p.track, p.scene, p.at, err))
		}
		if (i+1)%arrangementBatch == 0 {
			sleep(arrangementBatchPause)
		}
	}

	if sectionsTrack < 0 {
		sectionsTrack, err = c.AppendNamedTrack(ctx, live.TrackKindMIDI, arrangementSectionsTrack, len(trackNames), live.SleepFunc(sleep))
		if err != nil {
			return takeBack(fmt.Errorf("create the Sections track: %w", err))
		}
		owned = append(owned, sectionsTrack)
	}
	out.SectionsTrackIndex = sectionsTrack
	if err := writeSectionMarkers(ctx, c, sectionsTrack, numScenes, sections, from, bar); err != nil {
		return takeBack(err)
	}
	at = from
	for _, section := range sections {
		beats := float64(section.Bars) * bar
		expected[sectionsTrack] = append(expected[sectionsTrack], live.ArrangementClip{Name: section.Name, Start: at, End: at + beats})
		at += beats
	}

	// Believe the Arrangement, not the sends.
	for _, track := range owned {
		got, err := queryArrangementClips(ctx, c, track, from, clearTo)
		if err != nil {
			return takeBack(err)
		}
		if problem := compareArrangement(got, expected[track]); problem != "" {
			return takeBack(actionable("arrangement_not_as_planned",
				fmt.Sprintf("track %d does not hold what was planned: %s", track, problem),
				"Call ableton_get_arrangement to see what is there, then try again."))
		}
	}
	out.Verified = true
	out.Note = "A track that is playing a Session clip keeps playing it: the Arrangement sounds once Back to Arrangement is pressed in Live. The bounce records from the scenes, not from the Arrangement."
	return out, nil
}

// compareArrangement checks what was read back from the song's stretch against
// the plan. It has to be the plan and nothing else: no clip of an older version
// may be left in there.
func compareArrangement(got, want []live.ArrangementClip) string {
	if len(got) != len(want) {
		return fmt.Sprintf("%d clips in the song's stretch, %d planned", len(got), len(want))
	}
	sort.Slice(want, func(i, j int) bool { return want[i].Start < want[j].Start })
	for i := range want {
		if math.Abs(got[i].Start-want[i].Start) > arrangementBeatSlack || math.Abs(got[i].End-want[i].End) > arrangementBeatSlack {
			return fmt.Sprintf("clip %d runs from beat %v to %v, planned %v to %v", i, got[i].Start, got[i].End, want[i].Start, want[i].End)
		}
		if want[i].Name != "" && got[i].Name != want[i].Name {
			return fmt.Sprintf("clip %d is named %q, planned %q", i, got[i].Name, want[i].Name)
		}
	}
	return ""
}

// writeSectionMarkers puts one empty, named clip per section on the Sections
// track. The Arrangement only takes copies of Session clips, so each marker is
// made in a free slot, copied over, and removed from the slot again.
func writeSectionMarkers(ctx context.Context, c *live.Client, track, numScenes int, sections []SongSection, from, bar float64) error {
	slot := -1
	for s := 0; s < numScenes && slot < 0; s++ {
		has, err := c.SlotHasClip(ctx, track, s)
		if err != nil {
			return fmt.Errorf("look for a free slot on the Sections track: %w", err)
		}
		if !has {
			slot = s
		}
	}
	if slot < 0 {
		return fmt.Errorf("the Sections track has no free clip slot to build its markers in")
	}
	at := from
	for _, section := range sections {
		beats := float64(section.Bars) * bar
		if err := c.CreateClip(ctx, track, slot, beats); err != nil {
			return fmt.Errorf("mark section %q: %w", section.Name, err)
		}
		if err := c.SetClipName(ctx, track, slot, section.Name); err != nil {
			return fmt.Errorf("mark section %q: %w", section.Name, err)
		}
		if err := c.DuplicateClipToArrangement(ctx, track, slot, at); err != nil {
			return fmt.Errorf("mark section %q: %w", section.Name, err)
		}
		if err := c.DeleteClip(ctx, track, slot); err != nil {
			return fmt.Errorf("mark section %q: %w", section.Name, err)
		}
		// Live works through its messages in order: once this answers, the slot is free again.
		if _, err := c.SlotHasClip(ctx, track, slot); err != nil {
			return fmt.Errorf("mark section %q: %w", section.Name, err)
		}
		at += beats
	}
	return nil
}

func clipLabel(ctx context.Context, c *live.Client, track, scene int) string {
	name, err := c.ClipName(ctx, track, scene)
	if err != nil || strings.TrimSpace(name) == "" {
		return "unnamed clip"
	}
	return fmt.Sprintf("%q", name)
}

func trimFloat(v float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.3f", v), "0"), ".")
}

func getArrangement(ctx context.Context, c *live.Client, input GetArrangementInput) (GetArrangementOutput, error) {
	if input.FromBar < 0 || input.ToBar < 0 || (input.ToBar > 0 && input.ToBar < max(input.FromBar, 1)) {
		return GetArrangementOutput{}, fmt.Errorf("from_bar and to_bar must be 1 or more, and to_bar not before from_bar")
	}
	tempo, err := queryAuditionTempo(ctx, c)
	if err != nil {
		return GetArrangementOutput{}, err
	}
	beatsPerBar, err := queryAuditionBeatsPerBar(ctx, c)
	if err != nil {
		return GetArrangementOutput{}, err
	}
	trackNames, err := c.TrackNames(ctx)
	if err != nil {
		return GetArrangementOutput{}, fmt.Errorf("get track names: %w", err)
	}
	bar := float64(beatsPerBar)
	from, to := float64(max(input.FromBar, 1)-1)*bar, 1e9
	if input.ToBar > 0 {
		to = float64(input.ToBar) * bar
	}
	wanted := map[int]bool{}
	for _, track := range input.TrackIndices {
		if track < 0 || track >= len(trackNames) {
			return GetArrangementOutput{}, fmt.Errorf("track_indices: there is no track %d (the set has %d)", track, len(trackNames))
		}
		wanted[track] = true
	}

	out := GetArrangementOutput{TempoBPM: tempo, BeatsPerBar: beatsPerBar, Sections: []ArrangementSpan{}, Locators: []ArrangementLocator{}, Tracks: []ArrangementTrack{}}
	for track, name := range trackNames {
		if len(wanted) > 0 && !wanted[track] && name != arrangementSectionsTrack {
			continue
		}
		clips, err := queryArrangementClips(ctx, c, track, from, to)
		if err != nil {
			return GetArrangementOutput{}, err
		}
		if len(clips) == 0 {
			continue
		}
		spans := foldArrangementClips(clips, bar)
		out.EndBar = math.Max(out.EndBar, round3(clips[len(clips)-1].End/bar))
		if name == arrangementSectionsTrack {
			out.Sections = spans
			continue
		}
		out.Tracks = append(out.Tracks, ArrangementTrack{TrackIndex: track, Name: name, Clips: spans})
	}

	if cues, err := c.CuePoints(ctx); err == nil {
		for _, cue := range cues {
			if cue.Beat < from || cue.Beat >= to {
				continue
			}
			out.Locators = append(out.Locators, ArrangementLocator{Name: cue.Name, Bar: round3(cue.Beat/bar + 1)})
		}
		sort.Slice(out.Locators, func(i, j int) bool { return out.Locators[i].Bar < out.Locators[j].Bar }) // Live lists them in the order they were made
	}
	return out, nil
}

// foldArrangementClips turns clips into spans in bars, with copies of the same
// clip that follow one another without a gap folded into one line.
func foldArrangementClips(clips []live.ArrangementClip, bar float64) []ArrangementSpan {
	var spans []ArrangementSpan
	var lastEnd, lastLength float64
	for _, clip := range clips {
		length := clip.End - clip.Start
		if n := len(spans); n > 0 && spans[n-1].Name == clip.Name && math.Abs(clip.Start-lastEnd) < arrangementBeatSlack && math.Abs(length-lastLength) < arrangementBeatSlack {
			if spans[n-1].Repeats == 0 {
				spans[n-1].Repeats = 1
			}
			spans[n-1].Repeats++
		} else {
			spans = append(spans, ArrangementSpan{Name: clip.Name, StartBar: round3(clip.Start/bar + 1), Bars: round3(length / bar)})
		}
		lastEnd, lastLength = clip.End, length
	}
	return spans
}

func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
