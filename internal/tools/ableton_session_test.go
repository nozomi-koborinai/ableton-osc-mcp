package tools

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

type snapshotQueryResult struct {
	values []any
	err    error
}

type snapshotQuerierStub struct {
	results map[string]snapshotQueryResult
}

func (s snapshotQuerierStub) Send(_ context.Context, _ string, _ ...any) error {
	return nil
}

func (s snapshotQuerierStub) Query(_ context.Context, address string, _ ...any) ([]any, error) {
	result, ok := s.results[address]
	if !ok {
		return nil, errors.New("unexpected query")
	}
	return result.values, result.err
}

func TestSnapshotBasic(t *testing.T) {
	t.Parallel()

	stub := snapshotQuerierStub{results: map[string]snapshotQueryResult{
		"/live/song/get/tempo":       {values: []any{float32(128)}},
		"/live/song/get/is_playing":  {values: []any{int32(1)}},
		"/live/song/get/scenes/name": {values: []any{"Intro", "Hook"}},
		"/live/song/get/track_names": {values: []any{"Drums", "Bass"}},
	}}

	got, err := buildSnapshot(context.Background(), live.New(stub), SnapshotInput{})
	if err != nil {
		t.Fatalf("buildSnapshot() error = %v", err)
	}

	want := SnapshotOutput{
		Detail:    "basic",
		TempoBPM:  128,
		IsPlaying: true,
		NumScenes: 2,
		Scenes: []SceneNameEntry{
			{Index: 0, Name: "Intro"},
			{Index: 1, Name: "Hook"},
		},
		Tracks: []SnapshotTrack{
			{Index: 0, Name: "Drums"},
			{Index: 1, Name: "Bass"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("buildSnapshot() = %#v, want %#v", got, want)
	}
}

func TestSnapshotReturnsContextualError(t *testing.T) {
	t.Parallel()

	stub := snapshotQuerierStub{results: map[string]snapshotQueryResult{
		"/live/song/get/tempo": {err: errors.New("timeout")},
	}}

	_, err := buildSnapshot(context.Background(), live.New(stub), SnapshotInput{})
	if err == nil {
		t.Fatal("buildSnapshot() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "get tempo") {
		t.Errorf("buildSnapshot() error = %q, want tempo context", err)
	}
}

func TestSnapshotReturnsEmptyTrackList(t *testing.T) {
	t.Parallel()

	stub := snapshotQuerierStub{results: map[string]snapshotQueryResult{
		"/live/song/get/tempo":       {values: []any{float64(120)}},
		"/live/song/get/is_playing":  {values: []any{false}},
		"/live/song/get/scenes/name": {values: []any{}},
		"/live/song/get/track_names": {values: []any{}},
	}}

	got, err := buildSnapshot(context.Background(), live.New(stub), SnapshotInput{})
	if err != nil {
		t.Fatalf("buildSnapshot() error = %v", err)
	}
	if got.Tracks == nil {
		t.Fatal("buildSnapshot() Tracks = nil, want empty list")
	}
	if len(got.Tracks) != 0 {
		t.Errorf("buildSnapshot() Tracks = %v, want empty list", got.Tracks)
	}
}
