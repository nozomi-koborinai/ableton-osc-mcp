package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

type fakeSceneClient struct {
	numScenes   int
	sceneNames  []string
	numTracks   int
	hasClip     map[[2]int]bool
	sent        []string
	createFails bool
}

func (f *fakeSceneClient) Send(_ context.Context, address string, args ...any) error {
	f.sent = append(f.sent, address)
	switch address {
	case "/live/song/create_scene":
		if f.createFails {
			return nil
		}
		f.numScenes++
		f.sceneNames = append(f.sceneNames, "")
	case "/live/scene/set/name":
		idx := int(args[0].(int32))
		for len(f.sceneNames) <= idx {
			f.sceneNames = append(f.sceneNames, "")
		}
		f.sceneNames[idx] = args[1].(string)
	case "/live/clip_slot/delete_clip":
		key := [2]int{int(args[0].(int32)), int(args[1].(int32))}
		f.hasClip[key] = false
	case "/live/clip_slot/duplicate_clip_to":
		srcT, srcC := int(args[0].(int32)), int(args[1].(int32))
		dstT, dstC := int(args[2].(int32)), int(args[3].(int32))
		if f.hasClip[[2]int{srcT, srcC}] {
			f.hasClip[[2]int{dstT, dstC}] = true
		}
	}
	return nil
}

func (f *fakeSceneClient) Query(_ context.Context, address string, args ...any) ([]any, error) {
	switch address {
	case "/live/song/get/num_scenes":
		return []any{int32(f.numScenes)}, nil
	case "/live/song/get/scenes/name":
		out := make([]any, len(f.sceneNames))
		for i, n := range f.sceneNames {
			out[i] = n
		}
		return out, nil
	case "/live/song/get/num_tracks":
		return []any{int32(f.numTracks)}, nil
	case "/live/track/get/name":
		return []any{args[0], "Track"}, nil
	case "/live/clip_slot/get/has_clip":
		key := [2]int{int(args[0].(int32)), int(args[1].(int32))}
		return []any{args[0], args[1], f.hasClip[key]}, nil
	}
	return nil, nil
}

func TestCreateNamedScenes(t *testing.T) {
	f := &fakeSceneClient{numScenes: 1, sceneNames: []string{"Untitled"}}
	out, err := createNamedScenes(context.Background(), live.New(f), []string{"Intro", "Verse", "Hook"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.ScenesAfter == nil || *out.ScenesAfter != 4 || len(out.Created) != 3 {
		t.Fatalf("out = %+v", out)
	}
	if out.Created[0].Index != 1 || out.Created[0].Name != "Intro" {
		t.Errorf("first created = %+v", out.Created[0])
	}
	if out.Created[2].Name != "Hook" || out.Created[2].Index != 3 {
		t.Errorf("last created = %+v", out.Created[2])
	}
}

func TestCreateNamedScenesRejectsEmpty(t *testing.T) {
	f := &fakeSceneClient{}
	if _, err := createNamedScenes(context.Background(), live.New(f), []string{"Intro", "  "}); err == nil {
		t.Fatal("expected error for blank name")
	}
}

func TestSetSceneClipPresenceDelete(t *testing.T) {
	f := &fakeSceneClient{
		numTracks: 3,
		numScenes: 2,
		hasClip: map[[2]int]bool{
			{0, 1}: true,
			{1, 1}: true,
			{2, 1}: false,
		},
	}
	sceneIdx := 1
	present := false
	out, err := setSceneClipPresence(context.Background(), live.New(f), SceneManageInput{
		Action:     "set_clip_presence",
		SceneIndex: &sceneIdx,
		Present:    &present,
		Confirm:    true,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	actions := map[int]string{}
	for _, ch := range out.Changes {
		actions[ch.TrackIndex] = ch.Action
	}
	if actions[0] != "deleted" || actions[1] != "deleted" || actions[2] != "skipped_empty" {
		t.Errorf("actions = %v", actions)
	}
	if f.hasClip[[2]int{0, 1}] || f.hasClip[[2]int{1, 1}] {
		t.Error("clips should be deleted")
	}
}

func TestSetSceneClipPresenceRestore(t *testing.T) {
	src := 0
	sceneIdx := 1
	present := true
	f := &fakeSceneClient{
		numTracks: 2,
		numScenes: 2,
		hasClip: map[[2]int]bool{
			{0, 0}: true,
			{1, 0}: true,
			{0, 1}: false,
			{1, 1}: true, // already present → skip
		},
	}
	out, err := setSceneClipPresence(context.Background(), live.New(f), SceneManageInput{
		Action:           "set_clip_presence",
		SceneIndex:       &sceneIdx,
		Present:          &present,
		SourceSceneIndex: &src,
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	actions := map[int]string{}
	for _, ch := range out.Changes {
		actions[ch.TrackIndex] = ch.Action
	}
	if actions[0] != "restored" || actions[1] != "skipped_already_present" {
		t.Errorf("actions = %v", actions)
	}
	if !f.hasClip[[2]int{0, 1}] {
		t.Error("track 0 scene 1 should have been restored")
	}
}

func TestSetSceneClipPresenceRequiresSource(t *testing.T) {
	f := &fakeSceneClient{numTracks: 1}
	sceneIdx := 0
	present := true
	_, err := setSceneClipPresence(context.Background(), live.New(f), SceneManageInput{
		Action:     "set_clip_presence",
		SceneIndex: &sceneIdx,
		Present:    &present,
	})
	if err == nil || !strings.Contains(err.Error(), "source_scene_index") {
		t.Fatalf("expected source_scene_index error, got %v", err)
	}
}

func TestSetSceneClipPresenceRequiresConfirm(t *testing.T) {
	f := &fakeSceneClient{numTracks: 1, hasClip: map[[2]int]bool{{0, 0}: true}}
	sceneIdx := 0
	present := false
	_, err := setSceneClipPresence(context.Background(), live.New(f), SceneManageInput{
		Action:     "set_clip_presence",
		SceneIndex: &sceneIdx,
		Present:    &present,
	})
	if err == nil || !strings.Contains(err.Error(), "confirm_required") || !strings.Contains(err.Error(), "1 clip(s)") {
		t.Fatalf("expected confirm_required with occupied clip count, got %v", err)
	}
	if !f.hasClip[[2]int{0, 0}] {
		t.Error("clip should not be deleted without confirm")
	}
}
