package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/audioanalyze"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type AnalyzeAudioURLInput struct {
	URL             string   `json:"url" jsonschema:"http(s) URL to reference (e.g. YouTube). Streamed briefly for analysis and never saved."`
	ProjectTempo    *float64 `json:"project_tempo,omitempty" jsonschema:"Optional project BPM to estimate length in bars" schema:"minimum=20,maximum=400"`
	StartSec        *float64 `json:"start_sec,omitempty" jsonschema:"Optional window start in seconds (e.g. to skip a long intro); everything reported then describes the window" schema:"minimum=0"`
	EndSec          *float64 `json:"end_sec,omitempty" jsonschema:"Optional window end in seconds, at least 1 s after start_sec" schema:"minimum=0"`
	Deep            bool     `json:"deep,omitempty" jsonschema:"Also work out a beat and bar grid, the chords on it (extended chords, bass, degree against the key, the loop they make) and the drum pattern of three bands on sixteenths. For studying a reference track; takes seconds longer and reads up to two minutes (choose them with start_sec/end_sec)"`
	DownbeatSec     *float64 `json:"downbeat_sec,omitempty" jsonschema:"With deep: time of a bar line in seconds from the start of the window, when it is known (0 for a bounce that starts on its bar line). Otherwise the downbeat is estimated, with a confidence" schema:"minimum=0"`
	SaveReferenceAs string   `json:"save_reference_as,omitempty" jsonschema:"Keep this track's numbers (never audio) as a reference profile under this name; 1-40 characters from a-z, 0-9, '-' and '_'. Writes to disk"`
}

type AnalyzeAudioURLOutput struct {
	Source            string                         `json:"source"`
	Format            string                         `json:"format"`
	DurationSec       float64                        `json:"duration_sec"`
	SampleRate        int                            `json:"sample_rate"`
	Channels          int                            `json:"channels"`
	PeakLevel         float64                        `json:"peak_level"`
	RMSLevel          float64                        `json:"rms_level"`
	EstimatedBPM      float64                        `json:"estimated_bpm"`
	BPMConfidence     float64                        `json:"bpm_confidence"`
	BPMAlternatives   []audioanalyze.TempoHypothesis `json:"bpm_alternatives,omitempty"`
	OnsetCount        int                            `json:"onset_count"`
	RhythmDensity     float64                        `json:"rhythm_density,omitempty"`
	RMSPerBeat        []float64                      `json:"rms_per_beat,omitempty"`
	BandBalance       *audioanalyze.BandBalance      `json:"band_balance,omitempty"`
	SuggestedWarpMode string                         `json:"suggested_warp_mode"`
	Key               string                         `json:"key,omitempty"`
	Scale             string                         `json:"scale,omitempty"`
	KeyConfidence     float64                        `json:"key_confidence,omitempty"`
	KeyAlternatives   []audioanalyze.KeyHypothesis   `json:"key_alternatives,omitempty"`
	Tuning            *audioanalyze.Tuning           `json:"tuning,omitempty"`
	ChordProgression  []audioanalyze.ChordSegment    `json:"chord_progression,omitempty"`
	ChordSummary      string                         `json:"chord_summary,omitempty"`
	Sections          []audioanalyze.Section         `json:"sections,omitempty"`
	MatchAxes         []audioanalyze.MatchAxis       `json:"match_axes,omitempty"`
	BrightnessHz      float64                        `json:"brightness_hz,omitempty"`
	CrestFactorDB     float64                        `json:"crest_factor_db,omitempty"`
	StereoWidth       float64                        `json:"stereo_width"`
	RangeStartSec     float64                        `json:"range_start_sec,omitempty"`
	RangeEndSec       float64                        `json:"range_end_sec,omitempty"`
	MixProfile        *audioanalyze.MixProfile       `json:"mix_profile,omitempty"`
	Grid              *audioanalyze.BeatGrid         `json:"grid,omitempty"`
	Harmony           *audioanalyze.Harmony          `json:"harmony,omitempty"`
	DrumGrid          *audioanalyze.DrumGrid         `json:"drum_grid,omitempty"`
	DeepNote          string                         `json:"deep_note,omitempty"`
	SavedReference    string                         `json:"saved_reference,omitempty"`
	LengthBarsAtBPM   float64                        `json:"length_bars_at_project_tempo,omitempty"`
	Note              string                         `json:"note"`
	NextStep          string                         `json:"next_step"`
}

func newAbletonAnalyzeAudioURL(store ReferenceStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[AnalyzeAudioURLInput, AnalyzeAudioURLOutput]{
		Name:        "ableton_analyze_audio_url",
		Description: "Reference-analyze audio at an http(s) URL (e.g. YouTube) for tempo (+ half/double alternatives), key/scale (+ alternative), chords, section map, rhythm_density, rms_per_beat, band_balance, match_axes, texture, and mix_profile (integrated LUFS, true peak, crest, 9-band spectrum in dB, per-band stereo width). Key and chords are corrected for the track's tuning (`tuning`: cents away from A=440), which pitched-down references need. `deep` adds what one takes from a reference: a beat and bar `grid`, `harmony` (extended chords with bass, degree against the key, and the loop they make) and a `drum_grid` (kick/808, snare/clap, hats on sixteenths over two bars) — statistics folded over the track, from the full mix without stem separation, each with a confidence or a note on what blurs it; not a transcription. Streams via yt-dlp+ffmpeg in memory and never saves audio or extracts melodies/notes. `save_reference_as` writes the numbers to the reference profile file on disk — set it only when the person asked to keep this track as a reference. Requires yt-dlp and ffmpeg on PATH; you are responsible for your right to access the URL.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input AnalyzeAudioURLInput) (AnalyzeAudioURLOutput, error) {
			saveAs, err := checkReferenceName(store, input.SaveReferenceAs)
			if err != nil {
				return AnalyzeAudioURLOutput{}, err
			}
			got, err := audioanalyze.AnalyzeURL(ctx, input.URL, analysisOptions(input.ProjectTempo, input.StartSec, input.EndSec, input.Deep, input.DownbeatSec))
			if err != nil {
				return AnalyzeAudioURLOutput{}, err
			}
			if saveAs != "" {
				if err := saveReference(store, saveAs, "url", got.Path, got); err != nil {
					return AnalyzeAudioURLOutput{}, err
				}
			}
			return AnalyzeAudioURLOutput{
				Source:            got.Path,
				Format:            got.Format,
				DurationSec:       got.DurationSec,
				SampleRate:        got.SampleRate,
				Channels:          got.Channels,
				PeakLevel:         got.PeakLevel,
				RMSLevel:          got.RMSLevel,
				EstimatedBPM:      got.EstimatedBPM,
				BPMConfidence:     got.BPMConfidence,
				BPMAlternatives:   got.BPMAlternatives,
				OnsetCount:        got.OnsetCount,
				RhythmDensity:     got.RhythmDensity,
				RMSPerBeat:        got.RMSPerBeat,
				BandBalance:       got.BandBalance,
				SuggestedWarpMode: got.SuggestedWarpMode,
				Key:               got.Key,
				Scale:             got.Scale,
				KeyConfidence:     got.KeyConfidence,
				KeyAlternatives:   got.KeyAlternatives,
				Tuning:            got.Tuning,
				ChordProgression:  got.ChordProgression,
				ChordSummary:      got.ChordSummary,
				Sections:          got.Sections,
				MatchAxes:         got.MatchAxes,
				BrightnessHz:      got.BrightnessHz,
				CrestFactorDB:     got.CrestFactorDB,
				StereoWidth:       got.StereoWidth,
				RangeStartSec:     got.RangeStartSec,
				RangeEndSec:       got.RangeEndSec,
				MixProfile:        got.MixProfile,
				Grid:              got.Grid,
				Harmony:           capHarmony(got.Harmony, maxURLHarmonyChords),
				DrumGrid:          got.DrumGrid,
				DeepNote:          got.DeepNote,
				SavedReference:    saveAs,
				LengthBarsAtBPM:   got.LengthBarsAtBPM,
				Note:              got.Note,
				NextStep:          "Use match_axes + band_balance + section map as arrangement cues; build your own part from tempo/key/chords. This tool does not import audio — place only samples you have rights to use.",
			}, nil
		},
	})
}
