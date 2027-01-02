package tools

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type previewFakeClient struct {
	trackName string
	devices   []string
	hasClip   bool
	clipName  string
	numTracks int
}

func (f *previewFakeClient) Send(_ context.Context, _ string, _ ...any) error {
	return nil
}

func (f *previewFakeClient) Query(_ context.Context, address string, args ...any) ([]any, error) {
	switch address {
	case "/live/track/get/name":
		return []any{args[0], f.trackName}, nil
	case "/live/track/get/devices/name":
		out := []any{args[0]}
		for _, d := range f.devices {
			out = append(out, d)
		}
		return out, nil
	case "/live/song/get/num_tracks":
		return []any{int32(f.numTracks)}, nil
	case "/live/clip_slot/get/has_clip":
		return []any{args[0], args[1], f.hasClip}, nil
	case "/live/clip/get/name":
		return []any{args[0], args[1], f.clipName}, nil
	}
	return nil, nil
}

func TestDestructivePreviewsReturnRichDetails(t *testing.T) {
	stub := &previewFakeClient{
		trackName: "Drums",
		devices:   []string{"Kit", "EQ"},
		numTracks: 4,
		hasClip:   true,
		clipName:  "Intro Loop",
	}
	srv := newTestMCPServer(t, stub)

	res := callMCPTool(t, srv, "ableton_track_manage", map[string]any{"action": "delete", "track_index": 0})
	if !res.IsError || !strings.Contains(res.Text, "Drums") || !strings.Contains(res.Text, "Kit, EQ") || !strings.Contains(res.Text, "confirm=true") {
		t.Errorf("track delete preview = %+v", res)
	}

	res = callMCPTool(t, srv, "ableton_clip_action", map[string]any{"action": "delete", "track_index": 0, "clip_index": 1})
	if !res.IsError || !strings.Contains(res.Text, "Intro Loop") || !strings.Contains(res.Text, "confirm_required") {
		t.Errorf("clip delete preview = %+v", res)
	}

	res = callMCPTool(t, srv, "ableton_devices", map[string]any{"action": "delete", "track_index": 0, "device_index": 1})
	if !res.IsError || !strings.Contains(res.Text, "EQ") || !strings.Contains(res.Text, "confirm_required") {
		t.Errorf("device delete preview = %+v", res)
	}

	res = callMCPTool(t, srv, "ableton_scene_manage", map[string]any{"action": "set_clip_presence", "scene_index": 2, "present": false})
	if !res.IsError || !strings.Contains(res.Text, "4 clip(s)") || !strings.Contains(res.Text, "confirm_required") {
		t.Errorf("scene clear preview = %+v", res)
	}

	stub.hasClip = false
	res = callMCPTool(t, srv, "ableton_clip_action", map[string]any{"action": "delete", "track_index": 0, "clip_index": 1})
	if res.IsError || !strings.Contains(res.Text, `"had_clip":false`) {
		t.Errorf("empty clip delete should be idempotent no-op, got %+v", res)
	}
}

func TestDuplicateClipOntoOccupiedSlotNeedsConfirm(t *testing.T) {
	occupied := true
	stub := &handlerOSCStub{queryFn: func(_ context.Context, addr string, args ...any) ([]any, error) {
		if addr == "/live/clip/get/name" {
			return []any{args[0], args[1], "Old Take"}, nil
		}
		return []any{args[0], args[1], occupied}, nil
	}}
	srv := newTestMCPServer(t, stub)
	args := map[string]any{"action": "duplicate", "track_index": 0, "clip_index": 0, "target_track_index": 2, "target_clip_index": 3}

	res := callMCPTool(t, srv, "ableton_clip_action", args)
	if !res.IsError || !strings.Contains(res.Text, "confirm_required") || !strings.Contains(res.Text, "track 2 slot 3") || !strings.Contains(res.Text, "Old Take") {
		t.Errorf("preview = %+v", res)
	}
	if len(stub.sends) != 0 {
		t.Fatalf("sent %v without confirm", stub.sends)
	}

	args["confirm"] = true
	if res := callMCPTool(t, srv, "ableton_clip_action", args); res.IsError || len(stub.sends) != 1 {
		t.Errorf("confirmed = %+v, sent %v", res, stub.sends)
	}

	delete(args, "confirm")
	occupied = false
	if res := callMCPTool(t, srv, "ableton_clip_action", args); res.IsError || len(stub.sends) != 2 {
		t.Errorf("onto an empty slot = %+v, sent %v", res, stub.sends)
	}
}

func TestRequireConfirm(t *testing.T) {
	if err := requireConfirm(true, "delete_track", "x"); err != nil {
		t.Fatalf("confirm true should pass: %v", err)
	}
	err := requireConfirm(false, "delete_track", "track 0")
	if err == nil {
		t.Fatal("expected error")
	}
	ae, ok := err.(*ActionableError)
	if !ok || ae.Code != "confirm_required" {
		t.Fatalf("got %#v", err)
	}
	if !strings.Contains(err.Error(), "next:") {
		t.Errorf("error missing next step: %v", err)
	}
}

func TestActionableErrorFormat(t *testing.T) {
	err := actionable("no_clip", "slot empty", "Create a clip first.")
	got := err.Error()
	if !strings.Contains(got, "no_clip:") || !strings.Contains(got, "next: Create a clip first.") {
		t.Errorf("format = %q", got)
	}
}

func TestActionableErrorUnwrap(t *testing.T) {
	sentinel := errors.New("underlying cause")
	wrapped := wrapActionable(sentinel, "query_failed", "Retry.")
	if !errors.Is(wrapped, sentinel) {
		t.Errorf("errors.Is(wrapActionable(sentinel), sentinel) = false, want true")
	}
	if wrapActionable(nil, "query_failed", "Retry.") != nil {
		t.Errorf("wrapActionable(nil) should return nil")
	}
}
