package tools

import (
	"context"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
)

func TestCaptureMixSnapshotShowsLevelsInDB(t *testing.T) {
	t.Parallel()

	f := &fakeMixer{volumes: []float64{0.85, 0.6}}
	c := live.New(f)
	got, err := mixer.CaptureSnapshot(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("CaptureSnapshot() error = %v", err)
	}
	if len(got) != 2 || got[0].VolumeDB != "0.0 dB" || got[1].VolumeDB != "-10.0 dB" {
		t.Errorf("tracks = %+v", got)
	}

	f.noPatch = true
	got, err = mixer.CaptureSnapshot(context.Background(), c, nil)
	if err != nil || len(got) != 2 || got[0].VolumeDB != "" {
		t.Errorf("without the patch: tracks = %+v, err = %v; want raw volumes and no dB", got, err)
	}
}
