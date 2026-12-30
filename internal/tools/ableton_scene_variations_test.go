package tools

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/variation"
)

type sceneVariationCall struct {
	address string
	args    []any
}

type sceneVariationStub struct {
	queries map[string][][]any
	queryAt map[string]int
	calls   []sceneVariationCall
	sendErr map[string]error
}

func (s *sceneVariationStub) Query(_ context.Context, address string, args ...any) ([]any, error) {
	s.calls = append(s.calls, sceneVariationCall{address: "Query:" + address, args: append([]any{}, args...)})
	sequence, ok := s.queries[address]
	if !ok {
		return nil, errors.New("unexpected query: " + address)
	}
	index := s.queryAt[address]
	if index >= len(sequence) {
		index = len(sequence) - 1
	}
	s.queryAt[address]++
	return sequence[index], nil
}

func (s *sceneVariationStub) Send(_ context.Context, address string, args ...any) error {
	s.calls = append(s.calls, sceneVariationCall{address: "Send:" + address, args: append([]any{}, args...)})
	return s.sendErr[address]
}

func TestShiftNoteVelocities(t *testing.T) {
	t.Parallel()

	notes := []live.Note{
		{Pitch: 36, StartTime: 0, Duration: 0.25, Velocity: 120},
		{Pitch: 38, StartTime: 1, Duration: 0.25, Velocity: 5},
	}
	lifted, changed := variation.ShiftVelocities(notes, 12)
	if changed != 2 || lifted[0].Velocity != 127 || lifted[1].Velocity != 17 {
		t.Errorf("lifted = %#v changed=%d", lifted, changed)
	}
	pulledBack, changed := variation.ShiftVelocities(notes, -12)
	if changed != 2 || pulledBack[0].Velocity != 108 || pulledBack[1].Velocity != 1 {
		t.Errorf("pulledBack = %#v changed=%d", pulledBack, changed)
	}
	if notes[0].Velocity != 120 {
		t.Error("source notes were mutated")
	}
}

func TestCreateSceneEnergyVariation(t *testing.T) {
	t.Parallel()

	stub := &sceneVariationStub{
		queries: map[string][][]any{
			"/live/song/get/num_scenes": {
				{int32(3)},
				{int32(4)},
			},
			"/live/clip_slot/get/has_clip": {
				{int32(0), int32(1), true},
			},
			"/live/clip/get/notes": {
				{
					int32(0), int32(1),
					int32(36), float32(0), float32(0.25), int32(100), false,
				},
			},
		},
		queryAt: map[string]int{},
	}

	src := 1
	noAudition := false
	got, err := compareABVariation(context.Background(), live.New(stub), CompareABVariationInput{
		Kind:             "scene",
		SourceSceneIndex: &src,
		TrackIndices:     []int{0},
		Variation:        "lift",
		Audition:         &noAudition,
		Fire:             true,
	}, nil)
	if err != nil {
		t.Fatalf("compareABVariation(audition=false) error = %v", err)
	}
	if got.VariationIndex != 2 || got.NotesChanged != 1 || !got.Fired {
		t.Errorf("result = %#v", got)
	}
	if !hasSceneVariationSend(stub.calls, "/live/song/duplicate_scene") {
		t.Error("expected scene duplication")
	}
	if !hasSceneVariationSend(stub.calls, "/live/scene/set/name") {
		t.Error("expected scene name")
	}
	if !hasSceneVariationSend(stub.calls, "/live/scene/fire") {
		t.Error("expected target scene fire")
	}
}

func TestCreateSceneEnergyVariationSkipsEmptyTrack(t *testing.T) {
	t.Parallel()

	stub := &sceneVariationStub{
		queries: map[string][][]any{
			"/live/song/get/num_scenes": {
				{int32(3)},
			},
			"/live/clip_slot/get/has_clip": {
				{int32(0), int32(1), false},
			},
		},
		queryAt: map[string]int{},
	}
	src := 1
	noAudition := false
	_, err := compareABVariation(context.Background(), live.New(stub), CompareABVariationInput{
		Kind:             "scene",
		SourceSceneIndex: &src,
		TrackIndices:     []int{0},
		Variation:        "lift",
		Audition:         &noAudition,
	}, nil)
	if err == nil {
		t.Fatal("compareABVariation() error = nil, want no-MIDI error")
	}
	if hasSceneVariationSend(stub.calls, "/live/song/duplicate_scene") {
		t.Error("must not duplicate a scene when no MIDI notes can change")
	}
}

func TestCreateSceneEnergyVariationRemovesDuplicateOnFailure(t *testing.T) {
	t.Parallel()

	stub := &sceneVariationStub{
		queries: map[string][][]any{
			"/live/song/get/num_scenes": {
				{int32(2)},
				{int32(3)},
			},
			"/live/clip_slot/get/has_clip": {
				{int32(0), int32(0), true},
			},
			"/live/clip/get/notes": {
				{
					int32(0), int32(0),
					int32(36), float32(0), float32(0.25), int32(100), false,
				},
			},
		},
		queryAt: map[string]int{},
		sendErr: map[string]error{
			"/live/scene/set/name": errors.New("set name failed"),
		},
	}
	src := 0
	noAudition := false
	_, err := compareABVariation(context.Background(), live.New(stub), CompareABVariationInput{
		Kind:             "scene",
		SourceSceneIndex: &src,
		TrackIndices:     []int{0},
		Variation:        "lift",
		Audition:         &noAudition,
	}, nil)
	if err == nil {
		t.Fatal("compareABVariation() error = nil, want error")
	}
	if !hasSceneVariationSend(stub.calls, "/live/song/delete_scene") {
		t.Error("expected duplicated scene cleanup")
	}
}

func TestCreateSceneEnergyVariationKeepsSceneWhenFireFails(t *testing.T) {
	t.Parallel()

	stub := &sceneVariationStub{
		queries: map[string][][]any{
			"/live/song/get/num_scenes": {
				{int32(2)},
				{int32(3)},
			},
			"/live/clip_slot/get/has_clip": {
				{int32(0), int32(0), true},
			},
			"/live/clip/get/notes": {
				{
					int32(0), int32(0),
					int32(36), float32(0), float32(0.25), int32(100), false,
				},
			},
		},
		queryAt: map[string]int{},
		sendErr: map[string]error{
			"/live/scene/fire": errors.New("fire failed"),
		},
	}
	src := 0
	noAudition := false
	_, err := compareABVariation(context.Background(), live.New(stub), CompareABVariationInput{
		Kind:             "scene",
		SourceSceneIndex: &src,
		TrackIndices:     []int{0},
		Variation:        "lift",
		Audition:         &noAudition,
		Fire:             true,
	}, nil)
	if err == nil {
		t.Fatal("compareABVariation() error = nil, want fire error")
	}
	if !hasSceneVariationSend(stub.calls, "/live/song/duplicate_scene") {
		t.Error("expected scene duplication before fire")
	}
	if hasSceneVariationSend(stub.calls, "/live/song/delete_scene") {
		t.Error("fire failure must not delete a completed variation scene")
	}
	if !strings.Contains(err.Error(), "fire target scene 1 failed") || !strings.Contains(err.Error(), "variation scene kept") {
		t.Errorf("error = %q", err)
	}
}

func TestCreateSceneEnergyVariationRejectsDuplicateTracks(t *testing.T) {
	t.Parallel()

	stub := &sceneVariationStub{
		queries: map[string][][]any{
			"/live/song/get/num_scenes": {{int32(2)}},
		},
		queryAt: map[string]int{},
		sendErr: map[string]error{},
	}
	src := 0
	noAudition := false
	_, err := compareABVariation(context.Background(), live.New(stub), CompareABVariationInput{
		Kind:             "scene",
		SourceSceneIndex: &src,
		TrackIndices:     []int{0, 0},
		Variation:        "lift",
		Audition:         &noAudition,
	}, nil)
	if err == nil {
		t.Fatal("duplicate tracks should fail")
	}
}

func hasSceneVariationSend(calls []sceneVariationCall, address string) bool {
	for _, call := range calls {
		if call.address == "Send:"+address {
			return true
		}
	}
	return false
}
