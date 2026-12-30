package tools

import (
	"context"
	"errors"
	"strings"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/mcpserver"
)

type FindBrowserItemInput struct {
	Query string `json:"query" jsonschema:"Search string for Live Browser items (e.g. drum kit name)"`
}

type FindBrowserItemOutput struct {
	Matches []string `json:"matches" jsonschema:"Matching browser paths (up to 20)"`
}

type LoadBrowserItemInput struct {
	TrackIndex int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	ItemName   string `json:"item_name" jsonschema:"Browser item name to load (e.g. Street Kit)"`
}

type LoadBrowserItemOutput struct {
	TrackIndex    int    `json:"track_index"`
	Status        string `json:"status" jsonschema:"loaded or not_found"`
	ItemName      string `json:"item_name"`
	DevicesBefore *int   `json:"devices_before,omitempty"`
	DevicesAfter  *int   `json:"devices_after,omitempty"`
}

type LoadDevicePresetInput struct {
	TrackIndex  int    `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	DeviceIndex int    `json:"device_index" jsonschema:"Device index on the track (0-based; from ableton_get_track_devices)" schema:"minimum=0"`
	PresetName  string `json:"preset_name" jsonschema:"Preset name to hotswap onto the device"`
}

type LoadDevicePresetOutput struct {
	TrackIndex  int    `json:"track_index"`
	DeviceIndex int    `json:"device_index"`
	Status      string `json:"status" jsonschema:"loaded, not_found, or invalid_device_index"`
	PresetName  string `json:"preset_name"`
}

type ListBrowserFolderInput struct {
	RootName  string   `json:"root_name,omitempty" jsonschema:"Browser root name; omit to list roots"`
	PathParts []string `json:"path_parts,omitempty" jsonschema:"Optional folder path under root"`
}

type BrowserFolderItem struct {
	Name     string `json:"name"`
	Loadable bool   `json:"loadable"`
	Folder   bool   `json:"folder"`
}

type ListBrowserFolderOutput struct {
	RootName  string              `json:"root_name,omitempty" jsonschema:"Empty when listing roots"`
	PathParts []string            `json:"path_parts,omitempty"`
	Items     []BrowserFolderItem `json:"items"`
}

type LoadBrowserPathInput struct {
	TrackIndex int      `json:"track_index" jsonschema:"Track index (0-based regular tracks)" schema:"minimum=0"`
	RootName   string   `json:"root_name" jsonschema:"Browser root (e.g. Drums)"`
	PathParts  []string `json:"path_parts,omitempty" jsonschema:"Optional folder path under root"`
	ItemName   string   `json:"item_name" jsonschema:"Loadable item name under the folder"`
}

type LoadBrowserPathOutput struct {
	TrackIndex    int    `json:"track_index"`
	Loaded        string `json:"loaded"`
	DevicesBefore int    `json:"devices_before"`
	DevicesAfter  int    `json:"devices_after"`
}

func convertBrowserFolderListing(in live.BrowserFolderListing) ListBrowserFolderOutput {
	items := make([]BrowserFolderItem, 0, len(in.Items))
	for _, it := range in.Items {
		items = append(items, BrowserFolderItem{
			Name:     it.Name,
			Loadable: it.Loadable,
			Folder:   it.Folder,
		})
	}
	return ListBrowserFolderOutput{
		RootName:  in.RootName,
		PathParts: in.PathParts,
		Items:     items,
	}
}

func parseLoadBrowserItemResponse(res []any) (LoadBrowserItemOutput, error) {
	r, err := live.ParseLoadBrowserItem(res)
	return LoadBrowserItemOutput{
		TrackIndex:    r.TrackIndex,
		Status:        r.Status,
		ItemName:      r.ItemName,
		DevicesBefore: r.DevicesBefore,
		DevicesAfter:  r.DevicesAfter,
	}, err
}

func parseLoadDevicePresetResponse(res []any) (LoadDevicePresetOutput, error) {
	r, err := live.ParseLoadDevicePreset(res)
	return LoadDevicePresetOutput{
		TrackIndex:  r.TrackIndex,
		DeviceIndex: r.DeviceIndex,
		Status:      r.Status,
		PresetName:  r.PresetName,
	}, err
}

func parseListBrowserFolderResponse(res []any, rootName string, pathParts []string) (ListBrowserFolderOutput, error) {
	r, err := live.ParseBrowserFolderListing(res, rootName, pathParts)
	if err != nil {
		return ListBrowserFolderOutput{}, err
	}
	return convertBrowserFolderListing(r), nil
}

func parseLoadAtPathResponse(res []any) (live.LoadAtPathResult, error) {
	return live.ParseLoadAtPath(res)
}

func newAbletonFindBrowserItem(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[FindBrowserItemInput, FindBrowserItemOutput]{
		Name:        "ableton_find_browser_item",
		Description: "Ableton Live: search Browser for loadable items (requires browser patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input FindBrowserItemInput) (FindBrowserItemOutput, error) {
			query := strings.TrimSpace(input.Query)
			if query == "" {
				return FindBrowserItemOutput{}, errors.New("query is required")
			}
			matches, err := client.FindBrowserItems(ctx, query)
			if err != nil {
				return FindBrowserItemOutput{}, err
			}
			return FindBrowserItemOutput{Matches: matches}, nil
		},
	})
}

func newAbletonListBrowserFolder(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[ListBrowserFolderInput, ListBrowserFolderOutput]{
		Name:        "ableton_list_browser_folder",
		Description: "Ableton Live: list Browser roots or folder children (requires browser patch)",
		Annotations: mcpserver.ReadOnly(),
		Handler: func(ctx context.Context, input ListBrowserFolderInput) (ListBrowserFolderOutput, error) {
			rootName := strings.TrimSpace(input.RootName)
			pathParts := make([]string, 0, len(input.PathParts))
			for _, part := range input.PathParts {
				trimmed := strings.TrimSpace(part)
				if trimmed == "" {
					return ListBrowserFolderOutput{}, errors.New("path_parts must not contain empty strings")
				}
				pathParts = append(pathParts, trimmed)
			}
			if rootName == "" && len(pathParts) > 0 {
				return ListBrowserFolderOutput{}, errors.New("root_name is required when path_parts is set")
			}
			listing, err := client.ListBrowserFolder(ctx, rootName, pathParts)
			if err != nil {
				return ListBrowserFolderOutput{}, err
			}
			return convertBrowserFolderListing(listing), nil
		},
	})
}

func newAbletonLoadBrowserItem(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[LoadBrowserItemInput, LoadBrowserItemOutput]{
		Name:        "ableton_load_browser_item",
		Description: "Ableton Live: load a Browser item (e.g. Drum Rack kit) onto a track",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input LoadBrowserItemInput) (LoadBrowserItemOutput, error) {
			if input.TrackIndex < 0 {
				return LoadBrowserItemOutput{}, errors.New("track_index must be >= 0")
			}
			itemName := strings.TrimSpace(input.ItemName)
			if itemName == "" {
				return LoadBrowserItemOutput{}, errors.New("item_name is required")
			}
			r, err := client.LoadBrowserItem(ctx, input.TrackIndex, itemName)
			return LoadBrowserItemOutput{
				TrackIndex:    r.TrackIndex,
				Status:        r.Status,
				ItemName:      r.ItemName,
				DevicesBefore: r.DevicesBefore,
				DevicesAfter:  r.DevicesAfter,
			}, err
		},
	})
}

func newAbletonLoadBrowserPath(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[LoadBrowserPathInput, LoadBrowserPathOutput]{
		Name:        "ableton_load_browser_path",
		Description: "Ableton Live: load a Browser item onto a track by exact path (requires browser patch)",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input LoadBrowserPathInput) (LoadBrowserPathOutput, error) {
			if input.TrackIndex < 0 {
				return LoadBrowserPathOutput{}, errors.New("track_index must be >= 0")
			}
			rootName := strings.TrimSpace(input.RootName)
			itemName := strings.TrimSpace(input.ItemName)
			if rootName == "" || itemName == "" {
				return LoadBrowserPathOutput{}, errors.New("root_name and item_name are required")
			}
			pathParts := make([]string, 0, len(input.PathParts))
			for _, part := range input.PathParts {
				trimmed := strings.TrimSpace(part)
				if trimmed == "" {
					return LoadBrowserPathOutput{}, errors.New("path_parts must not contain empty strings")
				}
				pathParts = append(pathParts, trimmed)
			}

			parsed, err := client.LoadBrowserPath(ctx, input.TrackIndex, rootName, pathParts, itemName)
			if err != nil {
				return LoadBrowserPathOutput{}, err
			}
			return LoadBrowserPathOutput{
				TrackIndex:    parsed.TrackIndex,
				Loaded:        parsed.Loaded,
				DevicesBefore: parsed.DevicesBefore,
				DevicesAfter:  parsed.DevicesAfter,
			}, nil
		},
	})
}

func newAbletonLoadDevicePreset(client *live.Client) mcpserver.Tool {
	return mcpserver.MustNewTool(mcpserver.Spec[LoadDevicePresetInput, LoadDevicePresetOutput]{
		Name:        "ableton_load_device_preset",
		Description: "Ableton Live: hotswap a preset onto an existing device",
		Annotations: mcpserver.Mutation(),
		Handler: func(ctx context.Context, input LoadDevicePresetInput) (LoadDevicePresetOutput, error) {
			if input.TrackIndex < 0 {
				return LoadDevicePresetOutput{}, errors.New("track_index must be >= 0")
			}
			if input.DeviceIndex < 0 {
				return LoadDevicePresetOutput{}, errors.New("device_index must be >= 0")
			}
			presetName := strings.TrimSpace(input.PresetName)
			if presetName == "" {
				return LoadDevicePresetOutput{}, errors.New("preset_name is required")
			}
			r, err := client.LoadDevicePreset(ctx, input.TrackIndex, input.DeviceIndex, presetName)
			return LoadDevicePresetOutput{
				TrackIndex:  r.TrackIndex,
				DeviceIndex: r.DeviceIndex,
				Status:      r.Status,
				PresetName:  r.PresetName,
			}, err
		},
	})
}
