package osc

import (
	"context"
	"time"
)

// Transport is the canonical OSC transport interface used by internal/live and
// raw OSC tools. All network calls accept a context so MCP cancellation and
// deadlines propagate down to in-flight queries.
type Transport interface {
	Send(ctx context.Context, address string, args ...any) error
	Query(ctx context.Context, address string, args ...any) ([]any, error)
}

// QueryWithTimeout calls t.Query with timeout applied to ctx via
// context.WithTimeout. When timeout <= 0, ctx is passed through unchanged.
func QueryWithTimeout(ctx context.Context, t Transport, timeout time.Duration, address string, args ...any) ([]any, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		return t.Query(ctx, address, args...)
	}
	qctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return t.Query(qctx, address, args...)
}
