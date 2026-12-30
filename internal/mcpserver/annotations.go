package mcpserver

import "github.com/mark3labs/mcp-go/mcp"

// Annotations describes how a tool behaves for MCP clients.
// ReadOnly wins over Destructive: a read-only tool is never destructive.
// OpenWorld defaults to true because tools interact with Ableton Live or the
// local filesystem; use WithOpenWorld(false) to override.
type Annotations struct {
	Title       string
	ReadOnly    bool
	Destructive bool
	Idempotent  bool
	ClosedWorld bool
	classified  bool
}

// ReadOnly marks a tool that modifies neither Ableton Live nor local files.
func ReadOnly() Annotations {
	return Annotations{ReadOnly: true, classified: true}
}

// Idempotent marks a non-destructive mutating tool where repeating the same
// call leaves the same state.
func Idempotent() Annotations {
	return Annotations{Idempotent: true, classified: true}
}

// Destructive marks a non-idempotent tool that removes or replaces existing data.
func Destructive() Annotations {
	return Annotations{Destructive: true, classified: true}
}

// DestructiveIdempotent marks a destructive tool where repeating the same call
// leaves the same state.
func DestructiveIdempotent() Annotations {
	return Annotations{Destructive: true, Idempotent: true, classified: true}
}

// Mutation marks a non-destructive, non-idempotent mutating tool (such as
// creating tracks, firing clips, or running an audition).
func Mutation() Annotations {
	return Annotations{classified: true}
}

// WithTitle returns a copy of Annotations with a human-readable title set.
func (a Annotations) WithTitle(title string) Annotations {
	a.Title = title
	return a
}

// WithOpenWorld returns a copy of Annotations with OpenWorldHint set to open.
func (a Annotations) WithOpenWorld(open bool) Annotations {
	a.ClosedWorld = !open
	return a
}

// IsClassified reports whether the tool explicitly specified its behavior hints.
func (a Annotations) IsClassified() bool {
	return a.classified || a.ReadOnly || a.Destructive || a.Idempotent || a.ClosedWorld
}

// ToMCP converts Annotations into mcp-go's ToolAnnotation.
// Unclassified annotations fall back to the most cautious hints (destructive, non-read-only).
func (a Annotations) ToMCP() mcp.ToolAnnotation {
	if !a.IsClassified() {
		return mcp.ToolAnnotation{
			Title:           a.Title,
			ReadOnlyHint:    mcp.ToBoolPtr(false),
			DestructiveHint: mcp.ToBoolPtr(true),
			IdempotentHint:  mcp.ToBoolPtr(false),
			OpenWorldHint:   mcp.ToBoolPtr(true),
		}
	}
	return mcp.ToolAnnotation{
		Title:           a.Title,
		ReadOnlyHint:    mcp.ToBoolPtr(a.ReadOnly),
		DestructiveHint: mcp.ToBoolPtr(!a.ReadOnly && a.Destructive),
		IdempotentHint:  mcp.ToBoolPtr(a.Idempotent),
		OpenWorldHint:   mcp.ToBoolPtr(!a.ClosedWorld),
	}
}
