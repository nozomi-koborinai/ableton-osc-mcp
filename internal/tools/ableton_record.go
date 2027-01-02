package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/recorder"
)

type BounceSessionPassInput struct {
	Sections     []SongSection `json:"sections,omitempty" jsonschema:"The song as a list of sections, each a scene for so many bars, recorded in this order (1-64 sections, 400 bars in all). Use this or scene_indices, not both"`
	TailBars     *int          `json:"tail_bars,omitempty" jsonschema:"Bars recorded after the last section, with every clip stopped, so reverb and delay can ring out (default 2 with sections, 0 with scene_indices)" schema:"minimum=0,maximum=8"`
	SceneIndices []int         `json:"scene_indices,omitempty" jsonschema:"Older form: scene indices to fire in order, all for bars_per_scene (default Intro/Verse/Hook/Bridge/Hook = 2,1,0,3,0)"`
	BarsPerScene int           `json:"bars_per_scene,omitempty" jsonschema:"With scene_indices: bars to wait after each scene fire (default 4)" schema:"minimum=1,maximum=64"`
	TrackName    string        `json:"track_name,omitempty" jsonschema:"Bounce destination audio track name (default Bounce). A new audio track is added when no audio track has this name"`
}

// BouncedSection says where a section sits in the recorded file.
type BouncedSection struct {
	Name       string  `json:"name"`
	SceneIndex int     `json:"scene_index"`
	Bars       int     `json:"bars"`
	StartSec   float64 `json:"start_sec"`
}

type BounceSessionPassOutput struct {
	OK           bool             `json:"ok"`
	TrackIndex   int              `json:"track_index"`
	TrackName    string           `json:"track_name"`
	ScenesFired  []int            `json:"scenes_fired"`
	BarsPerScene int              `json:"bars_per_scene,omitempty"`
	Sections     []BouncedSection `json:"sections,omitempty"`
	TailSec      float64          `json:"tail_sec,omitempty" jsonschema:"Length of the ring-out recorded after the last section"`
	TempoBPM     float64          `json:"tempo_bpm"`
	DurationSec  float64          `json:"duration_sec" jsonschema:"Length of the recorded file, tail included"`
	RoutingType  string           `json:"routing_type"`
	FilePaths    []string         `json:"file_paths" jsonschema:"Audio files Live wrote for this pass; pass one to ableton_analyze_audio to measure it, or to ableton_finalize_audio when the person wants a delivery file"`
}

func newAbletonBounceSessionPass(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[BounceSessionPassInput, BounceSessionPassOutput]{
		Name:        "ableton_bounce_session_pass",
		Description: "Ableton Live: record a pass of scenes onto a Bounce audio track via Resampling and return the audio file Live wrote (leaves a Session clip; not a rendered export). `sections` records a whole song — each section a scene for so many bars — and then keeps recording tail_bars with every clip stopped, so that reverb and delay ring out instead of being cut on the bar line. Runs in real time and blocks for the length of the song, after up to a bar of waiting. Starts from a clean slate (Back to Arrangement, all clips stopped), and for the length of the pass disarms any other armed track, which it re-arms afterwards. The file is a raw 48 kHz recording: ableton_finalize_audio turns it into a delivery, when the person wants one.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input BounceSessionPassInput) (BounceSessionPassOutput, error) {
			return bounceSessionPass(ctx, client, recorder.Deps{}, input)
		},
	})
}

func bounceSessionPass(ctx context.Context, c *live.Client, deps recorder.Deps, input BounceSessionPassInput) (BounceSessionPassOutput, error) {
	res, err := recorder.Bounce(ctx, c, deps, recorder.BounceRequest{
		Sections:     input.Sections,
		TailBars:     input.TailBars,
		SceneIndices: input.SceneIndices,
		BarsPerScene: input.BarsPerScene,
		TrackName:    input.TrackName,
	})
	if err != nil {
		return BounceSessionPassOutput{}, err
	}
	var sections []BouncedSection
	if len(res.Sections) > 0 {
		sections = make([]BouncedSection, len(res.Sections))
		for i, s := range res.Sections {
			sections[i] = BouncedSection{
				Name:       s.Name,
				SceneIndex: s.SceneIndex,
				Bars:       s.Bars,
				StartSec:   s.StartSec,
			}
		}
	}
	return BounceSessionPassOutput{
		OK:           res.OK,
		TrackIndex:   res.TrackIndex,
		TrackName:    res.TrackName,
		ScenesFired:  res.ScenesFired,
		BarsPerScene: res.BarsPerScene,
		Sections:     sections,
		TailSec:      res.TailSec,
		TempoBPM:     res.TempoBPM,
		DurationSec:  res.DurationSec,
		RoutingType:  res.RoutingType,
		FilePaths:    res.FilePaths,
	}, nil
}
