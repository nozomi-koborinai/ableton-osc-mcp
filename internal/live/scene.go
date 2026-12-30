package live

import (
	"context"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// NumScenes returns the number of scenes in the Live set.
func (c *Client) NumScenes(ctx context.Context) (int, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/num_scenes")
	if err != nil {
		return 0, err
	}
	if err := ensureLen(res, 1); err != nil {
		return 0, err
	}
	return osc.AsInt(res[0])
}

// SceneNames returns every scene's name in order.
func (c *Client) SceneNames(ctx context.Context) ([]string, error) {
	res, err := c.transport.Query(ctx, "/live/song/get/scenes/name")
	if err != nil {
		return nil, err
	}
	return osc.ToStringSlice(res), nil
}

// FireScene launches a scene by 0-based index.
func (c *Client) FireScene(ctx context.Context, sceneIndex int) error {
	return c.transport.Send(ctx, "/live/scene/fire", int32(sceneIndex))
}

// SetSceneName renames a scene.
func (c *Client) SetSceneName(ctx context.Context, sceneIndex int, name string) error {
	return c.transport.Send(ctx, "/live/scene/set/name", int32(sceneIndex), name)
}

// CreateScene creates an empty scene at index (-1 to append).
func (c *Client) CreateScene(ctx context.Context, index int) error {
	return c.transport.Send(ctx, "/live/song/create_scene", int32(index))
}

// DuplicateScene duplicates a scene directly after sceneIndex.
func (c *Client) DuplicateScene(ctx context.Context, sceneIndex int) error {
	return c.transport.Send(ctx, "/live/song/duplicate_scene", int32(sceneIndex))
}

// DeleteScene deletes a scene by index.
func (c *Client) DeleteScene(ctx context.Context, sceneIndex int) error {
	return c.transport.Send(ctx, "/live/song/delete_scene", int32(sceneIndex))
}
