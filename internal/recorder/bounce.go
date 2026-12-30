package recorder

import (
	"context"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/arrangement"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

const (
	defaultSongTailBars = 2
	maxSongTailBars     = 8
)

// BounceRequest configures a full-song or scene-sequence Resampling bounce.
type BounceRequest struct {
	Sections     []arrangement.SongSection
	TailBars     *int
	SceneIndices []int
	BarsPerScene int
	TrackName    string
}

// BouncedSection records where one section sits inside the bounced audio file.
type BouncedSection struct {
	Name       string
	SceneIndex int
	Bars       int
	StartSec   float64
}

// BounceResult describes the recorded bounce pass.
type BounceResult struct {
	OK           bool
	TrackIndex   int
	TrackName    string
	ScenesFired  []int
	BarsPerScene int
	Sections     []BouncedSection
	TailSec      float64
	TempoBPM     float64
	DurationSec  float64
	RoutingType  string
	FilePaths    []string
}

// Bounce records a sequence of scenes (with optional ring-out tail) onto a
// Resampling audio track.
func Bounce(ctx context.Context, c *live.Client, deps Deps, req BounceRequest) (BounceResult, error) {
	trackName := strings.TrimSpace(req.TrackName)
	if trackName == "" {
		trackName = "Bounce"
	}
	out := BounceResult{OK: true, TrackName: trackName}

	var spans []Span
	tailBars := 0
	if len(req.Sections) > 0 {
		if len(req.SceneIndices) > 0 || req.BarsPerScene != 0 {
			return BounceResult{}, arrangement.InvalidSongPlan("give sections, or scene_indices with bars_per_scene, not both")
		}
		if err := arrangement.ValidateSections(req.Sections); err != nil {
			return BounceResult{}, err
		}
		tailBars = defaultSongTailBars
	} else {
		out.BarsPerScene = req.BarsPerScene
		if out.BarsPerScene <= 0 {
			out.BarsPerScene = 4
		}
	}
	if req.TailBars != nil {
		if tailBars = *req.TailBars; tailBars < 0 || tailBars > maxSongTailBars {
			return BounceResult{}, arrangement.InvalidSongPlan("tail_bars must be 0 to %d, got %d", maxSongTailBars, tailBars)
		}
	}

	var sections []arrangement.SongSection
	if len(req.Sections) > 0 {
		var err error
		if sections, err = arrangement.ResolveSections(ctx, c, req.Sections); err != nil {
			return BounceResult{}, err
		}
		for i := range sections {
			out.ScenesFired = append(out.ScenesFired, sections[i].SceneIndex)
			spans = append(spans, Span{SceneIndex: &sections[i].SceneIndex, Bars: sections[i].Bars})
		}
	} else {
		out.ScenesFired = req.SceneIndices
		if len(out.ScenesFired) == 0 {
			out.ScenesFired = []int{2, 1, 0, 3, 0}
		}
		for i := range out.ScenesFired {
			spans = append(spans, Span{SceneIndex: &out.ScenesFired[i], Bars: out.BarsPerScene})
		}
	}
	if tailBars > 0 {
		spans = append(spans, Span{StopClips: true, Bars: tailBars})
	}

	take, err := RecordPass(ctx, c, deps, Plan{TrackName: trackName, Spans: spans, StopClipsAtEnds: true})
	if err != nil {
		return BounceResult{}, err
	}
	secPerBar := float64(take.BeatsPerBar) * 60 / take.TempoBPM
	bar := 0
	for _, section := range sections {
		out.Sections = append(out.Sections, BouncedSection{
			Name:       section.Name,
			SceneIndex: section.SceneIndex,
			Bars:       section.Bars,
			StartSec:   round2(float64(bar) * secPerBar),
		})
		bar += section.Bars
	}
	out.TrackIndex = take.TrackIndex
	out.TailSec = round2(float64(tailBars) * secPerBar)
	out.TempoBPM = take.TempoBPM
	out.DurationSec = take.WindowBeats * 60 / take.TempoBPM
	out.RoutingType = take.RoutingType
	out.FilePaths = take.FilePaths
	return out, nil
}
