package mcpserver

import (
	"context"
	"log"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// Option adjusts how New builds the MCP server.
type Option func(*options)

type options struct {
	callScope   func() func()
	middlewares []server.ToolHandlerMiddleware
}

// WithCallScope runs open before every tool call via mcp-go's tool handler
// middleware chain and invokes the returned cleanup func once the call ends.
func WithCallScope(open func() func()) Option {
	return func(o *options) { o.callScope = open }
}

// WithMiddleware appends a mcp-go ToolHandlerMiddleware to the server.
func WithMiddleware(mw server.ToolHandlerMiddleware) Option {
	return func(o *options) {
		if mw != nil {
			o.middlewares = append(o.middlewares, mw)
		}
	}
}

// CallScopeMiddleware returns a server.ToolHandlerMiddleware that brackets each
// tool invocation with open() and its returned release function.
func CallScopeMiddleware(open func() func()) server.ToolHandlerMiddleware {
	return func(next server.ToolHandlerFunc) server.ToolHandlerFunc {
		return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			if open != nil {
				defer open()()
			}
			return next(ctx, req)
		}
	}
}

// New builds a native mark3labs/mcp-go server exposing toolList.
// Duplicate tool names are skipped with a warning.
func New(name, version string, toolList []Tool, opts ...Option) *server.MCPServer {
	var o options
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	if version == "" {
		version = "1.0.0"
	}

	serverOpts := []server.ServerOption{
		server.WithToolCapabilities(false),
	}
	if o.callScope != nil {
		serverOpts = append(serverOpts, server.WithToolHandlerMiddleware(CallScopeMiddleware(o.callScope)))
	}
	for _, mw := range o.middlewares {
		serverOpts = append(serverOpts, server.WithToolHandlerMiddleware(mw))
	}

	s := server.NewMCPServer(name, version, serverOpts...)

	seen := make(map[string]bool, len(toolList))
	for _, tl := range toolList {
		toolName := tl.Name()
		if seen[toolName] {
			log.Printf("Skipping duplicate tool: %s", toolName)
			continue
		}
		s.AddTool(tl.Definition, tl.Handler)
		seen[toolName] = true
		log.Printf("Exposing tool: %s", toolName)
	}
	log.Printf("MCP server ready: %d tools", len(seen))
	return s
}

// ServeStdio serves the MCP server over stdio.
func ServeStdio(s *server.MCPServer) error {
	return server.ServeStdio(s)
}
