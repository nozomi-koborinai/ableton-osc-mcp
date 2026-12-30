package mcpserver

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// BuildInputSchema generates a JSON Schema for In using google/jsonschema-go
// and applies any `schema:"..."` struct-tag constraints (minimum, maximum,
// exclusiveMinimum, exclusiveMaximum, minItems, maxItems, minLength, maxLength,
// pattern, enum).
func BuildInputSchema[In any]() (json.RawMessage, error) {
	schema, err := jsonschema.For[In](&jsonschema.ForOptions{
		IgnoreInvalidTypes: true,
	})
	if err != nil {
		return nil, fmt.Errorf("generate input schema: %w", err)
	}
	if schema.Type == "object" && schema.Properties == nil {
		schema.Properties = map[string]*jsonschema.Schema{}
	}
	if err := applySchemaTagConstraints(reflect.TypeFor[In](), schema, map[reflect.Type]bool{}); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, fmt.Errorf("marshal input schema: %w", err)
	}
	return json.RawMessage(raw), nil
}

func applySchemaTagConstraints(t reflect.Type, schema *jsonschema.Schema, active map[reflect.Type]bool) error {
	if schema == nil {
		return nil
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}

	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return applySchemaTagConstraints(t.Elem(), schema.Items, active)
	case reflect.Map:
		if t.Key().Kind() == reflect.String {
			return applySchemaTagConstraints(t.Elem(), schema.AdditionalProperties, active)
		}
		return nil
	case reflect.Struct:
		if schema.Properties == nil {
			return nil
		}
		if active[t] {
			return nil
		}
		active[t] = true
		defer delete(active, t)

		for _, field := range reflect.VisibleFields(t) {
			if field.Anonymous || !field.IsExported() {
				continue
			}
			jsonName, omit := jsonFieldName(field)
			if omit {
				continue
			}
			prop, ok := schema.Properties[jsonName]
			if !ok {
				continue
			}
			if tag, ok := field.Tag.Lookup("schema"); ok && strings.TrimSpace(tag) != "" {
				if err := applyConstraintTag(prop, tag); err != nil {
					return fmt.Errorf("%s.%s schema tag %q: %w", t.Name(), field.Name, tag, err)
				}
			}
			if err := applySchemaTagConstraints(field.Type, prop, active); err != nil {
				return err
			}
		}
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

func applyConstraintTag(prop *jsonschema.Schema, tag string) error {
	for _, part := range strings.Split(tag, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			return fmt.Errorf("expected key=value directive, got %q", part)
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch key {
		case "minimum", "min":
			v, err := strconv.ParseFloat(val, 64)
			if err != nil {
				return fmt.Errorf("invalid %s %q: %w", key, val, err)
			}
			prop.Minimum = jsonschema.Ptr(v)
		case "maximum", "max":
			v, err := strconv.ParseFloat(val, 64)
			if err != nil {
				return fmt.Errorf("invalid %s %q: %w", key, val, err)
			}
			prop.Maximum = jsonschema.Ptr(v)
		case "exclusiveMinimum":
			v, err := strconv.ParseFloat(val, 64)
			if err != nil {
				return fmt.Errorf("invalid %s %q: %w", key, val, err)
			}
			prop.ExclusiveMinimum = jsonschema.Ptr(v)
		case "exclusiveMaximum":
			v, err := strconv.ParseFloat(val, 64)
			if err != nil {
				return fmt.Errorf("invalid %s %q: %w", key, val, err)
			}
			prop.ExclusiveMaximum = jsonschema.Ptr(v)
		case "minItems":
			v, err := strconv.Atoi(val)
			if err != nil {
				return fmt.Errorf("invalid %s %q: %w", key, val, err)
			}
			prop.MinItems = jsonschema.Ptr(v)
		case "maxItems":
			v, err := strconv.Atoi(val)
			if err != nil {
				return fmt.Errorf("invalid %s %q: %w", key, val, err)
			}
			prop.MaxItems = jsonschema.Ptr(v)
		case "minLength":
			v, err := strconv.Atoi(val)
			if err != nil {
				return fmt.Errorf("invalid %s %q: %w", key, val, err)
			}
			prop.MinLength = jsonschema.Ptr(v)
		case "maxLength":
			v, err := strconv.Atoi(val)
			if err != nil {
				return fmt.Errorf("invalid %s %q: %w", key, val, err)
			}
			prop.MaxLength = jsonschema.Ptr(v)
		case "pattern":
			prop.Pattern = val
		case "enum":
			rawVals := strings.Split(val, "|")
			enums := make([]any, 0, len(rawVals))
			for _, rv := range rawVals {
				rv = strings.TrimSpace(rv)
				if rv != "" {
					enums = append(enums, rv)
				}
			}
			if len(enums) == 0 {
				return fmt.Errorf("enum must list at least one value")
			}
			prop.Enum = enums
		default:
			return fmt.Errorf("unsupported constraint %q", key)
		}
	}
	return nil
}
