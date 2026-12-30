package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Resource pairs a built mcp-go Resource definition with its read handler.
type Resource struct {
	Definition mcp.Resource
	Handler    server.ResourceHandlerFunc
}

// URI returns the resource's MCP URI.
func (r Resource) URI() string {
	return r.Definition.URI
}

// ResourceSpec describes a read-only JSON MCP resource to construct.
type ResourceSpec struct {
	URI         string
	Name        string
	Description string
	MIMEType    string
	Handler     func(ctx context.Context) (any, error)
}

// NewJSONResource constructs a read-only MCP Resource whose handler result is
// serialized as JSON text.
func NewJSONResource(spec ResourceSpec) Resource {
	mimeType := spec.MIMEType
	if mimeType == "" {
		mimeType = "application/json"
	}
	res := mcp.NewResource(spec.URI, spec.Name,
		mcp.WithResourceDescription(spec.Description),
		mcp.WithMIMEType(mimeType),
	)
	handler := func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
		out, err := spec.Handler(ctx)
		if err != nil {
			return nil, err
		}
		var text string
		switch v := out.(type) {
		case nil:
			text = "null"
		case string:
			text = v
		default:
			data, marshalErr := json.Marshal(out)
			if marshalErr != nil {
				return nil, fmt.Errorf("marshal resource %q: %w", spec.URI, marshalErr)
			}
			text = string(data)
		}
		uri := req.Params.URI
		if uri == "" {
			uri = spec.URI
		}
		return []mcp.ResourceContents{
			mcp.TextResourceContents{
				URI:      uri,
				MIMEType: mimeType,
				Text:     text,
			},
		}, nil
	}
	return Resource{
		Definition: res,
		Handler:    handler,
	}
}

// ResourceCallScopeMiddleware returns a server.ResourceHandlerMiddleware that
// brackets each resource read with open() and its returned release function.
func ResourceCallScopeMiddleware(open func() func()) server.ResourceHandlerMiddleware {
	return func(next server.ResourceHandlerFunc) server.ResourceHandlerFunc {
		return func(ctx context.Context, req mcp.ReadResourceRequest) ([]mcp.ResourceContents, error) {
			if open != nil {
				defer open()()
			}
			return next(ctx, req)
		}
	}
}
