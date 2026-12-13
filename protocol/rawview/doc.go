package rawview

import (
	"strings"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

// StringOf handles string of.
func StringOf(v jsondoc.Value) string {
	if v.Kind() != jsondoc.String {
		return ""
	}
	return v.Str()
}

// RawTextOf handles raw text of.
func RawTextOf(v jsondoc.Value) string {
	if !v.Exists() {
		return ""
	}
	return jsonview.Of(v.Raw())
}

// ObjectFieldsOf handles object fields of.
func ObjectFieldsOf(obj jsondoc.Value) []Field {
	return objectFieldsOf(obj, false)
}

// SchemaFieldsOf handles schema fields of.
func SchemaFieldsOf(obj jsondoc.Value) []Field {
	return objectFieldsOf(obj, true)
}

func objectFieldsOf(obj jsondoc.Value, lowercaseType bool) []Field {
	if !obj.IsObject() {
		return nil
	}
	index := map[string]int{}
	fields := make([]Field, 0)
	for key, value := range obj.Members() {
		field := Field{Key: key}
		if value.Kind() == jsondoc.String {
			field.IsString = true
			field.Value = value.Str()
			if lowercaseType && field.Key == "type" {
				field.Value = strings.ToLower(strings.TrimSpace(field.Value))
			}
		}
		if i, ok := index[field.Key]; ok {
			fields[i] = field
			continue
		}
		index[field.Key] = len(fields)
		fields = append(fields, field)
	}
	if len(fields) == 0 {
		return nil
	}
	SortFields(fields)
	return fields
}

func NonEmptyContainerOf(v jsondoc.Value) bool {
	switch v.Kind() {
	case jsondoc.Array:
		for range v.Elements() {
			return true
		}
	case jsondoc.Object:
		for range v.Members() {
			return true
		}
	}
	return false
}

// ElementsOf handles elements of.
func ElementsOf(v jsondoc.Value, fn func(elem jsondoc.Value) bool) {
	if !v.IsArray() {
		return
	}
	for elem := range v.Elements() {
		if !fn(elem) {
			return
		}
	}
}

// ObjectCharsOf handles object chars of.
func ObjectCharsOf(obj jsondoc.Value) int64 {
	if !obj.IsObject() {
		return 0
	}
	n := docValueChars(obj, "", false)
	if n <= 2 {
		return 0
	}
	return n
}

// SchemaCharsOf handles schema chars of.
func SchemaCharsOf(obj jsondoc.Value) int64 {
	if !obj.IsObject() {
		return 0
	}
	n := docValueChars(obj, "", true)
	if n <= 2 {
		return 0
	}
	return n
}

func docValueChars(v jsondoc.Value, key string, lowercaseType bool) int64 {
	switch v.Kind() {
	case jsondoc.Null:
		return 4
	case jsondoc.False:
		return 5
	case jsondoc.True:
		return 4
	case jsondoc.Number:
		return floatChars(gjson.Parse(jsonview.Of(v.Raw())).Float())
	case jsondoc.String:
		s := v.Str()
		if lowercaseType && key == "type" {
			s = strings.TrimSpace(s)
		}
		return int64(utf8.RuneCountInString(s)) + 2
	case jsondoc.Array:
		n, count := int64(2), int64(0)
		for elem := range v.Elements() {

			n += docValueChars(elem, key, lowercaseType)
			count++
		}
		if count > 1 {
			n += count - 1
		}
		return n
	}

	byKey := map[string]int64{}
	for name, child := range v.Members() {
		byKey[name] = int64(utf8.RuneCountInString(name)) + 3 + docValueChars(child, name, lowercaseType)
	}
	n := int64(2)
	for _, c := range byKey {
		n += c
	}
	if len(byKey) > 1 {
		n += int64(len(byKey) - 1)
	}
	return n
}
