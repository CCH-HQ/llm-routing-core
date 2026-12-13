package jsonfacts

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type TypeError struct {
	Field string
	Want  string
	Got   gjson.Type
	Raw   string
}

func (e *TypeError) Error() string {
	raw := e.Raw
	if len(raw) > 32 {
		raw = raw[:32] + "..."
	}
	field := e.Field
	if field == "" {
		field = "value"
	}
	return fmt.Sprintf("mismatched type for %s: want %s, got %s (%s)", field, e.Want, typeName(e.Got), raw)
}

// ErrDuplicateField indicates duplicate field.
var ErrDuplicateField = errors.New("jsonfacts: declared field appears more than once")

// DeclineDuplicates handles decline duplicates.
func DeclineDuplicates[T any](v *T, handled bool, err error) (*T, bool, error) {
	if errors.Is(err, ErrDuplicateField) {
		return nil, false, nil
	}
	return v, handled, err
}

// NewTypeError constructs and initializes a type error.
func NewTypeError(field, want string, v gjson.Result) error {
	return &TypeError{Field: field, Want: want, Got: v.Type, Raw: v.Raw}
}

func typeName(t gjson.Type) string {
	switch t {
	case gjson.Null:
		return "null"
	case gjson.False, gjson.True:
		return "bool"
	case gjson.Number:
		return "number"
	case gjson.String:
		return "string"
	case gjson.JSON:
		return "object/array"
	default:
		return "unknown"
	}
}

// BodyView handles body view.
func BodyView(body []byte) string {
	return jsonview.Of(body)
}

type FieldKind int

const (
	KindAny FieldKind = iota
	KindString
	KindBool
	KindInt
	KindFloat
	KindObject
	KindArray
	KindStringSlice
	KindStringMap
	KindStringOrContainer
)

const MaxFields = 24

type F struct {
	Name string
	Kind FieldKind
}

type Spec struct {
	names []string
	kinds []FieldKind
	exact bool
}

// NewSpec constructs and initializes a spec.
func NewSpec(fields ...F) *Spec {
	if len(fields) > MaxFields {
		panic(fmt.Sprintf("jsonfacts: spec has %d fields, max %d", len(fields), MaxFields))
	}
	s := &Spec{names: make([]string, len(fields)), kinds: make([]FieldKind, len(fields))}
	for i, f := range fields {
		s.names[i] = f.Name
		s.kinds[i] = f.Kind
	}
	return s
}

// Names handles names.
func Names(names ...string) *Spec {
	fields := make([]F, len(names))
	for i, name := range names {
		fields[i] = F{Name: name}
	}
	return NewSpec(fields...)
}

// ExactNames handles exact names.
func ExactNames(names ...string) *Spec {
	s := Names(names...)
	s.exact = true
	return s
}

type Fields struct {
	spec *Spec
	raws [MaxFields]string

	duplicate bool
}

// Get handles get.
func (f *Fields) Get(name string) gjson.Result {
	return materialize(f.raw(name))
}

// Kind handles kind.
func (f *Fields) Kind(name string) jsondoc.Kind {
	return jsondoc.RawKind(f.raw(name))
}

// Text handles text.
func (f *Fields) Text(name string) jsondoc.Text {
	return jsondoc.LiteralText(f.raw(name))
}

func (f *Fields) raw(name string) string {
	if f.spec == nil {
		return ""
	}
	for i, n := range f.spec.names {
		if n == name {
			return f.raws[i]
		}
	}
	return ""
}

// Collect handles collect.
func Collect(obj gjson.Result, spec *Spec) Fields {
	out := Fields{spec: spec}
	if !obj.IsObject() {
		return out
	}
	it := newMemberIter(obj.Raw)
	for {
		key, value, ok := it.next()
		if !ok {
			return out
		}
		name := rawKeyText(key)
		for i, w := range spec.names {
			if name == w || (!spec.exact && len(name) == len(w) && strings.EqualFold(name, w)) {
				if out.raws[i] != "" && !spec.exact {
					out.duplicate = true
				}
				out.raws[i] = value
				break
			}
		}
	}
}

// Validate validates validate invariants.
func Validate(obj gjson.Result, spec *Spec) (Fields, error) {
	if IsNullOrMissing(obj) {
		return Fields{spec: spec}, nil
	}
	if !obj.IsObject() {
		return Fields{spec: spec}, NewTypeError("", "object", obj)
	}
	out := Collect(obj, spec)
	if out.duplicate {
		return out, ErrDuplicateField
	}
	for i, kind := range spec.kinds {
		if err := checkRawKind(out.raws[i], spec.names[i], kind); err != nil {
			return out, err
		}
	}
	return out, nil
}

// CheckKind handles check kind.
func CheckKind(v gjson.Result, field string, kind FieldKind) error {
	return checkRawKind(v.Raw, field, kind)
}

func checkRawKind(raw, field string, kind FieldKind) error {
	if rawIsNull(raw) {
		return nil
	}
	want := ""
	switch kind {
	case KindString:
		if raw[0] != '"' {
			want = "string"
		}
	case KindBool:
		if raw != "true" && raw != "false" {
			want = "bool"
		}
	case KindInt:
		if !isIntRaw(raw) {
			want = "integer"
		}
	case KindFloat:
		if !isNumberRaw(raw) {
			want = "number"
		} else if _, err := strconv.ParseFloat(raw, 64); err != nil {
			want = "number"
		}
	case KindObject:
		if raw[0] != '{' {
			want = "object"
		}
	case KindArray:
		if raw[0] != '[' {
			want = "array"
		}
	case KindStringOrContainer:
		if raw[0] != '"' && raw[0] != '{' && raw[0] != '[' {
			want = "string, object or array"
		}
	case KindStringSlice:
		if raw[0] != '[' {
			want = "array"
			break
		}
		it := newElemIter(raw)
		for item, ok := it.next(); ok; item, ok = it.next() {
			if item[0] != '"' && item != "null" {
				return NewTypeError(field, "string", materialize(item))
			}
		}
	case KindStringMap:
		if raw[0] != '{' {
			want = "object"
			break
		}
		it := newMemberIter(raw)
		for _, item, ok := it.next(); ok; _, item, ok = it.next() {
			if item[0] != '"' && item != "null" {
				return NewTypeError(field, "string", materialize(item))
			}
		}
	}
	if want != "" {
		return NewTypeError(field, want, materialize(raw))
	}
	return nil
}

func isNumberRaw(raw string) bool {
	return raw != "" && (raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9'))
}

func isIntRaw(raw string) bool {
	if !isNumberRaw(raw) {
		return false
	}
	_, err := strconv.ParseInt(raw, 10, strconv.IntSize)
	return err == nil
}

func isIntLiteral(v gjson.Result) bool {
	if v.Type != gjson.Number {
		return false
	}
	_, err := strconv.ParseInt(v.Raw, 10, strconv.IntSize)
	return err == nil
}

func IsNullOrMissing(v gjson.Result) bool { return !v.Exists() || v.Type == gjson.Null }

// String returns the string representation.
func String(v gjson.Result) string {
	if v.Type != gjson.String {
		return ""
	}
	return v.String()
}

func Bool(v gjson.Result) bool { return v.Type == gjson.True }

// OptionalBool handles optional bool.
func OptionalBool(v gjson.Result) *bool {
	if v.Type != gjson.True && v.Type != gjson.False {
		return nil
	}
	b := v.Type == gjson.True
	return &b
}

// Int handles int.
func Int(v gjson.Result) int {
	if v.Type != gjson.Number {
		return 0
	}
	n, err := strconv.Atoi(v.Raw)
	if err != nil {
		return 0
	}
	return n
}

// OptionalInt handles optional int.
func OptionalInt(v gjson.Result) *int {
	if !isIntLiteral(v) {
		return nil
	}
	n := Int(v)
	return &n
}

// StringMap handles string map.
func StringMap(v gjson.Result) map[string]string {
	if !v.IsObject() {
		return nil
	}
	out := map[string]string{}
	v.ForEach(func(key, value gjson.Result) bool {
		out[strings.Clone(key.String())] = strings.Clone(String(value))
		return true
	})
	return out
}

// StringSlice handles string slice.
func StringSlice(v gjson.Result) []string {
	if !v.IsArray() {
		return nil
	}
	out := []string{}
	v.ForEach(func(_, item gjson.Result) bool {
		out = append(out, String(item))
		return true
	})
	return out
}

// EachElement handles each element.
func EachElement(v gjson.Result, fn func(elem gjson.Result) error) (int, error) {
	if IsNullOrMissing(v) {
		return 0, nil
	}
	if !v.IsArray() {
		return 0, NewTypeError("", "array", v)
	}
	count := 0
	it := newElemIter(v.Raw)
	for raw, ok := it.next(); ok; raw, ok = it.next() {
		if err := fn(materialize(raw)); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

// ObjectElement handles object element.
func ObjectElement(elem gjson.Result) error {
	if elem.Type == gjson.Null || elem.IsObject() {
		return nil
	}
	return NewTypeError("", "object", elem)
}

// UnknownSpecsFromRoot handles unknown specs from root.
func UnknownSpecsFromRoot(root gjson.Result, known func(string) bool) []UnknownSpec {
	if !root.IsObject() {
		return nil
	}
	var probe map[string]json.RawMessage
	it := newMemberIter(root.Raw)
	for key, value, ok := it.next(); ok; key, value, ok = it.next() {
		name := rawKeyText(key)
		if known != nil && known(name) {
			continue
		}
		if probe == nil {
			probe = map[string]json.RawMessage{}
		}
		probe[strings.Clone(name)] = json.RawMessage(value)
	}
	if len(probe) == 0 {
		return nil
	}
	return UnknownSpecsFromProbe(probe, nil)
}

// UnknownMemberNames handles unknown member names.
func UnknownMemberNames(root gjson.Result, known func(string) bool) []string {
	if !root.IsObject() {
		return nil
	}
	var names []string
	it := newMemberIter(root.Raw)
	for key, _, ok := it.next(); ok; key, _, ok = it.next() {
		if name := rawKeyText(key); !known(name) {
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
