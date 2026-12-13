package jsonfacts

import (
	"slices"
	"sort"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type DocFields struct {
	spec *Spec
	vals [MaxFields]jsondoc.Value

	duplicate bool
}

// Get handles get.
func (f *DocFields) Get(name string) jsondoc.Value {
	if f.spec == nil {
		return jsondoc.Value{}
	}
	for i, n := range f.spec.names {
		if n == name {
			return f.vals[i]
		}
	}
	return jsondoc.Value{}
}

// Kind handles kind.
func (f *DocFields) Kind(name string) jsondoc.Kind { return f.Get(name).Kind() }

// Text handles text.
func (f *DocFields) Text(name string) jsondoc.Text { return f.Get(name).Text() }

// CollectDoc handles collect doc.
func CollectDoc(obj jsondoc.Value, spec *Spec) DocFields {
	out := DocFields{spec: spec}
	if !obj.IsObject() {
		return out
	}
	for name, value := range obj.Members() {
		for i, w := range spec.names {
			if name == w || (!spec.exact && len(name) == len(w) && strings.EqualFold(name, w)) {
				if out.vals[i].Exists() && !spec.exact {
					out.duplicate = true
				}
				out.vals[i] = value
				break
			}
		}
	}
	return out
}

// ValidateDoc validates validate doc invariants.
func ValidateDoc(obj jsondoc.Value, spec *Spec) (DocFields, error) {
	if IsNullOrMissingDoc(obj) {
		return DocFields{spec: spec}, nil
	}
	if !obj.IsObject() {
		return DocFields{spec: spec}, NewTypeErrorDoc("", "object", obj)
	}
	out := CollectDoc(obj, spec)
	if out.duplicate {
		return out, ErrDuplicateField
	}
	for i, kind := range spec.kinds {
		if err := checkDocKind(out.vals[i], spec.names[i], kind); err != nil {
			return out, err
		}
	}
	return out, nil
}

func checkDocKind(v jsondoc.Value, field string, kind FieldKind) error {
	switch kind {
	case KindStringSlice:
		if v.Kind() != jsondoc.Array {
			break
		}
		for item := range v.Elements() {
			if item.Kind() != jsondoc.String && item.Kind() != jsondoc.Null {
				return NewTypeErrorDoc(field, "string", item)
			}
		}
		return nil
	case KindStringMap:
		if v.Kind() != jsondoc.Object {
			break
		}
		for _, item := range v.Members() {
			if item.Kind() != jsondoc.String && item.Kind() != jsondoc.Null {
				return NewTypeErrorDoc(field, "string", item)
			}
		}
		return nil
	}
	return checkRawKind(RawOf(v), field, kind)
}

// NewTypeErrorDoc constructs and initializes a type error doc.
func NewTypeErrorDoc(field, want string, v jsondoc.Value) error {
	return &TypeError{Field: field, Want: want, Got: gjsonType(v.Kind()), Raw: RawOf(v)}
}

func gjsonType(k jsondoc.Kind) gjson.Type {
	switch k {
	case jsondoc.Null:
		return gjson.Null
	case jsondoc.False:
		return gjson.False
	case jsondoc.True:
		return gjson.True
	case jsondoc.Number:
		return gjson.Number
	case jsondoc.String:
		return gjson.String
	case jsondoc.Object, jsondoc.Array:
		return gjson.JSON
	}
	return gjson.Null
}

// RawOf handles raw of.
func RawOf(v jsondoc.Value) string {
	if !v.Exists() {
		return ""
	}
	return jsonview.Of(v.Raw())
}

func IsNullOrMissingDoc(v jsondoc.Value) bool { return !v.Exists() || v.Kind() == jsondoc.Null }

// StringDoc handles string doc.
func StringDoc(v jsondoc.Value) string {
	if v.Kind() != jsondoc.String {
		return ""
	}
	return v.Str()
}

// EachElementDoc handles each element doc.
func EachElementDoc(v jsondoc.Value, fn func(elem jsondoc.Value) error) (int, error) {
	if IsNullOrMissingDoc(v) {
		return 0, nil
	}
	if !v.IsArray() {
		return 0, NewTypeErrorDoc("", "array", v)
	}
	count := 0
	for elem := range v.Elements() {
		if err := fn(elem); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// ObjectElementDoc handles object element doc.
func ObjectElementDoc(elem jsondoc.Value) error {
	if elem.Kind() == jsondoc.Null || elem.IsObject() {
		return nil
	}
	return NewTypeErrorDoc("", "object", elem)
}

// UnknownMemberNamesDoc handles unknown member names doc.
func UnknownMemberNamesDoc(root jsondoc.Value, known func(string) bool) []string {
	if !root.IsObject() {
		return nil
	}
	var names []string
	for name := range root.Members() {
		if !known(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	names = slices.Compact(names)
	for i, name := range names {
		names[i] = strings.Clone(name)
	}
	return names
}
