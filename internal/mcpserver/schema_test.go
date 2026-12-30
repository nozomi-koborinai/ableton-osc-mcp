package mcpserver

import (
	"encoding/json"
	"testing"
)

type nestedItem struct {
	Bars int `json:"bars" jsonschema:"Bars per section, counted from 1" schema:"minimum=1,maximum=64"`
}

type sampleInput struct {
	RootNote int          `json:"root_note" jsonschema:"Root note (0=C, 1=C#, 2=D)" schema:"minimum=0,maximum=11"`
	Mode     string       `json:"mode,omitempty" jsonschema:"Mode: beats, tones, or texture" schema:"enum=beats|tones|texture"`
	Items    []nestedItem `json:"items,omitempty" jsonschema:"Optional list of sections" schema:"minItems=1,maxItems=8"`
	Label    string       `json:"label,omitempty" jsonschema:"Short label" schema:"minLength=1,maxLength=40,pattern=^[a-z0-9_-]+$"`
}

func TestBuildInputSchemaPreservesDescriptionsAndConstraints(t *testing.T) {
	raw, err := BuildInputSchema[sampleInput]()
	if err != nil {
		t.Fatalf("BuildInputSchema: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}

	props, ok := got["properties"].(map[string]any)
	if !ok {
		t.Fatal("properties missing from schema")
	}

	root := props["root_note"].(map[string]any)
	if root["description"] != "Root note (0=C, 1=C#, 2=D)" {
		t.Errorf("root_note description = %v", root["description"])
	}
	if root["minimum"] != float64(0) || root["maximum"] != float64(11) {
		t.Errorf("root_note min/max = (%v, %v), want (0, 11)", root["minimum"], root["maximum"])
	}

	mode := props["mode"].(map[string]any)
	if mode["description"] != "Mode: beats, tones, or texture" {
		t.Errorf("mode description = %v", mode["description"])
	}
	enumVals, ok := mode["enum"].([]any)
	if !ok || len(enumVals) != 3 || enumVals[0] != "beats" || enumVals[2] != "texture" {
		t.Errorf("mode enum = %v, want [beats tones texture]", mode["enum"])
	}

	items := props["items"].(map[string]any)
	if items["minItems"] != float64(1) || items["maxItems"] != float64(8) {
		t.Errorf("items minItems/maxItems = (%v, %v), want (1, 8)", items["minItems"], items["maxItems"])
	}
	nestedProps := items["items"].(map[string]any)["properties"].(map[string]any)
	bars := nestedProps["bars"].(map[string]any)
	if bars["minimum"] != float64(1) || bars["maximum"] != float64(64) {
		t.Errorf("nested bars min/max = (%v, %v), want (1, 64)", bars["minimum"], bars["maximum"])
	}
	if bars["description"] != "Bars per section, counted from 1" {
		t.Errorf("nested bars description = %v", bars["description"])
	}

	label := props["label"].(map[string]any)
	if label["minLength"] != float64(1) || label["maxLength"] != float64(40) || label["pattern"] != "^[a-z0-9_-]+$" {
		t.Errorf("label constraints = %+v", label)
	}

	required, ok := got["required"].([]any)
	if !ok || len(required) != 1 || required[0] != "root_note" {
		t.Errorf("required = %v, want [root_note]", got["required"])
	}
}

func TestBuildInputSchemaEmptyStructHasPropertiesObject(t *testing.T) {
	raw, err := BuildInputSchema[struct{}]()
	if err != nil {
		t.Fatalf("BuildInputSchema: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	if got["type"] != "object" {
		t.Errorf("type = %v, want object", got["type"])
	}
	if _, ok := got["properties"].(map[string]any); !ok {
		t.Errorf("properties object missing for empty struct: %s", string(raw))
	}
}

func TestBuildInputSchemaOptions(t *testing.T) {
	type optInput struct {
		Action string   `json:"action" jsonschema:"Action to run"`
		Level  float64  `json:"level" jsonschema:"Output level"`
		Tags   []string `json:"tags,omitempty" jsonschema:"Tags"`
	}

	raw, err := BuildInputSchema[optInput](
		WithEnum("action", "play", "stop"),
		WithRange("level", 0, 1),
		WithMinItems("tags", 1),
		WithMaxItems("tags", 5),
	)
	if err != nil {
		t.Fatalf("BuildInputSchema: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	props := got["properties"].(map[string]any)
	if enum := props["action"].(map[string]any)["enum"].([]any); len(enum) != 2 {
		t.Errorf("action enum = %v, want 2 items", enum)
	}
	level := props["level"].(map[string]any)
	if level["minimum"] != float64(0) || level["maximum"] != float64(1) {
		t.Errorf("level range = (%v, %v), want (0, 1)", level["minimum"], level["maximum"])
	}
	tags := props["tags"].(map[string]any)
	if tags["minItems"] != float64(1) || tags["maxItems"] != float64(5) {
		t.Errorf("tags items = (%v, %v), want (1, 5)", tags["minItems"], tags["maxItems"])
	}
}

func TestBuildInputSchemaErrors(t *testing.T) {
	type badConstraint struct {
		X int `json:"x" schema:"minimum=notanumber"`
	}
	if _, err := BuildInputSchema[badConstraint](); err == nil {
		t.Error("expected error for non-numeric minimum")
	}

	type unknownKey struct {
		X int `json:"x" schema:"bogus=1"`
	}
	if _, err := BuildInputSchema[unknownKey](); err == nil {
		t.Error("expected error for unsupported schema constraint")
	}

	type validInput struct {
		X int `json:"x" jsonschema:"Value"`
	}
	if _, err := BuildInputSchema[validInput](WithMin("missing", 0)); err == nil {
		t.Error("expected error when SchemaOption names a missing field")
	}
}
