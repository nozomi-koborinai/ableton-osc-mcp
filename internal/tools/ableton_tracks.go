package tools

import (
	"context"
	"errors"
	"fmt"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/abletonosc"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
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

func NewAbletonGetTrackNames(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[TrackNamesInput, TrackNamesOutput]{
		Name:        "ableton_get_track_names",
		Description: "Ableton Live: list track names",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input TrackNamesInput) (TrackNamesOutput, error) {
			var args []interface{}
			if (input.IndexMin == nil) != (input.IndexMax == nil) {
				return TrackNamesOutput{}, errors.New("index_min and index_max must be set together")
			}
			if input.IndexMin != nil && input.IndexMax != nil {
				if *input.IndexMin < 0 {
					return TrackNamesOutput{}, errors.New("index_min must be >= 0")
				}
				if *input.IndexMax <= *input.IndexMin {
					return TrackNamesOutput{}, errors.New("index_max must be greater than index_min")
				}
				args = append(args, int32(*input.IndexMin), int32(*input.IndexMax))
			}
			res, err := client.Query("/live/song/get/track_names", args...)
			if err != nil {
				return TrackNamesOutput{}, err
			}
			return TrackNamesOutput{TrackNames: toStringSlice(res)}, nil
		},
	})
}

func NewAbletonCreateMidiTrack(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[CreateMidiTrackInput, NumTracksOutput]{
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
			if err := client.Send("/live/song/create_midi_track", int32(index)); err != nil {
				return NumTracksOutput{}, err
			}
			res, err := client.Query("/live/song/get/num_tracks")
			if err != nil {
				return NumTracksOutput{}, err
			}
			if err := ensureResponseLen(res, 1); err != nil {
				return NumTracksOutput{}, err
			}
			n, err := abletonosc.AsInt(res[0])
			if err != nil {
				return NumTracksOutput{}, err
			}
			return NumTracksOutput{NumTracks: n}, nil
		},
	})
}

func NewAbletonSetTrackName(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[SetTrackNameInput, SentOutput]{
		Name:        "ableton_set_track_name",
		Description: "Ableton Live: set track name",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetTrackNameInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			if err := client.Send("/live/track/set/name", int32(input.TrackIndex), input.Name); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func NewAbletonMuteTrack(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[TrackBoolInput, SentOutput]{
		Name:        "ableton_mute_track",
		Description: "Ableton Live: mute or unmute a track",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input TrackBoolInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			val := int32(0)
			if input.Value {
				val = 1
			}
			if err := client.Send("/live/track/set/mute", int32(input.TrackIndex), val); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func NewAbletonSoloTrack(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[TrackBoolInput, SentOutput]{
		Name:        "ableton_solo_track",
		Description: "Ableton Live: solo or unsolo a track",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input TrackBoolInput) (SentOutput, error) {
			if input.TrackIndex < 0 {
				return SentOutput{}, errors.New("track_index must be >= 0")
			}
			val := int32(0)
			if input.Value {
				val = 1
			}
			if err := client.Send("/live/track/set/solo", int32(input.TrackIndex), val); err != nil {
				return SentOutput{}, err
			}
			return SentOutput{Sent: true}, nil
		},
	})
}

func NewAbletonSetTrackVolume(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[SetTrackVolumeInput, MixerLevelOutput]{
		Name:        "ableton_set_track_volume",
		Description: "Ableton Live: set a track's volume as dB (`db`), as a change in dB (`delta_db`), or as a raw fader position (`volume`, 0.85 = 0 dB). Returns the level Live now displays.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetTrackVolumeInput) (MixerLevelOutput, error) {
			return setTrackVolume(client, input)
		},
	})
}

func setTrackVolume(c mixerDBClient, input SetTrackVolumeInput) (MixerLevelOutput, error) {
	if input.TrackIndex < 0 {
		return MixerLevelOutput{}, errors.New("track_index must be >= 0")
	}
	level, err := applyLevelChange(c, trackVolumeTarget(input.TrackIndex),
		levelChange{Raw: input.Volume, DB: input.DB, DeltaDB: input.DeltaDB}, "volume")
	if err != nil {
		return MixerLevelOutput{}, err
	}
	track := input.TrackIndex
	return MixerLevelOutput{TrackIndex: &track, Value: level.Raw, Display: level.Display}, nil
}

func NewAbletonGetTrackDevices(client *abletonosc.Client) mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Spec[TrackDevicesInput, TrackDevicesOutput]{
		Name:        "ableton_get_track_devices",
		Description: "Ableton Live: list devices on a track",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input TrackDevicesInput) (TrackDevicesOutput, error) {
			if input.TrackIndex < 0 {
				return TrackDevicesOutput{}, errors.New("track_index must be >= 0")
			}
			namesRes, err := client.Query("/live/track/get/devices/name", int32(input.TrackIndex))
			if err != nil {
				return TrackDevicesOutput{}, err
			}
			if err := ensureResponseLen(namesRes, 1); err != nil {
				return TrackDevicesOutput{}, err
			}
			trackIndex, err := abletonosc.AsInt(namesRes[0])
			if err != nil {
				return TrackDevicesOutput{}, err
			}
			names := toStringSlice(namesRes[1:])

			classRes, err := client.Query("/live/track/get/devices/class_name", int32(input.TrackIndex))
			if err != nil {
				return TrackDevicesOutput{}, err
			}
			if err := ensureResponseLen(classRes, 1); err != nil {
				return TrackDevicesOutput{}, err
			}
			classTrackIndex, err := abletonosc.AsInt(classRes[0])
			if err != nil {
				return TrackDevicesOutput{}, err
			}
			if classTrackIndex != trackIndex {
				return TrackDevicesOutput{}, fmt.Errorf("unexpected track index in class_name response: %d", classTrackIndex)
			}
			classNames := toStringSlice(classRes[1:])

			typesRes, err := client.Query("/live/track/get/devices/type", int32(input.TrackIndex))
			if err != nil {
				return TrackDevicesOutput{}, err
			}
			if err := ensureResponseLen(typesRes, 1); err != nil {
				return TrackDevicesOutput{}, err
			}
			typeTrackIndex, err := abletonosc.AsInt(typesRes[0])
			if err != nil {
				return TrackDevicesOutput{}, err
			}
			if typeTrackIndex != trackIndex {
				return TrackDevicesOutput{}, fmt.Errorf("unexpected track index in type response: %d", typeTrackIndex)
			}
			types := make([]int, 0, len(typesRes)-1)
			for _, v := range typesRes[1:] {
				t, err := abletonosc.AsInt(v)
				if err != nil {
					return TrackDevicesOutput{}, err
				}
				types = append(types, t)
			}

			if len(names) != len(classNames) || len(names) != len(types) {
				return TrackDevicesOutput{}, fmt.Errorf("unexpected device list lengths: names=%d class_names=%d types=%d", len(names), len(classNames), len(types))
			}

			devices := make([]TrackDevice, 0, len(names))
			for i := range names {
				devices = append(devices, TrackDevice{
					Name:      names[i],
					ClassName: classNames[i],
					Type:      types[i],
				})
			}

			return TrackDevicesOutput{
				TrackIndex: trackIndex,
				Devices:    devices,
			}, nil
		},
	})
}
