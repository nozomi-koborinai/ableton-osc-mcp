package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/arrangement"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

// SongSection is one stretch of a song: a scene for Bars bars.
type SongSection = arrangement.SongSection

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
	BeatsPerBar float64              `json:"beats_per_bar" jsonschema:"Length of one bar in quarter notes, from the song's time signature: 4 in 4/4, 3 in 6/8, 3.5 in 7/8"`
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
			return writeArrangement(ctx, client, timing.Sleep, input)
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

func writeArrangement(ctx context.Context, c *live.Client, sleep timing.Sleeper, input WriteArrangementInput) (WriteArrangementOutput, error) {
	res, err := arrangement.Write(ctx, c, sleep, arrangement.WriteRequest{
		Sections:  input.Sections,
		StartBar:  input.StartBar,
		Overwrite: input.Overwrite,
	})
	if err != nil {
		return WriteArrangementOutput{}, err
	}
	sections := make([]WrittenSection, len(res.Sections))
	for i, s := range res.Sections {
		sections[i] = WrittenSection{
			Name:        s.Name,
			SceneIndex:  s.SceneIndex,
			StartBar:    s.StartBar,
			Bars:        s.Bars,
			ClipsPlaced: s.ClipsPlaced,
		}
	}
	return WriteArrangementOutput{
		StartBar:           res.StartBar,
		EndBar:             res.EndBar,
		TotalBars:          res.TotalBars,
		DurationSec:        res.DurationSec,
		TempoBPM:           res.TempoBPM,
		Sections:           sections,
		TracksWritten:      res.TracksWritten,
		ClipsPlaced:        res.ClipsPlaced,
		ClipsReplaced:      res.ClipsReplaced,
		SectionsTrackIndex: res.SectionsTrackIndex,
		Verified:           res.Verified,
		Note:               res.Note,
	}, nil
}

func getArrangement(ctx context.Context, c *live.Client, input GetArrangementInput) (GetArrangementOutput, error) {
	res, err := arrangement.Read(ctx, c, arrangement.ReadRequest{
		FromBar:      input.FromBar,
		ToBar:        input.ToBar,
		TrackIndices: input.TrackIndices,
	})
	if err != nil {
		return GetArrangementOutput{}, err
	}
	mapSpans := func(in []arrangement.Span) []ArrangementSpan {
		out := make([]ArrangementSpan, len(in))
		for i, s := range in {
			out[i] = ArrangementSpan{Name: s.Name, StartBar: s.StartBar, Bars: s.Bars, Repeats: s.Repeats}
		}
		return out
	}
	locators := make([]ArrangementLocator, len(res.Locators))
	for i, l := range res.Locators {
		locators[i] = ArrangementLocator{Name: l.Name, Bar: l.Bar}
	}
	tracks := make([]ArrangementTrack, len(res.Tracks))
	for i, t := range res.Tracks {
		tracks[i] = ArrangementTrack{TrackIndex: t.TrackIndex, Name: t.Name, Clips: mapSpans(t.Clips)}
	}
	return GetArrangementOutput{
		TempoBPM:    res.TempoBPM,
		BeatsPerBar: res.BeatsPerBar,
		EndBar:      res.EndBar,
		Sections:    mapSpans(res.Sections),
		Locators:    locators,
		Tracks:      tracks,
	}, nil
}
