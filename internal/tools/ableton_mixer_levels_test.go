package tools

import (
	"context"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestMixerLevelSetTrackVolumeInDB(t *testing.T) {
	t.Parallel()

	f := &fakeMixer{volumes: []float64{0.85, 0.85}}
	c := live.New(f)
	got, err := handleMixerLevel(context.Background(), c, MixerLevelInput{TrackIndex: 1, DB: ptr(-6)})
	if err != nil {
		t.Fatalf("handleMixerLevel() error = %v", err)
	}
	if got.TrackIndex != 1 || got.Display != "-6.0 dB" || got.SendIndex != nil {
		t.Errorf("got = %+v, want track 1 at -6.0 dB", got)
	}
	if _, err := handleMixerLevel(context.Background(), c, MixerLevelInput{TrackIndex: -2, DB: ptr(-6)}); err == nil {
		t.Error("track_index < -1 should fail")
	}
}

func TestMixerLevelKeepsAcceptingRawValues(t *testing.T) {
	t.Parallel()

	f := &fakeMixer{volumes: []float64{0.85}, noPatch: true}
	got, err := handleMixerLevel(context.Background(), live.New(f), MixerLevelInput{TrackIndex: 0, Value: ptr(0.5)})
	if err != nil {
		t.Fatalf("handleMixerLevel() error = %v", err)
	}
	if got.Value != 0.5 || got.Display != "" || f.volumes[0] != 0.5 {
		t.Errorf("got = %+v, live = %v; want raw 0.5 applied on an old patch", got, f.volumes[0])
	}
}

func TestMixerLevelSetTrackSendByDelta(t *testing.T) {
	t.Parallel()

	f := &fakeMixer{volumes: []float64{0.85}, sends: map[[2]int]float64{{0, 1}: 0.6}} // -10.0 dB
	sendIdx := 1
	got, err := handleMixerLevel(context.Background(), live.New(f), MixerLevelInput{TrackIndex: 0, SendIndex: &sendIdx, DeltaDB: ptr(4)})
	if err != nil {
		t.Fatalf("handleMixerLevel(send) error = %v", err)
	}
	if got.Display != "-6.0 dB" || got.SendIndex == nil || *got.SendIndex != 1 {
		t.Errorf("got = %+v, want send 1 at -6.0 dB", got)
	}
}

func TestMixerLevelSetMasterVolumeInDB(t *testing.T) {
	t.Parallel()

	f := &fakeMixer{master: 0.85}
	c := live.New(f)
	got, err := handleMixerLevel(context.Background(), c, MixerLevelInput{TrackIndex: live.MasterTrack, DB: ptr(-3)})
	if err != nil {
		t.Fatalf("handleMixerLevel(master) error = %v", err)
	}
	if got.Display != "-3.0 dB" || got.TrackIndex != live.MasterTrack || got.SendIndex != nil {
		t.Errorf("got = %+v, want -3.0 dB on Master", got)
	}
}

func TestMixerLevelReadTrackIncludesSendsInDB(t *testing.T) {
	t.Parallel()

	f := &fakeMixer{volumes: []float64{0.85}, sends: map[[2]int]float64{{0, 0}: 0.85, {0, 1}: 0}}
	c := live.New(f)
	got, err := handleMixerLevel(context.Background(), c, MixerLevelInput{TrackIndex: 0})
	if err != nil {
		t.Fatalf("handleMixerLevel(read track) error = %v", err)
	}
	if len(got.Sends) != 2 || got.Sends[0].ReturnName != "A-Reverb" || got.Sends[0].Display != "0.0 dB" || got.Sends[1].Display != "-inf dB" {
		t.Errorf("sends = %+v", got.Sends)
	}

	f.noPatch = true
	got, err = handleMixerLevel(context.Background(), c, MixerLevelInput{TrackIndex: 0})
	if err != nil || len(got.Sends) != 2 || got.Sends[0].Display != "" {
		t.Errorf("without the patch: sends = %+v, err = %v; want raw values and no display", got.Sends, err)
	}
}

func TestMixerLevelReadMasterShowsLevelInDB(t *testing.T) {
	t.Parallel()

	f := &fakeMixer{master: 0.6}
	c := live.New(f)
	got, err := handleMixerLevel(context.Background(), c, MixerLevelInput{TrackIndex: live.MasterTrack})
	if err != nil || got.Display != "-10.0 dB" {
		t.Errorf("got = %+v, %v; want -10.0 dB", got, err)
	}
	f.noPatch = true
	got, err = handleMixerLevel(context.Background(), c, MixerLevelInput{TrackIndex: live.MasterTrack})
	if err != nil || got.Display != "" || got.Value == 0 {
		t.Errorf("without the patch: got = %+v, %v; want the raw volume and no display", got, err)
	}
}
