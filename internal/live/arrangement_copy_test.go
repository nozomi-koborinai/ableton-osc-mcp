package live

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	goosc "github.com/hypebeast/go-osc/osc"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

func TestArrangementCopiesSplitIntoRequestsThatFitADatagram(t *testing.T) {
	tr := &mockTransport{onQuery: func(_ context.Context, addr string, args ...any) ([]any, error) {
		msg := goosc.NewMessage(addr)
		msg.Append(args...)
		data, err := msg.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		if len(data) > 9216 {
			t.Errorf("request of %d bytes exceeds the macOS datagram limit", len(data))
		}
		return []any{"ok", args[0], int32((len(args) - 1) / 3)}, nil
	}}
	copies := make([]ArrangementCopy, ArrangementCopiesPerRequest+1)
	copies[0] = ArrangementCopy{TrackIndex: 2, ClipIndex: 3, StartBeat: 8}
	c := New(tr)
	if err := c.DuplicateClipsToArrangement(context.Background(), copies); err != nil {
		t.Fatal(err)
	}
	if len(tr.queried) != 2 || len(tr.sent) != 0 {
		t.Fatalf("%d queries, %d sends; want 2 queries", len(tr.queried), len(tr.sent))
	}
	if got, want := tr.queried[0].args[:4], []any{"copy", int32(2), int32(3), float32(8)}; !reflect.DeepEqual(got, want) {
		t.Errorf("args = %v, want %v", got, want)
	}
	if got := len(tr.queried[1].args); got != 4 {
		t.Errorf("second request has %d args, want 4", got)
	}

	tr.queried = nil
	if err := c.CheckArrangementCopies(context.Background(), nil); err != nil || len(tr.queried) != 1 {
		t.Errorf("empty check: err = %v, %d queries; want one probe", err, len(tr.queried))
	}
}

func TestArrangementCopyErrors(t *testing.T) {
	timeout := fmt.Errorf("%w: copy", osc.ErrQueryTimeout)
	deadline := fmt.Errorf("%w: copy: %w", osc.ErrQueryTimeout, context.DeadlineExceeded)
	copies := []ArrangementCopy{{}}
	client := func(reply []any, err error) *Client {
		return New(&mockTransport{onQuery: func(context.Context, string, ...any) ([]any, error) { return reply, err }})
	}
	ctx := context.Background()

	if err := client(nil, timeout).CheckArrangementCopies(ctx, copies); !errors.Is(err, ErrArrangementPatchMissing) {
		t.Errorf("check timeout = %v, want ErrArrangementPatchMissing", err)
	}
	if err := client(nil, deadline).CheckArrangementCopies(ctx, copies); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("check deadline = %v, want DeadlineExceeded", err)
	}
	if err := client(nil, timeout).DuplicateClipsToArrangement(ctx, copies); !errors.Is(err, osc.ErrQueryTimeout) {
		t.Errorf("copy timeout = %v, want ErrQueryTimeout", err)
	}

	var se *StatusError
	err := client([]any{"error", "copy", int32(0), int32(1), int32(2), "no_clip"}, nil).DuplicateClipsToArrangement(ctx, copies)
	if !errors.As(err, &se) || se.Code != "no_clip" {
		t.Errorf("refusal = %v, want StatusError no_clip", err)
	}
	for _, reply := range [][]any{
		nil,
		{"error", "invalid_args"},
		{"ok", "check", int32(1)},
		{"ok", "copy", int32(0)},
		{"error", "copy"},
	} {
		if err := client(reply, nil).DuplicateClipsToArrangement(ctx, copies); err == nil {
			t.Errorf("reply %v was accepted", reply)
		}
	}
}
