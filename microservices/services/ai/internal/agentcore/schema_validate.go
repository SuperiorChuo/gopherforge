package agentcore

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

const maxSchemaValidationDepth = 16

// ValidateJSONAgainstSchema validates raw JSON data against a JSON Schema object
// (supporting type, required, properties, additionalProperties, enum, minLength,
// maxLength, minimum, maximum, minItems, maxItems, and items). Used both to
// guard tool arguments before execution and to enforce version OutputSchema.
func ValidateJSONAgainstSchema(data []byte, schemaRaw []byte) error {
	if len(schemaRaw) == 0 {
		return nil
	}
	var schema map[string]any
	if err := json.Unmarshal(schemaRaw, &schema); err != nil {
		return fmt.Errorf("invalid schema: %w", err)
	}
	if len(schema) == 0 {
		return nil
	}
	var value any
	if err := json.Unmarshal(data, &value); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return validateValueAgainstSchema(value, schema, "$", 0)
}

func validateValueAgainstSchema(val any, schema map[string]any, path string, depth int) error {
	if depth > maxSchemaValidationDepth || len(schema) == 0 {
		return nil
	}

	if rawType, ok := schema["type"]; ok {
		if err := validateJSONType(val, rawType, path); err != nil {
			return err
		}
	}

	if rawEnum, ok := schema["enum"].([]any); ok && len(rawEnum) > 0 {
		matched := false
		for _, allowed := range rawEnum {
			if jsonValuesEqual(val, allowed) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s must be one of the allowed enum values", path)
		}
	}

	switch typed := val.(type) {
	case string:
		runeLen := utf8.RuneCountInString(typed)
		if minLen, ok := schemaNumber(schema["minLength"]); ok && float64(runeLen) < minLen {
			return fmt.Errorf("%s length %d is less than minLength %.0f", path, runeLen, minLen)
		}
		if maxLen, ok := schemaNumber(schema["maxLength"]); ok && float64(runeLen) > maxLen {
			return fmt.Errorf("%s length %d exceeds maxLength %.0f", path, runeLen, maxLen)
		}
	case float64:
		if minVal, ok := schemaNumber(schema["minimum"]); ok && typed < minVal {
			return fmt.Errorf("%s value %v is less than minimum %v", path, typed, minVal)
		}
		if maxVal, ok := schemaNumber(schema["maximum"]); ok && typed > maxVal {
			return fmt.Errorf("%s value %v exceeds maximum %v", path, typed, maxVal)
		}
	case []any:
		if minItems, ok := schemaNumber(schema["minItems"]); ok && float64(len(typed)) < minItems {
			return fmt.Errorf("%s has %d items, want at least %.0f", path, len(typed), minItems)
		}
		if maxItems, ok := schemaNumber(schema["maxItems"]); ok && float64(len(typed)) > maxItems {
			return fmt.Errorf("%s has %d items, want at most %.0f", path, len(typed), maxItems)
		}
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for i, item := range typed {
				if err := validateValueAgainstSchema(item, itemSchema, fmt.Sprintf("%s[%d]", path, i), depth+1); err != nil {
					return err
				}
			}
		}
	case map[string]any:
		if reqRaw, ok := schema["required"].([]any); ok {
			for _, r := range reqRaw {
				key, ok := r.(string)
				if !ok || key == "" {
					continue
				}
				if _, exists := typed[key]; !exists {
					return fmt.Errorf("%s.%s is required", path, key)
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for key, propVal := range typed {
			if props != nil {
				if rawPropSchema, exists := props[key]; exists {
					if propSchema, ok := rawPropSchema.(map[string]any); ok {
						if err := validateValueAgainstSchema(propVal, propSchema, path+"."+key, depth+1); err != nil {
							return err
						}
					}
					continue
				}
			}
			if addProps, hasAdd := schema["additionalProperties"]; hasAdd {
				switch ap := addProps.(type) {
				case bool:
					if !ap {
						return fmt.Errorf("%s.%s is not allowed by schema", path, key)
					}
				case map[string]any:
					if err := validateValueAgainstSchema(propVal, ap, path+"."+key, depth+1); err != nil {
						return err
					}
				}
			}
		}
	}
	return nil
}

func validateJSONType(val any, rawType any, path string) error {
	var allowed []string
	switch t := rawType.(type) {
	case string:
		allowed = []string{t}
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok {
				allowed = append(allowed, s)
			}
		}
	default:
		return nil
	}
	if len(allowed) == 0 {
		return nil
	}
	for _, want := range allowed {
		if matchesJSONType(val, want) {
			return nil
		}
	}
	return fmt.Errorf("%s must match type %s", path, strings.Join(allowed, "|"))
}

func matchesJSONType(val any, want string) bool {
	switch want {
	case "null":
		return val == nil
	case "boolean":
		_, ok := val.(bool)
		return ok
	case "string":
		_, ok := val.(string)
		return ok
	case "number":
		_, ok := val.(float64)
		return ok
	case "integer":
		f, ok := val.(float64)
		return ok && !math.IsNaN(f) && !math.IsInf(f, 0) && math.Trunc(f) == f
	case "array":
		_, ok := val.([]any)
		return ok
	case "object":
		_, ok := val.(map[string]any)
		return ok
	default:
		return true
	}
}

func schemaNumber(raw any) (float64, bool) {
	switch n := raw.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func jsonValuesEqual(a, b any) bool {
	ea, err1 := json.Marshal(a)
	eb, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(ea) == string(eb)
}
