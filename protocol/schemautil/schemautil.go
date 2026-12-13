// Package schemautil provides schemautil primitives.
package schemautil

import "strings"

// LowercaseTypes handles lowercase types.
func LowercaseTypes(schema map[string]any) map[string]any {
	return rewriteSchemaMap(schema, strings.ToLower)
}

// UppercaseTypes handles uppercase types.
func UppercaseTypes(schema map[string]any) map[string]any {
	return rewriteSchemaMap(schema, strings.ToUpper)
}

func rewriteSchemaMap(schema map[string]any, rewrite func(string) string) map[string]any {
	if schema == nil {
		return nil
	}
	return rewriteSchemaObject(schema, rewrite)
}

func isLiteralValueKey(key string) bool {
	switch key {
	case "enum", "const", "default", "examples":
		return true
	}
	return false
}

func isSchemaMapKey(key string) bool {
	switch key {
	case "properties", "patternProperties", "$defs", "definitions", "dependentSchemas":
		return true
	}
	return false
}

func cloneLiteralValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for k, v := range typed {
			out[k] = cloneLiteralValue(v)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, v := range typed {
			out[i] = cloneLiteralValue(v)
		}
		return out
	case []string:
		return append([]string(nil), typed...)
	default:
		return typed
	}
}

func rewriteTypeField(value any, rewrite func(string) string) any {
	switch typed := value.(type) {
	case string:
		return rewrite(strings.TrimSpace(typed))
	case []string:
		out := make([]string, len(typed))
		for i, item := range typed {
			out[i] = rewrite(strings.TrimSpace(item))
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			if s, ok := item.(string); ok {
				out[i] = rewrite(strings.TrimSpace(s))
			} else {
				out[i] = cloneLiteralValue(item)
			}
		}
		return out
	default:
		return cloneLiteralValue(value)
	}
}

func rewriteSchemaObject(schema map[string]any, rewrite func(string) string) map[string]any {
	out := make(map[string]any, len(schema))
	for key, val := range schema {
		switch {
		case key == "type":
			out[key] = rewriteTypeField(val, rewrite)
		case isLiteralValueKey(key):
			out[key] = cloneLiteralValue(val)
		case isSchemaMapKey(key):
			if subMap, ok := val.(map[string]any); ok {
				mapped := make(map[string]any, len(subMap))
				for propName, propSchema := range subMap {
					mapped[propName] = rewriteSchemaSubtree(propSchema, rewrite)
				}
				out[key] = mapped
			} else {
				out[key] = cloneLiteralValue(val)
			}
		default:
			out[key] = rewriteSchemaSubtree(val, rewrite)
		}
	}
	return out
}

func rewriteSchemaSubtree(value any, rewrite func(string) string) any {
	switch typed := value.(type) {
	case map[string]any:
		return rewriteSchemaObject(typed, rewrite)
	case []any:
		out := make([]any, len(typed))
		for i, elem := range typed {
			out[i] = rewriteSchemaSubtree(elem, rewrite)
		}
		return out
	default:
		return cloneLiteralValue(value)
	}
}
