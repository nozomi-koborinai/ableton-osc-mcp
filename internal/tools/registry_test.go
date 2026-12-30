package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/intent"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/preset"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/reference"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/taste"
)

const (
	wantToolCount     = 42
	wantResourceCount = 5
)

func TestRegisterReturnsUniqueClassifiedTools(t *testing.T) {
	list := Register(Deps{})

	if len(list) == 0 {
		t.Fatal("Register returned no tools")
	}

	seen := map[string]bool{}
	for _, tl := range list {
		name := tl.Name()
		if seen[name] {
			t.Errorf("duplicate tool name: %s", name)
		}
		seen[name] = true
		if !tl.Annotations.IsClassified() {
			t.Errorf("tool %s does not declare explicit MCP annotations", name)
		}
	}

	if len(seen) != wantToolCount {
		t.Errorf("tool count = %d, want %d", len(seen), wantToolCount)
	}
}

func TestRegisterResourcesReturnsUniqueResources(t *testing.T) {
	list := RegisterResources(Deps{})
	seen := map[string]bool{}
	for _, r := range list {
		uri := r.URI()
		if seen[uri] {
			t.Errorf("duplicate resource URI: %s", uri)
		}
		seen[uri] = true
		if strings.TrimSpace(r.Definition.Name) == "" || strings.TrimSpace(r.Definition.Description) == "" {
			t.Errorf("resource %s missing name or description", uri)
		}
	}
	if len(seen) != wantResourceCount {
		t.Errorf("resource count = %d, want %d", len(seen), wantResourceCount)
	}
}

func TestKeyToolAnnotationInvariants(t *testing.T) {
	byName := map[string]mcpserver.Tool{}
	for _, tl := range Register(Deps{}) {
		byName[tl.Name()] = tl
	}

	// ableton_analyze_audio can save references to disk, so it must be Idempotent and not ReadOnly.
	analyzeAnn := byName["ableton_analyze_audio"].Definition.Annotations
	if analyzeAnn.ReadOnlyHint == nil || *analyzeAnn.ReadOnlyHint {
		t.Error("ableton_analyze_audio must not be readOnly: save_reference_as writes to disk")
	}
	if analyzeAnn.DestructiveHint == nil || *analyzeAnn.DestructiveHint {
		t.Error("ableton_analyze_audio should not be destructive")
	}
	if analyzeAnn.IdempotentHint == nil || !*analyzeAnn.IdempotentHint {
		t.Error("ableton_analyze_audio should be idempotent")
	}

	// ableton_diagnose only runs read-only probes.
	diagAnn := byName["ableton_diagnose"].Definition.Annotations
	if diagAnn.ReadOnlyHint == nil || !*diagAnn.ReadOnlyHint {
		t.Error("ableton_diagnose should be readOnly")
	}

	// ableton_reference_profiles is strictly read-only.
	refAnn := byName["ableton_reference_profiles"].Definition.Annotations
	if refAnn.ReadOnlyHint == nil || !*refAnn.ReadOnlyHint {
		t.Error("ableton_reference_profiles should be readOnly")
	}

	// ableton_chop_draft is pure computation with no external/world side effects.
	chopAnn := byName["ableton_chop_draft"].Definition.Annotations
	if chopAnn.ReadOnlyHint == nil || !*chopAnn.ReadOnlyHint {
		t.Error("ableton_chop_draft should be readOnly")
	}
	if chopAnn.OpenWorldHint == nil || *chopAnn.OpenWorldHint {
		t.Error("ableton_chop_draft should set openWorldHint=false")
	}
}

func TestEveryInputParameterHasCleanDescription(t *testing.T) {
	var checkProps func(toolName, path string, schema map[string]any)
	checkProps = func(toolName, path string, schema map[string]any) {
		props, _ := schema["properties"].(map[string]any)
		for propName, rawProp := range props {
			prop, _ := rawProp.(map[string]any)
			fullName := propName
			if path != "" {
				fullName = path + "." + propName
			}
			desc, _ := prop["description"].(string)
			if strings.TrimSpace(desc) == "" {
				t.Errorf("tool %s parameter %q has no description", toolName, fullName)
			}
			if strings.HasPrefix(desc, "description=") {
				t.Errorf("tool %s parameter %q still has legacy description= prefix: %q", toolName, fullName, desc)
			}
			if strings.Contains(desc, `\,`) {
				t.Errorf("tool %s parameter %q still has escaped comma: %q", toolName, fullName, desc)
			}
			checkProps(toolName, fullName, prop)
			if items, ok := prop["items"].(map[string]any); ok {
				checkProps(toolName, fullName+"[]", items)
			}
		}
	}

	for _, tl := range Register(Deps{}) {
		var schema map[string]any
		if err := json.Unmarshal(tl.Definition.RawInputSchema, &schema); err != nil {
			t.Fatalf("%s: unmarshal input schema: %v", tl.Name(), err)
		}
		checkProps(tl.Name(), "", schema)
	}
}

func TestServerExposesFullSchemasAnnotationsAndResources(t *testing.T) {
	deps := Deps{}
	s := mcpserver.New("test", "0.0.1", Register(deps), mcpserver.WithResources(RegisterResources(deps)))

	initBody := json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize",` +
		`"params":{"protocolVersion":"2025-06-18","capabilities":{},` +
		`"clientInfo":{"name":"probe","version":"1"}}}`)
	if resp := s.HandleMessage(context.Background(), initBody); resp == nil {
		t.Fatal("initialize returned no response")
	}

	listBody := json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	raw, err := json.Marshal(s.HandleMessage(context.Background(), listBody))
	if err != nil {
		t.Fatalf("marshal tools/list response: %v", err)
	}
	payload := string(raw)

	var envelope struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("unmarshal response: %v (raw=%.400s)", err, payload)
	}
	if envelope.Error != nil {
		t.Fatalf("tools/list error: %s", envelope.Error.Message)
	}

	list := envelope.Result.Tools
	if len(list) != wantToolCount {
		t.Fatalf("tools/list returned %d tools, want %d", len(list), wantToolCount)
	}

	if !strings.Contains(payload, "Set song scale root note pitch class") {
		t.Error("parameter descriptions are missing from tools/list")
	}
	if !strings.Contains(payload, `"minimum"`) {
		t.Error("numeric constraints are missing from tools/list")
	}
	if !strings.Contains(payload, `"enum"`) {
		t.Error("enum constraints are missing from tools/list")
	}
	if !strings.Contains(payload, `"required"`) {
		t.Error("required lists are missing from tools/list")
	}
	if strings.Contains(payload, `"outputSchema"`) {
		t.Error("output schema must not be exposed")
	}

	var readOnly, destructive int
	for _, tl := range list {
		ann, _ := tl["annotations"].(map[string]any)
		if b, _ := ann["readOnlyHint"].(bool); b {
			readOnly++
		}
		if b, _ := ann["destructiveHint"].(bool); b {
			destructive++
		}
	}
	if readOnly != 9 {
		t.Errorf("readOnly tools = %d, want 9", readOnly)
	}
	if destructive != 8 {
		t.Errorf("destructive tools = %d, want 8", destructive)
	}

	resListBody := json.RawMessage(`{"jsonrpc":"2.0","id":3,"method":"resources/list","params":{}}`)
	resRaw, err := json.Marshal(s.HandleMessage(context.Background(), resListBody))
	if err != nil {
		t.Fatalf("marshal resources/list: %v", err)
	}
	var resEnv struct {
		Result struct {
			Resources []map[string]any `json:"resources"`
		} `json:"result"`
	}
	if err := json.Unmarshal(resRaw, &resEnv); err != nil {
		t.Fatalf("unmarshal resources/list: %v", err)
	}
	if len(resEnv.Result.Resources) != wantResourceCount {
		t.Fatalf("resources/list returned %d resources, want %d", len(resEnv.Result.Resources), wantResourceCount)
	}
}

func TestActionableErrorReturnedAsStructuredJSONOverMCP(t *testing.T) {
	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, _ ...any) ([]any, error) {
			switch addr {
			case "/live/song/get/num_tracks":
				return []any{int32(3)}, nil
			case "/live/track/get/name":
				return []any{int32(0), "Drums"}, nil
			case "/live/track/get/devices/name":
				return []any{int32(0), "Drum Rack", "EQ Eight"}, nil
			default:
				return nil, nil
			}
		},
	}
	srv := newTestMCPServer(t, stub)

	res := callMCPTool(t, srv, "ableton_track_manage", map[string]any{
		"action":      "delete",
		"track_index": 0,
	})
	if !res.IsError {
		t.Fatalf("expected isError=true preview, got %+v", res)
	}

	var payload mcpserver.ErrorPayload
	if err := json.Unmarshal([]byte(res.Text), &payload); err != nil {
		t.Fatalf("expected structured JSON error payload, got %q: %v", res.Text, err)
	}
	if payload.Code != "confirm_required" {
		t.Errorf("code = %q, want confirm_required", payload.Code)
	}
	if !strings.Contains(payload.Message, "Drums") || !strings.Contains(payload.Message, "EQ Eight") {
		t.Errorf("preview message missing track/device details: %q", payload.Message)
	}
	if !strings.Contains(payload.NextStep, "confirm=true") {
		t.Errorf("next_step = %q, want confirm=true hint", payload.NextStep)
	}
}

func TestResourcesReadEndToEnd(t *testing.T) {
	dir := t.TempDir()
	tasteStore, err := taste.NewStore(filepath.Join(dir, "taste.json"))
	if err != nil {
		t.Fatalf("taste store: %v", err)
	}
	refStore, err := reference.NewStore(filepath.Join(dir, "refs.json"))
	if err != nil {
		t.Fatalf("ref store: %v", err)
	}
	intentStore, err := intent.NewStore(filepath.Join(dir, "intents"))
	if err != nil {
		t.Fatalf("intent store: %v", err)
	}
	sliceStore, err := preset.NewStore(filepath.Join(dir, "slices"))
	if err != nil {
		t.Fatalf("slice store: %v", err)
	}

	stub := &handlerOSCStub{
		queryFn: func(_ context.Context, addr string, _ ...any) ([]any, error) {
			switch addr {
			case "/live/song/get/tempo":
				return []any{float32(128.0)}, nil
			case "/live/song/get/is_playing":
				return []any{true}, nil
			case "/live/song/get/scenes/name":
				return []any{"Intro", "Hook"}, nil
			case "/live/song/get/num_tracks":
				return []any{int32(1)}, nil
			case "/live/song/get/return_tracks":
				return []any{int32(1), "A-Reverb"}, nil
			case "/live/song/get/track_data":
				return []any{"Drums", false, false, int32(0), true, false}, nil
			case "/live/track/get/devices/name":
				return []any{int32(0), "Drum Rack"}, nil
			case "/live/track/get/devices/class_name":
				return []any{int32(0), "DrumGroupDevice"}, nil
			case "/live/song/get/tracks/volume_db":
				return []any{int32(1), "-3.0 dB", float32(0.75)}, nil
			default:
				return nil, nil
			}
		},
	}

	deps := Deps{
		Transport:        stub,
		Live:             live.New(stub),
		TasteStore:       tasteStore,
		ReferenceStore:   refStore,
		IntentStore:      intentStore,
		SlicePresetStore: sliceStore,
	}
	srv := mcpserver.New("test", "0.0.1", Register(deps), mcpserver.WithResources(RegisterResources(deps)))
	initBody := json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize",` +
		`"params":{"protocolVersion":"2025-06-18","capabilities":{},` +
		`"clientInfo":{"name":"test","version":"1"}}}`)
	if resp := srv.HandleMessage(context.Background(), initBody); resp == nil {
		t.Fatal("initialize returned nil")
	}

	for _, tc := range []struct {
		uri      string
		contains string
	}{
		{"ableton://session/snapshot", `"Drums"`},
		{"ableton://profiles/taste", `"preferences_recorded":0`},
		{"ableton://profiles/references", `"profiles":[]`},
		{"ableton://presets/intents", `"action":"list"`},
		{"ableton://presets/slices", `"action":"list"`},
	} {
		req, err := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      10,
			"method":  "resources/read",
			"params":  map[string]any{"uri": tc.uri},
		})
		if err != nil {
			t.Fatalf("marshal %s: %v", tc.uri, err)
		}
		raw, err := json.Marshal(srv.HandleMessage(context.Background(), req))
		if err != nil {
			t.Fatalf("read %s: %v", tc.uri, err)
		}
		var env struct {
			Result struct {
				Contents []struct {
					URI      string `json:"uri"`
					MimeType string `json:"mimeType"`
					Text     string `json:"text"`
				} `json:"contents"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.uri, err)
		}
		if len(env.Result.Contents) != 1 || env.Result.Contents[0].URI != tc.uri {
			t.Fatalf("resources/read %s contents = %+v", tc.uri, env.Result.Contents)
		}
		if !strings.Contains(env.Result.Contents[0].Text, tc.contains) {
			t.Errorf("resources/read %s text = %s, want substring %s", tc.uri, env.Result.Contents[0].Text, tc.contains)
		}
	}
}
