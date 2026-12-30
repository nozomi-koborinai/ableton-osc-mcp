package tools

import (
	"testing"
)

func TestValidateTrackClipIndices(t *testing.T) {
	tests := []struct {
		name       string
		trackIndex int
		clipIndex  int
		wantErr    bool
	}{
		{"both_valid", 0, 0, false},
		{"large_indices", 10, 20, false},
		{"negative_track", -1, 0, true},
		{"negative_clip", 0, -1, true},
		{"both_negative", -1, -1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateTrackClipIndices(tt.trackIndex, tt.clipIndex)
			if (err != nil) != tt.wantErr {
				t.Errorf("validateTrackClipIndices(%d, %d) error = %v, wantErr %v", tt.trackIndex, tt.clipIndex, err, tt.wantErr)
			}
		})
	}
}
