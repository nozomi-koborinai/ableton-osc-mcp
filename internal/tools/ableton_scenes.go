package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type SceneNameEntry struct {
	Index int    `json:"index"`
	Name  string `json:"name"`
}

type FiredOutput struct {
	Fired bool `json:"fired"`
}

type FireSceneInput struct {
	SceneIndex int `json:"scene_index" jsonschema:"Scene index (0-based)" schema:"minimum=0"`
}

type SceneManageInput struct {
	Action           string   `json:"action" jsonschema:"Action: create (append named scenes), rename (rename a scene), or set_clip_presence (hide/delete or restore clips across a scene row)" schema:"enum=create,enum=rename,enum=set_clip_presence"`
	Names            []string `json:"names,omitempty" jsonschema:"For create: scene names to append (e.g. Intro, Verse, Hook, Outro)"`
	SceneIndex       *int     `json:"scene_index,omitempty" jsonschema:"For rename and set_clip_presence: 0-based scene index" schema:"minimum=0"`
	Name             string   `json:"name,omitempty" jsonschema:"For rename: new scene name"`
	TrackIndices     []int    `json:"track_indices,omitempty" jsonschema:"For set_clip_presence: tracks to affect; omit or empty = all tracks"`
	Present          *bool    `json:"present,omitempty" jsonschema:"For set_clip_presence: false deletes clips on the scene (subtractive); true copies from source_scene_index"`
	SourceSceneIndex *int     `json:"source_scene_index,omitempty" jsonschema:"For set_clip_presence with present=true: scene to copy clips from" schema:"minimum=0"`
	Confirm          bool     `json:"confirm,omitempty" jsonschema:"For set_clip_presence with present=false: must be true to execute; omit/false returns a preview listing occupied tracks without deleting"`
}

type SceneClipPresenceChange struct {
	TrackIndex int    `json:"track_index"`
	Action     string `json:"action" jsonschema:"deleted, restored, skipped_empty, skipped_already_present, skipped_no_source"`
}

type SceneManageOutput struct {
	Action      string                    `json:"action"`
	SceneIndex  *int                      `json:"scene_index,omitempty"`
	Name        string                    `json:"name,omitempty"`
	Created     []SceneNameEntry          `json:"created,omitempty"`
	ScenesAfter *int                      `json:"scenes_after,omitempty"`
	Present     *bool                     `json:"present,omitempty"`
	Changes     []SceneClipPresenceChange `json:"changes,omitempty"`
}

func newAbletonSceneFire(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[FireSceneInput, FiredOutput]{
		Name:        "ableton_scene_fire",
		Description: "Ableton Live: fire (launch) a scene by 0-based index.",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input FireSceneInput) (FiredOutput, error) {
			if input.SceneIndex < 0 {
				return FiredOutput{}, errors.New("scene_index must be >= 0")
			}
			if err := client.FireScene(ctx, input.SceneIndex); err != nil {
				return FiredOutput{}, err
			}
			return FiredOutput{Fired: true}, nil
		},
	})
}

func newAbletonSceneManage(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[SceneManageInput, SceneManageOutput]{
		Name:        "ableton_scene_manage",
		Description: "Ableton Live: manage scenes — append named scenes (action=create), rename a scene (action=rename), or show/hide clips across a scene row for subtractive arrangement (action=set_clip_presence; present=false requires confirm=true and returns a preview of occupied tracks when confirm is omitted/false).",
		Annotations: mcpserver.Destructive(),
		Handler: func(ctx context.Context, in SceneManageInput) (SceneManageOutput, error) {
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "create":
				return createNamedScenes(ctx, client, in.Names)
			case "rename":
				if in.SceneIndex == nil || *in.SceneIndex < 0 {
					return SceneManageOutput{}, errors.New("scene_index (>= 0) is required for rename")
				}
				name := strings.TrimSpace(in.Name)
				if name == "" {
					return SceneManageOutput{}, errors.New("name is required for rename")
				}
				if err := client.SetSceneName(ctx, *in.SceneIndex, name); err != nil {
					return SceneManageOutput{}, err
				}
				si := *in.SceneIndex
				return SceneManageOutput{Action: "rename", SceneIndex: &si, Name: name}, nil
			case "set_clip_presence":
				return setSceneClipPresence(ctx, client, in)
			default:
				return SceneManageOutput{}, fmt.Errorf("action must be create, rename, or set_clip_presence, got %q", in.Action)
			}
		},
	})
}

func createNamedScenes(ctx context.Context, client *live.Client, names []string) (SceneManageOutput, error) {
	cleaned := make([]string, 0, len(names))
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			return SceneManageOutput{}, errors.New("names must not contain empty strings")
		}
		cleaned = append(cleaned, n)
	}
	if len(cleaned) == 0 {
		return SceneManageOutput{}, errors.New("names is required for create")
	}

	before, err := client.NumScenes(ctx)
	if err != nil {
		return SceneManageOutput{}, fmt.Errorf("get num scenes: %w", err)
	}

	created := make([]SceneNameEntry, 0, len(cleaned))
	for i, name := range cleaned {
		if err := client.CreateScene(ctx, -1); err != nil {
			return SceneManageOutput{}, fmt.Errorf("create scene %q: %w", name, err)
		}
		index := before + i
		if err := client.SetSceneName(ctx, index, name); err != nil {
			return SceneManageOutput{}, fmt.Errorf("name scene %q: %w", name, err)
		}
		created = append(created, SceneNameEntry{Index: index, Name: name})
	}

	after, err := client.NumScenes(ctx)
	if err != nil {
		return SceneManageOutput{}, fmt.Errorf("verify scenes: %w", err)
	}
	if after != before+len(cleaned) {
		return SceneManageOutput{}, fmt.Errorf("create scenes count mismatch (before=%d after=%d want=%d)", before, after, before+len(cleaned))
	}
	return SceneManageOutput{Action: "create", Created: created, ScenesAfter: &after}, nil
}

func setSceneClipPresence(ctx context.Context, client *live.Client, in SceneManageInput) (SceneManageOutput, error) {
	if in.SceneIndex == nil || *in.SceneIndex < 0 {
		return SceneManageOutput{}, errors.New("scene_index (>= 0) is required for set_clip_presence")
	}
	if in.Present == nil {
		return SceneManageOutput{}, errors.New("present (true or false) is required for set_clip_presence")
	}
	sceneIdx := *in.SceneIndex
	present := *in.Present

	if present {
		if in.SourceSceneIndex == nil {
			return SceneManageOutput{}, errors.New("source_scene_index is required when present=true")
		}
		if *in.SourceSceneIndex < 0 {
			return SceneManageOutput{}, errors.New("source_scene_index must be >= 0")
		}
		if *in.SourceSceneIndex == sceneIdx {
			return SceneManageOutput{}, errors.New("source_scene_index must differ from scene_index")
		}
	}

	numTracks, err := client.NumTracks(ctx)
	if err != nil {
		return SceneManageOutput{}, fmt.Errorf("get num tracks: %w", err)
	}
	tracks := in.TrackIndices
	if len(tracks) == 0 {
		tracks = make([]int, numTracks)
		for i := range tracks {
			tracks[i] = i
		}
	}
	for _, t := range tracks {
		if t < 0 || t >= numTracks {
			return SceneManageOutput{}, fmt.Errorf("track_index %d out of range (%d tracks)", t, numTracks)
		}
	}

	if !present && !in.Confirm {
		var occupied []string
		for _, t := range tracks {
			has, err := client.SlotHasClip(ctx, t, sceneIdx)
			if err != nil {
				return SceneManageOutput{}, fmt.Errorf("has_clip track %d clip %d: %w", t, sceneIdx, err)
			}
			if has {
				name, _ := client.TrackName(ctx, t)
				if name != "" {
					occupied = append(occupied, fmt.Sprintf("[%d] %s", t, name))
				} else {
					occupied = append(occupied, fmt.Sprintf("[%d]", t))
				}
			}
		}
		summary := fmt.Sprintf("delete %d clip(s) on scene %d across %d track(s)", len(occupied), sceneIdx, len(tracks))
		if len(occupied) > 0 {
			summary += " (" + strings.Join(occupied, ", ") + ")"
		}
		return SceneManageOutput{}, requireConfirm(false, "clear_scene_clips", summary)
	}

	out := SceneManageOutput{
		Action:     "set_clip_presence",
		SceneIndex: &sceneIdx,
		Present:    &present,
		Changes:    make([]SceneClipPresenceChange, 0, len(tracks)),
	}

	for _, track := range tracks {
		if !present {
			has, err := client.SlotHasClip(ctx, track, sceneIdx)
			if err != nil {
				return SceneManageOutput{}, fmt.Errorf("has_clip track %d clip %d: %w", track, sceneIdx, err)
			}
			if !has {
				out.Changes = append(out.Changes, SceneClipPresenceChange{TrackIndex: track, Action: "skipped_empty"})
				continue
			}
			if err := client.DeleteClip(ctx, track, sceneIdx); err != nil {
				return SceneManageOutput{}, fmt.Errorf("delete clip track %d: %w", track, err)
			}
			out.Changes = append(out.Changes, SceneClipPresenceChange{TrackIndex: track, Action: "deleted"})
			continue
		}

		src := *in.SourceSceneIndex
		srcHas, err := client.SlotHasClip(ctx, track, src)
		if err != nil {
			return SceneManageOutput{}, fmt.Errorf("has_clip track %d clip %d: %w", track, src, err)
		}
		if !srcHas {
			out.Changes = append(out.Changes, SceneClipPresenceChange{TrackIndex: track, Action: "skipped_no_source"})
			continue
		}
		dstHas, err := client.SlotHasClip(ctx, track, sceneIdx)
		if err != nil {
			return SceneManageOutput{}, fmt.Errorf("has_clip track %d clip %d: %w", track, sceneIdx, err)
		}
		if dstHas {
			out.Changes = append(out.Changes, SceneClipPresenceChange{TrackIndex: track, Action: "skipped_already_present"})
			continue
		}
		if err := client.DuplicateClipTo(ctx, track, src, track, sceneIdx); err != nil {
			return SceneManageOutput{}, fmt.Errorf("restore clip track %d: %w", track, err)
		}
		out.Changes = append(out.Changes, SceneClipPresenceChange{TrackIndex: track, Action: "restored"})
	}
	return out, nil
}
