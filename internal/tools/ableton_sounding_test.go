package tools

import (
	"context"
	"reflect"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestSnapshotFull(t *testing.T) {
	stub := snapshotQuerierStub{results: map[string]snapshotQueryResult{
		"/live/song/get/tempo":       {values: []any{float32(90)}},
		"/live/song/get/is_playing":  {values: []any{false}},
		"/live/song/get/num_tracks":  {values: []any{int32(1)}},
		"/live/song/get/scenes/name": {values: []any{"Intro"}},
		"/live/song/get/track_data": {values: []any{
			"Drums", false, false, int32(-1), true,
		}},
		"/live/track/get/devices/name":       {values: []any{int32(0), "Boom Bap Kit"}},
		"/live/track/get/devices/class_name": {values: []any{int32(0), "DrumGroupDevice"}},
		"/live/song/get/return_tracks":       {values: []any{int32(1), "A-Reverb"}},
	}}
	got, err := buildSnapshot(context.Background(), live.New(stub), SnapshotInput{Detail: "full"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.TempoBPM != 90 || got.IsPlaying || len(got.Scenes) != 1 || got.Scenes[0].Name != "Intro" {
		t.Errorf("header = %+v", got)
	}
	if len(got.ReturnTracks) != 1 || got.ReturnTracks[0].Name != "A-Reverb" {
		t.Errorf("return tracks = %+v", got.ReturnTracks)
	}
	if len(got.Tracks) != 1 || got.Tracks[0].Name != "Drums" {
		t.Fatalf("tracks = %+v", got.Tracks)
	}
	if len(got.Tracks[0].Devices) != 1 || got.Tracks[0].Devices[0].ClassName != "DrumGroupDevice" {
		t.Errorf("devices = %+v", got.Tracks[0].Devices)
	}
	if !reflect.DeepEqual(got.Tracks[0].ClipSlotsOccupied, []int{0}) {
		t.Errorf("occupied = %v", got.Tracks[0].ClipSlotsOccupied)
	}
}
