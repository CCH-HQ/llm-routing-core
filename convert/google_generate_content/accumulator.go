// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

type jsonAccumulator struct {
	root       *orderedObject
	text       strings.Builder
	stack      []stackEntry
	stringOpen bool
}

type stackEntry struct {
	segment    any
	isArray    bool
	childCount int
}

type orderedObject struct {
	keys   []string
	values map[string]any
}

type orderedArray struct {
	items []any
}

func newObject() *orderedObject { return &orderedObject{values: map[string]any{}} }

func newJSONAccumulator() *jsonAccumulator { return &jsonAccumulator{root: newObject()} }

var bracketPattern = regexp.MustCompile(`\[(\d+)\]`)

func parsePath(raw string) ([]any, error) {
	segs := make([]any, 0, 4)
	for _, p := range strings.Split(raw, ".") {
		idx := strings.IndexByte(p, '[')
		if idx < 0 {
			segs = append(segs, p)
			continue
		}
		if idx > 0 {
			segs = append(segs, p[:idx])
		}
		for _, m := range bracketPattern.FindAllStringSubmatch(p, -1) {
			n, err := strconv.Atoi(m[1])
			if err != nil {
				return nil, fmt.Errorf("partialArgs jsonPath %q: %w", raw, err)
			}
			segs = append(segs, n)
		}
	}
	return segs, nil
}

func jsonString(s string) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

func getNested(root *orderedObject, segs []any) (any, bool) {
	var cur any = root
	for _, s := range segs {
		switch c := cur.(type) {
		case *orderedObject:
			key, ok := s.(string)
			if !ok {
				return nil, false
			}
			v, ok := c.values[key]
			if !ok {
				return nil, false
			}
			cur = v
		case *orderedArray:
			i, ok := s.(int)
			if !ok || i >= len(c.items) {
				return nil, false
			}
			cur = c.items[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

func setChild(container any, seg any, value any) {
	switch c := container.(type) {
	case *orderedObject:
		key, ok := seg.(string)
		if !ok {
			key = strconv.Itoa(seg.(int))
		}
		if _, exists := c.values[key]; !exists {
			c.keys = append(c.keys, key)
		}
		c.values[key] = value
	case *orderedArray:
		i, ok := seg.(int)
		if !ok {
			return
		}
		for len(c.items) <= i {
			c.items = append(c.items, nil)
		}
		c.items[i] = value
	}
}

func setNested(root *orderedObject, segs []any, value any) {
	if len(segs) == 0 {
		return
	}
	var cur any = root
	for i := 0; i < len(segs)-1; i++ {
		next, ok := getNested(root, segs[:i+1])
		if !ok || next == nil {
			if _, isIndex := segs[i+1].(int); isIndex {
				next = &orderedArray{}
			} else {
				next = newObject()
			}
			setChild(cur, segs[i], next)
		}
		cur = next
	}
	setChild(cur, segs[len(segs)-1], value)
}

func marshalValue(buf *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case *orderedObject:
		if t == nil {
			buf.WriteString("null")
			return nil
		}
		buf.WriteByte('{')
		for i, k := range t.keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			key, err := jsonString(k)
			if err != nil {
				return err
			}
			buf.WriteString(key)
			buf.WriteByte(':')
			if err := marshalValue(buf, t.values[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case *orderedArray:
		if t == nil {
			buf.WriteString("null")
			return nil
		}
		buf.WriteByte('[')
		for i, e := range t.items {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := marshalValue(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case json.RawMessage:
		buf.Write(t)
	case string:
		s, err := jsonString(t)
		if err != nil {
			return err
		}
		buf.WriteString(s)
	case bool:
		buf.WriteString(strconv.FormatBool(t))
	case nil:
		buf.WriteString("null")
	default:
		return fmt.Errorf("partialArgs: unexpected value %T", v)
	}
	return nil
}

func partialValue(arg gjson.Result) (value any, jsonText string, ok bool, err error) {
	if s := arg.Get("stringValue"); s.Exists() && s.Type != gjson.Null {
		text, err := jsonString(s.Str)
		return s.Str, text, err == nil, err
	}
	if n := arg.Get("numberValue"); n.Exists() && n.Type != gjson.Null {
		return json.RawMessage(n.Raw), n.Raw, true, nil
	}
	if b := arg.Get("boolValue"); b.Exists() && b.Type != gjson.Null {
		return b.Bool(), b.Raw, true, nil
	}
	if arg.Get("nullValue").Exists() {

		return json.RawMessage("null"), "null", true, nil
	}
	return json.RawMessage("null"), "", false, nil
}

func (a *jsonAccumulator) process(args []gjson.Result) (string, error) {
	var delta strings.Builder
	for _, arg := range args {
		raw := strings.TrimPrefix(arg.Get("jsonPath").String(), "$.")
		if raw == "" {
			continue
		}
		segs, err := parsePath(raw)
		if err != nil {
			return "", err
		}
		existing, exists := getNested(a.root, segs)
		if s := arg.Get("stringValue"); s.Exists() && s.Type != gjson.Null && exists {
			escaped, err := jsonString(s.Str)
			if err != nil {
				return "", err
			}
			prev, _ := existing.(string)
			setNested(a.root, segs, prev+s.Str)
			delta.WriteString(escaped[1 : len(escaped)-1])
			continue
		}
		value, jsonText, ok, err := partialValue(arg)
		if err != nil {
			return "", err
		}
		if !ok {
			continue
		}
		setNested(a.root, segs, value)
		delta.WriteString(a.navigate(segs, arg, jsonText))
	}
	a.text.WriteString(delta.String())
	return delta.String(), nil
}

func (a *jsonAccumulator) finalize() (final string, closing string, err error) {
	var buf bytes.Buffer
	if err := marshalValue(&buf, a.root); err != nil {
		return "", "", err
	}
	final = buf.String()
	if n := a.text.Len(); n < len(final) {
		closing = final[n:]
	}
	return final, closing, nil
}

func (a *jsonAccumulator) ensureRoot() string {
	if len(a.stack) == 0 {
		a.stack = append(a.stack, stackEntry{segment: ""})
		return "{"
	}
	return ""
}

func (a *jsonAccumulator) navigate(target []any, arg gjson.Result, valueJSON string) string {
	if len(target) == 0 {
		return ""
	}
	var frag strings.Builder
	if a.stringOpen {
		frag.WriteByte('"')
		a.stringOpen = false
	}
	frag.WriteString(a.ensureRoot())
	container, leaf := target[:len(target)-1], target[len(target)-1]
	frag.WriteString(a.closeDownTo(a.commonDepth(container)))
	frag.WriteString(a.openDownTo(container, leaf))
	frag.WriteString(a.emitLeaf(leaf, arg, valueJSON))
	return frag.String()
}

func (a *jsonAccumulator) commonDepth(container []any) int {
	maxDepth := min(len(a.stack)-1, len(container))
	common := 0
	for i := 0; i < maxDepth; i++ {
		if a.stack[i+1].segment != container[i] {
			break
		}
		common++
	}
	return common + 1
}

func (a *jsonAccumulator) closeDownTo(depth int) string {
	var frag strings.Builder
	for len(a.stack) > depth {
		e := a.stack[len(a.stack)-1]
		a.stack = a.stack[:len(a.stack)-1]
		if e.isArray {
			frag.WriteByte(']')
		} else {
			frag.WriteByte('}')
		}
	}
	return frag.String()
}

func writeKey(frag *strings.Builder, seg any) {
	key, ok := seg.(string)
	if !ok {
		return
	}
	frag.WriteByte('"')
	for _, r := range key {
		switch {
		case r == '"' || r == '\\':
			frag.WriteByte('\\')
			frag.WriteRune(r)
		case r < 0x20:
			fmt.Fprintf(frag, `\u%04x`, r)
		default:
			frag.WriteRune(r)
		}
	}
	frag.WriteString(`":`)
}

func (a *jsonAccumulator) openDownTo(container []any, leaf any) string {
	var frag strings.Builder
	for i := len(a.stack) - 1; i < len(container); i++ {
		parent := &a.stack[len(a.stack)-1]
		if parent.childCount > 0 {
			frag.WriteByte(',')
		}
		parent.childCount++
		writeKey(&frag, container[i])
		child := leaf
		if i+1 < len(container) {
			child = container[i+1]
		}
		_, isArray := child.(int)
		if isArray {
			frag.WriteByte('[')
		} else {
			frag.WriteByte('{')
		}
		a.stack = append(a.stack, stackEntry{segment: container[i], isArray: isArray})
	}
	return frag.String()
}

func (a *jsonAccumulator) emitLeaf(leaf any, arg gjson.Result, valueJSON string) string {
	var frag strings.Builder
	c := &a.stack[len(a.stack)-1]
	if c.childCount > 0 {
		frag.WriteByte(',')
	}
	c.childCount++
	writeKey(&frag, leaf)
	if s := arg.Get("stringValue"); s.Exists() && s.Type != gjson.Null && arg.Get("willContinue").Bool() {
		frag.WriteString(valueJSON[:len(valueJSON)-1])
		a.stringOpen = true
	} else {
		frag.WriteString(valueJSON)
	}
	return frag.String()
}
