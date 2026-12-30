package mcpserver

import (
	"encoding/json"
	"errors"

	"github.com/mark3labs/mcp-go/mcp"
)

// ErrorPayload is the structured JSON payload emitted in MCP tool error results
// when a handler returns a StructuredError (such as tools.ActionableError).
type ErrorPayload struct {
	Code     string `json:"code,omitempty"`
	Message  string `json:"message"`
	NextStep string `json:"next_step,omitempty"`
}

// StructuredError is implemented by domain errors that expose machine-readable
// error fields ({code, message, next_step}) for MCP tool error responses.
type StructuredError interface {
	error
	ErrorPayload() ErrorPayload
}

func errorToolResult(err error) *mcp.CallToolResult {
	var se StructuredError
	if errors.As(err, &se) {
		payload := se.ErrorPayload()
		if payload.Message == "" {
			payload.Message = err.Error()
		}
		if data, marshalErr := json.Marshal(payload); marshalErr == nil {
			return mcp.NewToolResultError(string(data))
		}
	}
	return mcp.NewToolResultError(err.Error())
}
