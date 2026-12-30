package live

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/osc"
)

// ErrArrangementPatchMissing is returned when the Arrangement clip handlers are
// not installed in the AbletonOSC remote script.
var ErrArrangementPatchMissing = errors.New("arrangement patch missing")

// ArrangementClip is one clip on a track's Arrangement timeline (beats).
type ArrangementClip struct {
	Name  string
	Start float64
	End   float64
}

// ArrangementClips lists Arrangement clips on trackIndex overlapping [from, to) beats.
func (c *Client) ArrangementClips(ctx context.Context, trackIndex int, from, to float64) ([]ArrangementClip, error) {
	res, err := c.transport.Query(ctx, "/live/track/get/arrangement_clips",
		int32(trackIndex), float32(from), float32(to))
	if err != nil {
		if errors.Is(err, osc.ErrQueryTimeout) {
			return nil, ErrArrangementPatchMissing
		}
		return nil, err
	}
	if len(res) < 2 {
		return nil, fmt.Errorf("unexpected arrangement reply: %v", res)
	}
	count, err := osc.AsInt(res[1])
	if err != nil || len(res) < 2+3*count {
		return nil, fmt.Errorf("unexpected arrangement reply: %v", res)
	}
	clips := make([]ArrangementClip, 0, count)
	for i := 0; i < count; i++ {
		start, err1 := osc.AsFloat64(res[3+3*i])
		end, err2 := osc.AsFloat64(res[4+3*i])
		if err1 != nil || err2 != nil {
			return nil, fmt.Errorf("unexpected arrangement reply: %v", res)
		}
		clips = append(clips, ArrangementClip{Name: fmt.Sprint(res[2+3*i]), Start: start, End: end})
	}
	sort.Slice(clips, func(i, j int) bool { return clips[i].Start < clips[j].Start })
	return clips, nil
}

// DeleteArrangementClips deletes Arrangement clips on trackIndex overlapping
// [from, to) beats and returns how many clips Live deleted.
func (c *Client) DeleteArrangementClips(ctx context.Context, trackIndex int, from, to float64) (int, error) {
	res, err := c.transport.Query(ctx, "/live/track/delete_arrangement_clips",
		int32(trackIndex), float32(from), float32(to))
	if err != nil {
		if errors.Is(err, osc.ErrQueryTimeout) {
			return 0, ErrArrangementPatchMissing
		}
		return 0, err
	}
	if len(res) >= 1 && fmt.Sprint(res[0]) == "error" {
		return 0, fmt.Errorf("delete arrangement clips failed: %v", res)
	}
	if len(res) < 3 {
		return 0, fmt.Errorf("unexpected delete arrangement clips reply: %v", res)
	}
	status := fmt.Sprint(res[1])
	if status != "ok" {
		return 0, fmt.Errorf("delete arrangement clips failed (%s): %v", status, res)
	}
	deleted, err := osc.AsInt(res[2])
	if err != nil {
		return 0, fmt.Errorf("unexpected delete arrangement clips count in %v: %w", res, err)
	}
	return deleted, nil
}
