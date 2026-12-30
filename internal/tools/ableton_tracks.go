package tools

import (
	"context"
	"errors"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
)

type SetTrackNameInput struct {
	TrackIndex int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	Name       string `json:"name" jsonschema:"New track name"`
}

type TrackBoolInput struct {
	TrackIndex int  `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	Value      bool `json:"value" jsonschema:"true to enable; false to disable"`
}

type SetTrackVolumeInput struct {
	TrackIndex int      `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	Volume     *float64 `json:"volume,omitempty" jsonschema:"Raw fader position 0.0-1.0 (0.85 = 0 dB). Give exactly one of volume, db, delta_db" schema:"minimum=0,maximum=1"`
	DB         *float64 `json:"db,omitempty" jsonschema:"Absolute level in dB as Live displays it (e.g. -6). -70 or lower means silence"`
	DeltaDB    *float64 `json:"delta_db,omitempty" jsonschema:"Change from the current level in dB (e.g. -2 turns it down 2 dB)"`
}

// MixerLevelOutput reports a mixer level after a change.
type MixerLevelOutput struct {
	TrackIndex *int    `json:"track_index,omitempty"`
	SendIndex  *int    `json:"send_index,omitempty"`
	Value      float64 `json:"value" jsonschema:"Raw position after the change (0.0-1.0)"`
	Display    string  `json:"display,omitempty" jsonschema:"The level as Live shows it, e.g. -6.0 dB. Missing when the dB mixer patch is not installed"`
}

type TrackNamesInput struct {
	IndexMin *int `json:"index_min,omitempty" jsonschema:"Optional start index" schema:"minimum=0"`
	IndexMax *int `json:"index_max,omitempty" jsonschema:"Optional end index (exclusive)" schema:"minimum=1"`
}

type TrackNamesOutput struct {
	TrackNames []string `json:"track_names"`
}

type TrackDevicesInput struct {
	TrackIndex int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
}

type TrackDevice struct {
	Name      string `json:"name"`
	ClassName string `json:"class_name"`
	Type      int    `json:"type"`
}

type TrackDevicesOutput struct {
	TrackIndex int           `json:"track_index"`
	Devices    []TrackDevice `json:"devices"`
}

type CreateMidiTrackInput struct {
	Index *int `json:"index,omitempty" jsonschema:"Track index (-1 to append)" schema:"minimum=-1"`
}

type NumTracksOutput struct {
	NumTracks int `json:"num_tracks"`
}

func newAbletonGetTrackNames(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TrackNamesInput, TrackNamesOutput]{
		Name:        "ableton_get_track_names",
		Description: "Ableton Live: list track names",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input TrackNamesInput) (TrackNamesOutput, error) {
			if (input.IndexMin == nil) != (input.IndexMax == nil) {
				return TrackNamesOutput{}, errors.New("index_min and index_max must be set together")
			}
			var (
				names []string
				err   error
			)
			if input.IndexMin != nil && input.IndexMax != nil {
				if *input.IndexMin < 0 {
					return TrackNamesOutput{}, errors.New("index_min must be >= 0")
				}
				if *input.IndexMax <= *input.IndexMin {
					return TrackNamesOutput{}, errors.New("index_max must be greater than index_min")
				}
				names, err = client.TrackNamesRange(ctx, *input.IndexMin, *input.IndexMax)
			} else {
				names, err = client.TrackNames(ctx)
			}
			if err != nil {
				return TrackNamesOutput{}, err
			}
			return TrackNamesOutput{TrackNames: names}, nil
		},
	})
}

func newAbletonCreateMidiTrack(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[CreateMidiTrackInput, NumTracksOutput]{
		Name:        "ableton_create_midi_track",
		Description: "Ableton Live: create MIDI track",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input CreateMidiTrackInput) (NumTracksOutput, error) {
			index := -1
			if input.Index != nil {
				index = *input.Index
				if index < -1 {
					return NumTracksOutput{}, errors.New("index must be -1 or >= 0")
				}
			}
			if err := client.CreateMidiTrack(ctx, index); err != nil {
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

func newAbletonSetTrackName(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetTrackNameInput, SentOutput]{
		Name:        "ableton_set_track_name",
		Description: "Ableton Live: set track name",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetTrackNameInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			if err := client.SetTrackName(ctx, input.TrackIndex, input.Name); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func newAbletonMuteTrack(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TrackBoolInput, SentOutput]{
		Name:        "ableton_mute_track",
		Description: "Ableton Live: mute or unmute a track",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input TrackBoolInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			if err := client.SetTrackMute(ctx, input.TrackIndex, input.Value); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func newAbletonSoloTrack(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TrackBoolInput, SentOutput]{
		Name:        "ableton_solo_track",
		Description: "Ableton Live: solo or unsolo a track",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input TrackBoolInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			if err := client.SetTrackSolo(ctx, input.TrackIndex, input.Value); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func newAbletonSetTrackVolume(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetTrackVolumeInput, MixerLevelOutput]{
		Name:        "ableton_set_track_volume",
		Description: "Ableton Live: set a track's volume as dB (`db`), as a change in dB (`delta_db`), or as a raw fader position (`volume`, 0.85 = 0 dB). Returns the level Live now displays.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetTrackVolumeInput) (MixerLevelOutput, error) {
			return setTrackVolume(ctx, client, input)
		},
	})
}

func setTrackVolume(ctx context.Context, c *live.Client, input SetTrackVolumeInput) (MixerLevelOutput, error) {
	if input.TrackIndex < 0 {
		return MixerLevelOutput{}, errors.New("track_index must be >= 0")
	}
	level, err := mixer.ApplyLevelChange(ctx, c, live.TrackVolumeTarget(input.TrackIndex),
		mixer.LevelChange{Raw: input.Volume, DB: input.DB, DeltaDB: input.DeltaDB}, "volume")
	if err != nil {
		return MixerLevelOutput{}, err
	}
	track := input.TrackIndex
	return MixerLevelOutput{TrackIndex: &track, Value: level.Raw, Display: level.Display}, nil
}

func newAbletonGetTrackDevices(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[TrackDevicesInput, TrackDevicesOutput]{
		Name:        "ableton_get_track_devices",
		Description: "Ableton Live: list devices on a track",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input TrackDevicesInput) (TrackDevicesOutput, error) {
			if input.TrackIndex < 0 {
				return TrackDevicesOutput{}, errors.New("track_index must be >= 0")
			}
			rawDevices, err := client.Devices(ctx, input.TrackIndex)
			if err != nil {
				return TrackDevicesOutput{}, err
			}
			devices := make([]TrackDevice, 0, len(rawDevices))
			for _, d := range rawDevices {
				devices = append(devices, TrackDevice{
					Name:      d.Name,
					ClassName: d.ClassName,
					Type:      d.Type,
				})
			}
			return TrackDevicesOutput{
				TrackIndex: input.TrackIndex,
				Devices:    devices,
			}, nil
		},
	})
}
