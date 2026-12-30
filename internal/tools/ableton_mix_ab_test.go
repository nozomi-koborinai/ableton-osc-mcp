package tools

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mixer"
)

type mixABCall struct {
	address string
	index   int
	volume  float64
}

type mixABStub struct {
	volumes   map[int]float64
	failTrack *int
	calls     []mixABCall
}

func (s *mixABStub) Query(_ context.Context, address string, args ...any) ([]any, error) {
	switch address {
	case "/live/song/get/track_names":
		return []any{"Drums", "Bass"}, nil
	case "/live/track/get/volume":
		index := int(args[0].(int32))
		volume, ok := s.volumes[index]
		if !ok {
			return nil, errors.New("missing track volume")
		}
		return []any{int32(index), float32(volume)}, nil
	default:
		return nil, errors.New("unexpected query: " + address)
	}
}

func (s *mixABStub) Send(_ context.Context, address string, args ...any) error {
	if address != "/live/track/set/volume" {
		return errors.New("unexpected send: " + address)
	}
	index := int(args[0].(int32))
	volume := float64(args[1].(float32))
	s.calls = append(s.calls, mixABCall{address: address, index: index, volume: volume})
	if s.failTrack != nil && index == *s.failTrack {
		return errors.New("set volume failed")
	}
	s.volumes[index] = volume
	return nil
}

func TestCaptureMixSnapshot(t *testing.T) {
	t.Parallel()

	stub := &mixABStub{volumes: map[int]float64{0: 0.5, 1: 0.7}}
	got, err := mixer.CaptureSnapshot(context.Background(), live.New(stub), nil)
	if err != nil {
		t.Fatalf("CaptureSnapshot() error = %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("tracks = %#v, want two", got)
	}
	if got[0] != (mixer.TrackLevel{TrackIndex: 0, Volume: 0.5}) {
		t.Errorf("track 0 = %#v", got[0])
	}
}

func TestRestoreMixSnapshotPutsVolumesBack(t *testing.T) {
	t.Parallel()

	stub := &mixABStub{volumes: map[int]float64{0: 0.5, 1: 0.7}}
	c := live.New(stub)
	before, err := mixer.CaptureSnapshot(context.Background(), c, nil)
	if err != nil {
		t.Fatalf("CaptureSnapshot() error = %v", err)
	}
	stub.volumes[0], stub.volumes[1] = 0.6, 0.6

	restored, err := mixer.RestoreSnapshot(context.Background(), c, before)
	if err != nil {
		t.Fatalf("RestoreSnapshot() error = %v", err)
	}
	if len(restored) != 2 || math.Abs(stub.volumes[0]-0.5) > 1e-6 || math.Abs(stub.volumes[1]-0.7) > 1e-6 {
		t.Errorf("restored = %#v volumes=%v", restored, stub.volumes)
	}
}

func TestRestoreMixSnapshotRollsBackOnSetFailure(t *testing.T) {
	t.Parallel()

	failing := 1
	stub := &mixABStub{
		volumes:   map[int]float64{0: 0.6, 1: 0.6},
		failTrack: &failing,
	}
	_, err := mixer.RestoreSnapshot(context.Background(), live.New(stub), []mixer.TrackLevel{{TrackIndex: 0, Volume: 0.5}, {TrackIndex: 1, Volume: 0.7}})
	if err == nil {
		t.Fatal("RestoreSnapshot() error = nil, want error")
	}
	if math.Abs(stub.volumes[0]-0.6) > 1e-6 {
		t.Errorf("track 0 volume = %v, want rollback to 0.6", stub.volumes[0])
	}
}

func TestRestoreMixSnapshotValidation(t *testing.T) {
	t.Parallel()

	stub := &mixABStub{volumes: map[int]float64{0: 0.5}}
	c := live.New(stub)
	if _, err := mixer.RestoreSnapshot(context.Background(), c, nil); err == nil {
		t.Fatal("an empty snapshot should fail")
	}
	if _, err := mixer.RestoreSnapshot(context.Background(), c, []mixer.TrackLevel{{TrackIndex: 0, Volume: 1.3}}); err == nil {
		t.Fatal("a volume outside 0-1 should fail")
	}
	if len(stub.calls) != 0 {
		t.Errorf("calls = %v, want nothing sent", stub.calls)
	}
}
