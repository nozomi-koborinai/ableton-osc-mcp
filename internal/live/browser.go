package live

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// BrowserFolderItem is one entry returned by /live/browser/list_folder.
type BrowserFolderItem struct {
	Name     string
	Loadable bool
	Folder   bool
}

// BrowserFolderListing is the parsed reply of /live/browser/list_folder.
type BrowserFolderListing struct {
	RootName  string
	PathParts []string
	Items     []BrowserFolderItem
}

// LoadBrowserItemResult is the parsed reply of /live/track/load/browser_item.
type LoadBrowserItemResult struct {
	TrackIndex    int
	Status        string
	ItemName      string
	DevicesBefore *int
	DevicesAfter  *int
}

// LoadDevicePresetResult is the parsed reply of /live/device/load/preset.
type LoadDevicePresetResult struct {
	TrackIndex  int
	DeviceIndex int
	Status      string
	PresetName  string
}

// LoadAtPathResult is the parsed reply of /live/browser/load_at_path.
type LoadAtPathResult struct {
	TrackIndex    int
	Status        string
	Loaded        string
	DevicesBefore int
	DevicesAfter  int
}

// FindBrowserItems searches Live's Browser for items matching query (browser patch).
func (c *Client) FindBrowserItems(ctx context.Context, query string) ([]string, error) {
	res, err := c.transport.Query(ctx, "/live/browser/find", query)
	if err != nil {
		return nil, fmt.Errorf("browser find failed (abletonosc browser patch required): %w", err)
	}
	return osc.ToStringSlice(res), nil
}

// ListBrowserFolder lists Browser roots (when rootName == "") or folder children.
func (c *Client) ListBrowserFolder(ctx context.Context, rootName string, pathParts []string) (BrowserFolderListing, error) {
	var args []any
	if rootName != "" {
		args = append(args, rootName)
		for _, part := range pathParts {
			args = append(args, part)
		}
	}
	res, err := c.transport.Query(ctx, "/live/browser/list_folder", args...)
	if err != nil {
		return BrowserFolderListing{}, fmt.Errorf("browser list failed (abletonosc browser patch required): %w", err)
	}
	return ParseBrowserFolderListing(res, rootName, pathParts)
}

// LoadBrowserItem loads a Browser item by name onto a track (browser patch).
func (c *Client) LoadBrowserItem(ctx context.Context, trackIndex int, itemName string) (LoadBrowserItemResult, error) {
	res, err := c.transport.Query(ctx, "/live/track/load/browser_item", int32(trackIndex), itemName)
	if err != nil {
		return LoadBrowserItemResult{}, fmt.Errorf("browser load failed (abletonosc browser patch required): %w", err)
	}
	return ParseLoadBrowserItem(res)
}

// LoadBrowserPath loads a Browser item by exact path onto trackIndex (or MasterTrack).
func (c *Client) LoadBrowserPath(ctx context.Context, trackIndex int, rootName string, pathParts []string, itemName string) (LoadAtPathResult, error) {
	res, err := osc.QueryWithTimeout(
		ctx, c.transport, 10*time.Second, "/live/browser/load_at_path",
		LoadAtPathArgs(trackIndex, rootName, pathParts, itemName)...,
	)
	if err != nil {
		return LoadAtPathResult{}, fmt.Errorf("browser path load failed (abletonosc browser patch required): %w", err)
	}
	return ParseLoadAtPath(res)
}

// LoadDevicePreset hotswaps a preset onto an existing device (browser patch).
func (c *Client) LoadDevicePreset(ctx context.Context, trackIndex, deviceIndex int, presetName string) (LoadDevicePresetResult, error) {
	res, err := c.transport.Query(ctx, "/live/device/load/preset",
		int32(trackIndex), int32(deviceIndex), presetName)
	if err != nil {
		return LoadDevicePresetResult{}, fmt.Errorf("preset load failed (abletonosc browser patch required): %w", err)
	}
	return ParseLoadDevicePreset(res)
}

// LoadAtPathArgs builds the OSC argument slice for /live/browser/load_at_path.
func LoadAtPathArgs(trackIndex int, rootName string, pathParts []string, itemName string) []any {
	args := make([]any, 0, 4+len(pathParts))
	args = append(args, int32(trackIndex), int32(-1), rootName)
	for _, p := range pathParts {
		args = append(args, p)
	}
	args = append(args, itemName)
	return args
}

// ParseBrowserListEntry parses one "Name|loadable=True|folder=False" token.
func ParseBrowserListEntry(raw string) BrowserFolderItem {
	parts := strings.Split(raw, "|")
	item := BrowserFolderItem{Name: parts[0]}
	for _, part := range parts[1:] {
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		b, _ := osc.AsBool(value)
		switch key {
		case "loadable":
			item.Loadable = b
		case "folder":
			item.Folder = b
		}
	}
	return item
}

// ParseBrowserFolderListing unpacks a /live/browser/list_folder OSC reply.
func ParseBrowserFolderListing(res []any, rootName string, pathParts []string) (BrowserFolderListing, error) {
	if len(res) == 0 {
		return BrowserFolderListing{Items: []BrowserFolderItem{}}, nil
	}
	first := fmt.Sprint(res[0])
	switch first {
	case "root_not_found", "path_not_found":
		return BrowserFolderListing{}, fmt.Errorf("browser folder list failed: status=%s reply=%v", first, res)
	case "roots":
		items := make([]BrowserFolderItem, 0, len(res)-1)
		for _, v := range res[1:] {
			items = append(items, ParseBrowserListEntry(fmt.Sprint(v)))
		}
		return BrowserFolderListing{Items: items}, nil
	}

	prefixLen := 1 + len(pathParts)
	if len(res) < prefixLen {
		return BrowserFolderListing{}, fmt.Errorf("unexpected browser folder reply: %v", res)
	}
	if fmt.Sprint(res[0]) != rootName {
		return BrowserFolderListing{}, fmt.Errorf("unexpected browser folder root: got %q want %q", res[0], rootName)
	}
	for i, part := range pathParts {
		if fmt.Sprint(res[1+i]) != part {
			return BrowserFolderListing{}, fmt.Errorf("unexpected browser folder path at %d: got %q want %q", i, res[1+i], part)
		}
	}

	items := make([]BrowserFolderItem, 0, len(res)-prefixLen)
	for _, v := range res[prefixLen:] {
		items = append(items, ParseBrowserListEntry(fmt.Sprint(v)))
	}
	return BrowserFolderListing{
		RootName:  rootName,
		PathParts: append([]string(nil), pathParts...),
		Items:     items,
	}, nil
}

// ParseLoadBrowserItem unpacks a /live/track/load/browser_item OSC reply.
func ParseLoadBrowserItem(res []any) (LoadBrowserItemResult, error) {
	if err := ensureLen(res, 3); err != nil {
		return LoadBrowserItemResult{}, err
	}
	trackIndex, err := osc.AsInt(res[0])
	if err != nil {
		return LoadBrowserItemResult{}, fmt.Errorf("parse track_index: %w", err)
	}
	status := fmt.Sprint(res[1])
	out := LoadBrowserItemResult{
		TrackIndex: trackIndex,
		Status:     status,
		ItemName:   fmt.Sprint(res[2]),
	}
	if len(res) >= 5 {
		before, err1 := osc.AsInt(res[3])
		after, err2 := osc.AsInt(res[4])
		if err1 == nil && err2 == nil {
			out.DevicesBefore = &before
			out.DevicesAfter = &after
		}
	}
	if status != "loaded" {
		return out, fmt.Errorf("browser item not loaded: status=%s item=%s", status, out.ItemName)
	}
	return out, nil
}

// ParseLoadDevicePreset unpacks a /live/device/load/preset OSC reply.
func ParseLoadDevicePreset(res []any) (LoadDevicePresetResult, error) {
	if err := ensureLen(res, 4); err != nil {
		return LoadDevicePresetResult{}, err
	}
	trackIndex, err := osc.AsInt(res[0])
	if err != nil {
		return LoadDevicePresetResult{}, fmt.Errorf("parse track_index: %w", err)
	}
	deviceIndex, err := osc.AsInt(res[1])
	if err != nil {
		return LoadDevicePresetResult{}, fmt.Errorf("parse device_index: %w", err)
	}
	status := fmt.Sprint(res[2])
	out := LoadDevicePresetResult{
		TrackIndex:  trackIndex,
		DeviceIndex: deviceIndex,
		Status:      status,
		PresetName:  fmt.Sprint(res[3]),
	}
	if status != "loaded" {
		return out, fmt.Errorf("preset not loaded: status=%s preset=%s", status, out.PresetName)
	}
	return out, nil
}

// ParseLoadAtPath unpacks a /live/browser/load_at_path OSC reply.
func ParseLoadAtPath(res []any) (LoadAtPathResult, error) {
	if err := ensureLen(res, 3); err != nil {
		return LoadAtPathResult{}, err
	}
	trackIndex, err := osc.AsInt(res[0])
	if err != nil {
		return LoadAtPathResult{}, fmt.Errorf("parse track_index: %w", err)
	}
	status := fmt.Sprint(res[1])
	out := LoadAtPathResult{
		TrackIndex: trackIndex,
		Status:     status,
		Loaded:     fmt.Sprint(res[2]),
	}
	if status != "loaded" {
		return out, fmt.Errorf("load failed: status=%s reply=%v", status, res)
	}
	if err := ensureLen(res, 5); err != nil {
		return out, err
	}
	before, err := osc.AsInt(res[3])
	if err != nil {
		return out, fmt.Errorf("parse devices_before: %w", err)
	}
	after, err := osc.AsInt(res[4])
	if err != nil {
		return out, fmt.Errorf("parse devices_after: %w", err)
	}
	out.DevicesBefore = before
	out.DevicesAfter = after
	return out, nil
}
