package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/server"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/intent"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/preset"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/reference"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/taste"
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
	return newTestMCPServerWithDeps(t, Deps{
		Transport: stub,
		Live:      live.New(stub),
	})
}

func newTestMCPServerWithDeps(t *testing.T, deps Deps) *server.MCPServer {
	t.Helper()
	srv := mcpserver.New("test", "0.0.1", Register(deps), mcpserver.WithResources(RegisterResources(deps)))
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

func TestDiagnoseSongAndTransportHandlers(t *testing.T) {
	t.Parallel()

	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, _ ...any) ([]any, error) {
			switch addr {
			case "/live/test":
				return []any{"ok"}, nil
			case "/live/song/get/tempo":
				return []any{float32(124.5)}, nil
			case "/live/song/get/is_playing":
				return []any{false}, nil
			case "/live/song/get/session_record":
				return []any{true}, nil
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
	}
	srv := newTestMCPServer(t, stub)

	if res := callMCPTool(t, srv, "ableton_diagnose", map[string]any{"quick": true}); res.IsError || !strings.Contains(res.Text, `"connected":true`) || !strings.Contains(res.Text, `"ready":true`) {
		t.Errorf("ableton_diagnose quick = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_song", nil); res.IsError || !strings.Contains(res.Text, `124.5`) || !strings.Contains(res.Text, `"session_record":true`) {
		t.Errorf("ableton_song read = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_song", map[string]any{
		"tempo_bpm": 124.5, "root_note": 2, "scale_name": "Dorian", "metronome": true, "session_record": false,
	}); res.IsError || !strings.Contains(res.Text, `"Dorian"`) || !strings.Contains(res.Text, `"metronome":true`) {
		t.Errorf("ableton_song write = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_song", map[string]any{"root_note": 15, "scale_name": "Major"}); !res.IsError {
		t.Errorf("ableton_song invalid root should fail")
	}
	if res := callMCPTool(t, srv, "ableton_song", map[string]any{"root_note": 0, "scale_name": "  "}); !res.IsError {
		t.Errorf("ableton_song blank scale should fail")
	}
	if res := callMCPTool(t, srv, "ableton_song", map[string]any{"tempo_bpm": 0}); !res.IsError {
		t.Errorf("ableton_song tempo 0 should fail")
	}

	if res := callMCPTool(t, srv, "ableton_transport", map[string]any{"action": "play"}); res.IsError || !strings.Contains(res.Text, `"is_playing":true`) {
		t.Errorf("ableton_transport play = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_transport", map[string]any{"action": "stop"}); res.IsError || !strings.Contains(res.Text, `"is_playing":false`) {
		t.Errorf("ableton_transport stop = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_transport", map[string]any{"action": "stop_all_clips"}); res.IsError || !strings.Contains(res.Text, `"stopped_all":true`) {
		t.Errorf("ableton_transport stop_all_clips = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_transport", map[string]any{"action": "bogus"}); !res.IsError {
		t.Errorf("ableton_transport bogus should fail")
	}
}

func TestSnapshotTrackSceneAndClipActionHandlers(t *testing.T) {
	t.Parallel()

	numTracks := int32(2)
	hasClip := true
	returns := []any{int32(1), "A-Reverb"}
	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/song/get/tempo":
				return []any{float32(120)}, nil
			case "/live/song/get/is_playing":
				return []any{false}, nil
			case "/live/song/get/scenes/name":
				return []any{"Intro", "Hook"}, nil
			case "/live/song/get/track_names":
				if len(args) == 2 {
					return []any{"Bass"}, nil
				}
				return []any{"Drums", "Bass"}, nil
			case "/live/song/get/num_tracks":
				return []any{numTracks}, nil
			case "/live/song/get/return_tracks":
				return returns, nil
			case "/live/track/get/name":
				return []any{args[0], "Drums"}, nil
			case "/live/track/get/input_routing_type":
				return []any{args[0], "Ext. In"}, nil
			case "/live/track/get/available_input_routing_types":
				return []any{args[0], "Ext. In", "Resampling"}, nil
			case "/live/track/get/devices/name":
				return []any{args[0], "EQ Eight"}, nil
			case "/live/track/get/devices/class_name":
				return []any{args[0], "Eq8"}, nil
			case "/live/track/get/devices/type":
				return []any{args[0], int32(2)}, nil
			case "/live/clip_slot/get/has_clip":
				return []any{args[0], args[1], hasClip}, nil
			case "/live/clip/get/name":
				return []any{args[0], args[1], "Main Beat"}, nil
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
		sendFn: func(_ context.Context, addr string, _ ...any) error {
			switch addr {
			case "/live/song/create_midi_track", "/live/song/create_audio_track", "/live/song/duplicate_track":
				numTracks++
			case "/live/song/delete_track":
				numTracks--
			case "/live/song/create_return_track":
				returns = []any{int32(2), "A-Reverb", "B-Delay"}
			case "/live/clip_slot/delete_clip":
				hasClip = false
			}
			return nil
		},
	}
	srv := newTestMCPServer(t, stub)

	// Snapshot basic & range
	if res := callMCPTool(t, srv, "ableton_snapshot", nil); res.IsError || !strings.Contains(res.Text, `"Drums"`) || !strings.Contains(res.Text, `"A-Reverb"`) {
		t.Errorf("ableton_snapshot basic = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_snapshot", map[string]any{"track_index_min": 1, "track_index_max": 2}); res.IsError || !strings.Contains(res.Text, `"Bass"`) {
		t.Errorf("ableton_snapshot range = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_snapshot", map[string]any{"track_index_min": 1}); !res.IsError {
		t.Errorf("ableton_snapshot half range should fail")
	}

	// Track create (midi, audio, return)
	if res := callMCPTool(t, srv, "ableton_track_create", map[string]any{"kind": "midi", "name": "Lead"}); res.IsError || !strings.Contains(res.Text, `"num_tracks":3`) {
		t.Errorf("ableton_track_create midi = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_track_create", map[string]any{"kind": "audio"}); res.IsError || !strings.Contains(res.Text, `"num_tracks":4`) {
		t.Errorf("ableton_track_create audio = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_track_create", map[string]any{"kind": "return"}); res.IsError || !strings.Contains(res.Text, "B-Delay") {
		t.Errorf("ableton_track_create return = %+v", res)
	}

	// Track state read + batch write
	if res := callMCPTool(t, srv, "ableton_track_state", map[string]any{"track_index": 0}); res.IsError || !strings.Contains(res.Text, "Resampling") {
		t.Errorf("ableton_track_state read = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_track_state", map[string]any{
		"track_index": 0, "name": "Kick", "mute": true, "solo": false, "arm": true, "monitoring": 1, "input_routing": "Resampling",
	}); res.IsError || !strings.Contains(res.Text, `"name":"Kick"`) {
		t.Errorf("ableton_track_state write = %+v", res)
	}

	// Track manage duplicate + delete preview + confirmed delete
	if res := callMCPTool(t, srv, "ableton_track_manage", map[string]any{"action": "duplicate", "track_index": 0, "name": "Drums Copy"}); res.IsError || !strings.Contains(res.Text, `"Drums Copy"`) {
		t.Errorf("ableton_track_manage duplicate = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_track_manage", map[string]any{"action": "delete", "track_index": 0}); !res.IsError || !strings.Contains(res.Text, "confirm_required") {
		t.Errorf("ableton_track_manage delete preview = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_track_manage", map[string]any{"action": "delete", "track_index": 0, "confirm": true}); res.IsError || !strings.Contains(res.Text, `"tracks_after":4`) {
		t.Errorf("ableton_track_manage delete confirmed = %+v", res)
	}

	// Scene fire & rename
	if res := callMCPTool(t, srv, "ableton_scene_fire", map[string]any{"scene_index": 0}); res.IsError || !strings.Contains(res.Text, `"fired":true`) {
		t.Errorf("ableton_scene_fire = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_scene_manage", map[string]any{"action": "rename", "scene_index": 0, "name": "Drop"}); res.IsError || !strings.Contains(res.Text, `"Drop"`) {
		t.Errorf("ableton_scene_manage rename = %+v", res)
	}

	// Clip actions (fire, stop, duplicate, delete preview, confirmed delete)
	if res := callMCPTool(t, srv, "ableton_clip_action", map[string]any{"action": "fire", "track_index": 0, "clip_index": 1}); res.IsError {
		t.Errorf("ableton_clip_action fire = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_action", map[string]any{"action": "stop", "track_index": 0, "clip_index": 1}); res.IsError {
		t.Errorf("ableton_clip_action stop = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_action", map[string]any{"action": "duplicate", "track_index": 0, "clip_index": 0, "target_clip_index": 1, "target_track_index": 1, "confirm": true}); res.IsError {
		t.Errorf("ableton_clip_action duplicate = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_action", map[string]any{"action": "delete", "track_index": 0, "clip_index": 0}); !res.IsError || !strings.Contains(res.Text, "Main Beat") {
		t.Errorf("ableton_clip_action delete preview should include clip name: %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_action", map[string]any{"action": "delete", "track_index": 0, "clip_index": 0, "confirm": true}); res.IsError || !strings.Contains(res.Text, `"deleted":true`) {
		t.Errorf("ableton_clip_action delete confirmed = %+v", res)
	}
}

func TestClipPropertiesAndExtractHandlers(t *testing.T) {
	t.Parallel()

	isAudio := true
	slotOccupied := false
	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/song/get/tempo":
				return []any{float32(124)}, nil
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

	if res := callMCPTool(t, srv, "ableton_clip_properties", map[string]any{"track_index": 0, "clip_index": 0}); res.IsError || !strings.Contains(res.Text, "Complex Pro") {
		t.Errorf("ableton_clip_properties read = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_properties", map[string]any{
		"track_index": 0, "clip_index": 0,
		"pitch_coarse": -2, "pitch_fine": 10,
		"warping": true, "warp_mode": "Complex Pro",
		"start_marker": 2, "end_marker": 6, "loop_start": 2, "loop_end": 6,
	}); res.IsError || !strings.Contains(res.Text, `"pitch_coarse":-2`) || !strings.Contains(res.Text, `"end_marker":6`) {
		t.Errorf("ableton_clip_properties patch = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_properties", map[string]any{
		"track_index": 0, "clip_index": 0, "match_tempo": true, "fire": true,
	}); res.IsError || !strings.Contains(res.Text, `"fired":true`) {
		t.Errorf("ableton_clip_properties match_tempo = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_properties", map[string]any{
		"track_index": 0, "clip_index": 0, "fire": true,
	}); res.IsError || !strings.Contains(res.Text, `"fired":true`) {
		t.Errorf("ableton_clip_properties fire-only = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_properties", map[string]any{"track_index": 0, "clip_index": 0, "pitch_coarse": 99}); !res.IsError {
		t.Errorf("ableton_clip_properties out of range pitch should fail")
	}
	if res := callMCPTool(t, srv, "ableton_clip_properties", map[string]any{"track_index": 0, "clip_index": 0, "warp_mode": "Bogus"}); !res.IsError {
		t.Errorf("ableton_clip_properties bogus warp_mode should fail")
	}
	if res := callMCPTool(t, srv, "ableton_clip_extract_region", map[string]any{
		"track_index": 0, "source_clip_index": 0, "target_clip_index": 1,
		"start_beats": 2, "end_beats": 6, "name": "Chop 1",
	}); res.IsError || !strings.Contains(res.Text, `"name":"Chop 1"`) {
		t.Errorf("ableton_clip_extract_region = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_extract_region", map[string]any{
		"track_index": 0, "source_clip_index": 0, "target_clip_index": 0,
		"start_beats": 2, "end_beats": 6,
	}); !res.IsError {
		t.Errorf("ableton_clip_extract_region same slot should fail")
	}

	isAudio = false
	if res := callMCPTool(t, srv, "ableton_clip_properties", map[string]any{"track_index": 0, "clip_index": 0, "pitch_coarse": 2}); !res.IsError {
		t.Errorf("ableton_clip_properties pitch on MIDI clip should fail")
	}
}

func TestUnifiedMixerDevicesBrowserSimplerEnvelopeAndStoresHandlers(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	tasteStore, _ := taste.NewStore(filepath.Join(dir, "taste.json"))
	refStore, _ := reference.NewStore(filepath.Join(dir, "refs.json"))
	intentStore, _ := intent.NewStore(filepath.Join(dir, "intents"))
	sliceStore, _ := preset.NewStore(filepath.Join(dir, "slices"))

	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/track/get/volume":
				return []any{args[0], float32(0.85)}, nil
			case "/live/track/get/volume_db":
				return []any{args[0], "0.0 dB", float32(0.85)}, nil
			case "/live/track/get/send":
				return []any{args[0], args[1], float32(0.5)}, nil
			case "/live/track/get/send_db":
				return []any{args[0], args[1], "-12.0 dB", float32(0.5)}, nil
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
			case "/live/track/get/devices/name":
				return []any{args[0], "EQ Eight"}, nil
			case "/live/track/get/devices/class_name":
				return []any{args[0], "Eq8"}, nil
			case "/live/track/get/devices/type":
				return []any{args[0], int32(2)}, nil
			case "/live/browser/find":
				return []any{"Drums/Street Kit.adg"}, nil
			case "/live/browser/list":
				return []any{"Drums", int32(0), int32(1)}, nil
			case "/live/browser/load_item":
				return []any{args[0], "loaded", args[1], int32(0), int32(1)}, nil
			case "/live/browser/load_at_path":
				return []any{args[0], "loaded", "Limiter.adv", int32(0), int32(1)}, nil
			case "/live/browser/load_preset":
				return []any{args[0], args[1], "loaded", args[2]}, nil
			case "/live/device/get/parameters/name":
				return []any{args[0], args[1], "Device On", "Frequency"}, nil
			case "/live/device/get/parameters/value":
				return []any{args[0], args[1], float32(1), float32(0.5)}, nil
			case "/live/device/get/parameters/min":
				return []any{args[0], args[1], float32(0), float32(0)}, nil
			case "/live/device/get/parameters/max":
				return []any{args[0], args[1], float32(1), float32(1)}, nil
			case "/live/device/get/parameters/value_string":
				return []any{args[0], args[1], "On", "180 Hz"}, nil
			case "/live/device/get/parameters/is_quantized":
				return []any{args[0], args[1], true, false}, nil
			case "/live/device/set/parameter/string":
				return []any{args[0], args[1], args[2], "set", float32(0.5), "180 Hz"}, nil
			case "/live/device/delete":
				return []any{args[0], args[1], "deleted", "EQ Eight", int32(2), int32(1)}, nil
			case "/live/song/get/return_tracks":
				return []any{int32(1), "A-Reverb"}, nil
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
			case "/live/device/simpler/set/slices":
				return []any{args[0], args[1], "ok", int32(2)}, nil
			case "/live/browser/list_folder":
				return []any{"roots", "Drums|loadable=False|folder=True"}, nil
			case "/live/track/load/browser_item":
				return []any{args[0], "loaded", "Street Kit", int32(0), int32(1)}, nil
			case "/live/device/load/preset":
				return []any{args[0], args[1], "loaded", "Warm"}, nil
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
	}

	srv := newTestMCPServerWithDeps(t, Deps{
		Transport:        stub,
		Live:             live.New(stub),
		TasteStore:       tasteStore,
		ReferenceStore:   refStore,
		IntentStore:      intentStore,
		SlicePresetStore: sliceStore,
	})

	// Unified Track/Master meters & mixer levels
	if res := callMCPTool(t, srv, "ableton_meter", map[string]any{"track_index": 0}); res.IsError || !strings.Contains(res.Text, `"level":0.5`) {
		t.Errorf("ableton_meter track = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_meter", map[string]any{"track_index": -1}); res.IsError || !strings.Contains(res.Text, `"level":0.75`) {
		t.Errorf("ableton_meter master = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_mixer_level", map[string]any{"track_index": 0}); res.IsError || !strings.Contains(res.Text, `"A-Reverb"`) || !strings.Contains(res.Text, `"-12.0 dB"`) {
		t.Errorf("ableton_mixer_level read track = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_mixer_level", map[string]any{"track_index": -1}); res.IsError || !strings.Contains(res.Text, `"0.0 dB"`) {
		t.Errorf("ableton_mixer_level read master = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_mixer_level", map[string]any{"track_index": -1, "send_index": 0}); !res.IsError {
		t.Errorf("ableton_mixer_level master send should fail")
	}

	// Unified Track/Master devices & params
	if res := callMCPTool(t, srv, "ableton_devices", map[string]any{"action": "list", "track_index": 0}); res.IsError || !strings.Contains(res.Text, "EQ Eight") {
		t.Errorf("ableton_devices list track = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_devices", map[string]any{"action": "list", "track_index": -1}); res.IsError || !strings.Contains(res.Text, "Limiter") {
		t.Errorf("ableton_devices list master = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_devices", map[string]any{"action": "delete", "track_index": 0, "device_index": 0}); !res.IsError || !strings.Contains(res.Text, "confirm_required") || !strings.Contains(res.Text, "EQ Eight") {
		t.Errorf("ableton_devices delete preview = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_devices", map[string]any{"action": "delete", "track_index": 0, "device_index": 0, "confirm": true}); res.IsError || !strings.Contains(res.Text, "EQ Eight") {
		t.Errorf("ableton_devices delete confirmed = %+v", res)
	}

	if res := callMCPTool(t, srv, "ableton_device_params", map[string]any{"track_index": -1, "device_index": 0}); res.IsError || !strings.Contains(res.Text, "Gain") {
		t.Errorf("ableton_device_params list master = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_device_params", map[string]any{"track_index": -1, "device_index": 0, "parameter_index": 1, "value": 0.5}); res.IsError {
		t.Errorf("ableton_device_params set master = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_device_params", map[string]any{"track_index": 0, "device_index": 0, "parameter_index": 1, "display_value": "180 Hz"}); res.IsError || !strings.Contains(res.Text, "180 Hz") {
		t.Errorf("ableton_device_params set string = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_device_params", map[string]any{"track_index": -1, "device_index": 0, "parameter_index": 1, "display_value": "0 dB"}); !res.IsError {
		t.Errorf("ableton_device_params display_value on master should fail")
	}

	// Sidechain read & write
	if res := callMCPTool(t, srv, "ableton_device_sidechain", map[string]any{"track_index": 0, "device_index": 0}); res.IsError || !strings.Contains(res.Text, "Kick") {
		t.Errorf("ableton_device_sidechain read = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_device_sidechain", map[string]any{"track_index": 0, "device_index": 0, "routing_type": "Kick", "routing_channel": "Post FX"}); res.IsError || !strings.Contains(res.Text, "Post FX") {
		t.Errorf("ableton_device_sidechain write = %+v", res)
	}

	// Device intent apply+save & list
	if res := callMCPTool(t, srv, "ableton_device_intent", map[string]any{
		"action": "apply", "track_index": 0, "device_index": 0, "name": "hp_180",
		"settings": []map[string]any{{"param": "Frequency", "value": "180 Hz"}},
	}); res.IsError || !strings.Contains(res.Text, `"applied":1`) {
		t.Errorf("ableton_device_intent apply = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_device_intent", map[string]any{"action": "list"}); res.IsError || !strings.Contains(res.Text, "hp_180") {
		t.Errorf("ableton_device_intent list = %+v", res)
	}

	// Simpler & slice presets
	if res := callMCPTool(t, srv, "ableton_simpler", map[string]any{"action": "get", "track_index": 0, "device_index": 0}); res.IsError || !strings.Contains(res.Text, "slicing") {
		t.Errorf("ableton_simpler get = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_simpler", map[string]any{"action": "get_slices", "track_index": 0, "device_index": 0}); res.IsError || !strings.Contains(res.Text, `"sample_rate":44100`) {
		t.Errorf("ableton_simpler get_slices = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_simpler", map[string]any{"action": "set", "track_index": 0, "device_index": 0, "playback_mode": "slicing", "slicing_style": "beat", "beat_division": "1/8"}); res.IsError {
		t.Errorf("ableton_simpler set = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_slice_preset", map[string]any{"action": "save", "track_index": 0, "device_index": 0, "name": "break1"}); res.IsError || !strings.Contains(res.Text, `"num_slices":2`) {
		t.Errorf("ableton_slice_preset save = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_slice_preset", map[string]any{"action": "list"}); res.IsError || !strings.Contains(res.Text, "break1") {
		t.Errorf("ableton_slice_preset list = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_slice_preset", map[string]any{"action": "load", "track_index": 0, "device_index": 0, "name": "break1"}); res.IsError {
		t.Errorf("ableton_slice_preset load = %+v", res)
	}

	// Browser browse & load (including Master via track_index=-1)
	if res := callMCPTool(t, srv, "ableton_browser_browse", map[string]any{"action": "find", "query": "Street"}); res.IsError || !strings.Contains(res.Text, "Street Kit") {
		t.Errorf("ableton_browser_browse find = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_browser_browse", map[string]any{"action": "list_folder"}); res.IsError || !strings.Contains(res.Text, "Drums") {
		t.Errorf("ableton_browser_browse list_folder = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_browser_load", map[string]any{"mode": "item", "track_index": 0, "item_name": "Street Kit"}); res.IsError || !strings.Contains(res.Text, `"loaded"`) {
		t.Errorf("ableton_browser_load item = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_browser_load", map[string]any{"mode": "path", "track_index": -1, "root_name": "Audio Effects", "item_name": "Limiter.adv"}); res.IsError || !strings.Contains(res.Text, "Limiter.adv") {
		t.Errorf("ableton_browser_load master path = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_browser_load", map[string]any{"mode": "preset", "track_index": 0, "device_index": 0, "preset_name": "Warm"}); res.IsError || !strings.Contains(res.Text, "Warm") {
		t.Errorf("ableton_browser_load preset = %+v", res)
	}

	// Envelopes
	if res := callMCPTool(t, srv, "ableton_clip_envelope", map[string]any{"action": "get", "track_index": 0, "clip_index": 0}); !res.IsError || !strings.Contains(res.Text, "device_index is required") {
		t.Errorf("ableton_clip_envelope get without device_index should fail: %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_envelope", map[string]any{"action": "clear", "track_index": 0, "clip_index": 0, "device_index": -1}); !res.IsError || !strings.Contains(res.Text, "parameter_index is required") {
		t.Errorf("ableton_clip_envelope clear without parameter_index should fail: %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_envelope", map[string]any{"action": "get", "track_index": 0, "clip_index": 0, "device_index": -1, "parameter_index": 0}); res.IsError || !strings.Contains(res.Text, "Track Volume") {
		t.Errorf("ableton_clip_envelope get = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_envelope", map[string]any{
		"action": "set_steps", "track_index": 0, "clip_index": 0, "device_index": -1, "parameter_index": 0,
		"steps": []map[string]any{{"time": 0, "duration": 1, "value": 0.8}},
	}); res.IsError || !strings.Contains(res.Text, `"steps_set":1`) {
		t.Errorf("ableton_clip_envelope set_steps = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_envelope", map[string]any{"action": "clear", "track_index": 0, "clip_index": 0, "device_index": -1, "parameter_index": 0}); !res.IsError || !strings.Contains(res.Text, "confirm_required") {
		t.Errorf("ableton_clip_envelope clear without confirm = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_clip_envelope", map[string]any{"action": "clear_all", "track_index": 0, "clip_index": 0, "confirm": true}); res.IsError || !strings.Contains(res.Text, "cleared_all") {
		t.Errorf("ableton_clip_envelope clear_all = %+v", res)
	}

	// Taste & reference profiles
	if res := callMCPTool(t, srv, "ableton_taste", map[string]any{"action": "record_preference", "instrument": "drum", "variation": "groove", "preferred": "variation"}); res.IsError || !strings.Contains(res.Text, `"preferences_recorded":1`) {
		t.Errorf("ableton_taste record_preference = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_taste", map[string]any{"action": "get"}); res.IsError || !strings.Contains(res.Text, `"preferences_recorded":1`) {
		t.Errorf("ableton_taste get = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_reference_profiles", nil); res.IsError || !strings.Contains(res.Text, `"profiles":[]`) {
		t.Errorf("ableton_reference_profiles = %+v", res)
	}

	// Raw OSC
	if res := callMCPTool(t, srv, "ableton_osc_send", map[string]any{"address": "/live/custom/ping", "await_reply": true, "args_json": `["1","2.5","true"]`}); res.IsError || !strings.Contains(res.Text, "pong") {
		t.Errorf("ableton_osc_send await = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_osc_send", map[string]any{"address": "/live/custom/fire"}); res.IsError {
		t.Errorf("ableton_osc_send fire = %+v", res)
	}
	if res := callMCPTool(t, srv, "ableton_osc_send", map[string]any{"address": "  "}); !res.IsError {
		t.Errorf("ableton_osc_send empty address should fail")
	}
	if res := callMCPTool(t, srv, "ableton_osc_send", map[string]any{"address": "/live/x", "args_json": "not json"}); !res.IsError {
		t.Errorf("ableton_osc_send bad args_json should fail")
	}
}

func TestHandlersPropagateOSCErrors(t *testing.T) {
	t.Parallel()

	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, _ string, _ ...any) ([]any, error) {
			return nil, errors.New("timeout")
		},
		sendFn: func(_ context.Context, _ string, _ ...any) error {
			return errors.New("send failed")
		},
	}
	srv := newTestMCPServer(t, stub)

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{"ableton_song", nil},
		{"ableton_transport", map[string]any{"action": "play"}},
		{"ableton_snapshot", nil},
		{"ableton_meter", map[string]any{"track_index": 0}},
		{"ableton_meter", map[string]any{"track_index": -1}},
		{"ableton_devices", map[string]any{"action": "list", "track_index": -1}},
		{"ableton_clip_properties", map[string]any{"track_index": 0, "clip_index": 0}},
	} {
		if res := callMCPTool(t, srv, tc.tool, tc.args); !res.IsError {
			t.Errorf("%s should fail on OSC error", tc.tool)
		}
	}
}
