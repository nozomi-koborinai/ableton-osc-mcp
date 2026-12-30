package osc

import (
	"strconv"
	"strings"
)

// ParseArg converts a raw string argument from the raw OSC tool into a typed
// OSC value (bool, int32, float32, or string).
func ParseArg(s string) any {
	ss := strings.TrimSpace(s)
	if ss == "" {
		return ""
	}
	low := strings.ToLower(ss)
	if low == "true" {
		return true
	}
	if low == "false" {
		return false
	}
	if i, err := strconv.Atoi(ss); err == nil {
		return int32(i)
	}
	if f, err := strconv.ParseFloat(ss, 64); err == nil {
		return float32(f)
	}
	return ss
}
