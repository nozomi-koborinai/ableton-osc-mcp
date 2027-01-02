package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

type probeInput struct {
	Value int `json:"value" jsonschema:"Input value"`
}

type probeOutput struct {
	Doubled int    `json:"doubled"`
	Label   string `json:"label"`
}

type testActionableError struct {
	Code     string
	Message  string
	NextStep string
}

func (e *testActionableError) Error() string { return e.Code + ": " + e.Message }

func (e *testActionableError) ErrorPayload() ErrorPayload {
	return ErrorPayload{
		Code:     e.Code,
		Message:  e.Message,
		NextStep: e.NextStep,
	}
}

func textOf(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatal("result has no content")
	}
	tc, ok := res.Content[0].(mcp.TextContent)
	if !ok {
		t.Fatalf("content is %T, want mcp.TextContent", res.Content[0])
	}
	return tc.Text
}

func initServer(t *testing.T, s *server.MCPServer) {
	t.Helper()
	initBody := json.RawMessage(`{"jsonrpc":"2.0","id":1,"method":"initialize",` +
		`"params":{"protocolVersion":"2025-06-18","capabilities":{},` +
		`"clientInfo":{"name":"probe","version":"1"}}}`)
	if resp := s.HandleMessage(context.Background(), initBody); resp == nil {
		t.Fatal("initialize returned no response")
	}
}

func TestMustNewToolHandlerReturnsJSON(t *testing.T) {
	tl := MustNewTool(Spec[probeInput, probeOutput]{
		Name:        "probe_double",
		Description: "double a value",
		Annotations: ReadOnly(),
		Handler: func(ctx context.Context, in probeInput) (probeOutput, error) {
			return probeOutput{Doubled: in.Value * 2, Label: "ok"}, nil
		},
	})

	req := mcp.CallToolRequest{}
	req.Params.Name = "probe_double"
	req.Params.Arguments = map[string]any{"value": 21}

	res, err := tl.Handler(context.Background(), req)
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected error result: %s", textOf(t, res))
	}

	var got probeOutput
	if err := json.Unmarshal([]byte(textOf(t, res)), &got); err != nil {
		t.Fatalf("result was not JSON: %v (text=%q)", err, textOf(t, res))
	}
	if got.Doubled != 42 || got.Label != "ok" {
		t.Errorf("got %+v, want {Doubled:42 Label:ok}", got)
	}
}

func TestNewToolReturnsErrorOnInvalidSchema(t *testing.T) {
	type badInput struct {
		X int `json:"x" schema:"bogus=1"`
	}
	if _, err := NewTool(Spec[badInput, probeOutput]{
		Name:        "bad_tool",
		Description: "invalid schema tag",
		Annotations: ReadOnly(),
		Handler:     func(context.Context, badInput) (probeOutput, error) { return probeOutput{}, nil },
	}); err == nil {
		t.Fatal("expected error from NewTool on invalid schema tag")
	}
}

func TestMustNewToolHandlerPropagatesContext(t *testing.T) {
	type ctxKey struct{}
	var seen string

	tl := MustNewTool(Spec[struct{}, probeOutput]{
		Name:        "probe_ctx",
		Description: "reads context value",
		Annotations: ReadOnly(),
		Handler: func(ctx context.Context, _ struct{}) (probeOutput, error) {
			seen, _ = ctx.Value(ctxKey{}).(string)
			return probeOutput{Label: seen}, nil
		},
	})

	ctx := context.WithValue(context.Background(), ctxKey{}, "trace-123")
	req := mcp.CallToolRequest{}
	req.Params.Name = "probe_ctx"

	res, err := tl.Handler(ctx, req)
	if err != nil {
		t.Fatalf("handler: %v", err)
	}
	if res.IsError {
		t.Fatalf("unexpected error: %s", textOf(t, res))
	}
	if seen != "trace-123" {
		t.Errorf("ctx value = %q, want trace-123", seen)
	}
}

func TestMustNewToolHandlerReportsPlainErrors(t *testing.T) {
	tl := MustNewTool(Spec[probeInput, probeOutput]{
		Name:        "probe_fail",
		Description: "always fails",
		Annotations: ReadOnly(),
		Handler: func(ctx context.Context, _ probeInput) (probeOutput, error) {
			return probeOutput{}, errors.New("track_index must be >= 0")
		},
	})

	req := mcp.CallToolRequest{}
	req.Params.Name = "probe_fail"
	req.Params.Arguments = map[string]any{"value": 1}

	res, err := tl.Handler(context.Background(), req)
	if err != nil {
		t.Fatalf("handler returned a transport error: %v", err)
	}
	if !res.IsError {
		t.Fatal("expected IsError to be true")
	}
	if got := textOf(t, res); got != "track_index must be >= 0" {
		t.Errorf("error text = %q, want %q", got, "track_index must be >= 0")
	}
}

func TestMustNewToolHandlerMapsStructuredErrorViaErrorsAs(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{
			name: "direct",
			err: &testActionableError{
				Code:     "no_clip",
				Message:  "slot [0,1] is empty",
				NextStep: "Create a clip first.",
			},
		},
		{
			name: "wrapped",
			err: fmt.Errorf("clip read failed: %w", &testActionableError{
				Code:     "no_clip",
				Message:  "slot [0,1] is empty",
				NextStep: "Create a clip first.",
			}),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tl := MustNewTool(Spec[probeInput, probeOutput]{
				Name:        "probe_actionable",
				Description: "returns actionable error",
				Annotations: ReadOnly(),
				Handler: func(ctx context.Context, _ probeInput) (probeOutput, error) {
					return probeOutput{}, tc.err
				},
			})

			req := mcp.CallToolRequest{}
			req.Params.Name = "probe_actionable"
			req.Params.Arguments = map[string]any{"value": 1}

			res, err := tl.Handler(context.Background(), req)
			if err != nil {
				t.Fatalf("handler transport error: %v", err)
			}
			if !res.IsError {
				t.Fatal("expected IsError to be true")
			}

			var payload ErrorPayload
			if err := json.Unmarshal([]byte(textOf(t, res)), &payload); err != nil {
				t.Fatalf("error text is not structured JSON: %v (text=%q)", err, textOf(t, res))
			}
			if payload.Code != "no_clip" || payload.Message != "slot [0,1] is empty" || payload.NextStep != "Create a clip first." {
				t.Errorf("payload = %+v", payload)
			}
		})
	}
}

func TestToolCallRunsInsideCallScopeMiddleware(t *testing.T) {
	var scopeOpen, ranInsideScope, scopeClosed bool

	tl := MustNewTool(Spec[probeInput, probeOutput]{
		Name:        "probe_scope",
		Description: "reports whether the call scope is open",
		Annotations: ReadOnly(),
		Handler: func(ctx context.Context, _ probeInput) (probeOutput, error) {
			ranInsideScope = scopeOpen
			return probeOutput{Label: "ok"}, nil
		},
	})

	s := New("test", "0.0.1", []Tool{tl}, WithCallScope(func() func() {
		scopeOpen = true
		return func() {
			scopeOpen = false
			scopeClosed = true
		}
	}))

	initServer(t, s)

	callBody := json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/call",` +
		`"params":{"name":"probe_scope","arguments":{"value":1}}}`)
	if resp := s.HandleMessage(context.Background(), callBody); resp == nil {
		t.Fatal("tools/call returned no response")
	}

	if !ranInsideScope {
		t.Error("tool ran before the call scope middleware was opened")
	}
	if !scopeClosed {
		t.Error("call scope middleware was never closed after the tool returned")
	}
}

func TestCallScopeClosesOnErrorAndMiddlewareChains(t *testing.T) {
	var order []string

	tl := MustNewTool(Spec[probeInput, probeOutput]{
		Name:        "probe_order",
		Description: "fails after recording order",
		Annotations: ReadOnly(),
		Handler: func(ctx context.Context, _ probeInput) (probeOutput, error) {
			order = append(order, "handler")
			return probeOutput{}, errors.New("boom")
		},
	})

	s := New("test", "0.0.1", []Tool{tl},
		WithCallScope(func() func() {
			order = append(order, "scope_open")
			return func() {
				order = append(order, "scope_close")
			}
		}),
		WithMiddleware(func(next server.ToolHandlerFunc) server.ToolHandlerFunc {
			return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				order = append(order, "mw_before")
				res, err := next(ctx, req)
				order = append(order, "mw_after")
				return res, err
			}
		}),
	)

	initServer(t, s)

	callBody := json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/call",` +
		`"params":{"name":"probe_order","arguments":{"value":1}}}`)
	if resp := s.HandleMessage(context.Background(), callBody); resp == nil {
		t.Fatal("tools/call returned no response")
	}

	want := []string{"scope_open", "mw_before", "handler", "mw_after", "scope_close"}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Errorf("order[%d] = %q, want %q (full=%v)", i, order[i], want[i], order)
		}
	}
}

func TestNewSkipsDuplicateTools(t *testing.T) {
	listBody := json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`)
	var env struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}

	dupA := MustNewTool(Spec[struct{}, probeOutput]{
		Name:        "dup_tool",
		Description: "first",
		Annotations: ReadOnly(),
		Handler:     func(ctx context.Context, _ struct{}) (probeOutput, error) { return probeOutput{Label: "first"}, nil },
	})
	dupB := MustNewTool(Spec[struct{}, probeOutput]{
		Name:        "dup_tool",
		Description: "second",
		Annotations: ReadOnly(),
		Handler:     func(ctx context.Context, _ struct{}) (probeOutput, error) { return probeOutput{Label: "second"}, nil },
	})
	s2 := New("test", "", []Tool{dupA, dupB})
	initServer(t, s2)
	raw2, err := json.Marshal(s2.HandleMessage(context.Background(), listBody))
	if err != nil {
		t.Fatalf("marshal s2: %v", err)
	}
	if err := json.Unmarshal(raw2, &env); err != nil {
		t.Fatalf("unmarshal s2: %v", err)
	}
	if len(env.Result.Tools) != 1 || env.Result.Tools[0]["description"] != "first" {
		t.Fatalf("duplicate was not skipped cleanly: %s", string(raw2))
	}
}

func TestResourcesListReadAndCallScope(t *testing.T) {
	var scopeOpen, ranInsideScope, scopeClosed bool

	resA := NewJSONResource(ResourceSpec{
		URI:         "ableton://probe/state",
		Name:        "Probe State",
		Description: "first resource",
		Handler: func(ctx context.Context) (any, error) {
			ranInsideScope = scopeOpen
			return probeOutput{Doubled: 8, Label: "live"}, nil
		},
	})
	resDup := NewJSONResource(ResourceSpec{
		URI:         "ableton://probe/state",
		Name:        "Duplicate",
		Description: "second resource",
		Handler: func(ctx context.Context) (any, error) {
			return probeOutput{Doubled: 99, Label: "dup"}, nil
		},
	})

	s := New("test", "0.0.1", nil,
		WithResources([]Resource{resA, resDup}),
		WithCallScope(func() func() {
			scopeOpen = true
			return func() {
				scopeOpen = false
				scopeClosed = true
			}
		}),
	)
	initServer(t, s)

	listBody := json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"resources/list","params":{}}`)
	listRaw, err := json.Marshal(s.HandleMessage(context.Background(), listBody))
	if err != nil {
		t.Fatalf("marshal resources/list: %v", err)
	}
	var listEnv struct {
		Result struct {
			Resources []map[string]any `json:"resources"`
		} `json:"result"`
	}
	if err := json.Unmarshal(listRaw, &listEnv); err != nil {
		t.Fatalf("unmarshal resources/list: %v", err)
	}
	if len(listEnv.Result.Resources) != 1 || listEnv.Result.Resources[0]["uri"] != "ableton://probe/state" {
		t.Fatalf("resources/list = %s", string(listRaw))
	}

	readBody := json.RawMessage(`{"jsonrpc":"2.0","id":3,"method":"resources/read","params":{"uri":"ableton://probe/state"}}`)
	readRaw, err := json.Marshal(s.HandleMessage(context.Background(), readBody))
	if err != nil {
		t.Fatalf("marshal resources/read: %v", err)
	}
	var readEnv struct {
		Result struct {
			Contents []struct {
				URI      string `json:"uri"`
				MIMEType string `json:"mimeType"`
				Text     string `json:"text"`
			} `json:"contents"`
		} `json:"result"`
	}
	if err := json.Unmarshal(readRaw, &readEnv); err != nil {
		t.Fatalf("unmarshal resources/read: %v", err)
	}
	if len(readEnv.Result.Contents) != 1 || readEnv.Result.Contents[0].MIMEType != "application/json" {
		t.Fatalf("resources/read = %s", string(readRaw))
	}
	var got probeOutput
	if err := json.Unmarshal([]byte(readEnv.Result.Contents[0].Text), &got); err != nil {
		t.Fatalf("unmarshal resource text: %v", err)
	}
	if got.Doubled != 8 || got.Label != "live" {
		t.Errorf("got = %+v, want {Doubled:8 Label:live}", got)
	}
	if !ranInsideScope || !scopeClosed {
		t.Errorf("call scope not honored on resource read: ranInsideScope=%v scopeClosed=%v", ranInsideScope, scopeClosed)
	}
}

func TestServerValidatesInputAgainstSchema(t *testing.T) {
	type input struct {
		Action string `json:"action" schema:"enum=fire,enum=delete"`
		Index  int    `json:"index" schema:"minimum=0"`
		Count  *int   `json:"count,omitempty" schema:"maximum=8"`
	}
	calls := 0
	tl := MustNewTool(Spec[input, probeOutput]{
		Name:        "probe_validate",
		Description: "counts calls that reach the handler",
		Annotations: ReadOnly(),
		Handler: func(context.Context, input) (probeOutput, error) {
			calls++
			return probeOutput{Label: "ok"}, nil
		},
	})
	s := New("test", "0.0.1", []Tool{tl})
	initServer(t, s)

	for _, tc := range []struct {
		name    string
		args    string
		wantErr string
	}{
		{"valid", `{"action":"fire","index":0,"count":8}`, ""},
		{"null optional", `{"action":"delete","index":2,"count":null}`, ""},
		{"misspelled argument", `{"action":"delete","idx":3}`, "idx"},
		{"unknown extra argument", `{"action":"delete","index":1,"force":true}`, "force"},
		{"missing required", `{"action":"delete"}`, "index"},
		{"unknown enum value", `{"action":"explode","index":1}`, "/action"},
		{"below minimum", `{"action":"fire","index":-1}`, "/index"},
		{"above maximum", `{"action":"fire","index":1,"count":9}`, "/count"},
		{"wrong type", `{"action":"fire","index":"1"}`, "/index"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := calls
			body := json.RawMessage(`{"jsonrpc":"2.0","id":2,"method":"tools/call",` +
				`"params":{"name":"probe_validate","arguments":` + tc.args + `}}`)
			raw, err := json.Marshal(s.HandleMessage(context.Background(), body))
			if err != nil {
				t.Fatalf("marshal response: %v", err)
			}
			var env struct {
				Result struct {
					IsError bool `json:"isError"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"result"`
			}
			if err := json.Unmarshal(raw, &env); err != nil || len(env.Result.Content) == 0 {
				t.Fatalf("unexpected response %s (%v)", raw, err)
			}
			text := env.Result.Content[0].Text
			if tc.wantErr == "" {
				if env.Result.IsError || calls != before+1 {
					t.Errorf("valid call was rejected: %s", text)
				}
				return
			}
			if !env.Result.IsError || !strings.Contains(text, tc.wantErr) {
				t.Errorf("result = %+v, want an error mentioning %q", env.Result, tc.wantErr)
			}
			if calls != before {
				t.Error("invalid call reached the handler")
			}
		})
	}
}
