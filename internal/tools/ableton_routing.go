package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
)

// --- Return tracks ---

type ReturnTrack struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

type GetReturnTracksOutput struct {
	Returns []ReturnTrack `json:"returns"`
}

func convertReturnTracks(in []live.ReturnTrack) []ReturnTrack {
	out := make([]ReturnTrack, 0, len(in))
	for _, r := range in {
		out = append(out, ReturnTrack{Index: r.Index, Name: r.Name})
	}
	return out
}

func parseReturnTracks(res []any) (GetReturnTracksOutput, error) {
	parsed, err := live.ParseReturnTracks(res)
	if err != nil {
		return GetReturnTracksOutput{}, err
	}
	return GetReturnTracksOutput{Returns: convertReturnTracks(parsed)}, nil
}

func newAbletonGetReturnTracks(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[struct{}, GetReturnTracksOutput]{
		Name:        "ableton_get_return_tracks",
		Description: "Ableton Live: list return tracks (A/B/C…) with indices used as send_index. Requires the browser patch.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (GetReturnTracksOutput, error) {
			rts, err := client.ReturnTracks(ctx)
			if err != nil {
				return GetReturnTracksOutput{}, wrapActionable(err, "return_tracks_unavailable",
					"Install/update the browser patch and restart (or hot-reload) AbletonOSC, then retry.")
			}
			return GetReturnTracksOutput{Returns: convertReturnTracks(rts)}, nil
		},
	})
}

type CreateReturnTrackOutput struct {
	Index        int    `json:"index"`
	Name         string `json:"name"`
	ReturnsAfter int    `json:"returns_after"`
}

func newAbletonCreateReturnTrack(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[struct{}, CreateReturnTrackOutput]{
		Name:        "ableton_create_return_track",
		Description: "Ableton Live: create a new return track at the end of the return rack. Prefer ableton_get_return_tracks afterward for the name (A/B/…). Requires AbletonOSC.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, _ struct{}) (CreateReturnTrackOutput, error) {
			before := 0
			if rts, err := client.ReturnTracks(ctx); err == nil {
				before = len(rts)
			}
			if err := client.CreateReturnTrack(ctx); err != nil {
				return CreateReturnTrackOutput{}, fmt.Errorf("create return track: %w", err)
			}
			rts, err := client.ReturnTracks(ctx)
			if err != nil {
				// Stock create may have worked even without the list patch.
				return CreateReturnTrackOutput{Index: before, ReturnsAfter: before + 1}, nil
			}
			after := len(rts)
			if after != before+1 && before > 0 {
				return CreateReturnTrackOutput{}, fmt.Errorf("create return track count mismatch (before=%d after=%d)", before, after)
			}
			idx := after - 1
			if idx < 0 {
				return CreateReturnTrackOutput{}, errors.New("no return tracks after create")
			}
			return CreateReturnTrackOutput{
				Index:        idx,
				Name:         rts[idx].Name,
				ReturnsAfter: after,
			}, nil
		},
	})
}

// --- Sends ---

type TrackSend struct {
	SendIndex  int     `json:"send_index"`
	ReturnName string  `json:"return_name,omitempty"`
	Value      float64 `json:"value" jsonschema:"Normalized send amount (~0..1; ~0.85 ≈ 0 dB)"`
	Display    string  `json:"display,omitempty" jsonschema:"The send level as Live shows it, e.g. -12.0 dB (needs the dB mixer patch)"`
}

type GetTrackSendsInput struct {
	TrackIndex int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
}

type GetTrackSendsOutput struct {
	TrackIndex int         `json:"track_index"`
	Sends      []TrackSend `json:"sends"`
}

func newAbletonGetTrackSends(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[GetTrackSendsInput, GetTrackSendsOutput]{
		Name:        "ableton_get_track_sends",
		Description: "Ableton Live: get all send amounts on a track, raw (~0..1) and as Live displays them in dB. send_index matches return track order (0=A, 1=B, …).",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input GetTrackSendsInput) (GetTrackSendsOutput, error) {
			return getTrackSends(ctx, client, input)
		},
	})
}

func getTrackSends(ctx context.Context, client *live.Client, input GetTrackSendsInput) (GetTrackSendsOutput, error) {
	if input.TrackIndex < 0 {
		return GetTrackSendsOutput{}, errors.New("track_index must be >= 0")
	}
	returns := []live.ReturnTrack{}
	if rts, err := client.ReturnTracks(ctx); err == nil {
		returns = rts
	}
	n := len(returns)
	if n == 0 {
		// Fall back: probe send 0; if it fails, no returns.
		if _, err := client.TrackSend(ctx, input.TrackIndex, 0); err != nil {
			return GetTrackSendsOutput{TrackIndex: input.TrackIndex, Sends: []TrackSend{}}, nil
		}
		n = 1
	}
	sends := make([]TrackSend, 0, n)
	for i := 0; i < n; i++ {
		val, err := client.TrackSend(ctx, input.TrackIndex, i)
		if err != nil {
			break
		}
		s := TrackSend{SendIndex: i, Value: val}
		if i < len(returns) {
			s.ReturnName = returns[i].Name
		}
		// The display is a bonus: an old patch just leaves it out.
		if level, err := mixer.QueryLevel(ctx, client, live.TrackSendTarget(input.TrackIndex, i)); err == nil {
			s.Display = level.Display
		}
		sends = append(sends, s)
	}
	return GetTrackSendsOutput{TrackIndex: input.TrackIndex, Sends: sends}, nil
}

type SetTrackSendInput struct {
	TrackIndex int      `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	SendIndex  int      `json:"send_index" jsonschema:"Return index (0=A, 1=B, …)" schema:"minimum=0"`
	Value      *float64 `json:"value,omitempty" jsonschema:"Raw send amount 0.0-1.0. Give exactly one of value, db, delta_db" schema:"minimum=0,maximum=1"`
	DB         *float64 `json:"db,omitempty" jsonschema:"Absolute send level in dB as Live displays it (e.g. -12). -70 or lower means off"`
	DeltaDB    *float64 `json:"delta_db,omitempty" jsonschema:"Change from the current send level in dB"`
}

func newAbletonSetTrackSend(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetTrackSendInput, MixerLevelOutput]{
		Name:        "ableton_set_track_send",
		Description: "Ableton Live: set a track's send to a return (send_index 0=A, 1=B, …) as dB (`db`), as a change in dB (`delta_db`), or as a raw amount (`value`, 0.0-1.0). Returns the level Live now displays.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetTrackSendInput) (MixerLevelOutput, error) {
			return setTrackSend(ctx, client, input)
		},
	})
}

func setTrackSend(ctx context.Context, c *live.Client, input SetTrackSendInput) (MixerLevelOutput, error) {
	if input.TrackIndex < 0 || input.SendIndex < 0 {
		return MixerLevelOutput{}, errors.New("track_index and send_index must be >= 0")
	}
	level, err := mixer.ApplyLevelChange(ctx, c, live.TrackSendTarget(input.TrackIndex, input.SendIndex),
		mixer.LevelChange{Raw: input.Value, DB: input.DB, DeltaDB: input.DeltaDB}, "value")
	if err != nil {
		return MixerLevelOutput{}, err
	}
	track, send := input.TrackIndex, input.SendIndex
	return MixerLevelOutput{TrackIndex: &track, SendIndex: &send, Value: level.Raw, Display: level.Display}, nil
}

// --- Device sidechain (Compressor input routing) ---

type DeviceSidechainInput struct {
	TrackIndex  int `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int `json:"device_index" jsonschema:"Usually a Compressor (or other device with Sidechain input routing)" schema:"minimum=0"`
}

type DeviceSidechainOutput struct {
	TrackIndex        int      `json:"track_index"`
	DeviceIndex       int      `json:"device_index"`
	RoutingType       string   `json:"routing_type"`
	RoutingChannel    string   `json:"routing_channel,omitempty"`
	AvailableTypes    []string `json:"available_types"`
	AvailableChannels []string `json:"available_channels,omitempty"`
}

func mapSidechainError(err error) error {
	var se *live.StatusError
	if !errors.As(err, &se) {
		return err
	}
	switch se.Code {
	case "unsupported_device":
		return actionable("unsupported_device", se.Message,
			"Load Ableton Compressor on the track, enable Sidechain, then retry.")
	case "invalid_track_index", "invalid_device_index":
		return actionable(se.Code, se.Message,
			"Call ableton_get_track_devices and pick a valid Compressor device_index.")
	case "routing_not_found":
		return actionable("routing_not_found", se.Message,
			fmt.Sprintf("Pick one of: %s", strings.Join(se.Options, ", ")))
	default:
		return err
	}
}

func parseDeviceRoutingList(res []any) (track, device int, names []string, err error) {
	track, device, names, err = live.ParseDeviceRoutingList(res)
	return track, device, names, mapSidechainError(err)
}

func parseDeviceRoutingValue(res []any) (track, device int, value string, err error) {
	track, device, value, err = live.ParseDeviceRoutingValue(res)
	return track, device, value, mapSidechainError(err)
}

func parseDeviceRoutingSet(res []any) (string, error) {
	val, err := live.ParseDeviceRoutingSet(res)
	return val, mapSidechainError(err)
}

func newAbletonGetDeviceSidechain(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[DeviceSidechainInput, DeviceSidechainOutput]{
		Name:        "ableton_get_device_sidechain",
		Description: "Ableton Live: get a device's sidechain input routing (Compressor on Live 11+) — current type/channel and available options. Requires the browser patch.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input DeviceSidechainInput) (DeviceSidechainOutput, error) {
			if input.TrackIndex < 0 || input.DeviceIndex < 0 {
				return DeviceSidechainOutput{}, errors.New("track_index and device_index must be >= 0")
			}
			sc, err := client.DeviceSidechain(ctx, input.TrackIndex, input.DeviceIndex)
			if err != nil {
				var se *live.StatusError
				if errors.As(err, &se) {
					return DeviceSidechainOutput{}, mapSidechainError(err)
				}
				return DeviceSidechainOutput{}, wrapActionable(err, "sidechain_unavailable",
					"Install/update the browser patch and restart (or hot-reload) AbletonOSC, then retry.")
			}
			return DeviceSidechainOutput{
				TrackIndex:        sc.TrackIndex,
				DeviceIndex:       sc.DeviceIndex,
				RoutingType:       sc.RoutingType,
				RoutingChannel:    sc.RoutingChannel,
				AvailableTypes:    sc.AvailableTypes,
				AvailableChannels: sc.AvailableChannels,
			}, nil
		},
	})
}

type SetDeviceSidechainInput struct {
	TrackIndex     int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex    int    `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	RoutingType    string `json:"routing_type,omitempty" jsonschema:"Sidechain source track name (from available_types), e.g. the kick track"`
	RoutingChannel string `json:"routing_channel,omitempty" jsonschema:"Optional channel within the source (from available_channels)"`
}

type SetDeviceSidechainOutput struct {
	TrackIndex     int    `json:"track_index"`
	DeviceIndex    int    `json:"device_index"`
	RoutingType    string `json:"routing_type,omitempty"`
	RoutingChannel string `json:"routing_channel,omitempty"`
}

func newAbletonSetDeviceSidechain(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SetDeviceSidechainInput, SetDeviceSidechainOutput]{
		Name:        "ableton_set_device_sidechain",
		Description: "Ableton Live: set a device's sidechain input routing (Compressor). Pass routing_type (source track display name) and optionally routing_channel. Then enable Sidechain on the device via ableton_set_device_parameter_string if needed. Requires the browser patch.",
		Annotations: mcpserver.Idempotent(),
		Handler: func(ctx context.Context, input SetDeviceSidechainInput) (SetDeviceSidechainOutput, error) {
			if input.TrackIndex < 0 || input.DeviceIndex < 0 {
				return SetDeviceSidechainOutput{}, errors.New("track_index and device_index must be >= 0")
			}
			typeName := strings.TrimSpace(input.RoutingType)
			channelName := strings.TrimSpace(input.RoutingChannel)
			if typeName == "" && channelName == "" {
				return SetDeviceSidechainOutput{}, errors.New("routing_type and/or routing_channel is required")
			}
			out := SetDeviceSidechainOutput{TrackIndex: input.TrackIndex, DeviceIndex: input.DeviceIndex}
			if typeName != "" {
				set, err := client.SetDeviceSidechainType(ctx, input.TrackIndex, input.DeviceIndex, typeName)
				if err != nil {
					var se *live.StatusError
					if errors.As(err, &se) {
						return out, mapSidechainError(err)
					}
					return out, wrapActionable(err, "sidechain_unavailable",
						"Install/update the browser patch and restart (or hot-reload) AbletonOSC, then retry.")
				}
				out.RoutingType = set
			}
			if channelName != "" {
				set, err := client.SetDeviceSidechainChannel(ctx, input.TrackIndex, input.DeviceIndex, channelName)
				if err != nil {
					var se *live.StatusError
					if errors.As(err, &se) {
						return out, mapSidechainError(err)
					}
					return out, wrapActionable(err, "sidechain_unavailable",
						"Install/update the browser patch and restart (or hot-reload) AbletonOSC, then retry.")
				}
				out.RoutingChannel = set
			}
			return out, nil
		},
	})
}
