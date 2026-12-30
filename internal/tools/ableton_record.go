package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type CreateAudioTrackInput struct {
	Index *int `json:"index,omitempty" jsonschema:"Track index (-1 to append)" schema:"minimum=-1"`
}

type ArmTrackInput struct {
	TrackIndex int  `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	Armed      bool `json:"armed" jsonschema:"true to arm; false to disarm"`
}

type SetInputRoutingInput struct {
	TrackIndex  int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	RoutingType string `json:"routing_type" jsonschema:"Input routing type display name (e.g. Resampling)"`
}

type InputRoutingOutput struct {
	TrackIndex  int      `json:"track_index"`
	RoutingType string   `json:"routing_type"`
	Available   []string `json:"available,omitempty"`
}

type SetMonitoringInput struct {
	TrackIndex int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	State      int `json:"state" jsonschema:"Monitoring state: 0=In, 1=Auto, 2=Off" schema:"minimum=0,maximum=2"`
}

type SessionRecordInput struct {
	Enabled bool `json:"enabled" jsonschema:"true to enable Session Record"`
}

type SessionRecordOutput struct {
	Enabled bool `json:"enabled"`
}

type BounceSessionPassInput struct {
	Sections     []SongSection `json:"sections,omitempty" jsonschema:"The song as a list of sections, each a scene for so many bars, recorded in this order (1-64 sections, 400 bars in all). Use this or scene_indices, not both"`
	TailBars     *int          `json:"tail_bars,omitempty" jsonschema:"Bars recorded after the last section, with every clip stopped, so reverb and delay can ring out (default 2 with sections, 0 with scene_indices)" schema:"minimum=0,maximum=8"`
	SceneIndices []int         `json:"scene_indices,omitempty" jsonschema:"Older form: scene indices to fire in order, all for bars_per_scene (default Intro/Verse/Hook/Bridge/Hook = 2,1,0,3,0)"`
	BarsPerScene int           `json:"bars_per_scene,omitempty" jsonschema:"With scene_indices: bars to wait after each scene fire (default 4)" schema:"minimum=1,maximum=64"`
	TrackName    string        `json:"track_name,omitempty" jsonschema:"Bounce destination track name (default Bounce)"`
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
	FilePaths    []string         `json:"file_paths" jsonschema:"Audio files Live wrote for this pass; pass one to ableton_analyze_local_audio to measure it, or to ableton_finalize_audio when the person wants a file to hand in"`
}

func newAbletonCreateAudioTrack(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[CreateAudioTrackInput, NumTracksOutput]{
		Name:        "ableton_create_audio_track",
		Description: "Ableton Live: create audio track",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input CreateAudioTrackInput) (NumTracksOutput, error) {
			index := -1
			if input.Index != nil {
				index = *input.Index
				if index < -1 {
					return NumTracksOutput{}, errors.New("index must be -1 or >= 0")
				}
			}
			if err := client.CreateAudioTrack(ctx, index); err != nil {
				return NumTracksOutput{}, err
			}
			n, err := client.NumTracks(ctx)
			if err != nil {
				return NumTracksOutput{}, err
			}
			return NumTracksOutput{NumTracks: n}, nil
		},
	})
}

func newAbletonArmTrack(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ArmTrackInput, SentOutput]{
		Name:        "ableton_arm_track",
		Description: "Ableton Live: arm or disarm a track for recording",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input ArmTrackInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			if err := client.SetTrackArm(ctx, input.TrackIndex, input.Armed); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func newAbletonGetTrackInputRouting(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TrackDevicesInput, InputRoutingOutput]{
		Name:        "ableton_get_track_input_routing",
		Description: "Ableton Live: get track input routing type and available types",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input TrackDevicesInput) (InputRoutingOutput, error) {
			if input.TrackIndex < 0 {
				return InputRoutingOutput{}, errors.New("track_index must be >= 0")
			}
			r, err := client.TrackInputRouting(ctx, input.TrackIndex)
			if err != nil {
				return InputRoutingOutput{}, err
			}
			return InputRoutingOutput{
				TrackIndex:  input.TrackIndex,
				RoutingType: r.Current,
				Available:   r.Available,
			}, nil
		},
	})
}

func newAbletonSetTrackInputRouting(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetInputRoutingInput, SentOutput]{
		Name:        "ableton_set_track_input_routing",
		Description: "Ableton Live: set track input routing type (e.g. Resampling)",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetInputRoutingInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			if strings.TrimSpace(input.RoutingType) == "" {
				return SentOutput{}, errors.New("routing_type is required")
			}
			if err := client.SetTrackInputRouting(ctx, input.TrackIndex, input.RoutingType); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func newAbletonSetMonitoring(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetMonitoringInput, SentOutput]{
		Name:        "ableton_set_monitoring",
		Description: "Ableton Live: set track monitoring state (0=In 1=Auto 2=Off)",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetMonitoringInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			if input.State < 0 || input.State > 2 {
				return SentOutput{}, errors.New("state must be 0 (In), 1 (Auto), or 2 (Off)")
			}
			if err := client.SetTrackMonitoring(ctx, input.TrackIndex, input.State); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func newAbletonSetSessionRecord(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SessionRecordInput, SentOutput]{
		Name:        "ableton_set_session_record",
		Description: "Ableton Live: enable or disable Session Record",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SessionRecordInput) (SentOutput, error) {
			if err := client.SetSessionRecord(ctx, input.Enabled); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func newAbletonGetSessionRecord(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[EmptyInput, SessionRecordOutput]{
		Name:        "ableton_get_session_record",
		Description: "Ableton Live: get Session Record enabled state",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ EmptyInput) (SessionRecordOutput, error) {
			enabled, err := client.SessionRecord(ctx)
			if err != nil {
				return SessionRecordOutput{}, err
			}
			return SessionRecordOutput{Enabled: enabled}, nil
		},
	})
}

func newAbletonBounceSessionPass(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[BounceSessionPassInput, BounceSessionPassOutput]{
		Name:        "ableton_bounce_session_pass",
		Description: "Ableton Live: record a pass of scenes onto a Bounce audio track via Resampling and return the audio file Live wrote (leaves a Session clip; not a rendered export). `sections` records a whole song — each section a scene for so many bars — and then keeps recording tail_bars with every clip stopped, so that reverb and delay ring out instead of being cut on the bar line. Runs in real time and blocks for the length of the song (54 bars at 143 BPM: a minute and a half), after up to a bar of waiting. Starts from a clean slate (Back to Arrangement, all clips stopped), and for the length of the pass disarms any other armed track, which it re-arms afterwards. The file is a raw 48 kHz recording: ableton_finalize_audio turns it into a delivery, when the person wants one.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input BounceSessionPassInput) (BounceSessionPassOutput, error) {
			return bounceSessionPass(ctx, client, recordDeps{
				sleep: time.Sleep,
				fileSize: func(path string) (int64, error) {
					info, err := os.Stat(path)
					if err != nil {
						return 0, err
					}
					return info.Size(), nil
				},
			}, input)
		},
	})
}

const (
	defaultSongTailBars = 2
	maxSongTailBars     = 8
)

func bounceSessionPass(ctx context.Context, c *live.Client, deps recordDeps, input BounceSessionPassInput) (BounceSessionPassOutput, error) {
	trackName := strings.TrimSpace(input.TrackName)
	if trackName == "" {
		trackName = "Bounce"
	}
	out := BounceSessionPassOutput{OK: true, TrackName: trackName}

	var spans []recordSpan
	tailBars := 0
	if len(input.Sections) > 0 {
		if len(input.SceneIndices) > 0 || input.BarsPerScene != 0 {
			return BounceSessionPassOutput{}, invalidSongPlan("give sections, or scene_indices with bars_per_scene, not both")
		}
		if err := validateSongSections(input.Sections); err != nil {
			return BounceSessionPassOutput{}, err
		}
		tailBars = defaultSongTailBars
	} else {
		out.BarsPerScene = input.BarsPerScene
		if out.BarsPerScene <= 0 {
			out.BarsPerScene = 4
		}
	}
	if input.TailBars != nil {
		if tailBars = *input.TailBars; tailBars < 0 || tailBars > maxSongTailBars {
			return BounceSessionPassOutput{}, invalidSongPlan("tail_bars must be 0 to %d, got %d", maxSongTailBars, tailBars)
		}
	}

	var sections []SongSection
	if len(input.Sections) > 0 {
		var err error
		if sections, err = resolveSongSections(ctx, c, input.Sections); err != nil {
			return BounceSessionPassOutput{}, err
		}
		for i := range sections {
			out.ScenesFired = append(out.ScenesFired, sections[i].SceneIndex)
			spans = append(spans, recordSpan{SceneIndex: &sections[i].SceneIndex, Bars: sections[i].Bars})
		}
	} else {
		out.ScenesFired = input.SceneIndices
		if len(out.ScenesFired) == 0 {
			out.ScenesFired = []int{2, 1, 0, 3, 0} // Intro, Verse, Hook, Bridge, Hook
		}
		for i := range out.ScenesFired {
			spans = append(spans, recordSpan{SceneIndex: &out.ScenesFired[i], Bars: out.BarsPerScene})
		}
	}
	if tailBars > 0 {
		spans = append(spans, recordSpan{StopClips: true, Bars: tailBars})
	}

	take, err := recordResampledPass(ctx, c, deps, recordPlan{TrackName: trackName, Spans: spans, StopClipsAtEnds: true})
	if err != nil {
		return BounceSessionPassOutput{}, err
	}
	secPerBar := float64(take.BeatsPerBar) * 60 / take.TempoBPM
	bar := 0
	for _, section := range sections {
		out.Sections = append(out.Sections, BouncedSection{
			Name: section.Name, SceneIndex: section.SceneIndex, Bars: section.Bars, StartSec: round2(float64(bar) * secPerBar),
		})
		bar += section.Bars
	}
	out.TrackIndex = take.TrackIndex
	out.TailSec = round2(float64(tailBars) * secPerBar)
	out.TempoBPM = take.TempoBPM
	out.DurationSec = take.WindowBeats * 60 / take.TempoBPM // what was recorded, bar to bar
	out.RoutingType = take.RoutingType
	out.FilePaths = take.FilePaths
	return out, nil
}

func ensureNamedAudioTrack(ctx context.Context, client *live.Client, name string, sleep auditionSleeper) (int, error) {
	idx, _, _, err := client.EnsureNamedTrack(ctx, live.TrackKindAudio, name, nil, live.SleepFunc(sleep))
	if err != nil {
		return -1, err
	}
	return idx, nil
}

func pickResamplingRouting(ctx context.Context, client *live.Client, trackIndex int) (string, error) {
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
