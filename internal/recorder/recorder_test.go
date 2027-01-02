package recorder

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestLocateWindow(t *testing.T) {
	t.Parallel()

	take := Take{
		TempoBPM:      120,
		BeatsPerBar:   4,
		RecordOnBeat:  2,
		WindowStart:   4,
		WindowBeats:   8,
		RecordOffBeat: 12,
	}
	// Quantized file length = (12-4) * 0.5 = 4.0s
	start, end, err := LocateWindow(4.0, take)
	if err != nil || math.Abs(start) > 1e-6 || math.Abs(end-4.0) > 1e-6 {
		t.Errorf("LocateWindow(quantized) = (%v, %v, %v), want (0, 4, nil)", start, end, err)
	}
	// Immediate file length = (12-2) * 0.5 = 5.0s -> starts at (4-2)*0.5 = 1.0s
	start, end, err = LocateWindow(5.0, take)
	if err != nil || math.Abs(start-1.0) > 1e-6 || math.Abs(end-5.0) > 1e-6 {
		t.Errorf("LocateWindow(immediate) = (%v, %v, %v), want (1, 5, nil)", start, end, err)
	}
	// Too short
	_, _, err = LocateWindow(2.0, take)
	var ae *actionerr.Error
	if !errors.As(err, &ae) || ae.Code != "recording_too_short" {
		t.Errorf("LocateWindow(short) error = %v, want recording_too_short", err)
	}
}

type cancelRecTransport struct {
	armed   map[int]bool
	recOn   bool
	quant   int
	selScn  int
	disarmN int
}

func (f *cancelRecTransport) Send(_ context.Context, addr string, args ...any) error {
	switch addr {
	case "/live/track/set/arm":
		idx := int(args[0].(int32))
		on := args[1].(int32) != 0
		f.armed[idx] = on
		if idx == 1 && !on {
			f.disarmN++
		}
	case "/live/song/set/session_record":
		f.recOn = args[0].(int32) != 0
	case "/live/song/set/clip_trigger_quantization":
		f.quant = int(args[0].(int32))
	case "/live/view/set/selected_scene":
		f.selScn = int(args[0].(int32))
	}
	return nil
}

func (f *cancelRecTransport) Query(_ context.Context, addr string, args ...any) ([]any, error) {
	switch addr {
	case "/live/song/get/tempo":
		return []any{float32(120)}, nil
	case "/live/song/get/signature_numerator", "/live/song/get/signature_denominator":
		return []any{int32(4)}, nil
	case "/live/song/get/is_playing":
		return []any{int32(1)}, nil
	case "/live/song/get/num_scenes":
		return []any{int32(2)}, nil
	case "/live/song/get/track_names":
		return []any{"Drums", "Bounce"}, nil
	case "/live/track/get/available_input_routing_types":
		return []any{int32(1), "Resampling"}, nil
	case "/live/track/get/clips/name":
		return []any{int32(1), nil, nil}, nil
	case "/live/song/get/clip_trigger_quantization":
		return []any{int32(f.quant)}, nil
	case "/live/view/get/selected_scene":
		return []any{int32(f.selScn)}, nil
	case "/live/song/get/track_data":
		prop := args[2].(string)
		switch prop {
		case "track.has_audio_input":
			return []any{int32(1), int32(0)}, nil
		case "track.can_be_armed":
			return []any{int32(1), int32(1)}, nil
		case "track.arm":
			var a0, a1 int32
			if f.armed[0] {
				a0 = 1
			}
			if f.armed[1] {
				a1 = 1
			}
			return []any{a0, a1}, nil
		case "clip_slot.has_clip":
			return []any{int32(0), int32(0)}, nil
		case "clip_slot.has_stop_button":
			return []any{int32(1), int32(1)}, nil
		}
	case "/live/clip_slot/get/has_stop_button":
		return []any{args[0], args[1], int32(1)}, nil
	case "/live/track/get/arm":
		// Keep reporting unarmed so waitForArm polls and hits ctx cancellation.
		return []any{args[0], int32(0)}, nil
	case "/live/song/get/session_record_status":
		return []any{int32(0)}, nil
	}
	return nil, errors.New("unexpected query: " + addr)
}

func TestRecordPassCancelsWaitForArmAndRestoresState(t *testing.T) {
	t.Parallel()

	f := &cancelRecTransport{
		armed:  map[int]bool{0: true, 1: false},
		quant:  1,
		selScn: 0,
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancel()
	}()

	_, err := RecordPass(ctx, live.New(f), Deps{}, Plan{
		TrackName: "Bounce",
		Spans:     []Span{{Bars: 2}},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("RecordPass() error = %v, want context.Canceled", err)
	}
	if !f.armed[0] {
		t.Error("other track 0 was not re-armed after cancellation")
	}
	if f.disarmN == 0 {
		t.Error("recording track 1 was not disarmed on cleanup")
	}
	if f.quant != 1 {
		t.Errorf("quantization = %d, want restored 1", f.quant)
	}
}

func TestRecordCheckDelayLeavesRoomBeforeTheNextCommand(t *testing.T) {
	t.Parallel()

	scene := 0
	for _, tc := range []struct {
		name              string
		spans             []Span
		beatsPerBar, lead float64
		want              float64
	}{
		{"4/4", []Span{{Bars: 1}}, 4, 1, 0.5},
		{"2/4", []Span{{Bars: 1}}, 2, 1, 0.5},
		{"3/8", []Span{{Bars: 1}}, 1.5, 1, 0.25},
		{"1/4 before a launch", []Span{{Bars: 1}, {SceneIndex: &scene, Bars: 4}}, 1, 0.5, 0.25},
		{"1/4 before a tail", []Span{{Bars: 1}, {StopClips: true, Bars: 4}}, 1, 0.5, 0.25},
		{"1/4 playing on", []Span{{Bars: 1}, {Bars: 4}}, 1, 0.5, 0.5},
	} {
		if got := recordCheckDelay(tc.spans, tc.beatsPerBar, tc.lead); got != tc.want {
			t.Errorf("%s: recordCheckDelay() = %v, want %v", tc.name, got, tc.want)
		}
	}
}
