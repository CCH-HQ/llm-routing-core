// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode"

	"github.com/buger/jsonparser"

	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

type Text struct {
	s       string
	escaped bool
	parts   []Text
	sep     string
}

// Plain handles plain.
func Plain(s string) Text { return Text{s: s} }

// LiteralText handles literal text.
func LiteralText(literal string) Text {
	if len(literal) < 2 || literal[0] != '"' || literal[len(literal)-1] != '"' {
		return Text{}
	}
	s := literal[1 : len(literal)-1]
	if strings.IndexByte(s, '\\') < 0 {
		if strings.IndexByte(s, '"') >= 0 {
			return Text{}
		}
		return Text{s: s}
	}
	if !validJSONEscapes(s) {
		return Text{}
	}
	return Text{s: s, escaped: true}
}

func validJSONEscapes(s string) bool {
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '"':
			return false
		case '\\':
			i++
			if i >= len(s) {
				return false
			}
			switch s[i] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			case 'u':
				if i+4 >= len(s) || !isHex(s[i+1]) || !isHex(s[i+2]) || !isHex(s[i+3]) || !isHex(s[i+4]) {
					return false
				}
				i += 4
			default:
				return false
			}
		}
	}
	return true
}

// Join handles join.
func Join(parts []Text, sep string) Text {
	switch len(parts) {
	case 0:
		return Text{}
	case 1:
		return parts[0]
	default:
		return Text{parts: parts, sep: sep}
	}
}

func (t Text) Escaped() bool { return t.escaped }

func (t Text) IsEmpty() bool {
	if t.parts == nil {
		return t.s == ""
	}
	if t.sep != "" {
		return false
	}
	for _, p := range t.parts {
		if !p.IsEmpty() {
			return false
		}
	}
	return true
}

// Len handles len.
func (t Text) Len() int {
	if t.parts == nil && !t.escaped {
		return len(t.s)
	}
	n := 0
	t.Chunks(func(c string) bool {
		n += len(c)
		return true
	})
	return n
}

// String returns the string representation.
func (t Text) String() string {
	switch {
	case t.parts != nil:
		return jsonview.Of(t.AppendTo(make([]byte, 0, t.Len())))
	case !t.escaped:
		return t.s
	}
	out, err := jsonparser.Unescape(jsonparser.StringToBytes(t.s), nil)
	if err != nil {
		panic(fmt.Sprintf("jsondoc: unescape a validated string: %v", err))
	}
	return jsonview.Of(out)
}

const chunkBytes = 16 << 10

const maxEscapeBytes = 12

var chunkPool = sync.Pool{New: func() any {
	buf := make([]byte, 0, chunkBytes)
	return &buf
}}

// Chunks handles chunks.
func (t Text) Chunks(yield func(string) bool) {
	t.chunks(yield)
}

func (t Text) chunks(yield func(string) bool) bool {
	if t.parts != nil {
		for i, p := range t.parts {
			if i > 0 && t.sep != "" && !yield(t.sep) {
				return false
			}
			if !p.chunks(yield) {
				return false
			}
		}
		return true
	}
	if !t.escaped {
		return t.s == "" || yield(t.s)
	}
	bufp := chunkPool.Get().(*[]byte)
	defer chunkPool.Put(bufp)
	buf := *bufp
	if buf == nil {

		panic("jsondoc: the chunk pool returned a nil buffer")
	}
	buf = buf[:0]
	flush := func() bool {
		if len(buf) == 0 {
			return true
		}
		ok := yield(jsonview.Of(buf))
		buf = buf[:0]
		return ok
	}
	s := t.s
	for len(s) > 0 {
		j := strings.IndexByte(s, '\\')
		if j < 0 {
			j = len(s)
		}
		if j > 0 {
			run := s[:j]
			s = s[j:]
			switch {
			case len(buf)+len(run) <= cap(buf)-maxEscapeBytes:
				buf = append(buf, run...)
			case len(run) >= cap(buf)/2:

				if !flush() || !yield(run) {
					return false
				}
			default:
				if !flush() {
					return false
				}
				buf = append(buf, run...)
			}
			if len(s) == 0 {
				break
			}
		}
		if cap(buf)-len(buf) < maxEscapeBytes && !flush() {
			return false
		}
		n := escapeLen(s)
		var decoded [maxEscapeBytes]byte
		out, err := jsonparser.Unescape(jsonparser.StringToBytes(s[:n]), decoded[:])
		if err != nil {
			panic(fmt.Sprintf("jsondoc: unescape a validated string: %v", err))
		}
		buf = append(buf, out...)
		s = s[n:]
	}
	return flush()
}

func escapeLen(s string) int {
	if len(s) < 2 {
		return len(s)
	}
	if s[1] != 'u' {
		return 2
	}
	if len(s) >= maxEscapeBytes && surrogate(s[2:6], "89abAB") && s[6] == '\\' && s[7] == 'u' && surrogate(s[8:12], "cdefCDEF") {
		return maxEscapeBytes
	}
	return min(6, len(s))
}

func surrogate(hex, second string) bool {
	return (hex[0] == 'd' || hex[0] == 'D') && strings.IndexByte(second, hex[1]) >= 0
}

func (t Text) Equal(s string) bool {
	if t.parts == nil && !t.escaped {
		return t.s == s
	}
	rest, ok := s, true
	t.Chunks(func(c string) bool {
		if len(c) > len(rest) || rest[:len(c)] != c {
			ok = false
			return false
		}
		rest = rest[len(c):]
		return true
	})
	return ok && rest == ""
}

func (t Text) HasPrefix(prefix string) bool {
	if t.parts == nil && !t.escaped {
		return strings.HasPrefix(t.s, prefix)
	}
	rest, ok := prefix, true
	t.Chunks(func(c string) bool {
		if len(c) >= len(rest) {
			ok = c[:len(rest)] == rest
			rest = ""
			return false
		}
		if rest[:len(c)] != c {
			ok = false
			return false
		}
		rest = rest[len(c):]
		return true
	})
	return ok && rest == ""
}

// IndexByte handles index byte.
func (t Text) IndexByte(c byte) int {
	if t.parts == nil && !t.escaped {
		return strings.IndexByte(t.s, c)
	}
	offset, found := 0, -1
	t.Chunks(func(chunk string) bool {
		if i := strings.IndexByte(chunk, c); i >= 0 {
			found = offset + i
			return false
		}
		offset += len(chunk)
		return true
	})
	return found
}

// Head handles head.
func (t Text) Head(n int) string {
	if n <= 0 {
		return ""
	}
	if t.parts == nil && !t.escaped {
		return t.s[:min(n, len(t.s))]
	}
	out := make([]byte, 0, n)
	t.Chunks(func(c string) bool {
		out = append(out, c[:min(len(c), n-len(out))]...)
		return len(out) < n
	})
	return jsonview.Of(out)
}

func (t Text) IsBlank() bool {
	blank := true
	t.Chunks(func(c string) bool {
		blank = strings.TrimSpace(c) == ""
		return blank
	})
	return blank
}

// TrimSpaceChunks handles trim space chunks.
func (t Text) TrimSpaceChunks(yield func(string) bool) {
	started := false
	var pending []byte
	t.Chunks(func(c string) bool {
		if !started {
			c = strings.TrimLeftFunc(c, unicode.IsSpace)
			if c == "" {
				return true
			}
			started = true
		}
		body := strings.TrimRightFunc(c, unicode.IsSpace)
		if body == "" {
			pending = append(pending, c...)
			return true
		}
		if len(pending) > 0 {
			if !yield(jsonview.Of(pending)) {
				return false
			}
			pending = pending[:0]
		}
		if !yield(body) {
			return false
		}
		pending = append(pending, c[len(body):]...)
		return true
	})
}

// MarshalJSON handles marshal JSON.
func (t Text) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.String())
}

// AppendTo handles append to.
func (t Text) AppendTo(dst []byte) []byte {
	t.Chunks(func(c string) bool {
		dst = append(dst, c...)
		return true
	})
	return dst
}

// WriteTo handles write to.
func (t Text) WriteTo(w io.Writer) (int64, error) {
	var n int64
	var err error
	t.Chunks(func(c string) bool {
		var m int
		m, err = io.WriteString(w, c)
		n += int64(m)
		return err == nil
	})
	return n, err
}
