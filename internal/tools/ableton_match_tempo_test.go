package tools

import (
	"context"
	"errors"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

type matchTempoStub struct {
	hasClip  bool
	isAudio  bool
	warping  bool
	warpMode int32
	tempo    float64
	length   float64
	calls    []string
	sendErr  map[string]error
	queryErr map[string]error
}

func (s *matchTempoStub) Query(_ context.Context, address string, args ...any) ([]any, error) {
	if err := s.queryErr[address]; err != nil {
		return nil, err
	}
	switch address {
	case "/live/clip_slot/get/has_clip":
		return []any{args[0], args[1], s.hasClip}, nil
	case "/live/clip/get/is_audio_clip":
		if !s.hasClip {
			return nil, errors.New("clip slot empty")
		}
		return []any{args[0], args[1], s.isAudio}, nil
	case "/live/song/get/tempo":
		return []any{float32(s.tempo)}, nil
	case "/live/clip/get/length":
		return []any{args[0], args[1], float32(s.length)}, nil
	case "/live/clip/get/warping":
		return []any{args[0], args[1], s.warping}, nil
	case "/live/clip/get/warp_mode":
		return []any{args[0], args[1], s.warpMode}, nil
	default:
		return nil, errors.New("unexpected query: " + address)
	}
}

func (s *matchTempoStub) Send(_ context.Context, address string, args ...any) error {
	s.calls = append(s.calls, address)
	if err := s.sendErr[address]; err != nil {
		return err
	}
	switch address {
	case "/live/clip/set/warping":
		s.warping = true
		if s.length > 0 {
			s.length = s.length * 1.25
		}
	case "/live/clip/set/warp_mode":
		if len(args) >= 3 {
			if v, ok := args[2].(int32); ok {
				s.warpMode = v
			}
		}
	}
	return nil
}

func TestClipPropertiesMatchTempo(t *testing.T) {
	t.Parallel()

	stub := &matchTempoStub{
		hasClip: true,
		isAudio: true,
		tempo:   128,
		length:  4,
	}
	got, err := handleClipProperties(context.Background(), live.New(stub), ClipPropertiesInput{
		TrackIndex: 0,
		ClipIndex:  1,
		MatchTempo: true,
		WarpMode:   "Complex",
		Fire:       true,
	})
	if err != nil {
		t.Fatalf("handleClipProperties(match_tempo) error = %v", err)
	}
	if got.Warping == nil || !*got.Warping || got.WarpModeName != "Complex" || got.TempoBPM == nil || *got.TempoBPM != 128 || got.Fired == nil || !*got.Fired {
		t.Errorf("got = %#v", got)
	}
	if got.LengthBeatsBefore == nil || *got.LengthBeatsBefore != 4 || got.LengthBeats <= 4 {
		t.Errorf("lengths before/after = %v / %v", got.LengthBeatsBefore, got.LengthBeats)
	}
	if !containsCall(stub.calls, "/live/clip/set/warping") || !containsCall(stub.calls, "/live/clip/set/warp_mode") {
		t.Errorf("calls = %v", stub.calls)
	}
}

func TestClipPropertiesMatchTempoRejectsMIDI(t *testing.T) {
	t.Parallel()

	_, err := handleClipProperties(context.Background(), live.New(&matchTempoStub{hasClip: true, isAudio: false, tempo: 120, length: 4}), ClipPropertiesInput{
		TrackIndex: 0,
		ClipIndex:  0,
		MatchTempo: true,
	})
	if err == nil {
		t.Fatal("expected MIDI rejection")
	}
}

func TestClipPropertiesMatchTempoRejectsEmptySlot(t *testing.T) {
	t.Parallel()

	_, err := handleClipProperties(context.Background(), live.New(&matchTempoStub{hasClip: false}), ClipPropertiesInput{
		TrackIndex: 0,
		ClipIndex:  0,
		MatchTempo: true,
	})
	if err == nil {
		t.Fatal("expected empty slot error")
	}
}

func containsCall(calls []string, want string) bool {
	for _, call := range calls {
		if call == want {
			return true
		}
	}
	return false
}
