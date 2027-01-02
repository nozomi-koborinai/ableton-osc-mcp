package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/intent"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/preset"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/taste"
)

// wantToolEnums pins every enum published in tools/list, keyed by
// "<tool>.<parameter path>".
var wantToolEnums = map[string][]string{
	"ableton_snapshot.detail":           {"basic", "full"},
	"ableton_transport.action":          {"play", "stop", "stop_all_clips"},
	"ableton_track_create.kind":         {"midi", "audio", "return"},
	"ableton_track_manage.action":       {"duplicate", "duplicate_for_processing", "delete"},
	"ableton_mix_snapshot.action":       {"capture", "restore"},
	"ableton_clip_action.action":        {"fire", "stop", "duplicate", "delete"},
	"ableton_clip_envelope.action":      {"get", "set_steps", "clear", "clear_all"},
	"ableton_scene_manage.action":       {"create", "rename", "set_clip_presence"},
	"ableton_devices.action":            {"list", "delete"},
	"ableton_device_intent.action":      {"apply", "list"},
	"ableton_simpler.action":            {"get", "get_slices", "set"},
	"ableton_slice_preset.action":       {"save", "load", "list"},
	"ableton_browser_browse.action":     {"find", "list_folder"},
	"ableton_browser_load.mode":         {"item", "path", "preset"},
	"ableton_compare_ab_variation.kind": {"drum", "bass", "scene"},
	"ableton_taste.action":              {"get", "record_preference", "record_audition_choice"},
}

type publishedSchema struct {
	Type                 any                         `json:"type"`
	Enum                 []string                    `json:"enum"`
	Required             []string                    `json:"required"`
	Properties           map[string]*publishedSchema `json:"properties"`
	Items                *publishedSchema            `json:"items"`
	AdditionalProperties json.RawMessage             `json:"additionalProperties"`
}

func (s *publishedSchema) collectEnums(path string, out map[string][]string) error {
	if s.Enum != nil {
		out[path] = s.Enum
	}
	for name, prop := range s.Properties {
		if err := prop.collectEnums(path+"."+name, out); err != nil {
			return err
		}
	}
	if s.Items != nil {
		if err := s.Items.collectEnums(path+"[]", out); err != nil {
			return err
		}
	}
	if len(s.AdditionalProperties) > 0 && s.AdditionalProperties[0] == '{' {
		var values publishedSchema
		if err := json.Unmarshal(s.AdditionalProperties, &values); err != nil {
			return err
		}
		return values.collectEnums(path+"{}", out)
	}
	return nil
}

// requiredArgs fills every required parameter with a placeholder value.
func (s *publishedSchema) requiredArgs() map[string]any {
	args := map[string]any{}
	for _, name := range s.Required {
		switch s.Properties[name].Type {
		case "string":
			args[name] = "x"
		case "boolean":
			args[name] = false
		default:
			args[name] = 0
		}
	}
	return args
}

func listPublishedSchemas(t *testing.T, srv *server.MCPServer) map[string]*publishedSchema {
	t.Helper()
	body := json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	raw, err := json.Marshal(srv.HandleMessage(context.Background(), body))
	if err != nil {
		t.Fatalf("marshal tools/list: %v", err)
	}
	var env struct {
		Result struct {
			Tools []struct {
				Name        string           `json:"name"`
				InputSchema *publishedSchema `json:"inputSchema"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal tools/list: %v", err)
	}
	if len(env.Result.Tools) != wantToolCount {
		t.Fatalf("tools/list returned %d tools, want %d", len(env.Result.Tools), wantToolCount)
	}
	out := map[string]*publishedSchema{}
	for _, tl := range env.Result.Tools {
		out[tl.Name] = tl.InputSchema
	}
	return out
}

func TestPublishedEnumsMatchExpectedValues(t *testing.T) {
	got := map[string][]string{}
	for name, schema := range listPublishedSchemas(t, newTestMCPServerWithDeps(t, Deps{})) {
		if err := schema.collectEnums(name, got); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(wantToolEnums)) {
		if !slices.Equal(got[key], wantToolEnums[key]) {
			t.Errorf("%s enum = %q, want %q", key, got[key], wantToolEnums[key])
		}
	}
	for key, enum := range got {
		if _, ok := wantToolEnums[key]; !ok {
			t.Errorf("%s publishes unexpected enum %q", key, enum)
		}
	}
}

// TestHandlersAcceptEveryPublishedEnumValue catches an enum that offers a
// value its handler does not know.
func TestHandlersAcceptEveryPublishedEnumValue(t *testing.T) {
	dir := t.TempDir()
	tasteStore, err := taste.NewStore(filepath.Join(dir, "taste.json"))
	if err != nil {
		t.Fatal(err)
	}
	intentStore, err := intent.NewStore(filepath.Join(dir, "intents"))
	if err != nil {
		t.Fatal(err)
	}
	sliceStore, err := preset.NewStore(filepath.Join(dir, "slices"))
	if err != nil {
		t.Fatal(err)
	}
	stub := &handlerOSCStub{}
	deps := Deps{
		Transport:        stub,
		Live:             live.New(stub),
		TasteStore:       tasteStore,
		IntentStore:      intentStore,
		SlicePresetStore: sliceStore,
	}
	schemas := listPublishedSchemas(t, newTestMCPServerWithDeps(t, deps))

	call := func(tl mcpserver.Tool, args map[string]any) string {
		t.Helper()
		var req mcp.CallToolRequest
		req.Params.Name = tl.Name()
		req.Params.Arguments = args
		res, err := tl.Handler(context.Background(), req)
		if err != nil {
			t.Fatalf("%s: %v", tl.Name(), err)
		}
		if !res.IsError || len(res.Content) == 0 {
			return ""
		}
		text, _ := res.Content[0].(mcp.TextContent)
		return text.Text
	}

	for _, tl := range Register(deps) {
		schema := schemas[tl.Name()]
		for param, prop := range schema.Properties {
			if prop.Enum == nil {
				continue
			}
			args := schema.requiredArgs()
			args[param] = "no_such_value"
			// Every handler rejects an unknown value with "<param> must be ...".
			rejection, _, _ := strings.Cut(call(tl, args), ", got")
			if !strings.HasPrefix(rejection, param+" must be ") {
				t.Errorf("%s.%s: unexpected rejection of an unknown value: %q", tl.Name(), param, rejection)
				continue
			}
			for _, value := range prop.Enum {
				args[param] = value
				if msg := call(tl, args); strings.HasPrefix(msg, rejection) {
					t.Errorf("%s.%s: handler rejects published value %q: %s", tl.Name(), param, value, msg)
				}
			}
		}
	}
}

// mcp-go skips validation for a schema it cannot compile, so check that
// every registered tool actually enforces its schema.
func TestEveryToolEnforcesItsInputSchema(t *testing.T) {
	stub := &handlerOSCStub{}
	srv := newTestMCPServer(t, stub)
	for name := range listPublishedSchemas(t, srv) {
		res := callMCPTool(t, srv, name, map[string]any{"no_such_argument": 1})
		if !res.IsError || !strings.Contains(res.Text, "input schema validation failed") {
			t.Errorf("%s accepted an unknown argument: %+v", name, res)
		}
	}
	if len(stub.sends)+len(stub.queries) > 0 {
		t.Errorf("invalid calls reached Live: sends=%v queries=%v", stub.sends, stub.queries)
	}
}

func TestInputSchemaValidationOverMCP(t *testing.T) {
	// Stub handlers so that only schema validation decides the outcome.
	list := Register(Deps{})
	for i := range list {
		list[i].Handler = func(context.Context, mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcp.NewToolResultText("accepted"), nil
		}
	}
	srv := mcpserver.New("test", "0.0.1", list)
	initBody := json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize",` +
		`"params":{"protocolVersion":"2025-06-18","capabilities":{},` +
		`"clientInfo":{"name":"test","version":"1"}}}`)
	if resp := srv.HandleMessage(context.Background(), initBody); resp == nil {
		t.Fatal("initialize returned nil")
	}

	for _, tc := range []struct {
		tool   string
		args   string
		accept bool
	}{
		{"ableton_clip_action", `{"action":"delete","track":3,"confirm":true}`, false},
		{"ableton_clip_action", `{"action":"fire","track_index":3,"clip_index":0}`, true},
		{"ableton_transport", `{"action":"play"}`, true},
		{"ableton_transport", `{"action":"rewind"}`, false},
		{"ableton_devices", `{"action":"list","track_index":-1,"device_index":null}`, true},
		{"ableton_mixer_level", `{"track_index":-1,"value":0.85}`, true},
		{"ableton_mixer_level", `{"track_index":-2}`, false},
		{"ableton_mixer_level", `{"track_index":0,"value":1.5}`, false},
		{"ableton_diagnose", `{}`, true},
		{"ableton_reference_profiles", `{}`, true},
		{"ableton_clip_write", `{"track_index":0,"clip_index":0,"notation":"clip \"A\" bars=1 sig=4/4","rev":""}`, true},
		{"ableton_clip_envelope", `{"action":"set_steps","track_index":0,"clip_index":0,"device_index":-1,"parameter_index":0,"steps":[{"time":0,"duration":0,"value":0.5}]}`, true},
		{"ableton_mix_snapshot", `{"action":"restore","tracks":[{"track_index":0,"volume":0.85,"volume_db":"0.0 dB"}]}`, true},
		{"ableton_analyze_audio", `{"path":"/a.wav","project_tempo":999,"references":[{"name":"envy","weight":0}]}`, true},
		{"ableton_analyze_audio", `{"path":"/a.wav","project_tempo":1000}`, false},
		{"ableton_write_arrangement", `{"sections":[{"scene_index":0,"bars":64}]}`, true},
		{"ableton_write_arrangement", `{"sections":[{"scene_index":0,"bars":65}]}`, false},
		{"ableton_audition", `{"bars_per_variant":4,"variants":[{"label":"X","description":"as it is"},{"label":"C","description":"no chorus","devices":[{"track_index":5,"device_index":1,"active":false}]}]}`, true},
	} {
		t.Run(fmt.Sprintf("%s %s", tc.tool, tc.args), func(t *testing.T) {
			var args map[string]any
			if err := json.Unmarshal([]byte(tc.args), &args); err != nil {
				t.Fatal(err)
			}
			res := callMCPTool(t, srv, tc.tool, args)
			if accepted := !res.IsError && res.Text == "accepted"; accepted != tc.accept {
				t.Errorf("accepted = %v, want %v (%s)", accepted, tc.accept, res.Text)
			}
		})
	}
}
