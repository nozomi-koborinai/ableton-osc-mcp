package tools

import (
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestParseReturnTracks(t *testing.T) {
	res := []interface{}{int32(2), "A", "B"}
	returns, err := live.ParseReturnTracks(res)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(returns) != 2 || returns[0].Name != "A" || returns[1].Index != 1 {
		t.Fatalf("returns = %+v", returns)
	}
}

func TestParseReturnTracksEmpty(t *testing.T) {
	returns, err := live.ParseReturnTracks([]interface{}{int32(0)})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if returns == nil || len(returns) != 0 {
		t.Fatalf("want empty list, got %+v", returns)
	}
}

func TestParseDeviceRoutingListOK(t *testing.T) {
	res := []interface{}{int32(1), int32(0), "ok", "Drums", "Kick"}
	track, device, names, err := live.ParseDeviceRoutingList(res)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if track != 1 || device != 0 || len(names) != 2 || names[0] != "Drums" {
		t.Fatalf("got %d %d %v", track, device, names)
	}
}

func TestParseDeviceRoutingListUnsupported(t *testing.T) {
	res := []interface{}{int32(0), int32(0), "unsupported"}
	_, _, _, err := live.ParseDeviceRoutingList(res)
	mapped := mapSidechainError(err)
	if mapped == nil || !strings.Contains(mapped.Error(), "unsupported_device") {
		t.Fatalf("got %v", mapped)
	}
	if !strings.Contains(mapped.Error(), "next:") {
		t.Errorf("missing next step: %v", mapped)
	}
}

func TestParseDeviceRoutingSetNotFound(t *testing.T) {
	res := []interface{}{int32(0), int32(0), "not_found", "Ghost", "Drums", "Bass"}
	_, err := live.ParseDeviceRoutingSet(res)
	mapped := mapSidechainError(err)
	if mapped == nil || !strings.Contains(mapped.Error(), "routing_not_found") {
		t.Fatalf("got %v", mapped)
	}
	if !strings.Contains(mapped.Error(), "Drums") {
		t.Errorf("options missing from error: %v", mapped)
	}
}

func TestParseDeviceRoutingSetOK(t *testing.T) {
	got, err := live.ParseDeviceRoutingSet([]interface{}{int32(0), int32(0), "set", "Drums"})
	if err != nil || got != "Drums" {
		t.Fatalf("got %q err=%v", got, err)
	}
}
