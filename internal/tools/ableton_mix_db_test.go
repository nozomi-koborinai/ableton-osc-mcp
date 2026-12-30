package tools

import (
	"context"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestCaptureMixSnapshotShowsLevelsInDB(t *testing.T) {
	t.Parallel()

	f := &fakeMixer{volumes: []float64{0.85, 0.6}}
	c := live.New(f)
	got, err := captureMixSnapshot(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("captureMixSnapshot() error = %v", err)
	}
	if len(got.Tracks) != 2 || got.Tracks[0].VolumeDB != "0.0 dB" || got.Tracks[1].VolumeDB != "-10.0 dB" {
		t.Errorf("tracks = %+v", got.Tracks)
	}

	f.noPatch = true
	got, err = captureMixSnapshot(context.Background(), c, nil)
	if err != nil || len(got.Tracks) != 2 || got.Tracks[0].VolumeDB != "" {
		t.Errorf("without the patch: tracks = %+v, err = %v; want raw volumes and no dB", got.Tracks, err)
	}
}
