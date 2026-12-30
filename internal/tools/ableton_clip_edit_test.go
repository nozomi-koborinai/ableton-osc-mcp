package tools

import (
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestClipWarpModeNames(t *testing.T) {
	cases := map[int]string{0: "Beats", 3: "Re-Pitch", 5: "REX", 6: "Complex Pro"}
	for idx, want := range cases {
		if got := live.NameForIndex(live.WarpModes, idx); got != want {
			t.Errorf("warp mode %d = %q, want %q", idx, got, want)
		}
	}
	if idx, ok := live.IndexForName(live.WarpModes, "complex pro"); !ok || idx != 6 {
		t.Errorf("'complex pro' = (%d,%v), want (6,true)", idx, ok)
	}
	if idx, ok := live.IndexForName(live.WarpModes, "2"); !ok || idx != 2 {
		t.Errorf("numeric '2' = (%d,%v), want (2,true)", idx, ok)
	}
	if _, ok := live.IndexForName(live.WarpModes, "Nonsense"); ok {
		t.Error("unknown warp mode should not resolve")
	}
}
