package mcp

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/tools"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite testdata/tools_list.golden.json with the current tools/list response")

// toolsListJSON drives the server the way a client does and returns the raw
// tools/list response. Inspecting the wire format directly keeps this test
// independent of mcp-go's internal types.
func toolsListJSON(t *testing.T, toolList []ai.Tool) []byte {
	t.Helper()
	s := NewMCPServer("test", "0.0.1", toolList)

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
	return raw
}

func TestServerExposesFullSchemas(t *testing.T) {
	g := genkit.Init(context.Background())
	raw := toolsListJSON(t, tools.Register(g, tools.Deps{}))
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

	// The regression this whole change exists to prevent.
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

	// Annotations must differ per tool, not be one blanket value.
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

func canonicalToolsListJSON(t *testing.T, raw []byte) []byte {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		t.Fatalf("decode tools/list response: %v", err)
	}
	if result, ok := doc["result"].(map[string]any); ok {
		if toolSlice, ok := result["tools"].([]any); ok {
			slices.SortFunc(toolSlice, func(a, b any) int {
				am, _ := a.(map[string]any)
				bm, _ := b.(map[string]any)
				an, _ := am["name"].(string)
				bn, _ := bm["name"].(string)
				return cmp.Compare(an, bn)
			})
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		t.Fatalf("encode canonical tools/list response: %v", err)
	}
	return buf.Bytes()
}

func firstLineDiff(want, got []byte) string {
	wantLines := strings.Split(string(want), "\n")
	gotLines := strings.Split(string(got), "\n")
	limit := min(len(wantLines), len(gotLines))
	for i := range limit {
		if wantLines[i] != gotLines[i] {
			return fmt.Sprintf("first difference at line %d:\n  want: %s\n  got:  %s", i+1, wantLines[i], gotLines[i])
		}
	}
	return fmt.Sprintf("line count differs: want %d, got %d", len(wantLines), len(gotLines))
}

func TestServerToolsListGolden(t *testing.T) {
	g := genkit.Init(context.Background())
	got := canonicalToolsListJSON(t, toolsListJSON(t, tools.Register(g, tools.Deps{})))

	goldenPath := filepath.Join("testdata", "tools_list.golden.json")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(goldenPath), 0o755); err != nil {
			t.Fatalf("mkdir testdata: %v", err)
		}
		if err := os.WriteFile(goldenPath, got, 0o644); err != nil {
			t.Fatalf("write golden: %v", err)
		}
	}

	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden %s (run `go test ./internal/mcp -run TestServerToolsListGolden -update-golden` to regenerate): %v", goldenPath, err)
	}
	if !bytes.Equal(want, got) {
		t.Fatalf("tools/list wire response drifted from %s.\n%s\nRun `go test ./internal/mcp -run TestServerToolsListGolden -update-golden` only for intentional contract changes.",
			goldenPath, firstLineDiff(want, got))
	}
}

func TestToolsListGoldenCatchesDrift(t *testing.T) {
	g := genkit.Init(context.Background())
	registered := tools.Register(g, tools.Deps{})
	baseline := canonicalToolsListJSON(t, toolsListJSON(t, registered))

	// Removing a single tool must break the snapshot.
	trimmed := canonicalToolsListJSON(t, toolsListJSON(t, registered[:len(registered)-1]))
	if bytes.Equal(baseline, trimmed) {
		t.Fatal("snapshot failed to detect a removed tool")
	}

	// Mutating a parameter description, constraint, or annotation must break the snapshot.
	for _, tc := range []struct {
		name string
		old  string
		new  string
	}{
		{"description", "Root note (0=C 1=C# 2=D ... 11=B)", "Root note"},
		{"schema constraint", `"maximum": 11`, `"maximum": 12`},
		{"annotation", `"readOnlyHint": true`, `"readOnlyHint": false`},
	} {
		mutated := bytes.Replace(baseline, []byte(tc.old), []byte(tc.new), 1)
		if bytes.Equal(baseline, mutated) {
			t.Fatalf("test setup error: %q not found in baseline snapshot", tc.old)
		}
		if diff := firstLineDiff(baseline, mutated); !strings.Contains(diff, "first difference at line") {
			t.Errorf("%s drift produced unexpected diff: %s", tc.name, diff)
		}
	}
}
