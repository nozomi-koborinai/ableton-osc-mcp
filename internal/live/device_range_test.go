package live

import (
	"strings"
	"testing"
)

func TestParseSetDeviceParameterStringOutOfRange(t *testing.T) {
	got, err := ParseSetDeviceParameterString([]any{int32(0), int32(1), int32(2), "out_of_range", "20 s", "1.0 ms", "10.0 s"})
	if err == nil || got.Status != "out_of_range" || !strings.Contains(err.Error(), "1.0 ms to 10.0 s") {
		t.Errorf("got %+v, %v; want an out-of-range error naming the range", got, err)
	}
}
