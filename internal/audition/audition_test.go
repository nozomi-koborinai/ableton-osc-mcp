package audition

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestStateForAndCommandsBetween(t *testing.T) {
	t.Parallel()

	base := State{
		Clips:   map[int]int{2: 0, 5: -1},
		Volumes: map[int]float64{2: 0.7, 3: 0.85},
		Devices: map[[2]int]bool{{3, 1}: true},
	}
	b := StateFor(base, VariantState{Clips: map[int]int{2: 1}, Volumes: map[int]float64{3: 0.6}})
	c := StateFor(base, VariantState{Clips: map[int]int{5: 2}, Devices: map[[2]int]bool{{3, 1}: false}})

	wantXB := []Command{
		{Kind: CmdFireClip, TrackIndex: 2, SlotIndex: 1, Quantized: true},
		{Kind: CmdSetVolume, TrackIndex: 3, Volume: 0.6},
	}
	if got := CommandsBetween(base, b); !reflect.DeepEqual(got, wantXB) {
		t.Errorf("X -> B = %+v, want %+v", got, wantXB)
	}

	wantCX := []Command{
		{Kind: CmdStopTrack, TrackIndex: 5, Quantized: true},
		{Kind: CmdSetDeviceActive, TrackIndex: 3, DeviceIndex: 1, Active: true},
	}
	if got := CommandsBetween(c, base); !reflect.DeepEqual(got, wantCX) {
		t.Errorf("C -> X = %+v, want %+v", got, wantCX)
	}

	if got := CommandsBetween(b, b); len(got) != 0 {
		t.Errorf("B -> B = %+v, want empty", got)
	}
}

type fakeAuditionTransport struct {
	tempo       float64
	sigNum      int
	playing     bool
	songTime    float64
	quant       int
	trackNames  []string
	playingSlot map[int]int
	hasClip     map[[2]int]bool
	volumes     map[int]float64
	restoredVol bool
}

func (f *fakeAuditionTransport) Send(_ context.Context, addr string, args ...any) error {
	switch addr {
	case "/live/song/set/clip_trigger_quantization":
		f.quant = int(args[0].(int32))
	case "/live/song/start_playing":
		f.playing = true
	case "/live/song/stop_playing":
		f.playing = false
	case "/live/track/set/name":
		idx := int(args[0].(int32))
		if idx >= 0 && idx < len(f.trackNames) {
			f.trackNames[idx] = fmt.Sprint(args[1])
		}
	case "/live/clip_slot/fire":
		f.playingSlot[int(args[0].(int32))] = int(args[1].(int32))
	case "/live/track/set/volume":
		idx := int(args[0].(int32))
		vol := float64(args[1].(float32))
		f.volumes[idx] = vol
		if vol == 0.85 {
			f.restoredVol = true
		}
	}
	return nil
}

func (f *fakeAuditionTransport) Query(_ context.Context, addr string, args ...any) ([]any, error) {
	switch addr {
	case "/live/song/get/num_tracks":
		return []any{int32(len(f.trackNames))}, nil
	case "/live/song/get/num_scenes":
		return []any{int32(4)}, nil
	case "/live/song/get/track_names":
		out := make([]any, len(f.trackNames))
		for i, n := range f.trackNames {
			out[i] = n
		}
		return out, nil
	case "/live/clip_slot/get/has_clip":
		k := [2]int{int(args[0].(int32)), int(args[1].(int32))}
		if f.hasClip[k] {
			return []any{int32(k[0]), int32(k[1]), int32(1)}, nil
		}
		return []any{int32(k[0]), int32(k[1]), int32(0)}, nil
	case "/live/track/get/playing_slot_index":
		idx := int(args[0].(int32))
		return []any{int32(idx), int32(f.playingSlot[idx])}, nil
	case "/live/song/get/tempo":
		return []any{float32(f.tempo)}, nil
	case "/live/song/get/signature_numerator":
		return []any{int32(f.sigNum)}, nil
	case "/live/song/get/signature_denominator":
		return []any{int32(4)}, nil
	case "/live/song/get/is_playing":
		if f.playing {
			return []any{int32(1)}, nil
		}
		return []any{int32(0)}, nil
	case "/live/song/get/clip_trigger_quantization":
		return []any{int32(f.quant)}, nil
	case "/live/song/get/current_song_time":
		return []any{float32(f.songTime)}, nil
	}
	return nil, errors.New("unexpected query: " + addr)
}

func TestRunRestoresStateOnContextCancellation(t *testing.T) {
	t.Parallel()

	f := &fakeAuditionTransport{
		tempo:       120,
		sigNum:      4,
		playing:     true,
		songTime:    0,
		quant:       1,
		trackNames:  []string{"Drums", IndicatorTrackName},
		playingSlot: map[int]int{0: 0},
		hasClip:     map[[2]int]bool{{0, 0}: true, {0, 1}: true},
		volumes:     map[int]float64{0: 0.85},
	}

	ctx, cancel := context.WithCancel(context.Background())
	// Advance song time on sleeps until we enter variant B, then cancel ctx.
	sleeps := 0
	sleep := func(callCtx context.Context, d time.Duration) error {
		if err := callCtx.Err(); err != nil {
			return err
		}
		sleeps++
		f.songTime += d.Seconds() * f.tempo / 60
		if f.playingSlot[0] == 1 && sleeps > 5 {
			cancel()
			return context.Canceled
		}
		return nil
	}

	_, err := Run(ctx, live.New(f), sleep, Request{
		Variants: []Variant{
			{Label: "X", Description: "current"},
			{Label: "B", Description: "alt clip", Clips: []Clip{{TrackIndex: 0, ClipIndex: 1}}},
		},
		BarsPerVariant: 2,
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Run() error = %v, want wrapped context.Canceled", err)
	}
	var ae *actionerr.Error
	if !errors.As(err, &ae) || ae.Code != "audition_failed" {
		t.Errorf("error = %v, want actionable audition_failed", err)
	}
	if f.playingSlot[0] != 0 {
		t.Errorf("playing slot after cancellation = %d, want baseline 0", f.playingSlot[0])
	}
	if f.quant != 1 {
		t.Errorf("quantization after cancellation = %d, want restored 1", f.quant)
	}
	if f.trackNames[1] != IndicatorTrackName {
		t.Errorf("indicator name after cancellation = %q, want %q", f.trackNames[1], IndicatorTrackName)
	}
}
