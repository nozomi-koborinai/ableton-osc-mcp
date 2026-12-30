package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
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

	if len(seen) != 104 {
		t.Errorf("tool count = %d, want 104", len(seen))
	}
}

func TestAnalyzeToolsAreNotReadOnlyBecauseTheyCanSaveReferences(t *testing.T) {
	byName := map[string]mcpserver.Tool{}
	for _, tl := range Register(Deps{}) {
		byName[tl.Name()] = tl
	}

	for _, name := range []string{"ableton_analyze_local_audio", "ableton_analyze_audio_url"} {
		ann := byName[name].Definition.Annotations
		if ann.ReadOnlyHint == nil || *ann.ReadOnlyHint {
			t.Errorf("%s must not be readOnly: save_reference_as writes to disk", name)
		}
		if ann.DestructiveHint == nil || *ann.DestructiveHint {
			t.Errorf("%s should not be destructive", name)
		}
		if ann.IdempotentHint == nil || !*ann.IdempotentHint {
			t.Errorf("%s should be idempotent: saving the same profile twice leaves one profile", name)
		}
	}

	ann := byName["ableton_list_reference_profiles"].Definition.Annotations
	if ann.ReadOnlyHint == nil || !*ann.ReadOnlyHint {
		t.Error("ableton_list_reference_profiles should be readOnly")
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

func TestServerExposesFullSchemasAndAnnotations(t *testing.T) {
	s := mcpserver.New("test", "0.0.1", Register(Deps{}))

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
	if len(list) != 104 {
		t.Fatalf("tools/list returned %d tools, want 104", len(list))
	}

	if !strings.Contains(payload, "Root note (0=C 1=C# 2=D ... 11=B)") {
		t.Error("parameter descriptions are missing from tools/list")
	}
	if !strings.Contains(payload, `"minimum"`) {
		t.Error("numeric constraints are missing from tools/list")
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
	if readOnly != 35 {
		t.Errorf("readOnly tools = %d, want 35", readOnly)
	}
	if destructive != 9 {
		t.Errorf("destructive tools = %d, want 9", destructive)
	}
}

func TestActionableErrorReturnedAsStructuredJSONOverMCP(t *testing.T) {
	s := mcpserver.New("test", "0.0.1", Register(Deps{}))

	initBody := json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize",` +
		`"params":{"protocolVersion":"2025-06-18","capabilities":{},` +
		`"clientInfo":{"name":"probe","version":"1"}}}`)
	if resp := s.HandleMessage(context.Background(), initBody); resp == nil {
		t.Fatal("initialize returned no response")
	}

	callBody := json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/call",` +
		`"params":{"name":"ableton_preview_destructive","arguments":{"action":"delete_track"}}}`)
	raw, err := json.Marshal(s.HandleMessage(context.Background(), callBody))
	if err != nil {
		t.Fatalf("marshal tools/call response: %v", err)
	}

	var envelope struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("unmarshal response: %v (raw=%s)", err, string(raw))
	}
	if !envelope.Result.IsError {
		t.Fatalf("expected isError=true, got %s", string(raw))
	}
	if len(envelope.Result.Content) == 0 {
		t.Fatal("expected error content")
	}

	var payload mcpserver.ErrorPayload
	if err := json.Unmarshal([]byte(envelope.Result.Content[0].Text), &payload); err != nil {
		t.Fatalf("expected structured JSON error payload, got %q: %v", envelope.Result.Content[0].Text, err)
	}
	if payload.Code != "missing_args" {
		t.Errorf("code = %q, want missing_args", payload.Code)
	}
	if payload.Message == "" || payload.NextStep == "" {
		t.Errorf("expected non-empty message and next_step, got %+v", payload)
	}
}
