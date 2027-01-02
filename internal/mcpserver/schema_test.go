package mcpserver

import (
	"encoding/json"
	"reflect"
	"strings"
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

func TestBuildInputSchemaEnumSpellings(t *testing.T) {
	type input struct {
		Repeated string  `json:"repeated" schema:"enum=fire,enum=stop,enum=delete"`
		Piped    string  `json:"piped" schema:"enum=fire|stop|delete"`
		Mixed    string  `json:"mixed" schema:"enum=fire|stop, enum=delete"`
		Spaced   string  `json:"spaced" schema:"enum=Re-Pitch,enum=Complex Pro"`
		Nullable *string `json:"nullable,omitempty" schema:"enum=fire,enum=stop"`
	}
	raw, err := BuildInputSchema[input]()
	if err != nil {
		t.Fatalf("BuildInputSchema: %v", err)
	}
	var got struct {
		Properties map[string]struct {
			Enum []any `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal schema: %v", err)
	}
	actions := []any{"fire", "stop", "delete"}
	for name, want := range map[string][]any{
		"repeated": actions,
		"piped":    actions,
		"mixed":    actions,
		"spaced":   {"Re-Pitch", "Complex Pro"},
		"nullable": {"fire", "stop", nil},
	} {
		if enum := got.Properties[name].Enum; !reflect.DeepEqual(enum, want) {
			t.Errorf("%s enum = %v, want %v", name, enum, want)
		}
	}
}

func TestBuildInputSchemaErrors(t *testing.T) {
	intT, strT, sliceT := reflect.TypeFor[int](), reflect.TypeFor[string](), reflect.TypeFor[[]string]()
	tests := []struct {
		name string
		typ  reflect.Type
		tag  string
		want string
	}{
		{"non-numeric", intT, `schema:"minimum=notanumber"`, "invalid minimum"},
		{"non-finite", intT, `schema:"maximum=Inf"`, "must be finite"},
		{"unknown key", intT, `schema:"bogus=1"`, "unsupported constraint"},
		{"missing equals", strT, `schema:"enum=a,b"`, "expected key=value"},
		{"empty tag", intT, `schema:""`, "empty directive"},
		{"empty directive", intT, `schema:"minimum=1,"`, "empty directive"},
		{"empty value", strT, `schema:"enum="`, "needs a value"},
		{"empty enum value", strT, `schema:"enum=a||b"`, "must not be empty"},
		{"repeated enum value", strT, `schema:"enum=a,enum=a"`, "repeated"},
		{"repeated constraint", intT, `schema:"minimum=1,minimum=2"`, "more than once"},
		{"repeated alias", intT, `schema:"minimum=1,min=2"`, "more than once"},
		{"bound on string", strT, `schema:"minimum=1"`, "field is string"},
		{"enum on int", intT, `schema:"enum=1,enum=2"`, "field is integer"},
		{"enum on slice", sliceT, `schema:"enum=a,enum=b"`, "field is array"},
		{"items on int", intT, `schema:"maxItems=2"`, "field is integer"},
		{"negative count", sliceT, `schema:"minItems=-1"`, "must not be negative"},
		{"bad pattern", strT, `schema:"pattern=["`, "invalid pattern"},
		{"inverted bounds", intT, `schema:"minimum=5,maximum=1"`, "allow no value"},
		{"empty exclusive range", intT, `schema:"exclusiveMinimum=1,maximum=1"`, "allow no value"},
		{"inverted items", sliceT, `schema:"minItems=3,maxItems=2"`, "exceeds maxItems"},
		{"inverted length", strT, `schema:"minLength=3,maxLength=2"`, "exceeds maxLength"},
		{"unknown tag key", strT, `jsonschema_extras:"enum=a"`, "unsupported struct tag key"},
		{"repeated tag key", strT, `schema:"enum=a" schema:"enum=b"`, "is repeated"},
		{"constraint in description", intT, `jsonschema:"Bar count,minimum=0"`, "put constraints in a schema tag"},
		{"unsupported type", reflect.TypeFor[map[int]string](), ``, "generate input schema"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := reflect.StructOf([]reflect.StructField{{
				Name: "X", Type: tc.typ, Tag: reflect.StructTag(`json:"x" ` + tc.tag),
			}})
			_, err := buildInputSchema(in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}

	type ignored struct {
		X int `json:"-" schema:"minimum=0"`
	}
	if _, err := BuildInputSchema[ignored](); err == nil {
		t.Error("expected error for a constraint on an ignored field")
	}
	if _, err := BuildInputSchema[string](); err == nil {
		t.Error("expected error for a non-object input type")
	}
}
