package arrangement

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

const (
	// SectionsTrackName is the MIDI track holding one named empty clip per section.
	SectionsTrackName = "Sections"
	beatSlack         = 1e-3
)

// WriteRequest describes a song timeline to lay out in the Arrangement.
type WriteRequest struct {
	Sections  []SongSection
	StartBar  int
	Overwrite bool
}

// WrittenSection reports where one section was placed in the Arrangement.
type WrittenSection struct {
	Name        string
	SceneIndex  int
	StartBar    int
	Bars        int
	ClipsPlaced int
}

// WriteResult summarizes a verified Arrangement write.
type WriteResult struct {
	StartBar           int
	EndBar             int
	TotalBars          int
	DurationSec        float64
	TempoBPM           float64
	Sections           []WrittenSection
	TracksWritten      []int
	ClipsPlaced        int
	ClipsReplaced      int
	SectionsTrackIndex int
	Verified           bool
	Note               string
}

// ReadRequest filters what portion of the Arrangement to read back.
type ReadRequest struct {
	FromBar      int
	ToBar        int
	TrackIndices []int
}

// Span is an Arrangement clip or several identical consecutive copies folded
// into one entry.
type Span struct {
	Name     string
	StartBar float64
	Bars     float64
	Repeats  int
}

// Locator is a Live Arrangement cue point in 1-based bars.
type Locator struct {
	Name string
	Bar  float64
}

// Track holds the folded Arrangement clip spans for one regular track.
type Track struct {
	TrackIndex int
	Name       string
	Clips      []Span
}

// ReadResult is a human-readable snapshot of the Arrangement in bars.
type ReadResult struct {
	TempoBPM    float64
	BeatsPerBar int
	EndBar      float64
	Sections    []Span
	Locators    []Locator
	Tracks      []Track
}

func patchMissingError() error {
	return &actionerr.Error{
		Code:     "arrangement_patch_missing",
		Message:  "this AbletonOSC install cannot read the Arrangement",
		NextStep: "Run `ableton-osc-mcp install-patch`, then restart Live (or send /live/api/reload).",
		Err:      live.ErrArrangementPatchMissing,
	}
}

func queryClips(ctx context.Context, c *live.Client, track int, from, to float64) ([]live.ArrangementClip, error) {
	clips, err := c.ArrangementClips(ctx, track, from, to)
	if err != nil {
		if errors.Is(err, live.ErrArrangementPatchMissing) {
			return nil, patchMissingError()
		}
		return nil, err
	}
	return clips, nil
}

// checkCopies makes sure, before anything is deleted or written, that the
// handler that copies clips into the Arrangement is installed and accepts every
// source clip and, when it exists already, the Sections track. An older patch
// can read and delete but not copy.
func checkCopies(ctx context.Context, c *live.Client, placements []live.ArrangementCopy, sectionsTrack int) error {
	seen := map[[2]int]bool{}
	var sources []live.ArrangementCopy
	if sectionsTrack >= 0 {
		sources = append(sources, live.ArrangementCopy{TrackIndex: sectionsTrack, ClipIndex: live.ScratchClip})
	}
	for _, p := range placements {
		if key := [2]int{p.TrackIndex, p.ClipIndex}; !seen[key] {
			seen[key] = true
			sources = append(sources, p)
		}
	}
	err := c.CheckArrangementCopies(ctx, sources)
	if err == nil {
		return nil
	}
	if errors.Is(err, live.ErrArrangementPatchMissing) {
		return &actionerr.Error{
			Code:     "arrangement_patch_missing",
			Message:  "this AbletonOSC install did not answer the request that copies clips into the Arrangement",
			NextStep: "Run `ableton-osc-mcp install-patch`, then restart Live (or send /live/api/reload). Nothing in Live was touched.",
			Err:      live.ErrArrangementPatchMissing,
		}
	}
	var se *live.StatusError
	if errors.As(err, &se) {
		return &actionerr.Error{
			Code:     "arrangement_copy_refused",
			Message:  se.Message,
			NextStep: "Unfreeze that track in Live or check that the clip is still there, then try again. A track named Sections has to be a MIDI track with a free clip slot. Nothing in Live was touched.",
			Err:      se,
		}
	}
	return fmt.Errorf("check the copies into the Arrangement: %w", err)
}

// Write plans, conflict-checks, writes, and verifies a song Arrangement from
// Session scenes. Context cancellation between requests aborts cleanly and
// rolls back clips written into an empty range.
func Write(ctx context.Context, c *live.Client, sleep timing.Sleeper, req WriteRequest) (WriteResult, error) {
	sleep = timing.ResolveSleeper(sleep)
	if err := ValidateSections(req.Sections); err != nil {
		return WriteResult{}, err
	}
	startBar := req.StartBar
	if startBar == 0 {
		startBar = 1
	}
	if startBar < 1 {
		return WriteResult{}, InvalidSongPlan("start_bar must be 1 or more, got %d", req.StartBar)
	}
	sections, err := ResolveSections(ctx, c, req.Sections)
	if err != nil {
		return WriteResult{}, err
	}
	tempo, err := timing.Tempo(ctx, c)
	if err != nil {
		return WriteResult{}, err
	}
	beatsPerBar, err := timing.BeatsPerBar(ctx, c)
	if err != nil {
		return WriteResult{}, err
	}
	trackNames, err := c.TrackNames(ctx)
	if err != nil {
		return WriteResult{}, fmt.Errorf("get track names: %w", err)
	}
	numScenes, err := c.NumScenes(ctx)
	if err != nil {
		return WriteResult{}, err
	}
	lengths, err := c.SessionClipLengths(ctx, len(trackNames), numScenes)
	if err != nil {
		return WriteResult{}, fmt.Errorf("read clip lengths: %w", err)
	}

	bar := float64(beatsPerBar)
	from := float64(startBar-1) * bar
	out := WriteResult{StartBar: startBar, TempoBPM: tempo, SectionsTrackIndex: -1}
	var placements []live.ArrangementCopy
	expected := map[int][]live.ArrangementClip{}
	at := from
	for _, section := range sections {
		beats := float64(section.Bars) * bar
		written := WrittenSection{Name: section.Name, SceneIndex: section.SceneIndex, StartBar: startBar + out.TotalBars, Bars: section.Bars}
		for track := range trackNames {
			length := lengths[track][section.SceneIndex]
			if length <= 0 || trackNames[track] == SectionsTrackName {
				continue
			}
			copies := math.Round(beats / length)
			if copies < 1 || math.Abs(copies*length-beats) > beatSlack {
				return WriteResult{}, actionerr.New("section_not_multiple_of_clip",
					fmt.Sprintf("section %q is %d bars, but the clip of track %d (%s) in scene %d is %s bars long and does not fill it a whole number of times",
						section.Name, section.Bars, track, clipLabel(ctx, c, track, section.SceneIndex), section.SceneIndex, trimFloat(length/bar)),
					"Change the section's bars to a multiple of that clip, or put a shorter version of the clip into a scene of its own. Nothing in Live was touched.")
			}
			for i := 0; i < int(copies); i++ {
				start := at + float64(i)*length
				placements = append(placements, live.ArrangementCopy{TrackIndex: track, ClipIndex: section.SceneIndex, StartBeat: start})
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
		return WriteResult{}, actionerr.New("song_target_missing",
			"none of the sections' scenes has a clip, so there is nothing to lay out",
			"Call ableton_snapshot (detail=full) to see which scenes hold clips. Nothing in Live was touched.")
	}
	for track := range expected {
		out.TracksWritten = append(out.TracksWritten, track)
	}
	sort.Ints(out.TracksWritten)
	out.EndBar = startBar + out.TotalBars - 1
	out.DurationSec = round2((to - from) * 60 / tempo)

	sectionsTrack := -1
	var owned []int
	for track, name := range trackNames {
		if name == SectionsTrackName {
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

	if err := checkCopies(ctx, c, placements, sectionsTrack); err != nil {
		return WriteResult{}, err
	}

	clearTo := to
	if sectionsTrack >= 0 {
		markers, err := queryClips(ctx, c, sectionsTrack, from, 1e9)
		if err != nil {
			return WriteResult{}, err
		}
		reach := from
		for _, marker := range markers {
			if marker.Start > reach+beatSlack {
				break
			}
			reach = math.Max(reach, marker.End)
		}
		clearTo = math.Max(to, reach)
	}

	var inTheWay, crossing []string
	blocked := 0
	for _, track := range owned {
		clips, err := queryClips(ctx, c, track, from, clearTo)
		if err != nil {
			return WriteResult{}, err
		}
		blocked += len(clips)
		for _, clip := range clips {
			if clip.Start < from-beatSlack || clip.End > clearTo+beatSlack {
				crossing = append(crossing, fmt.Sprintf("%q on track %d (%s), bars %s-%s", clip.Name, track, trackNames[track], trimFloat(clip.Start/bar+1), trimFloat(clip.End/bar)))
			}
		}
		for _, span := range FoldClips(clips, bar) {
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
		return WriteResult{}, actionerr.New("arrangement_clip_crosses_range",
			fmt.Sprintf("the song would run from bar %s to bar %s, and these clips lie across one of those bar lines: %s",
				trimFloat(from/bar+1), trimFloat(clearTo/bar), strings.Join(crossing, "; ")),
			"Start the song where such a clip starts (start_bar) or after it ends, or have the person remove or split that clip in Live. overwrite cannot help: it deletes whole clips only. Nothing in Live was touched.")
	}
	if len(inTheWay) > 0 && !req.Overwrite {
		shown := inTheWay
		if len(shown) > 8 {
			shown = append(shown[:8:8], fmt.Sprintf("and %d more entries", len(inTheWay)-8))
		}
		return WriteResult{}, actionerr.New("arrangement_occupied",
			fmt.Sprintf("the Arrangement already has %d clips where the song would go: %s", blocked, strings.Join(shown, "; ")),
			"Ask the person whether those may be replaced, then pass overwrite=true; or write the song further along with start_bar. Nothing in Live was touched.")
	}

	wasEmpty := len(inTheWay) == 0
	takeBack := func(cause error) (WriteResult, error) {
		if wasEmpty {
			cleanupCtx := context.WithoutCancel(ctx)
			for _, track := range owned {
				_, _ = c.DeleteArrangementClips(cleanupCtx, track, from, clearTo)
			}
			return WriteResult{}, cause
		}
		return WriteResult{}, fmt.Errorf("%w (the clips that overwrite deleted are gone; what was placed so far stays)", cause)
	}
	for _, track := range owned {
		if !req.Overwrite {
			break
		}
		deleted, err := c.DeleteArrangementClips(ctx, track, from, clearTo)
		if err != nil {
			return takeBack(fmt.Errorf("clear track %d: %w", track, err))
		}
		out.ClipsReplaced += deleted
	}

	if err := c.DuplicateClipsToArrangement(ctx, placements); err != nil {
		return takeBack(fmt.Errorf("copy clips into the Arrangement: %w", err))
	}

	if sectionsTrack < 0 {
		sectionsTrack, err = c.AppendNamedTrack(ctx, live.TrackKindMIDI, SectionsTrackName, len(trackNames), timing.LiveSleep(sleep))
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

	for _, track := range owned {
		got, err := queryClips(ctx, c, track, from, clearTo)
		if err != nil {
			return takeBack(err)
		}
		if problem := Compare(got, expected[track]); problem != "" {
			return takeBack(actionerr.New("arrangement_not_as_planned",
				fmt.Sprintf("track %d does not hold what was planned: %s", track, problem),
				"Call ableton_get_arrangement to see what is there, then try again."))
		}
	}
	out.Verified = true
	out.Note = "A track that is playing a Session clip keeps playing it: the Arrangement sounds once Back to Arrangement is pressed in Live. The bounce records from the scenes, not from the Arrangement."
	return out, nil
}

// Compare checks what was read back from the Arrangement against the plan.
func Compare(got, want []live.ArrangementClip) string {
	if len(got) != len(want) {
		return fmt.Sprintf("%d clips in the song's stretch, %d planned", len(got), len(want))
	}
	sorted := make([]live.ArrangementClip, len(want))
	copy(sorted, want)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start < sorted[j].Start })
	for i := range sorted {
		if math.Abs(got[i].Start-sorted[i].Start) > beatSlack || math.Abs(got[i].End-sorted[i].End) > beatSlack {
			return fmt.Sprintf("clip %d runs from beat %v to %v, planned %v to %v", i, got[i].Start, got[i].End, sorted[i].Start, sorted[i].End)
		}
		if sorted[i].Name != "" && got[i].Name != sorted[i].Name {
			return fmt.Sprintf("clip %d is named %q, planned %q", i, got[i].Name, sorted[i].Name)
		}
	}
	return ""
}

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
		marker := live.ArrangementCopy{TrackIndex: track, ClipIndex: slot, StartBeat: at}
		if err := c.DuplicateClipsToArrangement(ctx, []live.ArrangementCopy{marker}); err != nil {
			_ = c.DeleteClip(context.WithoutCancel(ctx), track, slot)
			return fmt.Errorf("mark section %q: %w", section.Name, err)
		}
		if err := c.DeleteClip(ctx, track, slot); err != nil {
			return fmt.Errorf("mark section %q: %w", section.Name, err)
		}
		if _, err := c.SlotHasClip(ctx, track, slot); err != nil {
			return fmt.Errorf("mark section %q: %w", section.Name, err)
		}
		at += beats
	}
	return nil
}

// Read returns the Arrangement timeline in bars, folding consecutive identical
// clip copies into single spans.
func Read(ctx context.Context, c *live.Client, req ReadRequest) (ReadResult, error) {
	if req.FromBar < 0 || req.ToBar < 0 || (req.ToBar > 0 && req.ToBar < max(req.FromBar, 1)) {
		return ReadResult{}, fmt.Errorf("from_bar and to_bar must be 1 or more, and to_bar not before from_bar")
	}
	tempo, err := timing.Tempo(ctx, c)
	if err != nil {
		return ReadResult{}, err
	}
	beatsPerBar, err := timing.BeatsPerBar(ctx, c)
	if err != nil {
		return ReadResult{}, err
	}
	trackNames, err := c.TrackNames(ctx)
	if err != nil {
		return ReadResult{}, fmt.Errorf("get track names: %w", err)
	}
	bar := float64(beatsPerBar)
	from, to := float64(max(req.FromBar, 1)-1)*bar, 1e9
	if req.ToBar > 0 {
		to = float64(req.ToBar) * bar
	}
	wanted := map[int]bool{}
	for _, track := range req.TrackIndices {
		if track < 0 || track >= len(trackNames) {
			return ReadResult{}, fmt.Errorf("track_indices: there is no track %d (the set has %d)", track, len(trackNames))
		}
		wanted[track] = true
	}

	out := ReadResult{TempoBPM: tempo, BeatsPerBar: beatsPerBar, Sections: []Span{}, Locators: []Locator{}, Tracks: []Track{}}
	for track, name := range trackNames {
		if len(wanted) > 0 && !wanted[track] && name != SectionsTrackName {
			continue
		}
		clips, err := queryClips(ctx, c, track, from, to)
		if err != nil {
			return ReadResult{}, err
		}
		if len(clips) == 0 {
			continue
		}
		spans := FoldClips(clips, bar)
		out.EndBar = math.Max(out.EndBar, round3(clips[len(clips)-1].End/bar))
		if name == SectionsTrackName {
			out.Sections = spans
			continue
		}
		out.Tracks = append(out.Tracks, Track{TrackIndex: track, Name: name, Clips: spans})
	}

	if cues, err := c.CuePoints(ctx); err == nil {
		for _, cue := range cues {
			if cue.Beat < from || cue.Beat >= to {
				continue
			}
			out.Locators = append(out.Locators, Locator{Name: cue.Name, Bar: round3(cue.Beat/bar + 1)})
		}
		sort.Slice(out.Locators, func(i, j int) bool { return out.Locators[i].Bar < out.Locators[j].Bar })
	}
	return out, nil
}

// FoldClips turns Arrangement clips into bar spans, folding back-to-back copies
// of the same clip into one span with Repeats.
func FoldClips(clips []live.ArrangementClip, bar float64) []Span {
	var spans []Span
	var lastEnd, lastLength float64
	for _, clip := range clips {
		length := clip.End - clip.Start
		if n := len(spans); n > 0 && spans[n-1].Name == clip.Name && math.Abs(clip.Start-lastEnd) < beatSlack && math.Abs(length-lastLength) < beatSlack {
			if spans[n-1].Repeats == 0 {
				spans[n-1].Repeats = 1
			}
			spans[n-1].Repeats++
		} else {
			spans = append(spans, Span{Name: clip.Name, StartBar: round3(clip.Start/bar + 1), Bars: round3(length / bar)})
		}
		lastEnd, lastLength = clip.End, length
	}
	return spans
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

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
