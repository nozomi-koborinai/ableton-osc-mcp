package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type BrowserBrowseInput struct {
	Action    string   `json:"action" jsonschema:"Action: find (search loadable items by query) or list_folder (list browser roots or folder children)" schema:"enum=find,enum=list_folder"`
	Query     string   `json:"query,omitempty" jsonschema:"For find: search string (e.g. drum kit or effect name)"`
	RootName  string   `json:"root_name,omitempty" jsonschema:"For list_folder: browser root name; omit to list roots"`
	PathParts []string `json:"path_parts,omitempty" jsonschema:"For list_folder: optional folder path under root"`
}

type BrowserFolderItem struct {
	Name     string `json:"name"`
	Loadable bool   `json:"loadable"`
	Folder   bool   `json:"folder"`
}

type BrowserBrowseOutput struct {
	Action    string              `json:"action"`
	Matches   []string            `json:"matches,omitempty" jsonschema:"For find: matching browser paths (up to 20)"`
	RootName  string              `json:"root_name,omitempty"`
	PathParts []string            `json:"path_parts,omitempty"`
	Items     []BrowserFolderItem `json:"items,omitempty"`
}

type BrowserLoadInput struct {
	Mode        string   `json:"mode" jsonschema:"Load mode: item (search+load by name), path (load by exact root_name/path_parts/item_name; supports Master via track_index=-1), or preset (hotswap preset onto existing device)" schema:"enum=item,enum=path,enum=preset"`
	TrackIndex  int      `json:"track_index" jsonschema:"Track index (0-based regular tracks), or -1 for Master track (path mode only; requires browser+master patches)" schema:"minimum=-1"`
	ItemName    string   `json:"item_name,omitempty" jsonschema:"For item/path: browser item name (e.g. Street Kit or Limiter.adv)"`
	RootName    string   `json:"root_name,omitempty" jsonschema:"For path: browser root (e.g. Drums, Audio Effects)"`
	PathParts   []string `json:"path_parts,omitempty" jsonschema:"For path: optional folder path under root"`
	DeviceIndex *int     `json:"device_index,omitempty" jsonschema:"For preset: 0-based device index on the track" schema:"minimum=0"`
	PresetName  string   `json:"preset_name,omitempty" jsonschema:"For preset: preset name to hotswap onto the device"`
}

type BrowserLoadOutput struct {
	Mode          string `json:"mode"`
	TrackIndex    int    `json:"track_index"`
	DeviceIndex   *int   `json:"device_index,omitempty"`
	Status        string `json:"status,omitempty"`
	Loaded        string `json:"loaded,omitempty"`
	ItemName      string `json:"item_name,omitempty"`
	PresetName    string `json:"preset_name,omitempty"`
	DevicesBefore *int   `json:"devices_before,omitempty"`
	DevicesAfter  *int   `json:"devices_after,omitempty"`
}

func newAbletonBrowserBrowse(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[BrowserBrowseInput, BrowserBrowseOutput]{
		Name:        "ableton_browser_browse",
		Description: "Ableton Live: search Live's Browser for loadable items (action=find) or list browser roots/folders (action=list_folder). Requires the browser patch.",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, in BrowserBrowseInput) (BrowserBrowseOutput, error) {
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "find":
				query := strings.TrimSpace(in.Query)
				if query == "" {
					return BrowserBrowseOutput{}, errors.New("query is required for find")
				}
				matches, err := client.FindBrowserItems(ctx, query)
				if err != nil {
					return BrowserBrowseOutput{}, err
				}
				return BrowserBrowseOutput{Action: "find", Matches: matches}, nil

			case "list_folder":
				rootName := strings.TrimSpace(in.RootName)
				pathParts, err := cleanPathParts(in.PathParts)
				if err != nil {
					return BrowserBrowseOutput{}, err
				}
				if rootName == "" && len(pathParts) > 0 {
					return BrowserBrowseOutput{}, errors.New("root_name is required when path_parts is set")
				}
				listing, err := client.ListBrowserFolder(ctx, rootName, pathParts)
				if err != nil {
					return BrowserBrowseOutput{}, err
				}
				items := make([]BrowserFolderItem, 0, len(listing.Items))
				for _, it := range listing.Items {
					items = append(items, BrowserFolderItem{Name: it.Name, Loadable: it.Loadable, Folder: it.Folder})
				}
				return BrowserBrowseOutput{
					Action:    "list_folder",
					RootName:  listing.RootName,
					PathParts: listing.PathParts,
					Items:     items,
				}, nil

			default:
				return BrowserBrowseOutput{}, fmt.Errorf("action must be find or list_folder, got %q", in.Action)
			}
		},
	})
}

func newAbletonBrowserLoad(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[BrowserLoadInput, BrowserLoadOutput]{
		Name:        "ableton_browser_load",
		Description: "Ableton Live: load a Browser item onto a track by search name (mode=item), by exact root/folder/item path (mode=path; supports Master via track_index=-1), or hotswap a preset onto an existing device (mode=preset). Requires the browser patch (and master patch for track_index=-1).",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, in BrowserLoadInput) (BrowserLoadOutput, error) {
			if in.TrackIndex < live.MasterTrack {
				return BrowserLoadOutput{}, errors.New("track_index must be -1 (Master) or >= 0")
			}
			switch strings.ToLower(strings.TrimSpace(in.Mode)) {
			case "item":
				if in.TrackIndex < 0 {
					return BrowserLoadOutput{}, errors.New("mode=item requires track_index >= 0 (use mode=path for Master)")
				}
				itemName := strings.TrimSpace(in.ItemName)
				if itemName == "" {
					return BrowserLoadOutput{}, errors.New("item_name is required for mode=item")
				}
				r, err := client.LoadBrowserItem(ctx, in.TrackIndex, itemName)
				return BrowserLoadOutput{
					Mode:          "item",
					TrackIndex:    r.TrackIndex,
					Status:        r.Status,
					ItemName:      r.ItemName,
					DevicesBefore: r.DevicesBefore,
					DevicesAfter:  r.DevicesAfter,
				}, err

			case "path":
				rootName := strings.TrimSpace(in.RootName)
				itemName := strings.TrimSpace(in.ItemName)
				if rootName == "" || itemName == "" {
					return BrowserLoadOutput{}, errors.New("root_name and item_name are required for mode=path")
				}
				pathParts, err := cleanPathParts(in.PathParts)
				if err != nil {
					return BrowserLoadOutput{}, err
				}
				parsed, err := client.LoadBrowserPath(ctx, in.TrackIndex, rootName, pathParts, itemName)
				if err != nil {
					return BrowserLoadOutput{}, err
				}
				before, after := parsed.DevicesBefore, parsed.DevicesAfter
				return BrowserLoadOutput{
					Mode:          "path",
					TrackIndex:    in.TrackIndex,
					Status:        "loaded",
					Loaded:        parsed.Loaded,
					DevicesBefore: &before,
					DevicesAfter:  &after,
				}, nil

			case "preset":
				if in.TrackIndex < 0 {
					return BrowserLoadOutput{}, errors.New("mode=preset requires track_index >= 0")
				}
				if in.DeviceIndex == nil || *in.DeviceIndex < 0 {
					return BrowserLoadOutput{}, errors.New("device_index (>= 0) is required for mode=preset")
				}
				presetName := strings.TrimSpace(in.PresetName)
				if presetName == "" {
					return BrowserLoadOutput{}, errors.New("preset_name is required for mode=preset")
				}
				r, err := client.LoadDevicePreset(ctx, in.TrackIndex, *in.DeviceIndex, presetName)
				di := r.DeviceIndex
				return BrowserLoadOutput{
					Mode:        "preset",
					TrackIndex:  r.TrackIndex,
					DeviceIndex: &di,
					Status:      r.Status,
					PresetName:  r.PresetName,
				}, err

			default:
				return BrowserLoadOutput{}, fmt.Errorf("mode must be item, path, or preset, got %q", in.Mode)
			}
		},
	})
}

func cleanPathParts(parts []string) ([]string, error) {
	cleaned := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			return nil, errors.New("path_parts must not contain empty strings")
		}
		cleaned = append(cleaned, trimmed)
	}
	return cleaned, nil
}
