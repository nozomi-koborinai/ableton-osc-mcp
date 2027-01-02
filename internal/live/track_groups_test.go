package live

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

type fakeTrack struct {
	name                          string
	group, midi, armed, unarmable bool
}

// trackSetTransport answers track_data the way AbletonOSC does: one property
// Live refuses fails the whole query.
func trackSetTransport(tracks []fakeTrack) *mockTransport {
	return &mockTransport{onQuery: func(_ context.Context, addr string, args ...any) ([]any, error) {
		switch addr {
		case "/live/song/get/track_names":
			var out []any
			for _, t := range tracks {
				out = append(out, t.name)
			}
			return out, nil
		case "/live/song/get/num_tracks":
			return []any{int32(len(tracks) + 1)}, nil
		case "/live/song/get/track_data":
			from, to := int(args[0].(int32)), int(args[1].(int32))
			if to == -1 {
				to = len(tracks)
			}
			var out []any
			for _, t := range tracks[from:to] {
				armable := !t.group && !t.unarmable
				for _, prop := range args[2:] {
					switch prop {
					case "track.can_be_armed":
						out = append(out, armable)
					case "track.is_foldable":
						out = append(out, t.group)
					case "track.has_audio_input":
						out = append(out, !t.group && !t.midi)
					case "track.arm":
						if !armable {
							return nil, errors.New("Master and Return Tracks have no 'Arm' state!")
						}
						out = append(out, t.armed)
					default:
						return nil, fmt.Errorf("unexpected property %v", prop)
					}
				}
			}
			return out, nil
		}
		return nil, fmt.Errorf("unexpected query %s", addr)
	}}
}

func TestAllTrackArmStatesSkipsTracksThatCannotBeArmed(t *testing.T) {
	t.Parallel()

	tr := trackSetTransport([]fakeTrack{
		{group: true},
		{group: true}, // a group inside a group
		{armed: true},
		{},
		{group: true},
		{armed: true},
		{unarmable: true},
	})
	got, err := New(tr).AllTrackArmStates(context.Background())
	if err != nil {
		t.Fatalf("AllTrackArmStates() error = %v", err)
	}
	if want := []bool{false, false, true, false, false, true, false}; !reflect.DeepEqual(got, want) {
		t.Errorf("AllTrackArmStates() = %v, want %v", got, want)
	}
	var ranges [][]any
	for _, q := range tr.queried[1:] {
		ranges = append(ranges, q.args[:2])
	}
	if want := [][]any{{int32(2), int32(4)}, {int32(5), int32(6)}}; !reflect.DeepEqual(ranges, want) {
		t.Errorf("arm queried for %v, want one query per run of armable tracks %v", ranges, want)
	}
}

func TestAllTrackArmStatesRejectsAShortReply(t *testing.T) {
	t.Parallel()

	tr := &mockTransport{onQuery: func(_ context.Context, _ string, args ...any) ([]any, error) {
		if args[2] == "track.can_be_armed" {
			return []any{true, true}, nil
		}
		return []any{true}, nil
	}}
	if got, err := New(tr).AllTrackArmStates(context.Background()); err == nil {
		t.Errorf("AllTrackArmStates() = %v, want an error", got)
	}
}

func TestAllTrackGroupFlags(t *testing.T) {
	t.Parallel()

	got, err := New(trackSetTransport([]fakeTrack{{group: true}, {midi: true}, {}})).AllTrackGroupFlags(context.Background())
	if want := []bool{true, false, false}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("AllTrackGroupFlags() = %v, %v; want %v", got, err, want)
	}
}

func TestEnsureNamedAudioTrackPassesOverOtherKinds(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tr := trackSetTransport([]fakeTrack{{name: "Bounce"}, {name: "Bounce", group: true}, {name: "Bounce", midi: true}})
	if got, err := New(tr).EnsureNamedAudioTrack(ctx, "Bounce", nil); err != nil || got != 0 || len(tr.sent) != 0 {
		t.Errorf("EnsureNamedAudioTrack() = %d, %v, sent %v; want the audio track at 0", got, err, tr.sent)
	}

	tr = trackSetTransport([]fakeTrack{{name: "Bounce", group: true}, {name: "Vox"}})
	if got, err := New(tr).EnsureNamedAudioTrack(ctx, "Bounce", nil); err != nil || got != 2 {
		t.Errorf("EnsureNamedAudioTrack() = %d, %v; want a new track at 2", got, err)
	}
	if len(tr.sent) == 0 || tr.sent[0].addr != "/live/song/create_audio_track" {
		t.Errorf("sent %v, want an audio track created", tr.sent)
	}
}
