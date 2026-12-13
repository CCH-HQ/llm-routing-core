package rawview

import (
	"strings"

	"github.com/tidwall/gjson"
)

// String returns the string representation.
func String(v gjson.Result) string {
	if v.Type != gjson.String {
		return ""
	}
	return v.String()
}

// RawText handles raw text.
func RawText(v gjson.Result) string {
	if !v.Exists() {
		return ""
	}
	return v.Raw
}

// ObjectFields handles object fields.
func ObjectFields(obj gjson.Result) []Field {
	return objectFields(obj, false)
}

// SchemaFields handles schema fields.
func SchemaFields(obj gjson.Result) []Field {
	return objectFields(obj, true)
}

func objectFields(obj gjson.Result, lowercaseType bool) []Field {
	if !obj.IsObject() {
		return nil
	}
	index := map[string]int{}
	var fields []Field
	obj.ForEach(func(key, value gjson.Result) bool {
		field := Field{Key: key.String()}
		if value.Type == gjson.String {
			field.IsString = true
			field.Value = value.String()
			if lowercaseType && field.Key == "type" {
				field.Value = strings.ToLower(strings.TrimSpace(field.Value))
			}
		}
		if i, ok := index[field.Key]; ok {
			fields[i] = field
			return true
		}
		index[field.Key] = len(fields)
		fields = append(fields, field)
		return true
	})
	SortFields(fields)
	return fields
}

func NonEmptyContainer(v gjson.Result) bool {
	if !v.IsArray() && !v.IsObject() {
		return false
	}
	nonEmpty := false
	v.ForEach(func(_, _ gjson.Result) bool {
		nonEmpty = true
		return false
	})
	return nonEmpty
}

// Elements handles elements.
func Elements(v gjson.Result, fn func(key, value gjson.Result) bool) {
	if !v.IsArray() {
		return
	}
	v.ForEach(fn)
}
