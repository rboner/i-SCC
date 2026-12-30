package mockclaude

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
)

// takes says whether structured outputs take a schema. It knows the part of
// JSON Schema that this project uses and refuses the rest: a keyword that
// the real API answers with a 400 must not go through here.
func takes(schema map[string]any, at string) error {
	if len(schema) == 0 {
		return fmt.Errorf("%s: field required", at)
	}
	for key := range schema {
		if !slices.Contains([]string{"type", "properties", "required", "additionalProperties", "items", "minItems", "enum", "const", "anyOf", "description"}, key) {
			return fmt.Errorf("%s: %q is not supported", at, key)
		}
	}
	if branches, ok := schema["anyOf"]; ok {
		return takesAnyOf(schema, branches, at)
	}
	switch schema["type"] {
	case "object":
		return takesObject(schema, at)
	case "array":
		if least, ok := schema["minItems"]; ok && least != 0.0 && least != 1.0 {
			return fmt.Errorf("%s: minItems must be 0 or 1", at)
		}
		items, _ := schema["items"].(map[string]any)
		return takes(items, at+".items")
	}
	return nil
}

func takesAnyOf(schema map[string]any, branches any, at string) error {
	if _, typed := schema["type"]; typed || schema["properties"] != nil {
		return fmt.Errorf("%s: anyOf cannot stand next to type or properties", at)
	}
	list, _ := branches.([]any)
	if len(list) == 0 {
		return fmt.Errorf("%s: anyOf is empty", at)
	}
	for i, branch := range list {
		b, _ := branch.(map[string]any)
		if err := takes(b, fmt.Sprintf("%s.anyOf[%d]", at, i)); err != nil {
			return err
		}
	}
	return nil
}

func takesObject(schema map[string]any, at string) error {
	if schema["additionalProperties"] != false {
		return fmt.Errorf("%s: additionalProperties must be false", at)
	}
	properties, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]any)
	for _, name := range required {
		if _, ok := properties[fmt.Sprint(name)]; !ok {
			return fmt.Errorf("%s: %v is required and is no property", at, name)
		}
	}
	for name, property := range properties {
		p, _ := property.(map[string]any)
		if err := takes(p, at+"."+name); err != nil {
			return err
		}
	}
	return nil
}

// follows says whether a text is JSON that follows a schema.
func follows(schema map[string]any, text string) error {
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		return err
	}
	return match(schema, value, "$")
}

func match(schema map[string]any, value any, at string) error {
	if branches, ok := schema["anyOf"].([]any); ok {
		var last error
		for _, branch := range branches {
			b, _ := branch.(map[string]any)
			if last = match(b, value, at); last == nil {
				return nil
			}
		}
		return fmt.Errorf("%s fits none of the forms it may have; the last one says: %w", at, last)
	}
	if only, ok := schema["const"]; ok && value != only {
		return fmt.Errorf("%s is %v, want %v", at, value, only)
	}
	if allowed, ok := schema["enum"].([]any); ok && !slices.Contains(allowed, value) {
		return fmt.Errorf("%s is %v, want one of %v", at, value, allowed)
	}
	if !typed(schema["type"], value) {
		return fmt.Errorf("%s is %T, want %v", at, value, schema["type"])
	}
	switch v := value.(type) {
	case map[string]any:
		return matchObject(schema, v, at)
	case []any:
		if schema["minItems"] == 1.0 && len(v) == 0 {
			return fmt.Errorf("%s is empty", at)
		}
		items, _ := schema["items"].(map[string]any)
		for i, item := range v {
			if err := match(items, item, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	}
	return nil
}

func matchObject(schema, value map[string]any, at string) error {
	properties, _ := schema["properties"].(map[string]any)
	required, _ := schema["required"].([]any)
	for _, name := range required {
		if _, ok := value[fmt.Sprint(name)]; !ok {
			return fmt.Errorf("%s has no %v", at, name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(value)) {
		property, ok := properties[name].(map[string]any)
		if !ok {
			return fmt.Errorf("%s has a %q, which the schema does not name", at, name)
		}
		if err := match(property, value[name], at+"."+name); err != nil {
			return err
		}
	}
	return nil
}

// typed says whether a value has the type, or one of the types, of a schema.
func typed(want, value any) bool {
	if list, ok := want.([]any); ok {
		return slices.ContainsFunc(list, func(one any) bool { return typed(one, value) })
	}
	switch want {
	case nil:
		return true // const and enum say it all
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "integer":
		number, ok := value.(float64)
		return ok && number == math.Trunc(number)
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "null":
		return value == nil
	}
	return false
}
