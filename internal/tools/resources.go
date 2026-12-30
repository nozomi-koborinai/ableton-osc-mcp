package tools

import (
	"context"
	"errors"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

// RegisterResources builds read-only MCP Resources for live session state and
// persistent profiles/presets. Tools remain completely usable on their own for
// tool-only MCP clients.
func RegisterResources(deps Deps) []mcpserver.Resource {
	c := deps.Live
	if c == nil && deps.Transport != nil {
		c = live.New(deps.Transport)
	}
	return []mcpserver.Resource{
		mcpserver.NewJSONResource(mcpserver.ResourceSpec{
			URI:         "ableton://session/snapshot",
			Name:        "Ableton Live Session Snapshot",
			Description: "Full read-only snapshot of the current Ableton Live session: tempo, playback state, scenes, return tracks, and per-track mute/solo, dB volume, playing slot, device chains, and occupied clip slots.",
			Handler: func(ctx context.Context) (any, error) {
				if c == nil {
					return nil, errors.New("live client is not configured")
				}
				return buildSnapshot(ctx, c, SnapshotInput{Detail: "full"})
			},
		}),
		mcpserver.NewJSONResource(mcpserver.ResourceSpec{
			URI:         "ableton://profiles/taste",
			Name:        "Listener Taste Profile",
			Description: "Read-only summary of saved A/B variation preferences, recent audition choices, and next comparison suggestions.",
			Handler: func(ctx context.Context) (any, error) {
				return loadTasteProfile(deps.TasteStore)
			},
		}),
		mcpserver.NewJSONResource(mcpserver.ResourceSpec{
			URI:         "ableton://profiles/references",
			Name:        "Saved Reference Mix Profiles",
			Description: "Read-only list of saved reference track mix profiles (LUFS, crest, and 9-band spectrum).",
			Handler: func(ctx context.Context) (any, error) {
				return listReferenceProfiles(deps.ReferenceStore)
			},
		}),
		mcpserver.NewJSONResource(mcpserver.ResourceSpec{
			URI:         "ableton://presets/intents",
			Name:        "Saved Device Intents",
			Description: "Read-only list of saved reusable device-parameter intent names.",
			Handler: func(ctx context.Context) (any, error) {
				if deps.IntentStore == nil {
					return nil, errors.New("intent store is not configured")
				}
				intents, err := deps.IntentStore.List()
				if err != nil {
					return nil, err
				}
				return DeviceIntentOutput{Action: "list", Dir: deps.IntentStore.Dir(), Intents: intents}, nil
			},
		}),
		mcpserver.NewJSONResource(mcpserver.ResourceSpec{
			URI:         "ableton://presets/slices",
			Name:        "Saved Simpler Slice Presets",
			Description: "Read-only list of saved Simpler slice-map preset names.",
			Handler: func(ctx context.Context) (any, error) {
				if deps.SlicePresetStore == nil {
					return nil, errors.New("slice preset store is not configured")
				}
				presets, err := deps.SlicePresetStore.List()
				if err != nil {
					return nil, err
				}
				return SlicePresetOutput{Action: "list", Dir: deps.SlicePresetStore.Dir(), Presets: presets}, nil
			},
		}),
	}
}
