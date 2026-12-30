package tools

import (
	"strings"
	"testing"

	"github.com/nozomi-koborinai/ableton-osc-mcp/internal/live"
)

func TestParseEnvelopeGetOK(t *testing.T) {
	res := []interface{}{
		int32(0), int32(1), "ok", "Volume",
		float32(0), float32(0.5),
		float32(1), float32(0.8),
	}
	out, err := live.ParseClipEnvelope(res, -1, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !out.Exists || out.ParamName != "Volume" || len(out.Samples) != 2 {
		t.Fatalf("out = %+v", out)
	}
	if out.Samples[1].Time != 1 || out.Samples[1].Value < 0.79 || out.Samples[1].Value > 0.81 {
		t.Errorf("sample1 = %+v", out.Samples[1])
	}
}

func TestParseEnvelopeGetMissing(t *testing.T) {
	out, err := live.ParseClipEnvelope([]interface{}{int32(0), int32(0), "missing", "Volume"}, -1, 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Exists {
		t.Error("expected exists=false")
	}
}

func TestParseEnvelopeGetNoClip(t *testing.T) {
	_, err := live.ParseClipEnvelope([]interface{}{int32(0), int32(0), "no_clip"}, -1, 0)
	mapped := mapEnvelopeError(err)
	if mapped == nil || !strings.Contains(mapped.Error(), "no_clip") {
		t.Fatalf("got %v", mapped)
	}
}

func TestParseEnvelopeSetStepsOK(t *testing.T) {
	out, err := live.ParseSetClipEnvelopeSteps([]interface{}{int32(0), int32(0), "ok", int32(3), "Volume"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.StepsSet != 3 || out.ParamName != "Volume" {
		t.Fatalf("out = %+v", out)
	}
}

func TestParseEnvelopeSetStepsCreateError(t *testing.T) {
	_, err := live.ParseSetClipEnvelopeSteps([]interface{}{int32(0), int32(0), "error", "create", "boom"})
	mapped := mapEnvelopeError(err)
	if mapped == nil || !strings.Contains(mapped.Error(), "envelope_write_failed") {
		t.Fatalf("got %v", mapped)
	}
}

func TestValidateEnvelopeIndices(t *testing.T) {
	if err := validateEnvelopeIndices(-1, 0); err != nil {
		t.Fatalf("valid mixer target failed: %v", err)
	}
	if err := validateEnvelopeIndices(-2, 0); err == nil {
		t.Fatal("expected error for device_index < -1")
	}
	if err := validateEnvelopeIndices(0, -1); err == nil {
		t.Fatal("expected error for parameter_index < 0")
	}
	zero := 0
	if _, _, err := resolveEnvelopeIndices(nil, &zero); err == nil {
		t.Fatal("expected error for missing device_index")
	}
	if _, _, err := resolveEnvelopeIndices(&zero, nil); err == nil {
		t.Fatal("expected error for missing parameter_index")
	}
}
