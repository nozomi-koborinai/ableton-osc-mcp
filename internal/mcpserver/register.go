package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Tool pairs a built mcp-go Tool definition with its handler and annotations metadata.
type Tool struct {
	Definition  mcp.Tool
	Handler     server.ToolHandlerFunc
	Annotations Annotations
}

// Name returns the tool's MCP name.
func (t Tool) Name() string {
	return t.Definition.Name
}

// Spec describes a typed MCP tool to construct or register.
type Spec[In, Out any] struct {
	Name        string
	Description string
	Annotations Annotations
	Schema      []SchemaOption
	Handler     func(ctx context.Context, input In) (Out, error)
}

// NewTool constructs a typed MCP Tool from spec using google/jsonschema-go
// input schema generation and mcp.NewTypedToolHandler argument binding.
// It panics if the compile-time input schema cannot be built.
func NewTool[In, Out any](spec Spec[In, Out]) Tool {
	rawSchema, err := BuildInputSchema[In](spec.Schema...)
	if err != nil {
		panic(fmt.Sprintf("mcpserver: build input schema for tool %q: %v", spec.Name, err))
	}

	tool := mcp.NewTool(spec.Name,
		mcp.WithDescription(spec.Description),
		withRawInputSchema(rawSchema),
		mcp.WithToolAnnotation(spec.Annotations.ToMCP()),
	)

	handler := mcp.NewTypedToolHandler(func(ctx context.Context, _ mcp.CallToolRequest, in In) (*mcp.CallToolResult, error) {
		out, err := spec.Handler(ctx, in)
		if err != nil {
			return errorToolResult(err), nil
		}
		return successToolResult(out), nil
	})

	return Tool{
		Definition:  tool,
		Handler:     handler,
		Annotations: spec.Annotations,
	}
}

// Register builds a typed MCP Tool from spec and adds it directly to s.
func Register[In, Out any](s *server.MCPServer, spec Spec[In, Out]) Tool {
	t := NewTool(spec)
	s.AddTool(t.Definition, t.Handler)
	return t
}

func withRawInputSchema(raw json.RawMessage) mcp.ToolOption {
	return func(t *mcp.Tool) {
		t.InputSchema.Type = ""
		t.InputSchema.Types = nil
		t.RawInputSchema = raw
	}
}

func successToolResult(out any) *mcp.CallToolResult {
	switch v := out.(type) {
	case nil:
		return mcp.NewToolResultText("")
	case string:
		return mcp.NewToolResultText(v)
	}
	data, err := json.Marshal(out)
	if err != nil {
		return mcp.NewToolResultText(fmt.Sprintf("%v", out))
	}
	return mcp.NewToolResultText(string(data))
}
