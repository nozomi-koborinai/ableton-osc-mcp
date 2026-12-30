package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/server"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

type handlerOSCStub struct {
	queryFn func(ctx context.Context, addr string, args ...any) ([]any, error)
	sendFn  func(ctx context.Context, addr string, args ...any) error
	sends   []string
	queries []string
}

func (s *handlerOSCStub) Query(ctx context.Context, addr string, args ...any) ([]any, error) {
	s.queries = append(s.queries, addr)
	if s.queryFn != nil {
		return s.queryFn(ctx, addr, args...)
	}
	return nil, fmt.Errorf("unexpected query %s", addr)
}

func (s *handlerOSCStub) Send(ctx context.Context, addr string, args ...any) error {
	s.sends = append(s.sends, addr)
	if s.sendFn != nil {
		return s.sendFn(ctx, addr, args...)
	}
	return nil
}

type mcpCallResult struct {
	IsError bool
	Text    string
}

func newTestMCPServer(t *testing.T, stub osc.Transport) *server.MCPServer {
	t.Helper()
	srv := mcpserver.New("test", "0.0.1", Register(Deps{
		Transport: stub,
		Live:      live.New(stub),
	}))
	initBody := json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize",` +
		`"params":{"protocolVersion":"2025-06-18","capabilities":{},` +
		`"clientInfo":{"name":"test","version":"1"}}}`)
	if resp := srv.HandleMessage(context.Background(), initBody); resp == nil {
		t.Fatal("initialize returned nil")
	}
	return srv
}

func callMCPTool(t *testing.T, srv *server.MCPServer, name string, args map[string]any) mcpCallResult {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	reqBytes, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	raw, err := json.Marshal(srv.HandleMessage(context.Background(), reqBytes))
	if err != nil {
		t.Fatalf("marshal response: %v", err)
	}
	var env struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal response (%s): %v", string(raw), err)
	}
	if env.Error != nil {
		return mcpCallResult{IsError: true, Text: env.Error.Message}
	}
	text := ""
	if len(env.Result.Content) > 0 {
		text = env.Result.Content[0].Text
	}
	return mcpCallResult{IsError: env.Result.IsError, Text: text}
}

func TestSongToolsHandlers(t *testing.T) {
	t.Parallel()

	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, _ ...any) ([]any, error) {
			switch addr {
			case "/live/test":
				return []any{"ok"}, nil
			case "/live/song/get/tempo":
				return []any{float32(124.5)}, nil
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
	}
	srv := newTestMCPServer(t, stub)

	if res := callMCPTool(t, srv, "ableton_test", nil); res.IsError || !strings.Contains(res.Text, `"ok":"ok"`) {
		t.Errorf("ableton_test = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_get_tempo", nil); res.IsError || !strings.Contains(res.Text, `124.5`) {
		t.Errorf("ableton_get_tempo = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_play", nil); res.IsError || !strings.Contains(res.Text, `"is_playing":true`) {
		t.Errorf("ableton_play = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_stop", nil); res.IsError || !strings.Contains(res.Text, `"is_playing":false`) {
		t.Errorf("ableton_stop = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_stop_all_clips", nil); res.IsError || !strings.Contains(res.Text, `"stopped":true`) {
		t.Errorf("ableton_stop_all_clips = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_metronome", map[string]any{"enabled": true}); res.IsError || !strings.Contains(res.Text, `"enabled":true`) {
		t.Errorf("ableton_set_metronome = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_song_key", map[string]any{"root_note": 2, "scale_name": "Dorian"}); res.IsError || !strings.Contains(res.Text, `"Dorian"`) {
		t.Errorf("ableton_set_song_key = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_song_key", map[string]any{"root_note": 15, "scale_name": "Major"}); !res.IsError {
		t.Errorf("ableton_set_song_key invalid root should fail")
	}
	if res := callMCPTool(t, srv, "ableton_set_song_key", map[string]any{"root_note": 0, "scale_name": "  "}); !res.IsError {
		t.Errorf("ableton_set_song_key blank scale should fail")
	}
	if res := callMCPTool(t, srv, "ableton_set_tempo", map[string]any{"tempo_bpm": 124.5}); res.IsError || !strings.Contains(res.Text, `124.5`) {
		t.Errorf("ableton_set_tempo = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_tempo", map[string]any{"tempo_bpm": 0}); !res.IsError {
		t.Errorf("ableton_set_tempo 0 should fail")
	}
}

func TestTrackSceneClipToolsHandlers(t *testing.T) {
	t.Parallel()

	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/song/get/track_names":
				if len(args) == 2 {
					return []any{"Bass"}, nil
				}
				return []any{"Drums", "Bass"}, nil
			case "/live/song/get/num_tracks":
				return []any{int32(3)}, nil
			case "/live/track/get/devices/name":
				return []any{int32(0), "EQ Eight"}, nil
			case "/live/track/get/devices/class_name":
				return []any{int32(0), "Eq8"}, nil
			case "/live/track/get/devices/type":
				return []any{int32(0), int32(2)}, nil
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
	}
	srv := newTestMCPServer(t, stub)

	if res := callMCPTool(t, srv, "ableton_get_track_names", nil); res.IsError || !strings.Contains(res.Text, "Drums") {
		t.Errorf("ableton_get_track_names = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_get_track_names", map[string]any{"index_min": 1, "index_max": 2}); res.IsError || !strings.Contains(res.Text, "Bass") {
		t.Errorf("ableton_get_track_names range = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_get_track_names", map[string]any{"index_min": 1}); !res.IsError {
		t.Errorf("ableton_get_track_names half range should fail")
	}
	if res := callMCPTool(t, srv, "ableton_get_track_names", map[string]any{"index_min": 2, "index_max": 1}); !res.IsError {
		t.Errorf("ableton_get_track_names inverted range should fail")
	}
	if res := callMCPTool(t, srv, "ableton_create_midi_track", nil); res.IsError || !strings.Contains(res.Text, `"num_tracks":3`) {
		t.Errorf("ableton_create_midi_track = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_create_midi_track", map[string]any{"index": -2}); !res.IsError {
		t.Errorf("ableton_create_midi_track index=-2 should fail")
	}
	if res := callMCPTool(t, srv, "ableton_set_track_name", map[string]any{"track_index": 0, "name": "Kick"}); res.IsError {
		t.Errorf("ableton_set_track_name = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_mute_track", map[string]any{"track_index": 0, "value": true}); res.IsError {
		t.Errorf("ableton_mute_track = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_solo_track", map[string]any{"track_index": 0, "value": false}); res.IsError {
		t.Errorf("ableton_solo_track = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_get_track_devices", map[string]any{"track_index": 0}); res.IsError || !strings.Contains(res.Text, "EQ Eight") {
		t.Errorf("ableton_get_track_devices = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_fire_scene", map[string]any{"scene_index": 0}); res.IsError || !strings.Contains(res.Text, `"fired":true`) {
		t.Errorf("ableton_fire_scene = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_fire_scene", map[string]any{"scene_index": -1}); !res.IsError {
		t.Errorf("ableton_fire_scene -1 should fail")
	}
	if res := callMCPTool(t, srv, "ableton_fire_clip_slot", map[string]any{"track_index": 0, "clip_index": 1}); res.IsError {
		t.Errorf("ableton_fire_clip_slot = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_stop_clip", map[string]any{"track_index": 0, "clip_index": 1}); res.IsError {
		t.Errorf("ableton_stop_clip = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_duplicate_clip_to", map[string]any{"track_index": 0, "clip_index": 0, "target_clip_index": 1, "target_track_index": 1}); res.IsError {
		t.Errorf("ableton_duplicate_clip_to = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_duplicate_clip_to", map[string]any{"track_index": 0, "clip_index": 0, "target_clip_index": -1}); !res.IsError {
		t.Errorf("ableton_duplicate_clip_to negative target should fail")
	}

	// Cover parseClipNotesResponse helper directly.
	tr, cl, notes, err := parseClipNotesResponse([]any{int32(1), int32(2), int32(60), float32(0), float32(0.5), int32(100), false})
	if err != nil || tr != 1 || cl != 2 || len(notes) != 1 || notes[0].Pitch != 60 {
		t.Errorf("parseClipNotesResponse = (%d,%d,%+v,%v)", tr, cl, notes, err)
	}
}

func TestClipEditToolsHandlers(t *testing.T) {
	t.Parallel()

	isAudio := true
	slotOccupied := false
	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/clip/get/is_audio_clip":
				return []any{args[0], args[1], isAudio}, nil
			case "/live/clip/get/length":
				return []any{args[0], args[1], float32(16)}, nil
			case "/live/clip/get/file_path":
				return []any{args[0], args[1], "/tmp/loop.wav"}, nil
			case "/live/clip/get/gain":
				return []any{args[0], args[1], float32(0.4)}, nil
			case "/live/clip/get/gain_display_string":
				return []any{args[0], args[1], "0.0 dB"}, nil
			case "/live/clip/get/pitch_coarse":
				return []any{args[0], args[1], int32(-2)}, nil
			case "/live/clip/get/pitch_fine":
				return []any{args[0], args[1], int32(10)}, nil
			case "/live/clip/get/warp_mode":
				return []any{args[0], args[1], int32(6)}, nil
			case "/live/clip/get/warping":
				return []any{args[0], args[1], true}, nil
			case "/live/clip/get/start_marker":
				return []any{args[0], args[1], float32(2)}, nil
			case "/live/clip/get/end_marker":
				return []any{args[0], args[1], float32(6)}, nil
			case "/live/clip/get/loop_start":
				return []any{args[0], args[1], float32(2)}, nil
			case "/live/clip/get/loop_end":
				return []any{args[0], args[1], float32(6)}, nil
			case "/live/clip_slot/get/has_clip":
				return []any{args[0], args[1], slotOccupied}, nil
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
		sendFn: func(_ context.Context, addr string, _ ...any) error {
			if addr == "/live/clip_slot/duplicate_clip_to" {
				slotOccupied = true
			}
			return nil
		},
	}
	srv := newTestMCPServer(t, stub)

	if res := callMCPTool(t, srv, "ableton_get_clip_properties", map[string]any{"track_index": 0, "clip_index": 0}); res.IsError || !strings.Contains(res.Text, "Complex Pro") {
		t.Errorf("ableton_get_clip_properties = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_clip_pitch", map[string]any{"track_index": 0, "clip_index": 0, "coarse": -2, "fine": 10}); res.IsError || !strings.Contains(res.Text, `"pitch_coarse":-2`) {
		t.Errorf("ableton_set_clip_pitch = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_clip_pitch", map[string]any{"track_index": 0, "clip_index": 0}); !res.IsError {
		t.Errorf("ableton_set_clip_pitch empty should fail")
	}
	if res := callMCPTool(t, srv, "ableton_set_clip_pitch", map[string]any{"track_index": 0, "clip_index": 0, "coarse": 99}); !res.IsError {
		t.Errorf("ableton_set_clip_pitch out of range should fail")
	}
	if res := callMCPTool(t, srv, "ableton_set_clip_warp", map[string]any{"track_index": 0, "clip_index": 0, "warping": true, "warp_mode": "Complex Pro"}); res.IsError || !strings.Contains(res.Text, "Complex Pro") {
		t.Errorf("ableton_set_clip_warp = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_clip_warp", map[string]any{"track_index": 0, "clip_index": 0, "warp_mode": "Bogus"}); !res.IsError {
		t.Errorf("ableton_set_clip_warp invalid mode should fail")
	}
	if res := callMCPTool(t, srv, "ableton_set_clip_region", map[string]any{"track_index": 0, "clip_index": 0, "start_marker": 2, "end_marker": 6, "loop_start": 2, "loop_end": 6}); res.IsError || !strings.Contains(res.Text, `"end_marker":6`) {
		t.Errorf("ableton_set_clip_region = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_clip_region", map[string]any{"track_index": 0, "clip_index": 0}); !res.IsError {
		t.Errorf("ableton_set_clip_region empty should fail")
	}
	if res := callMCPTool(t, srv, "ableton_extract_clip_region", map[string]any{
		"track_index": 0, "source_clip_index": 0, "target_clip_index": 1,
		"start_beats": 2, "end_beats": 6, "name": "Chop 1",
	}); res.IsError || !strings.Contains(res.Text, `"name":"Chop 1"`) {
		t.Errorf("ableton_extract_clip_region = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_extract_clip_region", map[string]any{
		"track_index": 0, "source_clip_index": 0, "target_clip_index": 0,
		"start_beats": 2, "end_beats": 6,
	}); !res.IsError {
		t.Errorf("ableton_extract_clip_region same slot should fail")
	}

	isAudio = false
	if res := callMCPTool(t, srv, "ableton_set_clip_pitch", map[string]any{"track_index": 0, "clip_index": 0, "coarse": 2}); !res.IsError {
		t.Errorf("ableton_set_clip_pitch on MIDI clip should fail")
	}
}

func TestMixDeviceRoutingSimplerEnvelopeRawHandlers(t *testing.T) {
	t.Parallel()

	returns := []any{int32(1), "A-Reverb"}
	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/track/get/output_meter_level":
				return []any{args[0], float32(0.5)}, nil
			case "/live/track/get/output_meter_left":
				return []any{args[0], float32(0.45)}, nil
			case "/live/track/get/output_meter_right":
				return []any{args[0], float32(0.55)}, nil
			case "/live/master/get/output_meter_level":
				return []any{float32(0.75)}, nil
			case "/live/master/get/output_meter_left":
				return []any{float32(0.75)}, nil
			case "/live/master/get/output_meter_right":
				return []any{float32(0.75)}, nil
			case "/live/master/device/set/parameter/value":
				return []any{"ok"}, nil
			case "/live/master/get/volume":
				return []any{float32(0.85)}, nil
			case "/live/master/get/volume_db":
				return []any{"0.0 dB", float32(0.85)}, nil
			case "/live/master/get/devices/name":
				return []any{"Limiter"}, nil
			case "/live/master/get/devices/class_name":
				return []any{"Limiter"}, nil
			case "/live/master/get/devices/type":
				return []any{int32(2)}, nil
			case "/live/master/device/get/parameters/name":
				return []any{int32(0), "Device On", "Gain"}, nil
			case "/live/master/device/get/parameters/value":
				return []any{int32(0), float32(1), float32(0.5)}, nil
			case "/live/master/device/get/parameters/min":
				return []any{int32(0), float32(0), float32(0)}, nil
			case "/live/master/device/get/parameters/max":
				return []any{int32(0), float32(1), float32(1)}, nil
			case "/live/master/device/get/parameters/value_string":
				return []any{int32(0), "On", "0.0 dB"}, nil
			case "/live/master/device/get/parameters/is_quantized":
				return []any{int32(0), true, false}, nil
			case "/live/browser/load_at_path":
				return []any{int32(-1), "loaded", "Limiter.adv", int32(0), int32(1)}, nil
			case "/live/device/get/parameters/name":
				return []any{args[0], args[1], "Device On"}, nil
			case "/live/device/get/parameters/value":
				return []any{args[0], args[1], float32(1)}, nil
			case "/live/device/get/parameters/min":
				return []any{args[0], args[1], float32(0)}, nil
			case "/live/device/get/parameters/max":
				return []any{args[0], args[1], float32(1)}, nil
			case "/live/device/get/parameters/value_string":
				return []any{args[0], args[1], "On"}, nil
			case "/live/device/get/parameters/is_quantized":
				return []any{args[0], args[1], true}, nil
			case "/live/device/set/parameter/string":
				return []any{args[0], args[1], args[2], "set", float32(0.5), "180 Hz"}, nil
			case "/live/device/delete":
				return []any{args[0], args[1], "deleted", "EQ Eight", int32(2), int32(1)}, nil
			case "/live/song/get/return_tracks":
				return returns, nil
			case "/live/device/get/available_input_routing_types":
				return []any{args[0], args[1], "ok", "Kick", "Snare"}, nil
			case "/live/device/get/input_routing_type":
				return []any{args[0], args[1], "ok", "Kick"}, nil
			case "/live/device/get/available_input_routing_channels":
				return []any{args[0], args[1], "ok", "Post FX"}, nil
			case "/live/device/get/input_routing_channel":
				return []any{args[0], args[1], "ok", "Post FX"}, nil
			case "/live/device/set/input_routing_type":
				return []any{args[0], args[1], "set", args[2]}, nil
			case "/live/device/set/input_routing_channel":
				return []any{args[0], args[1], "set", args[2]}, nil
			case "/live/device/simpler/get":
				return []any{args[0], args[1], "ok", int32(2), int32(1), int32(1), int32(4), int32(8), int32(1)}, nil
			case "/live/device/simpler/set":
				return []any{args[0], args[1], "set"}, nil
			case "/live/device/simpler/get/slices":
				return []any{args[0], args[1], "ok", int32(44100), int32(88200), int32(0), int32(22050)}, nil
			case "/live/clip/envelope/get":
				return []any{args[0], args[1], "ok", "Track Volume", float32(0), float32(0.85)}, nil
			case "/live/clip/envelope/set_steps":
				return []any{args[0], args[1], "ok", int32(1), "Track Volume"}, nil
			case "/live/clip/envelope/clear":
				return []any{args[0], args[1], "cleared", "Track Volume"}, nil
			case "/live/clip/envelope/clear_all":
				return []any{args[0], args[1], "cleared_all"}, nil
			case "/live/custom/ping":
				return []any{"pong", int32(42)}, nil
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
		sendFn: func(_ context.Context, addr string, _ ...any) error {
			if addr == "/live/song/create_return_track" {
				returns = []any{int32(2), "A-Reverb", "B-Delay"}
			}
			return nil
		},
	}
	srv := newTestMCPServer(t, stub)

	// Mix / Master tools
	if res := callMCPTool(t, srv, "ableton_get_track_meter", map[string]any{"track_index": 0}); res.IsError || !strings.Contains(res.Text, `"level":0.5`) {
		t.Errorf("ableton_get_track_meter = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_get_master_meter", nil); res.IsError || !strings.Contains(res.Text, `"level":0.75`) {
		t.Errorf("ableton_get_master_meter = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_get_master_volume", nil); res.IsError || !strings.Contains(res.Text, `"0.0 dB"`) {
		t.Errorf("ableton_get_master_volume = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_get_master_devices", nil); res.IsError || !strings.Contains(res.Text, "Limiter") {
		t.Errorf("ableton_get_master_devices = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_get_master_device_parameters", map[string]any{"device_index": 0}); res.IsError || !strings.Contains(res.Text, "Gain") {
		t.Errorf("ableton_get_master_device_parameters = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_master_device_parameter", map[string]any{"device_index": 0, "parameter_index": 1, "value": 0.5}); res.IsError {
		t.Errorf("ableton_set_master_device_parameter = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_load_on_master", map[string]any{"root_name": "Audio Effects", "item_name": "Limiter.adv"}); res.IsError || !strings.Contains(res.Text, "Limiter.adv") {
		t.Errorf("ableton_load_on_master = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_load_on_master", map[string]any{"root_name": ""}); !res.IsError {
		t.Errorf("ableton_load_on_master empty should fail")
	}

	// Device tools
	if res := callMCPTool(t, srv, "ableton_get_device_parameters", map[string]any{"track_index": 0, "device_index": 0}); res.IsError || !strings.Contains(res.Text, "Device On") {
		t.Errorf("ableton_get_device_parameters = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_device_parameter", map[string]any{"track_index": 0, "device_index": 0, "parameter_index": 0, "value": 1}); res.IsError {
		t.Errorf("ableton_set_device_parameter = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_device_parameter_string", map[string]any{"track_index": 0, "device_index": 0, "parameter_index": 1, "value": "180 Hz"}); res.IsError || !strings.Contains(res.Text, "180 Hz") {
		t.Errorf("ableton_set_device_parameter_string = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_delete_device", map[string]any{"track_index": 0, "device_index": 0}); !res.IsError || !strings.Contains(res.Text, "confirm_required") {
		t.Errorf("ableton_delete_device without confirm = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_delete_device", map[string]any{"track_index": 0, "device_index": 0, "confirm": true}); res.IsError || !strings.Contains(res.Text, "EQ Eight") {
		t.Errorf("ableton_delete_device confirmed = %+v", res)
	}

	// Routing tools
	if res := callMCPTool(t, srv, "ableton_get_return_tracks", nil); res.IsError || !strings.Contains(res.Text, "A-Reverb") {
		t.Errorf("ableton_get_return_tracks = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_create_return_track", nil); res.IsError || !strings.Contains(res.Text, "B-Delay") {
		t.Errorf("ableton_create_return_track = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_get_device_sidechain", map[string]any{"track_index": 0, "device_index": 0}); res.IsError || !strings.Contains(res.Text, "Kick") {
		t.Errorf("ableton_get_device_sidechain = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_device_sidechain", map[string]any{"track_index": 0, "device_index": 0, "routing_type": "Kick", "routing_channel": "Post FX"}); res.IsError || !strings.Contains(res.Text, "Post FX") {
		t.Errorf("ableton_set_device_sidechain = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_device_sidechain", map[string]any{"track_index": 0, "device_index": 0}); !res.IsError {
		t.Errorf("ableton_set_device_sidechain empty should fail")
	}
	if _, _, val, err := parseDeviceRoutingValue([]any{int32(0), int32(0), "ok", "Kick"}); err != nil || val != "Kick" {
		t.Errorf("parseDeviceRoutingValue = (%q, %v)", val, err)
	}

	// Simpler tools
	if res := callMCPTool(t, srv, "ableton_get_simpler", map[string]any{"track_index": 0, "device_index": 0}); res.IsError || !strings.Contains(res.Text, "slicing") {
		t.Errorf("ableton_get_simpler = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_simpler_playback_mode", map[string]any{"track_index": 0, "device_index": 0, "mode": "slicing"}); res.IsError {
		t.Errorf("ableton_set_simpler_playback_mode = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_simpler_playback_mode", map[string]any{"track_index": 0, "device_index": 0, "mode": "bad"}); !res.IsError {
		t.Errorf("ableton_set_simpler_playback_mode bad mode should fail")
	}
	if res := callMCPTool(t, srv, "ableton_set_simpler_slicing", map[string]any{"track_index": 0, "device_index": 0, "style": "beat", "beat_division": "1/4"}); res.IsError {
		t.Errorf("ableton_set_simpler_slicing = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_simpler_slicing", map[string]any{"track_index": 0, "device_index": 0}); !res.IsError {
		t.Errorf("ableton_set_simpler_slicing empty should fail")
	}
	if res := callMCPTool(t, srv, "ableton_get_simpler_slices", map[string]any{"track_index": 0, "device_index": 0}); res.IsError || !strings.Contains(res.Text, `"sample_rate":44100`) {
		t.Errorf("ableton_get_simpler_slices = %+v", res)
	}

	// Envelope tools
	if res := callMCPTool(t, srv, "ableton_get_clip_envelope", map[string]any{"track_index": 0, "clip_index": 0, "device_index": -1, "parameter_index": 0}); res.IsError || !strings.Contains(res.Text, "Track Volume") {
		t.Errorf("ableton_get_clip_envelope = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_clip_envelope_steps", map[string]any{
		"track_index": 0, "clip_index": 0, "device_index": -1, "parameter_index": 0,
		"steps": []map[string]any{{"time": 0, "duration": 1, "value": 0.5}},
	}); res.IsError || !strings.Contains(res.Text, `"steps_set":1`) {
		t.Errorf("ableton_set_clip_envelope_steps = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_set_clip_envelope_steps", map[string]any{
		"track_index": 0, "clip_index": 0, "device_index": -1, "parameter_index": 0,
		"steps": []map[string]any{},
	}); !res.IsError {
		t.Errorf("ableton_set_clip_envelope_steps empty should fail")
	}
	if res := callMCPTool(t, srv, "ableton_clear_clip_envelope", map[string]any{"track_index": 0, "clip_index": 0, "device_index": -1, "parameter_index": 0}); !res.IsError || !strings.Contains(res.Text, "confirm_required") {
		t.Errorf("ableton_clear_clip_envelope without confirm = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clear_clip_envelope", map[string]any{"track_index": 0, "clip_index": 0, "device_index": -1, "parameter_index": 0, "confirm": true}); res.IsError || !strings.Contains(res.Text, "cleared") {
		t.Errorf("ableton_clear_clip_envelope single = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clear_clip_envelope", map[string]any{"track_index": 0, "clip_index": 0, "all": true, "confirm": true}); res.IsError || !strings.Contains(res.Text, "cleared_all") {
		t.Errorf("ableton_clear_clip_envelope all = %+v", res)
	}

	// Raw OSC tool
	if res := callMCPTool(t, srv, "ableton_osc_send", map[string]any{"address": "/live/custom/ping", "args_json": `["1","true"]`, "await_reply": true, "timeout_ms": 200}); res.IsError || !strings.Contains(res.Text, "pong") {
		t.Errorf("ableton_osc_send await = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_osc_send", map[string]any{"address": "/live/custom/fire", "args": []string{"0"}}); res.IsError {
		t.Errorf("ableton_osc_send fire-and-forget = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_osc_send", map[string]any{"address": "  "}); !res.IsError {
		t.Errorf("ableton_osc_send blank address should fail")
	}
	if res := callMCPTool(t, srv, "ableton_osc_send", map[string]any{"address": "/live/x", "args_json": "{not json"}); !res.IsError || !strings.Contains(res.Text, "parse args_json") {
		t.Errorf("ableton_osc_send bad args_json = %+v", res)
	}

	if err := mapSidechainError(&live.StatusError{Code: "unsupported_device", Message: "nope"}); err == nil {
		t.Error("expected error from mapSidechainError")
	}
	stubErr := &handlerOSCStub{
		sendFn: func(_ context.Context, _ string, _ ...any) error {
			return errors.New("udp down")
		},
	}
	srvErr := newTestMCPServer(t, stubErr)
	if res := callMCPTool(t, srvErr, "ableton_osc_send", map[string]any{"address": "/live/x"}); !res.IsError || !strings.Contains(res.Text, "udp down") {
		t.Errorf("ableton_osc_send send error = %+v", res)
	}
}
