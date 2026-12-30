package osc

import (
	"fmt"
	"strings"
)

// AsFloat64 converts an OSC numeric value to float64.
func AsFloat64(v any) (float64, error) {
	switch t := v.(type) {
	case float32:
		return float64(t), nil
	case float64:
		return t, nil
	case int32:
		return float64(t), nil
	case int64:
		return float64(t), nil
	case int:
		return float64(t), nil
	default:
		return 0, fmt.Errorf("cannot convert %T to float64", v)
	}
}

// AsInt converts an OSC numeric value to int.
func AsInt(v any) (int, error) {
	switch t := v.(type) {
	case int32:
		return int(t), nil
	case int64:
		return int(t), nil
	case int:
		return t, nil
	case float32:
		return int(t), nil
	case float64:
		return int(t), nil
	default:
		return 0, fmt.Errorf("cannot convert %T to int", v)
	}
}

// AsBool converts an OSC boolean, numeric, or boolean string value to bool.
func AsBool(v any) (bool, error) {
	switch t := v.(type) {
	case bool:
		return t, nil
	case int32:
		return t != 0, nil
	case int64:
		return t != 0, nil
	case int:
		return t != 0, nil
	case float32:
		return t != 0, nil
	case float64:
		return t != 0, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true", "1":
			return true, nil
		case "false", "0":
			return false, nil
		}
		return false, fmt.Errorf("cannot convert %q (%T) to bool", t, v)
	default:
		return false, fmt.Errorf("cannot convert %T to bool", v)
	}
}

// AsString returns v when it is a string, or an error otherwise.
func AsString(v any) (string, error) {
	switch t := v.(type) {
	case string:
		return t, nil
	default:
		return "", fmt.Errorf("cannot convert %T to string", v)
	}
}

// BoolInt32 encodes a boolean as the int32 0/1 convention expected by AbletonOSC.
func BoolInt32(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// ToStringSlice formats every OSC value in values as a string.
func ToStringSlice(values []any) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		out = append(out, fmt.Sprint(v))
	}
	return out
}
