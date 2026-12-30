package mixer

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

type fakeTransport struct {
	volumes   map[int]float64
	meterGain map[int]float64
	failSet   int
	setCalls  int
}

func (f *fakeTransport) Send(_ context.Context, addr string, args ...any) error {
	if addr == "/live/track/set/volume" {
		f.setCalls++
		if f.failSet > 0 && f.setCalls == f.failSet {
			return errors.New("udp send failed")
		}
		idx := int(args[0].(int32))
		f.volumes[idx] = float64(args[1].(float32))
	}
	return nil
}

func (f *fakeTransport) Query(_ context.Context, addr string, args ...any) ([]any, error) {
	switch addr {
	case "/live/song/get/track_names":
		return []any{"Drums", "Bass"}, nil
	case "/live/track/get/volume":
		idx := int(args[0].(int32))
		return []any{int32(idx), float32(f.volumes[idx])}, nil
	case "/live/track/get/output_meter_level":
		idx := int(args[0].(int32))
		return []any{int32(idx), float32(f.volumes[idx] * f.meterGain[idx])}, nil
	case "/live/song/get/track_volumes_db":
		return nil, osc.ErrQueryTimeout
	}
	return nil, errors.New("unexpected query: " + addr)
}

func TestAutogainHonorsContextCancellation(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	tr := &fakeTransport{
		volumes:   map[int]float64{0: 0.2},
		meterGain: map[int]float64{0: 0.5},
	}
	settle := 500
	go func() {
		time.Sleep(15 * time.Millisecond)
		cancel()
	}()

	_, err := Autogain(ctx, live.New(tr), AutogainOptions{
		TrackIndices: []int{0},
		SettleMs:     &settle,
	}, nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Autogain() error = %v, want context.Canceled", err)
	}
}

func TestSnapshotRollbackOnFailure(t *testing.T) {
	t.Parallel()

	tr := &fakeTransport{
		volumes: map[int]float64{0: 0.5, 1: 0.6},
		failSet: 2,
	}
	_, err := RestoreSnapshot(context.Background(), live.New(tr), []TrackLevel{
		{TrackIndex: 0, Volume: 0.8},
		{TrackIndex: 1, Volume: 0.9},
	})
	if err == nil {
		t.Fatal("RestoreSnapshot() expected failure")
	}
	if math.Abs(tr.volumes[0]-0.5) > 1e-6 {
		t.Errorf("track 0 volume after rollback = %v, want 0.5", tr.volumes[0])
	}
}

func TestMapErrorProducesActionableErrors(t *testing.T) {
	t.Parallel()

	err := MapError(live.ErrMixerDBPatchMissing)
	if !IsDBPatchMissing(err) {
		t.Error("IsDBPatchMissing() = false, want true")
	}
	var ae *actionerr.Error
	if !errors.As(err, &ae) || ae.Code != "mixer_db_patch_missing" {
		t.Errorf("MapError(patch missing) = %v", err)
	}
}
