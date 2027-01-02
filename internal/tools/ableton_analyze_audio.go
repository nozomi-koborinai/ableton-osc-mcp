package tools

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/audioanalyze"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/reference"
)

type AnalyzeAudioInput struct {
	Path            string             `json:"path,omitempty" jsonschema:"Absolute local path to a .wav, .aif, or .aiff file (provide either path or url, not both)"`
	URL             string             `json:"url,omitempty" jsonschema:"http(s) URL to reference (e.g. YouTube; streamed in memory via yt-dlp+ffmpeg, never saved; provide either path or url, not both)"`
	ProjectTempo    *float64           `json:"project_tempo,omitempty" jsonschema:"Optional project BPM to estimate length in bars" schema:"minimum=20,maximum=999"`
	StartSec        *float64           `json:"start_sec,omitempty" jsonschema:"Optional window start in seconds; everything reported then describes the window. One analysis reads up to 20 minutes" schema:"minimum=0"`
	EndSec          *float64           `json:"end_sec,omitempty" jsonschema:"Optional window end in seconds, at least 1 s after start_sec" schema:"minimum=0"`
	Deep            bool               `json:"deep,omitempty" jsonschema:"Also work out a beat and bar grid, extended harmony/chords with bass and degree against key, and 3-band drum pattern on sixteenths (reads the first 2 minutes of the window; deep_analyzed_sec says how much)"`
	DownbeatSec     *float64           `json:"downbeat_sec,omitempty" jsonschema:"With deep: time of a bar line in seconds from the start of the window when known (0 for a bounce starting on bar 1)" schema:"minimum=0"`
	References      []reference.Weight `json:"references,omitempty" jsonschema:"Saved reference profiles to compare mix_profile against, blended by weight"`
	SaveReferenceAs string             `json:"save_reference_as,omitempty" jsonschema:"Keep this audio's numbers (never audio) as a reference profile under this name (1-40 chars a-z, 0-9, '-', '_'). Writes to disk"`
}

type AnalyzeAudioOutput struct {
	SourceKind        string                         `json:"source_kind" jsonschema:"file or url"`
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
	OnsetCount        int                            `json:"onset_count" jsonschema:"All onsets in the analyzed audio, also those not listed in onsets"`
	Onsets            []audioanalyze.Onset           `json:"onsets,omitempty" jsonschema:"The first 512 onsets at most; see truncated"`
	RhythmDensity     float64                        `json:"rhythm_density,omitempty" jsonschema:"Onsets per bar at estimated BPM over the whole analyzed audio"`
	RMSPerBeat        []float64                      `json:"rms_per_beat,omitempty" jsonschema:"RMS envelope over the whole analyzed audio, at most 128 values"`
	RMSBeatsPerPoint  int                            `json:"rms_beats_per_point,omitempty" jsonschema:"Set on long audio: each rms_per_beat value spans this many beats. Without it, one beat each"`
	Truncated         []audioanalyze.Truncation      `json:"truncated,omitempty" jsonschema:"Lists that show only their beginning. Counts and aggregates still cover everything"`
	BandBalance       *audioanalyze.BandBalance      `json:"band_balance,omitempty"`
	SuggestedWarpMode string                         `json:"suggested_warp_mode"`
	Key               string                         `json:"key,omitempty"`
	Scale             string                         `json:"scale,omitempty"`
	KeyConfidence     float64                        `json:"key_confidence,omitempty"`
	KeyAlternatives   []audioanalyze.KeyHypothesis   `json:"key_alternatives,omitempty"`
	Tuning            *audioanalyze.Tuning           `json:"tuning,omitempty"`
	ChordProgression  []audioanalyze.ChordSegment    `json:"chord_progression,omitempty" jsonschema:"The first 100 chord segments at most; see truncated"`
	ChordSummary      string                         `json:"chord_summary,omitempty"`
	Sections          []audioanalyze.Section         `json:"sections,omitempty"`
	MatchAxes         []audioanalyze.MatchAxis       `json:"match_axes,omitempty"`
	BrightnessHz      float64                        `json:"brightness_hz,omitempty"`
	CrestFactorDB     float64                        `json:"crest_factor_db,omitempty"`
	StereoWidth       float64                        `json:"stereo_width"`
	RangeStartSec     float64                        `json:"range_start_sec,omitempty"`
	RangeEndSec       float64                        `json:"range_end_sec,omitempty"`
	SourceTruncated   bool                           `json:"source_truncated,omitempty" jsonschema:"The URL source goes on past range_end_sec, where the 20-minute limit cut it"`
	MixProfile        *audioanalyze.MixProfile       `json:"mix_profile,omitempty"`
	Grid              *audioanalyze.BeatGrid         `json:"grid,omitempty"`
	Harmony           *audioanalyze.Harmony          `json:"harmony,omitempty"`
	DrumGrid          *audioanalyze.DrumGrid         `json:"drum_grid,omitempty"`
	DeepAnalyzedSec   float64                        `json:"deep_analyzed_sec,omitempty" jsonschema:"Seconds from the start of the analyzed audio that grid, harmony and drum_grid describe"`
	DeepNote          string                         `json:"deep_note,omitempty"`
	Reference         *reference.Comparison          `json:"reference,omitempty" jsonschema:"mix_profile measured against the blended references; differences only, no prescription"`
	SavedReference    string                         `json:"saved_reference,omitempty"`
	LengthBarsAtBPM   float64                        `json:"length_bars_at_project_tempo,omitempty"`
	Note              string                         `json:"note"`
	NextStep          string                         `json:"next_step"`
}

func newAbletonAnalyzeAudio(store ReferenceStore) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[AnalyzeAudioInput, AnalyzeAudioOutput]{
		Name:        "ableton_analyze_audio",
		Description: "Analyze a local .wav/.aif file (`path`) or stream an http(s) URL (`url`, via yt-dlp+ffmpeg in memory, never saved) for tempo (+ half/double alternatives), tuning-corrected key/scale, chords, section map, onsets, rhythm density, band balance, texture, and mix_profile (LUFS, true peak, crest, 9-band spectrum, per-band stereo width). Pass `deep: true` for beat/bar grid, extended harmony, and 3-band drum grid; `references` to compare mix_profile against saved references; `save_reference_as` to save numbers (never audio) to disk.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input AnalyzeAudioInput) (AnalyzeAudioOutput, error) {
			return analyzeAudio(ctx, input, store)
		},
	})
}

func analyzeAudio(ctx context.Context, input AnalyzeAudioInput, store ReferenceStore) (AnalyzeAudioOutput, error) {
	path := strings.TrimSpace(input.Path)
	rawURL := strings.TrimSpace(input.URL)
	if (path == "") == (rawURL == "") {
		return AnalyzeAudioOutput{}, errors.New("provide either path (local .wav/.aif) or url (http/https), not both")
	}

	saveAs, err := checkReferenceName(store, input.SaveReferenceAs)
	if err != nil {
		return AnalyzeAudioOutput{}, err
	}
	refMix, blend, err := blendReferences(store, input.References)
	if err != nil {
		return AnalyzeAudioOutput{}, err
	}

	opts := analysisOptions(input.ProjectTempo, input.StartSec, input.EndSec, input.Deep, input.DownbeatSec)

	var (
		got        audioanalyze.Result
		sourceKind string
		harmony    *audioanalyze.Harmony
		onsets     []audioanalyze.Onset
		nextStep   string
	)
	if path != "" {
		sourceKind = "file"
		got, err = audioanalyze.AnalyzeFile(ctx, path, opts)
		if errors.Is(err, audioanalyze.ErrTooLong) {
			return AnalyzeAudioOutput{}, wrapActionable(err, "audio_too_long", "Analyze a shorter part with start_sec and end_sec, for example start_sec=0 and end_sec=300.")
		}
		if err != nil {
			return AnalyzeAudioOutput{}, wrapUnsupportedFormat(err)
		}
		harmony = got.Harmony
		onsets = got.Onsets
		nextStep = "Use match_axes + band_balance for arrangement decisions; for chop placement use onsets/rms_per_beat. If loading into Live, call ableton_clip_properties with match_tempo=true and suggested_warp_mode."
	} else {
		sourceKind = "url"
		got, err = audioanalyze.AnalyzeURL(ctx, rawURL, opts)
		if err != nil {
			return AnalyzeAudioOutput{}, err
		}
		harmony = capHarmony(got.Harmony, maxURLHarmonyChords)
		// URL analyses list no onsets, so there is no cut to report.
		got.Truncated = slices.DeleteFunc(got.Truncated, func(t audioanalyze.Truncation) bool { return t.Field == "onsets" })
		nextStep = "Use match_axes + band_balance + section map as arrangement cues; build your own part from tempo/key/chords. This tool does not import audio — place only samples you have rights to use."
	}

	var comparison *reference.Comparison
	if refMix != nil && got.MixProfile != nil {
		c := reference.Compare(*got.MixProfile, *refMix, blend)
		comparison = &c
	}
	if saveAs != "" {
		if err := saveReference(store, saveAs, sourceKind, got.Path, got); err != nil {
			return AnalyzeAudioOutput{}, err
		}
	}

	return AnalyzeAudioOutput{
		SourceKind:        sourceKind,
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
		Onsets:            onsets,
		RhythmDensity:     got.RhythmDensity,
		RMSPerBeat:        got.RMSPerBeat,
		RMSBeatsPerPoint:  got.RMSBeatsPerPoint,
		Truncated:         got.Truncated,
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
		SourceTruncated:   got.SourceTruncated,
		MixProfile:        got.MixProfile,
		Grid:              got.Grid,
		Harmony:           harmony,
		DrumGrid:          got.DrumGrid,
		DeepAnalyzedSec:   got.DeepAnalyzedSec,
		DeepNote:          got.DeepNote,
		Reference:         comparison,
		SavedReference:    saveAs,
		LengthBarsAtBPM:   got.LengthBarsAtBPM,
		Note:              got.Note,
		NextStep:          nextStep,
	}, nil
}
