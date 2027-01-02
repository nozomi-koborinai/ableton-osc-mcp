package live

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

type sentCall struct {
	addr string
	args []any
}

type mockTransport struct {
	sent    []sentCall
	queried []sentCall
	onQuery func(ctx context.Context, addr string, args ...any) ([]any, error)
	onSend  func(ctx context.Context, addr string, args ...any) error
}

func (m *mockTransport) Send(ctx context.Context, addr string, args ...any) error {
	m.sent = append(m.sent, sentCall{addr: addr, args: args})
	if m.onSend != nil {
		return m.onSend(ctx, addr, args...)
	}
	return nil
}

func (m *mockTransport) Query(ctx context.Context, addr string, args ...any) ([]any, error) {
	m.queried = append(m.queried, sentCall{addr: addr, args: args})
	if m.onQuery != nil {
		return m.onQuery(ctx, addr, args...)
	}
	return nil, fmt.Errorf("unexpected query %s", addr)
}

func TestSongDomainMethods(t *testing.T) {
	ctx := context.Background()
	tr := &mockTransport{
		onQuery: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/test":
				return []any{"ok"}, nil
			case "/live/song/get/tempo":
				return []any{float32(124.5)}, nil
			case "/live/song/get/is_playing":
				return []any{int32(1)}, nil
			case "/live/song/get/signature_numerator":
				return []any{int32(4)}, nil
			case "/live/song/get/signature_denominator":
				return []any{int32(4)}, nil
			case "/live/song/get/current_song_time":
				return []any{float32(16.25)}, nil
			case "/live/song/get/clip_trigger_quantization":
				return []any{int32(4)}, nil
			case "/live/song/get/session_record":
				return []any{int32(1)}, nil
			case "/live/song/get/session_record_status":
				return []any{int32(2)}, nil
			case "/live/view/get/selected_track":
				return []any{int32(3)}, nil
			case "/live/view/get/selected_scene":
				return []any{int32(1)}, nil
			case "/live/song/get/cue_points":
				return []any{"Intro", float32(0), "Drop", float32(32)}, nil
			default:
				return nil, fmt.Errorf("unhandled %s", addr)
			}
		},
	}
	c := New(tr)
	if c.Transport() != tr {
		t.Fatal("Transport() did not return underlying transport")
	}

	if got, err := c.Test(ctx); err != nil || got != "ok" {
		t.Fatalf("Test = %q, %v", got, err)
	}
	if bpm, err := c.SetTempo(ctx, 124.5); err != nil || bpm != 124.5 {
		t.Fatalf("SetTempo = %v, %v", bpm, err)
	}
	if playing, err := c.IsPlaying(ctx); err != nil || !playing {
		t.Fatalf("IsPlaying = %v, %v", playing, err)
	}
	if err := c.StartPlaying(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.StopPlaying(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.StopAllClips(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.SetSongKey(ctx, 9, "Minor"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetMetronome(ctx, true); err != nil {
		t.Fatal(err)
	}
	if num, den, err := c.TimeSignature(ctx); err != nil || num != 4 || den != 4 {
		t.Fatalf("TimeSignature = %d/%d, %v", num, den, err)
	}
	if beat, err := c.CurrentSongTime(ctx); err != nil || beat != 16.25 {
		t.Fatalf("CurrentSongTime = %v, %v", beat, err)
	}
	if q, err := c.ClipTriggerQuantization(ctx); err != nil || q != 4 {
		t.Fatalf("ClipTriggerQuantization = %d, %v", q, err)
	}
	if err := c.SetClipTriggerQuantization(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if sr, err := c.SessionRecord(ctx); err != nil || !sr {
		t.Fatalf("SessionRecord = %v, %v", sr, err)
	}
	if err := c.SetSessionRecord(ctx, false); err != nil {
		t.Fatal(err)
	}
	if st, err := c.SessionRecordStatus(ctx); err != nil || st != 2 {
		t.Fatalf("SessionRecordStatus = %d, %v", st, err)
	}
	if err := c.SetBackToArranger(ctx, true); err != nil {
		t.Fatal(err)
	}
	if trIdx, err := c.SelectedTrack(ctx); err != nil || trIdx != 3 {
		t.Fatalf("SelectedTrack = %d, %v", trIdx, err)
	}
	if err := c.SetSelectedTrack(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if scIdx, err := c.SelectedScene(ctx); err != nil || scIdx != 1 {
		t.Fatalf("SelectedScene = %d, %v", scIdx, err)
	}
	if err := c.SetSelectedScene(ctx, 2); err != nil {
		t.Fatal(err)
	}
	cues, err := c.CuePoints(ctx)
	if err != nil || len(cues) != 2 || cues[1].Name != "Drop" || cues[1].Beat != 32 {
		t.Fatalf("CuePoints = %+v, %v", cues, err)
	}
}

func TestEnsureNamedTrackFindsExistingOrCreatesAndRestoresSelection(t *testing.T) {
	ctx := context.Background()

	t.Run("finds existing from end", func(t *testing.T) {
		tr := &mockTransport{
			onQuery: func(_ context.Context, addr string, _ ...any) ([]any, error) {
				if addr == "/live/song/get/track_names" {
					return []any{"Drums", "Bass", "Bounce"}, nil
				}
				return nil, fmt.Errorf("unexpected %s", addr)
			},
		}
		c := New(tr)
		idx, name, created, err := c.EnsureNamedTrack(ctx, TrackKindAudio, "Bounce", nil, func(context.Context, time.Duration) error { return nil })
		if err != nil || idx != 2 || name != "Bounce" || created {
			t.Fatalf("got idx=%d name=%q created=%v err=%v", idx, name, created, err)
		}
		if len(tr.sent) != 0 {
			t.Fatalf("expected no sends, got %+v", tr.sent)
		}
	})

	t.Run("creates audio track, polls num_tracks, names it, restores selection", func(t *testing.T) {
		polls := 0
		tr := &mockTransport{
			onQuery: func(_ context.Context, addr string, _ ...any) ([]any, error) {
				switch addr {
				case "/live/song/get/track_names":
					return []any{"Drums", "Bass"}, nil
				case "/live/view/get/selected_track":
					return []any{int32(1)}, nil
				case "/live/song/get/num_tracks":
					polls++
					if polls == 1 {
						return []any{int32(2)}, nil
					}
					return []any{int32(3)}, nil
				default:
					return nil, fmt.Errorf("unexpected %s", addr)
				}
			},
		}
		c := New(tr)
		idx, name, created, err := c.EnsureNamedTrack(ctx, TrackKindAudio, "Bounce", nil, func(context.Context, time.Duration) error { return nil })
		if err != nil || idx != 2 || name != "Bounce" || !created {
			t.Fatalf("got idx=%d name=%q created=%v err=%v", idx, name, created, err)
		}
		if polls != 2 {
			t.Fatalf("expected 2 num_tracks polls, got %d", polls)
		}
		if len(tr.sent) != 3 {
			t.Fatalf("expected 3 sends (create, rename, restore selection), got %+v", tr.sent)
		}
		if tr.sent[0].addr != "/live/song/create_audio_track" ||
			tr.sent[1].addr != "/live/track/set/name" ||
			tr.sent[2].addr != "/live/view/set/selected_track" {
			t.Fatalf("unexpected sends order: %+v", tr.sent)
		}
		if tr.sent[2].args[0] != int32(1) {
			t.Fatalf("expected restored selected_track=1, got %v", tr.sent[2].args)
		}
	})

	t.Run("honors context cancellation while polling", func(t *testing.T) {
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()
		tr := &mockTransport{
			onQuery: func(_ context.Context, addr string, _ ...any) ([]any, error) {
				switch addr {
				case "/live/view/get/selected_track":
					return []any{int32(0)}, nil
				case "/live/song/get/num_tracks":
					return []any{int32(1)}, nil
				default:
					return nil, nil
				}
			},
		}
		c := New(tr)
		_, err := c.AppendNamedTrack(cancelCtx, TrackKindMIDI, "Sections", 1, nil)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}

func TestTrackAndSceneDomainMethods(t *testing.T) {
	ctx := context.Background()
	tr := &mockTransport{
		onQuery: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/song/get/num_tracks":
				return []any{int32(2)}, nil
			case "/live/song/get/track_names":
				return []any{"Drums", "Bass"}, nil
			case "/live/track/get/name":
				return []any{args[0], "Drums"}, nil
			case "/live/track/get/arm":
				return []any{args[0], int32(1)}, nil
			case "/live/track/get/playing_slot_index":
				return []any{args[0], int32(-2)}, nil
			case "/live/track/get/input_routing_type":
				return []any{args[0], "Resampling"}, nil
			case "/live/track/get/available_input_routing_types":
				return []any{args[0], "Ext. In", "Resampling"}, nil
			case "/live/song/get/return_tracks":
				return []any{int32(2), "A-Reverb", "B-Delay"}, nil
			case "/live/track/get/send":
				return []any{args[0], args[1], float32(0.5)}, nil
			case "/live/song/get/num_scenes":
				return []any{int32(2)}, nil
			case "/live/song/get/scenes/name":
				return []any{"Intro", "Drop"}, nil
			case "/live/song/get/track_data":
				prop := fmt.Sprint(args[2])
				switch prop {
				case "track.solo":
					return []any{int32(0), int32(1)}, nil
				case "track.can_be_armed":
					return []any{int32(1), int32(1)}, nil
				case "track.arm":
					return []any{int32(1), int32(0)}, nil
				case "clip_slot.has_clip":
					if args[1] == int32(1) {
						return []any{int32(1), int32(0)}, nil
					}
					return []any{int32(1), int32(0), int32(0), int32(1)}, nil
				case "clip_slot.has_stop_button":
					return []any{int32(0)}, nil
				case "clip.length":
					return []any{float32(16), nil, nil, float32(8)}, nil
				case "track.name":
					return []any{
						"Drums", int32(0), int32(0), int32(0), int32(1), int32(0),
						"Bass", int32(1), int32(0), int32(-1), int32(0), int32(1),
					}, nil
				}
			}
			return nil, fmt.Errorf("unexpected %s %v", addr, args)
		},
	}
	c := New(tr)

	if n, err := c.NumTracks(ctx); err != nil || n != 2 {
		t.Fatalf("NumTracks = %d, %v", n, err)
	}
	if names, err := c.TrackNamesRange(ctx, 0, 2); err != nil || len(names) != 2 {
		t.Fatalf("TrackNamesRange = %v, %v", names, err)
	}
	if name, err := c.TrackName(ctx, 0); err != nil || name != "Drums" {
		t.Fatalf("TrackName = %q, %v", name, err)
	}
	if armed, err := c.TrackArm(ctx, 0); err != nil || !armed {
		t.Fatalf("TrackArm = %v, %v", armed, err)
	}
	if slot, err := c.PlayingSlotIndex(ctx, 0); err != nil || slot != -1 {
		t.Fatalf("PlayingSlotIndex = %d, %v", slot, err)
	}
	routing, err := c.TrackInputRouting(ctx, 0)
	if err != nil || routing.Current != "Resampling" || len(routing.Available) != 2 {
		t.Fatalf("TrackInputRouting = %+v, %v", routing, err)
	}
	rts, err := c.ReturnTracks(ctx)
	if err != nil || len(rts) != 2 || rts[1].Name != "B-Delay" {
		t.Fatalf("ReturnTracks = %+v, %v", rts, err)
	}
	if sv, err := c.TrackSend(ctx, 0, 1); err != nil || sv != 0.5 {
		t.Fatalf("TrackSend = %v, %v", sv, err)
	}
	if solos, err := c.AllTrackSoloStates(ctx); err != nil || len(solos) != 2 || !solos[1] {
		t.Fatalf("AllTrackSoloStates = %v, %v", solos, err)
	}
	if arms, err := c.AllTrackArmStates(ctx); err != nil || !arms[0] || arms[1] {
		t.Fatalf("AllTrackArmStates = %v, %v", arms, err)
	}
	if has, err := c.TrackClipSlotHasClip(ctx, 0); err != nil || len(has) != 2 || !has[0] {
		t.Fatalf("TrackClipSlotHasClip = %v, %v", has, err)
	}
	if stops, err := c.TrackClipSlotStopButtons(ctx, 0, 2); err != nil || stops[0] || !stops[1] {
		t.Fatalf("TrackClipSlotStopButtons = %v, %v", stops, err)
	}
	lengths, err := c.SessionClipLengths(ctx, 2, 2)
	if err != nil || lengths[0][0] != 16 || lengths[1][1] != 8 {
		t.Fatalf("SessionClipLengths = %v, %v", lengths, err)
	}
	tracksInScene, err := c.TracksWithClipInScene(ctx, 2, 2, 1)
	if err != nil || len(tracksInScene) != 1 || tracksInScene[0] != 1 {
		t.Fatalf("TracksWithClipInScene = %v, %v", tracksInScene, err)
	}
	grid, err := c.SoundingTrackGrid(ctx, 2, 2)
	if err != nil || len(grid) != 2 || !grid[1].Mute || len(grid[0].ClipSlotsOccupied) != 1 {
		t.Fatalf("SoundingTrackGrid = %+v, %v", grid, err)
	}
	if ns, err := c.NumScenes(ctx); err != nil || ns != 2 {
		t.Fatalf("NumScenes = %d, %v", ns, err)
	}
	if sns, err := c.SceneNames(ctx); err != nil || len(sns) != 2 {
		t.Fatalf("SceneNames = %v, %v", sns, err)
	}
	_ = c.FireScene(ctx, 0)
	_ = c.SetSceneName(ctx, 0, "A")
	_ = c.CreateScene(ctx, -1)
	_ = c.DuplicateScene(ctx, 0)
	_ = c.DeleteScene(ctx, 0)
}

func TestClipDomainMethods(t *testing.T) {
	ctx := context.Background()
	tr := &mockTransport{
		onQuery: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/clip_slot/get/has_clip":
				return []any{args[0], args[1], int32(1)}, nil
			case "/live/clip_slot/create_audio_clip":
				return []any{args[0], args[1], "created"}, nil
			case "/live/clip/get/notes":
				return []any{int32(0), int32(0), int32(36), float32(0), float32(0.5), int32(100), int32(0)}, nil
			case "/live/clip/get/is_audio_clip":
				return []any{args[0], args[1], int32(1)}, nil
			case "/live/clip/get/length":
				return []any{args[0], args[1], float32(16)}, nil
			case "/live/clip/get/start_marker":
				return []any{args[0], args[1], float32(0)}, nil
			case "/live/clip/get/end_marker":
				return []any{args[0], args[1], float32(16)}, nil
			case "/live/clip/get/loop_start":
				return []any{args[0], args[1], float32(0)}, nil
			case "/live/clip/get/loop_end":
				return []any{args[0], args[1], float32(16)}, nil
			case "/live/clip/get/file_path":
				return []any{args[0], args[1], "/tmp/loop.wav"}, nil
			case "/live/clip/get/gain":
				return []any{args[0], args[1], float32(0.4)}, nil
			case "/live/clip/get/gain_display_string":
				return []any{args[0], args[1], "0.0 dB"}, nil
			case "/live/clip/get/pitch_coarse":
				return []any{args[0], args[1], int32(-2)}, nil
			case "/live/clip/get/pitch_fine":
				return []any{args[0], args[1], int32(10)}, nil
			case "/live/clip/get/warping":
				return []any{args[0], args[1], int32(1)}, nil
			case "/live/clip/get/warp_mode":
				return []any{args[0], args[1], int32(4)}, nil
			case "/live/clip/get/name":
				return []any{args[0], args[1], "Loop A"}, nil
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
	}
	c := New(tr)

	if has, err := c.SlotHasClip(ctx, 0, 0); err != nil || !has {
		t.Fatalf("SlotHasClip = %v, %v", has, err)
	}
	if err := c.CreateAudioClip(ctx, 0, 0, "/tmp/loop.wav"); err != nil {
		t.Fatalf("CreateAudioClip: %v", err)
	}
	notes, err := c.ClipNotes(ctx, 0, 0)
	if err != nil || len(notes) != 1 || notes[0].Pitch != 36 || notes[0].Velocity != 100 {
		t.Fatalf("ClipNotes = %+v, %v", notes, err)
	}
	if err := c.AddClipNotes(ctx, 0, 0, notes); err != nil {
		t.Fatal(err)
	}
	props, err := c.ClipProperties(ctx, 0, 0)
	if err != nil || !props.IsAudioClip || props.WarpModeName != "Complex" || props.FilePath != "/tmp/loop.wav" {
		t.Fatalf("ClipProperties = %+v, %v", props, err)
	}
	if err := ParseCreateAudioClipResponse([]any{int32(0), int32(0), "not_audio_track"}, 0, 0); err == nil {
		t.Fatal("expected not_audio_track error")
	}
}

func TestDevicesAndMasterDomainMethods(t *testing.T) {
	ctx := context.Background()
	tr := &mockTransport{
		onQuery: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/track/get/num_devices":
				return []any{args[0], int32(1)}, nil
			case "/live/track/get/devices/name":
				return []any{args[0], "EQ Eight"}, nil
			case "/live/track/get/devices/class_name":
				return []any{args[0], "Eq8"}, nil
			case "/live/track/get/devices/type":
				return []any{args[0], int32(1)}, nil
			case "/live/master/get/devices/name":
				return []any{"Limiter"}, nil
			case "/live/master/get/devices/class_name":
				return []any{"Limiter"}, nil
			case "/live/master/get/devices/type":
				return []any{int32(1)}, nil
			case "/live/device/get/parameters/name":
				return []any{args[0], args[1], "Device On", "Gain"}, nil
			case "/live/device/get/parameters/value":
				return []any{args[0], args[1], float32(1), float32(0.5)}, nil
			case "/live/device/get/parameters/min":
				return []any{args[0], args[1], float32(0), float32(0)}, nil
			case "/live/device/get/parameters/max":
				return []any{args[0], args[1], float32(1), float32(1)}, nil
			case "/live/device/get/parameters/value_string":
				return []any{args[0], args[1], "On", "0.0 dB"}, nil
			case "/live/device/get/parameters/is_quantized":
				return []any{args[0], args[1], int32(1), int32(0)}, nil
			case "/live/master/device/get/parameters/name":
				return []any{args[0], "Device On"}, nil
			case "/live/master/device/get/parameters/value":
				return []any{args[0], float32(1)}, nil
			case "/live/master/device/get/parameters/min":
				return []any{args[0], float32(0)}, nil
			case "/live/master/device/get/parameters/max":
				return []any{args[0], float32(1)}, nil
			case "/live/device/get/parameter/value":
				return []any{args[0], args[1], args[2], float32(1)}, nil
			case "/live/master/device/set/parameter/value":
				return []any{args[0], args[1], args[2]}, nil
			case "/live/device/set/parameter/string":
				return []any{int32(0), int32(0), int32(1), "set", float32(0.5), "0.0 dB"}, nil
			case "/live/device/delete":
				return []any{int32(0), int32(0), "deleted", "EQ Eight", int32(2), int32(1)}, nil
			case "/live/device/get/available_input_routing_types":
				return []any{int32(0), int32(0), "ok", "1-Kick"}, nil
			case "/live/device/get/input_routing_type":
				return []any{int32(0), int32(0), "ok", "1-Kick"}, nil
			case "/live/device/get/available_input_routing_channels":
				return []any{int32(0), int32(0), "ok", "Post FX"}, nil
			case "/live/device/get/input_routing_channel":
				return []any{int32(0), int32(0), "ok", "Post FX"}, nil
			case "/live/device/set/input_routing_type":
				return []any{int32(0), int32(0), "set", "1-Kick"}, nil
			case "/live/device/set/input_routing_channel":
				return []any{int32(0), int32(0), "set", "Post FX"}, nil
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
	}
	c := New(tr)

	devs, err := c.Devices(ctx, 0)
	if err != nil || len(devs) != 1 || devs[0].ClassName != "Eq8" {
		t.Fatalf("Devices(0) = %+v, %v", devs, err)
	}
	mdevs, err := c.Devices(ctx, MasterTrack)
	if err != nil || len(mdevs) != 1 || mdevs[0].Name != "Limiter" {
		t.Fatalf("Devices(Master) = %+v, %v", mdevs, err)
	}
	params, err := c.DeviceParameters(ctx, 0, 0)
	if err != nil || len(params) != 2 || params[1].DisplayValue != "0.0 dB" || params[0].IsQuantized == nil || !*params[0].IsQuantized {
		t.Fatalf("DeviceParameters = %+v, %v", params, err)
	}
	mparams, err := c.DeviceParameters(ctx, MasterTrack, 0)
	if err != nil || len(mparams) != 1 || mparams[0].Name != "Device On" {
		t.Fatalf("Master DeviceParameters = %+v, %v", mparams, err)
	}
	if on, err := c.DeviceOn(ctx, 0, 0); err != nil || !on {
		t.Fatalf("DeviceOn = %v, %v", on, err)
	}
	if err := c.SetDeviceParameter(ctx, 0, 0, 1, 0.7); err != nil {
		t.Fatal(err)
	}
	if err := c.SetDeviceParameter(ctx, MasterTrack, 0, 0, 1); err != nil {
		t.Fatal(err)
	}
	setRes, err := c.SetDeviceParameterString(ctx, 0, 0, 1, "0 dB")
	if err != nil || setRes.DisplayValue != "0.0 dB" {
		t.Fatalf("SetDeviceParameterString = %+v, %v", setRes, err)
	}
	delRes, err := c.DeleteDevice(ctx, 0, 0)
	if err != nil || delRes.DeviceName != "EQ Eight" || *delRes.DevicesAfter != 1 {
		t.Fatalf("DeleteDevice = %+v, %v", delRes, err)
	}
	sc, err := c.DeviceSidechain(ctx, 0, 0)
	if err != nil || sc.RoutingType != "1-Kick" || sc.RoutingChannel != "Post FX" {
		t.Fatalf("DeviceSidechain = %+v, %v", sc, err)
	}
	if got, err := c.SetDeviceSidechainType(ctx, 0, 0, "1-Kick"); err != nil || got != "1-Kick" {
		t.Fatalf("SetDeviceSidechainType = %q, %v", got, err)
	}
	if got, err := c.SetDeviceSidechainChannel(ctx, 0, 0, "Post FX"); err != nil || got != "Post FX" {
		t.Fatalf("SetDeviceSidechainChannel = %q, %v", got, err)
	}
}

func TestSimplerEnvelopeBrowserArrangementMixerDiagnose(t *testing.T) {
	ctx := context.Background()
	timeoutErr := fmt.Errorf("%w: /live/timeout", osc.ErrQueryTimeout)

	tr := &mockTransport{
		onQuery: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/device/simpler/get":
				return []any{int32(0), int32(0), "ok", int32(2), int32(0), int32(1), int32(2), int32(8), int32(1)}, nil
			case "/live/device/simpler/set":
				return []any{int32(0), int32(0), "set"}, nil
			case "/live/device/simpler/get/slices":
				return []any{int32(0), int32(0), "ok", int32(44100), int32(88200), int32(0), int32(44100)}, nil
			case "/live/device/simpler/set/slices":
				return []any{int32(0), int32(0), "ok", int32(2)}, nil
			case "/live/clip/envelope/get":
				return []any{int32(0), int32(0), "ok", "Volume", float32(0), float32(0.5), float32(4), float32(0.85)}, nil
			case "/live/clip/envelope/set_steps":
				return []any{int32(0), int32(0), "ok", int32(2), "Volume"}, nil
			case "/live/clip/envelope/clear":
				return []any{int32(0), int32(0), "cleared", "Volume"}, nil
			case "/live/clip/envelope/clear_all":
				return []any{int32(0), int32(0), "cleared"}, nil
			case "/live/browser/find":
				return []any{"Drums/Kit.adg"}, nil
			case "/live/browser/list_folder":
				if len(args) == 0 {
					return []any{"roots", "Drums|loadable=False|folder=True"}, nil
				}
				return []any{"Drums", "Kit.adg|loadable=True|folder=False"}, nil
			case "/live/track/load/browser_item":
				return []any{int32(0), "loaded", "Kit.adg", int32(0), int32(1)}, nil
			case "/live/browser/load_at_path":
				return []any{int32(0), "loaded", "Kit.adg", int32(0), int32(1)}, nil
			case "/live/device/load/preset":
				return []any{int32(0), int32(0), "loaded", "Warm.adv"}, nil
			case "/live/track/get/arrangement_clips":
				if args[0] == int32(99) {
					return nil, timeoutErr
				}
				return []any{args[0], int32(1), "Intro", float32(0), float32(16)}, nil
			case "/live/track/delete_arrangement_clips":
				return []any{args[0], "ok", int32(3)}, nil
			case "/live/track/get/volume":
				return []any{args[0], float32(0.85)}, nil
			case "/live/master/get/volume":
				return []any{float32(0.85)}, nil
			case "/live/track/get/volume_db":
				if args[0] == int32(99) {
					return nil, timeoutErr
				}
				return []any{args[0], "-6.0 dB", float32(0.7)}, nil
			case "/live/track/get/volume_for_db":
				return []any{args[0], float32(0.7), "-6.0 dB", "ok"}, nil
			case "/live/song/get/track_volumes_db":
				return []any{int32(1), "-6.0 dB", float32(0.7)}, nil
			case "/live/track/get/output_meter_level",
				"/live/track/get/output_meter_left",
				"/live/track/get/output_meter_right":
				return []any{args[0], float32(0.5)}, nil
			case "/live/master/get/output_meter_level",
				"/live/master/get/output_meter_left",
				"/live/master/get/output_meter_right":
				return []any{float32(0.6)}, nil
			case "/live/test":
				return []any{"ok"}, nil
			case "/live/application/get/version":
				return []any{int32(12), int32(1)}, nil
			case "/live/clip_slot/create_audio_clip":
				return nil, timeoutErr
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
	}
	c := New(tr)

	st, err := c.Simpler(ctx, 0, 0)
	if err != nil || st.PlaybackModeName != "slicing" || st.SlicingBeatDivisionName != "1/8" || !st.HasSample {
		t.Fatalf("Simpler = %+v, %v", st, err)
	}
	if err := c.SetSimplerProperty(ctx, 0, 0, "playback_mode", 2); err != nil {
		t.Fatal(err)
	}
	sl, err := c.SimplerSlices(ctx, 0, 0)
	if err != nil || len(sl.Slices) != 2 || sl.Slices[1].StartSec != 1.0 || sl.Slices[1].Note != 37 {
		t.Fatalf("SimplerSlices = %+v, %v", sl, err)
	}
	if n, err := c.SetSimplerSlices(ctx, 0, 0, []int{0, 44100}); err != nil || n != 2 {
		t.Fatalf("SetSimplerSlices = %d, %v", n, err)
	}

	env, err := c.ClipEnvelope(ctx, 0, 0, -1, 0, EnvelopeWindow{})
	if err != nil || !env.Exists || len(env.Samples) != 2 {
		t.Fatalf("ClipEnvelope = %+v, %v", env, err)
	}
	setEnv, err := c.SetClipEnvelopeSteps(ctx, 0, 0, -1, 0, true, []EnvelopeStep{{Time: 0, Duration: 1, Value: 0.5}})
	if err != nil || setEnv.StepsSet != 2 {
		t.Fatalf("SetClipEnvelopeSteps = %+v, %v", setEnv, err)
	}
	if clr, err := c.ClearClipEnvelope(ctx, 0, 0, -1, 0); err != nil || clr.Status != "cleared" {
		t.Fatalf("ClearClipEnvelope = %+v, %v", clr, err)
	}
	if clr, err := c.ClearAllClipEnvelopes(ctx, 0, 0); err != nil || clr.Status != "cleared" {
		t.Fatalf("ClearAllClipEnvelopes = %+v, %v", clr, err)
	}

	if matches, err := c.FindBrowserItems(ctx, "Kit"); err != nil || len(matches) != 1 {
		t.Fatalf("FindBrowserItems = %v, %v", matches, err)
	}
	if listing, err := c.ListBrowserFolder(ctx, "Drums", nil); err != nil || len(listing.Items) != 1 || !listing.Items[0].Loadable {
		t.Fatalf("ListBrowserFolder = %+v, %v", listing, err)
	}
	if lr, err := c.LoadBrowserItem(ctx, 0, "Kit.adg"); err != nil || *lr.DevicesAfter != 1 {
		t.Fatalf("LoadBrowserItem = %+v, %v", lr, err)
	}
	if lpr, err := c.LoadBrowserPath(ctx, 0, "Drums", nil, "Kit.adg"); err != nil || lpr.DevicesAfter != 1 {
		t.Fatalf("LoadBrowserPath = %+v, %v", lpr, err)
	}
	if pr, err := c.LoadDevicePreset(ctx, 0, 0, "Warm.adv"); err != nil || pr.Status != "loaded" {
		t.Fatalf("LoadDevicePreset = %+v, %v", pr, err)
	}

	clips, err := c.ArrangementClips(ctx, 0, 0, 32)
	if err != nil || len(clips) != 1 || clips[0].Name != "Intro" {
		t.Fatalf("ArrangementClips = %+v, %v", clips, err)
	}
	if _, err := c.ArrangementClips(ctx, 99, 0, 32); !errors.Is(err, ErrArrangementPatchMissing) {
		t.Fatalf("expected ErrArrangementPatchMissing, got %v", err)
	}
	if deleted, err := c.DeleteArrangementClips(ctx, 0, 0, 32); err != nil || deleted != 3 {
		t.Fatalf("DeleteArrangementClips = %d, %v", deleted, err)
	}

	if vol, err := c.TrackVolumeRaw(ctx, 0); err != nil || vol < 0.84 {
		t.Fatalf("TrackVolumeRaw(0) = %v, %v", vol, err)
	}
	if vol, err := c.TrackVolumeRaw(ctx, MasterTrack); err != nil || vol < 0.84 {
		t.Fatalf("TrackVolumeRaw(Master) = %v, %v", vol, err)
	}
	if lvl, err := c.MixerLevel(ctx, TrackVolumeTarget(0)); err != nil || lvl.DB != -6.0 {
		t.Fatalf("MixerLevel = %+v, %v", lvl, err)
	}
	if _, err := c.MixerLevel(ctx, TrackVolumeTarget(99)); !errors.Is(err, ErrMixerDBPatchMissing) {
		t.Fatalf("expected ErrMixerDBPatchMissing, got %v", err)
	}
	if raw, err := c.ResolveRawForDB(ctx, TrackVolumeTarget(0), -6.0); err != nil || raw < 0.69 {
		t.Fatalf("ResolveRawForDB = %v, %v", raw, err)
	}
	if vols, err := c.TrackVolumesDB(ctx); err != nil || len(vols) != 1 {
		t.Fatalf("TrackVolumesDB = %+v, %v", vols, err)
	}
	if m, err := c.TrackMeter(ctx, 0); err != nil || m.Level != 0.5 {
		t.Fatalf("TrackMeter(0) = %+v, %v", m, err)
	}
	if m, err := c.TrackMeter(ctx, MasterTrack); err != nil || m.Right < 0.59 {
		t.Fatalf("TrackMeter(Master) = %+v, %v", m, err)
	}

	if pr, err := c.ProbeAbletonOSC(ctx); err != nil || !pr.OK {
		t.Fatalf("ProbeAbletonOSC = %+v, %v", pr, err)
	}
	if pr := c.ProbeBrowserPatch(ctx); !pr.OK || pr.Detail != "roots=1" {
		t.Fatalf("ProbeBrowserPatch = %+v", pr)
	}
	if pr := c.ProbeMasterPatch(ctx); !pr.OK || !strings.HasPrefix(pr.Detail, "volume=") {
		t.Fatalf("ProbeMasterPatch = %+v", pr)
	}
	if ver, pr := c.LiveVersion(ctx); !pr.OK || ver == nil || ver.Label != "12.1" {
		t.Fatalf("LiveVersion = %+v, %+v", ver, pr)
	}
	if c.HasCreateAudioClipHandler(ctx) {
		t.Fatal("expected HasCreateAudioClipHandler=false on ErrQueryTimeout")
	}
	if got := FormatProbeError(timeoutErr); !strings.Contains(got, "timeout") {
		t.Fatalf("FormatProbeError = %q", got)
	}
}

func TestRemainingClientMethodsAndErrorPaths(t *testing.T) {
	ctx := context.Background()
	tr := &mockTransport{
		onQuery: func(_ context.Context, addr string, args ...any) ([]any, error) {
			switch addr {
			case "/live/clip/get/name":
				return []any{args[0], args[1], "Loop A"}, nil
			case "/live/clip/get/length":
				return []any{args[0], args[1], float32(8)}, nil
			case "/live/clip/get/file_path":
				return []any{args[0], args[1], "/tmp/a.wav"}, nil
			case "/live/clip/get/warping":
				return []any{args[0], args[1], true}, nil
			case "/live/track/get/num_devices":
				return []any{args[0], int32(2)}, nil
			case "/live/track/get/devices/name":
				return []any{args[0], "EQ", "Comp"}, nil
			case "/live/track/get/devices/class_name":
				return []any{args[0], "Eq8", "Compressor2"}, nil
			case "/live/device/get/parameters/name":
				return []any{args[0], args[1], "Device On", "Threshold"}, nil
			case "/live/track/get/send_db":
				return []any{args[0], args[1], "invalid_send_index"}, nil
			case "/live/master/get/volume_db":
				return []any{"0.0 dB", float32(0.85)}, nil
			case "/live/track/get/output_meter_level":
				return []any{args[0], float32(0.4)}, nil
			case "/live/master/get/output_meter_level":
				return []any{float32(0.9)}, nil
			case "/live/device/simpler/get":
				return []any{args[0], args[1], "not_simpler"}, nil
			default:
				return nil, fmt.Errorf("unexpected %s", addr)
			}
		},
	}
	c := New(tr)

	// StatusError.Error
	se := &StatusError{Code: "test_code", Message: "details"}
	if !strings.Contains(se.Error(), "details") {
		t.Errorf("StatusError.Error() = %q", se.Error())
	}
	if (&StatusError{Code: "only_code"}).Error() != "only_code" {
		t.Errorf("StatusError code-only failed")
	}

	// Clip sends and queries
	for _, err := range []error{
		c.CreateClip(ctx, 0, 0, 4),
		c.DeleteClip(ctx, 0, 0),
		c.FireClipSlot(ctx, 0, 0),
		c.StopClip(ctx, 0, 0),
		c.DuplicateClipTo(ctx, 0, 0, 1, 1),
		c.DuplicateClipToArrangement(ctx, 0, 0, 8),
		c.SetClipSlotHasStopButton(ctx, 0, 0, false),
		c.RemoveClipNotes(ctx, 0, 0),
		c.SetClipProperty(ctx, 0, 0, "loop_start", float32(0)),
		c.SetClipName(ctx, 0, 0, "New"),
		c.SetClipWarping(ctx, 0, 0, true),
		c.SetClipWarpMode(ctx, 0, 0, 6),
		c.SetClipPitchCoarse(ctx, 0, 0, 3),
		c.SetClipPitchFine(ctx, 0, 0, -5),
		c.SetClipLooping(ctx, 0, 0, true),
	} {
		if err != nil {
			t.Fatalf("clip send failed: %v", err)
		}
	}
	if name, err := c.ClipName(ctx, 0, 0); err != nil || name != "Loop A" {
		t.Errorf("ClipName = %q, %v", name, err)
	}
	if l, err := c.ClipLength(ctx, 0, 0); err != nil || l != 8 {
		t.Errorf("ClipLength = %v, %v", l, err)
	}
	if fp, err := c.ClipFilePath(ctx, 0, 0); err != nil || fp != "/tmp/a.wav" {
		t.Errorf("ClipFilePath = %q, %v", fp, err)
	}
	if w, err := c.ClipWarping(ctx, 0, 0); err != nil || !w {
		t.Errorf("ClipWarping = %v, %v", w, err)
	}

	// Device helpers
	if n, err := c.NumDevices(ctx, 0); err != nil || n != 2 {
		t.Errorf("NumDevices = %d, %v", n, err)
	}
	if names, err := c.DeviceNames(ctx, 0); err != nil || len(names) != 2 {
		t.Errorf("DeviceNames = %v, %v", names, err)
	}
	if sum, err := c.DevicesSummary(ctx, 0); err != nil || len(sum) != 2 || sum[1].ClassName != "Compressor2" {
		t.Errorf("DevicesSummary = %+v, %v", sum, err)
	}
	if pnames, err := c.DeviceParameterNames(ctx, 0, 0); err != nil || len(pnames) != 2 {
		t.Errorf("DeviceParameterNames = %v, %v", pnames, err)
	}

	// Mixer targets & setters
	if _, err := c.MixerLevel(ctx, TrackSendTarget(0, 9)); err == nil {
		t.Errorf("expected invalid_send_index error")
	}
	if lvl, err := c.MixerLevel(ctx, MasterVolumeTarget()); err != nil || lvl.Display != "0.0 dB" {
		t.Errorf("MasterVolumeTarget = %+v, %v", lvl, err)
	}
	for _, err := range []error{
		c.SetTrackVolumeRaw(ctx, 0, 0.8),
		c.SetTrackVolumeRaw(ctx, MasterTrack, 0.85),
		c.SetTrackPanning(ctx, 0, -0.25),
		c.SetTrackSendRaw(ctx, 0, 0, 0.5),
		c.SetMixerTargetRaw(ctx, TrackVolumeTarget(0), 0.7),
		c.SetMixerTargetRaw(ctx, TrackSendTarget(0, 0), 0.4),
		c.SetMixerTargetRaw(ctx, MasterVolumeTarget(), 0.85),
	} {
		if err != nil {
			t.Fatalf("mixer send failed: %v", err)
		}
	}
	if ml, err := c.TrackMeterLevel(ctx, 0); err != nil || ml < 0.39 {
		t.Errorf("TrackMeterLevel(0) = %v, %v", ml, err)
	}
	if ml, err := c.TrackMeterLevel(ctx, MasterTrack); err != nil || ml < 0.89 {
		t.Errorf("TrackMeterLevel(Master) = %v, %v", ml, err)
	}

	// Simpler enum + status error
	if idx, ok := IndexForName(SimplerPlaybackModes, "slicing"); !ok || idx != 2 {
		t.Errorf("IndexForName = %d, %v", idx, ok)
	}
	if _, err := c.Simpler(ctx, 0, 0); err == nil || !strings.Contains(err.Error(), "Simpler") {
		t.Errorf("expected not_simpler error, got %v", err)
	}

	// Track sends
	for _, err := range []error{
		c.DuplicateTrack(ctx, 0),
		c.DeleteTrack(ctx, 0),
		c.SetTrackMute(ctx, 0, true),
		c.SetTrackSolo(ctx, 0, false),
		c.SetTrackArm(ctx, 0, true),
		c.SetTrackMonitoring(ctx, 0, 1),
		c.StopTrackClips(ctx, 0),
		c.SetTrackInputRouting(ctx, 0, "Resampling"),
		c.CreateReturnTrack(ctx),
	} {
		if err != nil {
			t.Fatalf("track send failed: %v", err)
		}
	}
}

func TestDeleteArrangementClipsErrorReplies(t *testing.T) {
	ctx := context.Background()
	timeoutErr := fmt.Errorf("%w: /live/track/delete_arrangement_clips", osc.ErrQueryTimeout)
	deadlineErr := fmt.Errorf("%w: /live/track/delete_arrangement_clips: %w", osc.ErrQueryTimeout, context.DeadlineExceeded)
	cases := []struct {
		name      string
		reply     []any
		err       error
		wantIs    error
		wantNotIs error
	}{
		{"timeout", nil, timeoutErr, osc.ErrQueryTimeout, ErrArrangementPatchMissing},
		{"deadline", nil, deadlineErr, context.DeadlineExceeded, ErrArrangementPatchMissing},
		{"missing_args", []any{"error", "missing_args"}, nil, nil, nil},
		{"invalid_track", []any{int32(9), "invalid_track_index"}, nil, nil, nil},
		{"exception", []any{int32(0), "error", "boom"}, nil, nil, nil},
		{"non_int_count", []any{int32(0), "ok", "nope"}, nil, nil, nil},
		{"short_reply", []any{int32(0)}, nil, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := New(&mockTransport{
				onQuery: func(context.Context, string, ...any) ([]any, error) {
					return tc.reply, tc.err
				},
			})
			_, err := c.DeleteArrangementClips(ctx, 0, 0, 16)
			if err == nil {
				t.Fatalf("DeleteArrangementClips(%s) = nil error, want error", tc.name)
			}
			if tc.wantIs != nil && !errors.Is(err, tc.wantIs) {
				t.Fatalf("DeleteArrangementClips(%s) err = %v, want errors.Is(_, %v)", tc.name, err, tc.wantIs)
			}
			if tc.wantNotIs != nil && errors.Is(err, tc.wantNotIs) {
				t.Fatalf("DeleteArrangementClips(%s) err = %v, did not want %v", tc.name, err, tc.wantNotIs)
			}
		})
	}
}

func TestHandlerPresentRejectsTransportErrors(t *testing.T) {
	ctx := context.Background()
	for _, err := range []error{
		fmt.Errorf("%w: /live/x", osc.ErrQueryTimeout),
		context.Canceled,
		osc.ErrReplyPortInUse,
		errors.New("udp write failed"),
	} {
		c := New(&mockTransport{
			onQuery: func(context.Context, string, ...any) ([]any, error) {
				return nil, err
			},
		})
		if c.HandlerPresent(ctx, "/live/x") {
			t.Errorf("HandlerPresent with err=%v returned true, want false", err)
		}
	}
	c := New(&mockTransport{
		onQuery: func(context.Context, string, ...any) ([]any, error) {
			return []any{"error", "missing_args"}, nil
		},
	})
	if !c.HandlerPresent(ctx, "/live/x") {
		t.Error("HandlerPresent with reply returned false, want true")
	}
}
