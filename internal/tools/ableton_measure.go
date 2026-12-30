package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/audioanalyze"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/recorder"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/reference"
)

type MeasureGroup struct {
	Name         string `json:"name" jsonschema:"Label for the group, e.g. drums"`
	TrackIndices []int  `json:"track_indices" jsonschema:"Tracks soloed together for this group's pass"`
}

type MeasureMixInput struct {
	SceneIndex    *int               `json:"scene_index,omitempty" jsonschema:"Scene to fire for the pass. Omit to measure whatever is playing" schema:"minimum=0"`
	Bars          int                `json:"bars,omitempty" jsonschema:"Bars to record (default 8). The call takes this long in real time" schema:"minimum=1,maximum=64"`
	References    []reference.Weight `json:"references,omitempty" jsonschema:"Saved reference profiles to compare against, blended by weight"`
	Groups        []MeasureGroup     `json:"groups,omitempty" jsonschema:"Optional track groups (e.g. drums, 808, tops). Each adds one more real-time pass with those tracks soloed" schema:"maxItems=6"`
	KeepRecording bool               `json:"keep_recording,omitempty" jsonschema:"Leave the recorded clip on the Measure track instead of deleting it"`
}

type MeasuredGroup struct {
	Name         string                  `json:"name"`
	TrackIndices []int                   `json:"track_indices"`
	LUFS         float64                 `json:"lufs_integrated"`
	LevelVsMixDB float64                 `json:"level_vs_mix_db" jsonschema:"Group loudness minus full-mix loudness"`
	Mix          audioanalyze.MixProfile `json:"mix"`
}

type MeasureMixOutput struct {
	Mix           audioanalyze.MixProfile `json:"mix"`
	Groups        []MeasuredGroup         `json:"groups,omitempty"`
	Reference     *reference.Comparison   `json:"reference,omitempty" jsonschema:"The full mix against the blended references; differences only, no prescription"`
	RecordedFiles []string                `json:"recorded_files" jsonschema:"Files Live wrote for the passes; Live does not delete them"`
	DurationSec   float64                 `json:"duration_sec"`
	Note          string                  `json:"note"`
}

type measureDeps struct {
	recorder recorder.MeasureDeps
	store    ReferenceStore
}

func newAbletonMeasureMix(client *live.Client, store ReferenceStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[MeasureMixInput, MeasureMixOutput]{
		Name:        "ableton_measure_mix",
		Description: "Ableton Live: record what Live is putting out (Resampling onto a muted 'Measure' audio track) and measure it — integrated LUFS, true peak, crest, 9-band spectrum, per-band stereo width — optionally against saved reference profiles and per track group. Runs in real time: `bars` bars (bar to bar, so up to one bar of waiting first), plus one more pass per group. It creates the Measure track if missing, leaves the audio files in the Live project's recordings folder, and deletes its own clips unless keep_recording is set. For the length of a pass it disarms any other armed track, selects an unused scene row (adding an empty scene at the end if there is none) and removes the stop buttons on its own track's other rows (Session Record would otherwise record on those tracks too, and a launched scene would stop the take); arming, selection and stop buttons are put back afterwards. Use when the listener asks to measure the mix, or to check a mix change against the references; not for a level check of one track (ableton_get_track_meter). It reports differences and never moves a fader or an EQ.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input MeasureMixInput) (MeasureMixOutput, error) {
			return measureMixTool(ctx, client, measureDeps{store: store}, input)
		},
	})
}

func measureMixTool(ctx context.Context, c *live.Client, deps measureDeps, input MeasureMixInput) (MeasureMixOutput, error) {
	// Resolve the references first: a typo should not cost a real-time pass.
	refMix, blend, err := blendReferences(deps.store, input.References)
	if err != nil {
		return MeasureMixOutput{}, err
	}
	groups := make([]recorder.MeasureGroup, len(input.Groups))
	for i, g := range input.Groups {
		groups[i] = recorder.MeasureGroup{Name: g.Name, TrackIndices: g.TrackIndices}
	}
	res, err := recorder.MeasureMix(ctx, c, deps.recorder, recorder.MeasureRequest{
		SceneIndex:    input.SceneIndex,
		Bars:          input.Bars,
		Groups:        groups,
		KeepRecording: input.KeepRecording,
	})
	if err != nil {
		return MeasureMixOutput{}, err
	}
	out := MeasureMixOutput{
		Mix:           res.Mix,
		RecordedFiles: res.RecordedFiles,
		DurationSec:   res.DurationSec,
		Note:          res.Note,
	}
	if len(res.Groups) > 0 {
		out.Groups = make([]MeasuredGroup, len(res.Groups))
		for i, g := range res.Groups {
			out.Groups[i] = MeasuredGroup{
				Name:         g.Name,
				TrackIndices: g.TrackIndices,
				LUFS:         g.LUFS,
				LevelVsMixDB: g.LevelVsMixDB,
				Mix:          g.Mix,
			}
		}
	}
	if refMix != nil {
		comparison := reference.Compare(res.Mix, *refMix, blend)
		out.Reference = &comparison
	}
	return out, nil
}
