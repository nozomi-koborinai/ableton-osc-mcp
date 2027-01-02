package arrangement

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/actionerr"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestValidateSections(t *testing.T) {
	t.Parallel()

	if err := ValidateSections([]SongSection{{SceneIndex: 0, Bars: 4, Name: "Intro"}}); err != nil {
		t.Fatalf("ValidateSections() error = %v", err)
	}
	for name, bad := range map[string][]SongSection{
		"empty":     nil,
		"neg scene": {{SceneIndex: -1, Bars: 4}},
		"zero bars": {{SceneIndex: 0, Bars: 0}},
		"long name": {{SceneIndex: 0, Bars: 4, Name: strings.Repeat("a", 41)}},
	} {
		err := ValidateSections(bad)
		var ae *actionerr.Error
		if !errors.As(err, &ae) || ae.Code != "invalid_song_plan" {
			t.Errorf("%s: error = %v, want invalid_song_plan", name, err)
		}
	}
}

func TestFoldClipsAndCompare(t *testing.T) {
	t.Parallel()

	clips := []live.ArrangementClip{
		{Name: "Drums", Start: 0, End: 4},
		{Name: "Drums", Start: 4, End: 8},
		{Name: "Drums", Start: 8, End: 12},
		{Name: "Fill", Start: 12, End: 16},
	}
	spans := FoldClips(clips, 4)
	if len(spans) != 2 || spans[0].Repeats != 3 || spans[0].StartBar != 1 || spans[1].Name != "Fill" {
		t.Errorf("FoldClips() = %+v", spans)
	}

	if msg := Compare(clips, clips); msg != "" {
		t.Errorf("Compare(equal) = %q, want empty", msg)
	}
	if msg := Compare(clips[:2], clips); msg == "" {
		t.Error("Compare(different len) should report mismatch")
	}
}

type cancelArrTransport struct{}

func (cancelArrTransport) Send(context.Context, string, ...any) error { return nil }
func (cancelArrTransport) Query(_ context.Context, addr string, _ ...any) ([]any, error) {
	switch addr {
	case "/live/song/get/scenes/name":
		return []any{"Intro"}, nil
	case "/live/song/get/tempo":
		return []any{float32(120)}, nil
	case "/live/song/get/signature_numerator", "/live/song/get/signature_denominator":
		return []any{int32(4)}, nil
	case "/live/song/get/track_names":
		return []any{"Drums"}, nil
	case "/live/song/get/num_scenes":
		return []any{int32(1)}, nil
	case "/live/song/get/track_data":
		return []any{float32(4)}, nil
	case "/live/track/get/arrangement_clips":
		return []any{int32(0), int32(0)}, nil
	case "/live/track/delete_arrangement_clips":
		return []any{int32(0), "ok", int32(0)}, nil
	case "/live/song/duplicate_clips_to_arrangement":
		return []any{"ok", "check", int32(1)}, nil
	}
	return nil, errors.New("unexpected query: " + addr)
}

func TestWriteHonorsCancelledContext(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Write(ctx, live.New(cancelArrTransport{}), nil, WriteRequest{
		Sections: []SongSection{{SceneIndex: 0, Bars: 4}},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Write(cancelled) error = %v, want context.Canceled", err)
	}
}
