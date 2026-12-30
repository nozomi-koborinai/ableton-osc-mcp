package tools

import "errors"

func validateTrackClipIndices(trackIndex int, clipIndex int) error {
	if trackIndex < 0 || clipIndex < 0 {
		return errors.New("track_index and clip_index must be >= 0")
	}
	return nil
}
