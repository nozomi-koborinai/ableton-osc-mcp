package mcpserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// BuildInputSchema generates a JSON Schema for In using google/jsonschema-go
// and applies any `schema:"..."` struct-tag constraints (minimum, maximum,
// exclusiveMinimum, exclusiveMaximum, minItems, maxItems, minLength, maxLength,
// pattern, enum).
//
// Directives are comma-separated key=value pairs. Enum values may be listed as
// repeated directives (`enum=a,enum=b`) or in one directive (`enum=a|b`);
// every other constraint may appear once per field.
//
// The server enforces this schema on every call, so a tag that cannot be
// applied exactly as written is an error: unknown or repeated constraints,
// constraints that do not fit the field's type, contradictory bounds, and
// constraints written where they would be ignored.
func BuildInputSchema[In any]() (json.RawMessage, error) {
	return buildInputSchema(reflect.TypeFor[In]())
}

func buildInputSchema(t reflect.Type) (json.RawMessage, error) {
	schema, err := jsonschema.ForType(t, nil)
	if err != nil {
		return nil, fmt.Errorf("generate input schema: %w", err)
	}
	if schema.Type != "object" {
		return nil, fmt.Errorf("input type %s must describe a JSON object", t)
	}
	if schema.Properties == nil {
		schema.Properties = map[string]*jsonschema.Schema{}
	}
	if err := applySchemaTagConstraints(t, schema); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("marshal input schema: %w", err)
	}
	return json.RawMessage(raw), nil
}

// misplacedConstraint matches a constraint directive left inside a
// `jsonschema:"..."` description, where invopop/jsonschema used to read it.
var misplacedConstraint = regexp.MustCompile(
	`(^|,)\s*(description|minimum|maximum|exclusiveMinimum|exclusiveMaximum|minItems|maxItems|minLength|maxLength|pattern|enum|default|required|format|uniqueItems)=`)

func applySchemaTagConstraints(t reflect.Type, schema *jsonschema.Schema) error {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return applySchemaTagConstraints(t.Elem(), schema.Items)
	case reflect.Map:
		return applySchemaTagConstraints(t.Elem(), schema.AdditionalProperties)
	case reflect.Struct:
		if schema.Properties == nil {
			return nil
		}
		for _, field := range reflect.VisibleFields(t) {
			where := t.Name() + "." + field.Name
			if err := checkStructTag(field.Tag); err != nil {
				return fmt.Errorf("%s: %w", where, err)
			}
			tag, tagged := field.Tag.Lookup("schema")
			jsonName, omit := jsonFieldName(field)
			prop := schema.Properties[jsonName]
			if field.Anonymous || !field.IsExported() || omit || prop == nil {
				if tagged {
					return fmt.Errorf("%s schema tag %q: field has no property in the input schema", where, tag)
				}
				continue
			}
			if tagged {
				if err := applyConstraintTag(prop, tag); err != nil {
					return fmt.Errorf("%s schema tag %q: %w", where, tag, err)
				}
			}
			if err := applySchemaTagConstraints(field.Type, prop); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkStructTag rejects struct tags that would be silently ignored, such as
// a misspelled `schema` key or constraints from another schema library.
func checkStructTag(tag reflect.StructTag) error {
	rest := strings.TrimLeft(string(tag), " ")
	seen := map[string]bool{}
	for rest != "" {
		key, quoted, ok := strings.Cut(rest, ":")
		if !ok || key == "" || !strings.HasPrefix(quoted, `"`) {
			return fmt.Errorf("malformed struct tag %q", string(tag))
		}
		end := 1
		for end < len(quoted) && quoted[end] != '"' {
			if quoted[end] == '\\' {
				end++
			}
			end++
		}
		if end >= len(quoted) {
			return fmt.Errorf("malformed struct tag %q", string(tag))
		}
		value, err := strconv.Unquote(quoted[:end+1])
		if err != nil {
			return fmt.Errorf("malformed struct tag %q: %w", string(tag), err)
		}
		switch key {
		case "json", "schema":
		case "jsonschema":
			if m := misplacedConstraint.FindStringSubmatch(value); m != nil {
				return fmt.Errorf("jsonschema description contains constraint %q; put constraints in a schema tag", m[2])
			}
		default:
			return fmt.Errorf("unsupported struct tag key %q (want json, jsonschema, or schema)", key)
		}
		if seen[key] {
			return fmt.Errorf("struct tag key %q is repeated", key)
		}
		seen[key] = true
		rest = strings.TrimLeft(quoted[end+1:], " ")
	}
	return nil
}

func jsonFieldName(field reflect.StructField) (string, bool) {
	tag, ok := field.Tag.Lookup("json")
	if !ok {
		return field.Name, false
	}
	name, _, found := strings.Cut(tag, ",")
	if name == "-" && !found {
		return "", true
	}
	if name != "" {
		return name, false
	}
	return field.Name, false
}

// schemaValueType returns the JSON type of a property, ignoring the "null"
// that pointers and slices also allow.
func schemaValueType(s *jsonschema.Schema) string {
	if s.Type != "" {
		return s.Type
	}
	for _, t := range s.Types {
		if t != "null" {
			return t
		}
	}
	return "any"
}

type constraint struct {
	key   string
	types []string
	apply func(s *jsonschema.Schema, key, val string) error
}

var (
	numericTypes = []string{"integer", "number"}
	arrayTypes   = []string{"array"}
	stringTypes  = []string{"string"}
)

func boundConstraint(key string, slot func(*jsonschema.Schema) **float64) constraint {
	return constraint{key, numericTypes, func(s *jsonschema.Schema, key, val string) error {
		v, err := strconv.ParseFloat(val, 64)
		if err != nil {
			return fmt.Errorf("invalid %s %q: %w", key, val, err)
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("invalid %s %q: must be finite", key, val)
		}
		*slot(s) = jsonschema.Ptr(v)
		return nil
	}}
}

func countConstraint(key string, types []string, slot func(*jsonschema.Schema) **int) constraint {
	return constraint{key, types, func(s *jsonschema.Schema, key, val string) error {
		v, err := strconv.Atoi(val)
		if err != nil {
			return fmt.Errorf("invalid %s %q: %w", key, val, err)
		}
		if v < 0 {
			return fmt.Errorf("invalid %s %q: must not be negative", key, val)
		}
		*slot(s) = jsonschema.Ptr(v)
		return nil
	}}
}

var constraints = func() map[string]constraint {
	minimum := boundConstraint("minimum", func(s *jsonschema.Schema) **float64 { return &s.Minimum })
	maximum := boundConstraint("maximum", func(s *jsonschema.Schema) **float64 { return &s.Maximum })
	m := map[string]constraint{"min": minimum, "max": maximum}
	for _, c := range []constraint{
		minimum,
		maximum,
		boundConstraint("exclusiveMinimum", func(s *jsonschema.Schema) **float64 { return &s.ExclusiveMinimum }),
		boundConstraint("exclusiveMaximum", func(s *jsonschema.Schema) **float64 { return &s.ExclusiveMaximum }),
		countConstraint("minItems", arrayTypes, func(s *jsonschema.Schema) **int { return &s.MinItems }),
		countConstraint("maxItems", arrayTypes, func(s *jsonschema.Schema) **int { return &s.MaxItems }),
		countConstraint("minLength", stringTypes, func(s *jsonschema.Schema) **int { return &s.MinLength }),
		countConstraint("maxLength", stringTypes, func(s *jsonschema.Schema) **int { return &s.MaxLength }),
		{"pattern", stringTypes, func(s *jsonschema.Schema, key, val string) error {
			if _, err := regexp.Compile(val); err != nil {
				return fmt.Errorf("invalid %s %q: %w", key, val, err)
			}
			s.Pattern = val
			return nil
		}},
		{"enum", stringTypes, appendEnumValues},
	} {
		m[c.key] = c
	}
	return m
}()

func appendEnumValues(s *jsonschema.Schema, _, val string) error {
	for _, v := range strings.Split(val, "|") {
		v = strings.TrimSpace(v)
		if v == "" {
			return errors.New("enum value must not be empty")
		}
		if slices.Contains(s.Enum, any(v)) {
			return fmt.Errorf("enum value %q is repeated", v)
		}
		s.Enum = append(s.Enum, v)
	}
	return nil
}

func applyConstraintTag(prop *jsonschema.Schema, tag string) error {
	valueType := schemaValueType(prop)
	seen := map[string]bool{}
	for _, part := range strings.Split(tag, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return errors.New("empty directive")
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			return fmt.Errorf("expected key=value directive, got %q", part)
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		c, ok := constraints[key]
		if !ok {
			return fmt.Errorf("unsupported constraint %q", key)
		}
		if !slices.Contains(c.types, valueType) {
			return fmt.Errorf("%s applies to %s, but the field is %s", key, strings.Join(c.types, " or "), valueType)
		}
		if val == "" {
			return fmt.Errorf("%s needs a value", key)
		}
		if seen[c.key] && c.key != "enum" {
			return fmt.Errorf("%s is set more than once", c.key)
		}
		seen[c.key] = true
		if err := c.apply(prop, key, val); err != nil {
			return err
		}
	}
	if len(prop.Enum) > 0 && slices.Contains(prop.Types, "null") {
		prop.Enum = append(prop.Enum, nil)
	}
	return checkBounds(prop)
}

// checkBounds rejects ranges that no value can satisfy.
func checkBounds(s *jsonschema.Schema) error {
	type bound struct {
		name      string
		val       *float64
		exclusive bool
	}
	lows := []bound{{"minimum", s.Minimum, false}, {"exclusiveMinimum", s.ExclusiveMinimum, true}}
	highs := []bound{{"maximum", s.Maximum, false}, {"exclusiveMaximum", s.ExclusiveMaximum, true}}
	for _, lo := range lows {
		for _, hi := range highs {
			if lo.val == nil || hi.val == nil {
				continue
			}
			if *lo.val > *hi.val || (*lo.val == *hi.val && (lo.exclusive || hi.exclusive)) {
				return fmt.Errorf("%s %v and %s %v allow no value", lo.name, *lo.val, hi.name, *hi.val)
			}
		}
	}
	if s.MinItems != nil && s.MaxItems != nil && *s.MinItems > *s.MaxItems {
		return fmt.Errorf("minItems %d exceeds maxItems %d", *s.MinItems, *s.MaxItems)
	}
	if s.MinLength != nil && s.MaxLength != nil && *s.MinLength > *s.MaxLength {
		return fmt.Errorf("minLength %d exceeds maxLength %d", *s.MinLength, *s.MaxLength)
	}
	return nil
}
