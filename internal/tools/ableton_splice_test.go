package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

type spliceStub struct {
	hasClip  bool
	calls    []string
	reply    []any
	queryErr error
}

func (s *spliceStub) Query(_ context.Context, address string, args ...any) ([]any, error) {
	s.calls = append(s.calls, "Query:"+address)
	if s.queryErr != nil {
		return nil, s.queryErr
	}
	if address == "/live/clip_slot/get/has_clip" {
		return []any{int32(0), int32(0), s.hasClip}, nil
	}
	if address == "/live/clip_slot/create_audio_clip" {
		if s.reply != nil {
			return s.reply, nil
		}
		return []any{int32(0), int32(0), "created", args[2]}, nil
	}
	return nil, errors.New("unexpected query: " + address)
}

func (s *spliceStub) Send(_ context.Context, address string, _ ...any) error {
	s.calls = append(s.calls, "Send:"+address)
	return nil
}

func TestGetSpliceLibraryMissing(t *testing.T) {
	t.Parallel()

	got, err := searchSpliceSamples(context.Background(), filepath.Join(t.TempDir(), "nope"), SpliceSearchInput{InfoOnly: true})
	if err != nil || got.Exists || got.Source != "env" {
		t.Errorf("got = %#v, err = %v", got, err)
	}
}

func TestSearchSpliceSamples(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "kick.wav")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	max := 5
	got, err := searchSpliceSamples(context.Background(), root, SpliceSearchInput{Query: "kick", MaxResults: &max})
	if err != nil {
		t.Fatalf("searchSpliceSamples(context.Background(), ) error = %v", err)
	}
	if len(got.Samples) != 1 || got.Samples[0].Name != "kick.wav" {
		t.Errorf("got = %#v", got)
	}
}

func TestLoadSpliceSample(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	abs := filepath.Join(root, "snare.wav")
	if err := os.WriteFile(abs, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	stub := &spliceStub{}
	got, err := loadSpliceSample(context.Background(), live.New(stub), root, LoadSpliceSampleInput{
		AbsolutePath: abs,
		TrackIndex:   0,
		ClipIndex:    0,
		Fire:         true,
	})
	if err != nil {
		t.Fatalf("loadSpliceSample() error = %v", err)
	}
	if !got.Fired || got.AbsolutePath != abs {
		t.Errorf("got = %#v", got)
	}
}

func TestLoadSpliceSampleRejectsOccupiedSlot(t *testing.T) {
	t.Parallel()

	stub := &spliceStub{hasClip: true}
	_, err := loadSpliceSample(context.Background(), live.New(stub), t.TempDir(), LoadSpliceSampleInput{
		AbsolutePath: "/tmp/x.wav",
		TrackIndex:   0,
		ClipIndex:    1,
	})
	if err == nil {
		t.Fatal("expected occupied slot error")
	}
}

func TestLoadSpliceSampleUnsupportedLive(t *testing.T) {
	t.Parallel()

	stub := &spliceStub{
		reply: []any{int32(0), int32(0), "unsupported", "create_audio_clip requires Ableton Live 12.0.5+"},
	}
	_, err := loadSpliceSample(context.Background(), live.New(stub), t.TempDir(), LoadSpliceSampleInput{
		AbsolutePath: "/tmp/x.wav",
		TrackIndex:   0,
		ClipIndex:    0,
	})
	if err == nil || err.Error() == "" {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveSpliceSampleRelativePath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	got, err := resolveSpliceSamplePath(root, "", "sounds/kick.wav")
	if err != nil {
		t.Fatalf("resolveSpliceSamplePath() error = %v", err)
	}
	want := filepath.Join(root, "sounds", "kick.wav")
	if got != want {
		t.Errorf("got %q want %q", got, want)
	}
	_, err = resolveSpliceSamplePath(root, "", "../escape.wav")
	if err == nil {
		t.Fatal("expected path escape error")
	}
}

func TestLoadSpliceSampleRejectsNotAudioTrack(t *testing.T) {
	t.Parallel()

	stub := &spliceStub{
		reply: []any{int32(1), int32(2), "not_audio_track"},
	}
	_, err := loadSpliceSample(context.Background(), live.New(stub), t.TempDir(), LoadSpliceSampleInput{
		AbsolutePath: "/tmp/a.wav",
		TrackIndex:   1,
		ClipIndex:    2,
	})
	if err == nil {
		t.Fatal("expected not_audio_track error")
	}
}
