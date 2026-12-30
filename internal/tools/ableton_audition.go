package tools

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/audition"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/timing"
)

type AuditionInput struct {
	Variants       []AuditionVariant `json:"variants" jsonschema:"2 to 8 variants. Make one of them X: a label and a description with no clips, mix or devices, so the current state is always heard next to the changes"`
	BarsPerVariant int               `json:"bars_per_variant,omitempty" jsonschema:"Bars each variant plays (default 8). The call lasts plays x bars in real time: five variants of 8 bars at 140 BPM take about 70 seconds" schema:"minimum=1,maximum=32"`
	Play           []string          `json:"play,omitempty" jsonschema:"Labels to play, in order (up to 16). Omit to play every variant once in the order given. Repeat labels to alternate, e.g. J K J K"`
	Commit         string            `json:"commit,omitempty" jsonschema:"Label to write into the set instead of playing anything. Only after the listener has chosen it"`
	StopAfter      bool              `json:"stop_after,omitempty" jsonschema:"Stop playback when done"`
}

type AuditionVariant struct {
	Label       string           `json:"label" jsonschema:"Short name the listener answers with, e.g. X or A or B (1-8 characters)"`
	Description string           `json:"description" jsonschema:"The one thing this variant changes, in the listener's language (1-60 characters). Shown in Live while it plays"`
	Clips       []AuditionClip   `json:"clips,omitempty" jsonschema:"Clips that play during this variant instead of what the track plays now"`
	Mix         []AuditionMix    `json:"mix,omitempty" jsonschema:"Track volume changes, relative to the current level"`
	Devices     []AuditionDevice `json:"devices,omitempty" jsonschema:"Devices switched on or off during this variant. Switching an instrument off silences its track"`
}

type AuditionClip struct {
	TrackIndex int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ClipIndex  int `json:"clip_index" jsonschema:"Clip slot on this track. The clip must exist already" schema:"minimum=0"`
}

type AuditionMix struct {
	TrackIndex int     `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeltaDB    float64 `json:"delta_db" jsonschema:"Change in dB from the current level" schema:"minimum=-24,maximum=24"`
}

type AuditionDevice struct {
	TrackIndex  int  `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int  `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	Active      bool `json:"active" jsonschema:"true switches the device on, false bypasses it"`
}

type AuditionPlayed struct {
	Label       string  `json:"label"`
	Description string  `json:"description"`
	StartBar    int     `json:"start_bar"`
	StartSec    float64 `json:"start_sec"` // from the start of the first variant
}

type AuditionCommittedMix struct {
	TrackIndex int    `json:"track_index"`
	VolumeDB   string `json:"volume_db"`
}

type AuditionCommit struct {
	Label   string                 `json:"label"`
	Clips   []AuditionClip         `json:"clips,omitempty"`
	Mix     []AuditionCommittedMix `json:"mix,omitempty"`
	Devices []AuditionDevice       `json:"devices,omitempty"`
}

type AuditionOutput struct {
	Played          []AuditionPlayed `json:"played"`
	BarsPerVariant  int              `json:"bars_per_variant"`
	TempoBPM        float64          `json:"tempo_bpm"`
	DurationSec     float64          `json:"duration_sec"`
	PlaybackStarted bool             `json:"playback_started,omitempty"`
	Restored        bool             `json:"restored"`
	Committed       *AuditionCommit  `json:"committed,omitempty"`
	Prompt          string           `json:"prompt,omitempty"`
}

func newAbletonAudition(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[AuditionInput, AuditionOutput]{
		Name:        "ableton_audition",
		Description: "Ableton Live: play 2-8 labelled variants back to back, switching on bar lines, so the listener can answer with one letter. Each variant is the current state plus its own changes — clips to play instead, track volume changes in dB, devices switched on or off — and a variant with no changes (X) keeps the current state in the line-up. Runs in real time and blocks until the end: one pass is plays × bars_per_variant bars, after up to a bar of waiting. It starts playback if it is stopped, sets clip launch quantization to 1 bar for the duration, and adds one audio track named 'Audition' at the end of the set whose name shows which variant is sounding. Faders, devices, playing clips and quantization are put back when it ends, when it fails, and when the listener stops playback. It plays what exists: write variant clips first (e.g. ableton_clip_write). Use when the listener is to choose between alternatives by ear; change one thing per variant. Pass commit only after the listener has named their choice: it plays nothing, writes that variant into the set and puts nothing back.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input AuditionInput) (AuditionOutput, error) {
			return runAudition(ctx, client, timing.Sleep, input)
		},
	})
}

func runAudition(ctx context.Context, client *live.Client, sleep timing.Sleeper, input AuditionInput) (AuditionOutput, error) {
	res, err := audition.Run(ctx, client, sleep, toAuditionRequest(input))
	if err != nil {
		return AuditionOutput{}, err
	}
	return fromAuditionResult(res), nil
}

func toAuditionRequest(input AuditionInput) audition.Request {
	variants := make([]audition.Variant, len(input.Variants))
	for i, v := range input.Variants {
		clips := make([]audition.Clip, len(v.Clips))
		for j, c := range v.Clips {
			clips[j] = audition.Clip{TrackIndex: c.TrackIndex, ClipIndex: c.ClipIndex}
		}
		mix := make([]audition.Mix, len(v.Mix))
		for j, m := range v.Mix {
			mix[j] = audition.Mix{TrackIndex: m.TrackIndex, DeltaDB: m.DeltaDB}
		}
		devices := make([]audition.Device, len(v.Devices))
		for j, d := range v.Devices {
			devices[j] = audition.Device{TrackIndex: d.TrackIndex, DeviceIndex: d.DeviceIndex, Active: d.Active}
		}
		variants[i] = audition.Variant{
			Label:       v.Label,
			Description: v.Description,
			Clips:       clips,
			Mix:         mix,
			Devices:     devices,
		}
	}
	return audition.Request{
		Variants:       variants,
		BarsPerVariant: input.BarsPerVariant,
		Play:           input.Play,
		Commit:         input.Commit,
		StopAfter:      input.StopAfter,
	}
}

func fromAuditionResult(res audition.Result) AuditionOutput {
	played := make([]AuditionPlayed, len(res.Played))
	for i, p := range res.Played {
		played[i] = AuditionPlayed{
			Label:       p.Label,
			Description: p.Description,
			StartBar:    p.StartBar,
			StartSec:    p.StartSec,
		}
	}
	out := AuditionOutput{
		Played:          played,
		BarsPerVariant:  res.BarsPerVariant,
		TempoBPM:        res.TempoBPM,
		DurationSec:     res.DurationSec,
		PlaybackStarted: res.PlaybackStarted,
		Restored:        res.Restored,
		Prompt:          res.Prompt,
	}
	if res.Committed != nil {
		commit := &AuditionCommit{Label: res.Committed.Label}
		for _, c := range res.Committed.Clips {
			commit.Clips = append(commit.Clips, AuditionClip{TrackIndex: c.TrackIndex, ClipIndex: c.ClipIndex})
		}
		for _, m := range res.Committed.Mix {
			commit.Mix = append(commit.Mix, AuditionCommittedMix{TrackIndex: m.TrackIndex, VolumeDB: m.VolumeDB})
		}
		for _, d := range res.Committed.Devices {
			commit.Devices = append(commit.Devices, AuditionDevice{TrackIndex: d.TrackIndex, DeviceIndex: d.DeviceIndex, Active: d.Active})
		}
		out.Committed = commit
	}
	return out
}
