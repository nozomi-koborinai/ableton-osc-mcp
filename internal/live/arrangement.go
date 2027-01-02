package live

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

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
		if errors.Is(err, osc.ErrQueryTimeout) && !errors.Is(err, context.DeadlineExceeded) {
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

const (
	// ArrangementCopiesPerRequest is how many copies one request carries. Each
	// takes 15 bytes on the wire, so a request stays near 3 KB, well inside the
	// 9216 bytes macOS allows one UDP datagram.
	ArrangementCopiesPerRequest = 200

	// ScratchClip as the ClipIndex of a checked copy stands for a MIDI clip
	// that will be made in a free slot of the track.
	ScratchClip = -1

	// arrangementCopyTimeout is how long Live may take over one request of
	// copies. The handler is known to exist by then, and giving up early would
	// abandon a write halfway, possibly after an overwrite deleted clips.
	arrangementCopyTimeout = 30 * time.Second
)

// ArrangementCopy places a copy of the Session clip in [TrackIndex, ClipIndex]
// at StartBeat on the same track's Arrangement.
type ArrangementCopy struct {
	TrackIndex int
	ClipIndex  int
	StartBeat  float64
}

// CheckArrangementCopies asks the copy handler whether copies can be made,
// changing nothing. It returns ErrArrangementPatchMissing when the handler does
// not answer, and a *StatusError when Live would refuse one of the copies.
func (c *Client) CheckArrangementCopies(ctx context.Context, copies []ArrangementCopy) error {
	if len(copies) == 0 {
		return c.arrangementCopyRequest(ctx, "check", nil)
	}
	return c.arrangementCopies(ctx, "check", copies)
}

// DuplicateClipsToArrangement makes copies in order and returns once Live has
// confirmed every one of them.
func (c *Client) DuplicateClipsToArrangement(ctx context.Context, copies []ArrangementCopy) error {
	return c.arrangementCopies(ctx, "copy", copies)
}

func (c *Client) arrangementCopies(ctx context.Context, mode string, copies []ArrangementCopy) error {
	for start := 0; start < len(copies); start += ArrangementCopiesPerRequest {
		if err := ctx.Err(); err != nil {
			return err
		}
		batch := copies[start:min(start+ArrangementCopiesPerRequest, len(copies))]
		if err := c.arrangementCopyRequest(ctx, mode, batch); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) arrangementCopyRequest(ctx context.Context, mode string, batch []ArrangementCopy) error {
	const address = "/live/song/duplicate_clips_to_arrangement"
	args := make([]any, 0, 1+3*len(batch))
	args = append(args, mode)
	for _, cp := range batch {
		args = append(args, int32(cp.TrackIndex), int32(cp.ClipIndex), float32(cp.StartBeat))
	}

	var (
		res []any
		err error
	)
	if mode == "check" {
		res, err = c.transport.Query(ctx, address, args...)
		if errors.Is(err, osc.ErrQueryTimeout) && !errors.Is(err, context.DeadlineExceeded) {
			return ErrArrangementPatchMissing
		}
	} else {
		res, err = osc.QueryWithTimeout(ctx, c.transport, arrangementCopyTimeout, address, args...)
	}
	if err != nil {
		return err
	}
	return parseArrangementCopies(res, mode, len(batch))
}

func parseArrangementCopies(res []any, mode string, want int) error {
	if len(res) < 2 || fmt.Sprint(res[1]) != mode {
		return fmt.Errorf("unexpected arrangement copy reply: %v", res)
	}
	switch fmt.Sprint(res[0]) {
	case "ok":
		if len(res) == 3 {
			if n, err := osc.AsInt(res[2]); err == nil && n == want {
				return nil
			}
		}
	case "error":
		if len(res) == 6 {
			detail := fmt.Sprint(res[5])
			message := fmt.Sprintf("Live cannot copy the clip of track %v, scene %v into the Arrangement: %s (%v of %d copies in this request made)",
				res[3], res[4], detail, res[2], want)
			if clip, err := osc.AsInt(res[4]); err == nil && clip == ScratchClip {
				message = fmt.Sprintf("Live cannot make a new clip on track %v to copy into the Arrangement: %s", res[3], detail)
			}
			return &StatusError{Code: detail, Message: message, Detail: detail}
		}
	}
	return fmt.Errorf("unexpected arrangement copy reply: %v", res)
}
