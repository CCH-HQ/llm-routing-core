package jsonfacts

import (
	"strings"

	"github.com/tidwall/gjson"
)

type memberIter struct {
	s string
	i int
}

func newMemberIter(obj string) memberIter {
	i := skipSpace(obj, 0)
	if i >= len(obj) || obj[i] != '{' {
		return memberIter{s: obj, i: len(obj)}
	}
	return memberIter{s: obj, i: i + 1}
}

func (it *memberIter) next() (key, value string, ok bool) {
	s := it.s
	i := skipSpace(s, it.i)
	if i < len(s) && s[i] == ',' {
		i = skipSpace(s, i+1)
	}
	if i >= len(s) || s[i] != '"' {
		it.i = len(s)
		return "", "", false
	}
	keyEnd := stringEnd(s, i)
	key = s[i:keyEnd]
	i = skipSpace(s, keyEnd)
	if i >= len(s) || s[i] != ':' {
		it.i = len(s)
		return "", "", false
	}
	i = skipSpace(s, i+1)
	end := valueEnd(s, i)
	if end <= i {
		it.i = len(s)
		return "", "", false
	}
	it.i = end
	return key, s[i:end], true
}

type elemIter struct {
	s string
	i int
}

func newElemIter(arr string) elemIter {
	i := skipSpace(arr, 0)
	if i >= len(arr) || arr[i] != '[' {
		return elemIter{s: arr, i: len(arr)}
	}
	return elemIter{s: arr, i: i + 1}
}

func (it *elemIter) next() (string, bool) {
	s := it.s
	i := skipSpace(s, it.i)
	if i < len(s) && s[i] == ',' {
		i = skipSpace(s, i+1)
	}
	if i >= len(s) || s[i] == ']' {
		it.i = len(s)
		return "", false
	}
	end := valueEnd(s, i)
	if end <= i {
		it.i = len(s)
		return "", false
	}
	it.i = end
	return s[i:end], true
}

func skipSpace(s string, i int) int {
	for i < len(s) && s[i] <= ' ' {
		i++
	}
	return i
}

func stringEnd(s string, i int) int {
	j := i + 1
	for j < len(s) {
		k := strings.IndexByte(s[j:], '"')
		if k < 0 {
			return len(s)
		}
		j += k
		backslashes := 0
		for b := j - 1; b > i && s[b] == '\\'; b-- {
			backslashes++
		}
		if backslashes%2 == 0 {
			return j + 1
		}
		j++
	}
	return len(s)
}

var structural = [256]bool{'"': true, '{': true, '}': true, '[': true, ']': true}

func containerEnd(s string, i int) int {
	depth := 0
	for j := i; j < len(s); {
		c := s[j]
		if !structural[c] {
			j++
			continue
		}
		switch c {
		case '"':
			j = stringEnd(s, j)
			continue
		case '{', '[':
			depth++
		default:
			depth--
			if depth == 0 {
				return j + 1
			}
		}
		j++
	}
	return len(s)
}

func valueEnd(s string, i int) int {
	if i >= len(s) {
		return i
	}
	switch s[i] {
	case '"':
		return stringEnd(s, i)
	case '{', '[':
		return containerEnd(s, i)
	}
	j := i
	for j < len(s) {
		switch s[j] {
		case ',', '}', ']', ' ', '\t', '\n', '\r':
			return j
		}
		j++
	}
	return j
}

func rawKeyText(raw string) string {
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' && strings.IndexByte(raw, '\\') < 0 {
		return raw[1 : len(raw)-1]
	}
	return gjson.Parse(raw).Str
}

func materialize(raw string) gjson.Result {
	if raw == "" {
		return gjson.Result{}
	}
	return gjson.Parse(raw)
}

func rawIsNull(raw string) bool { return raw == "" || raw == "null" }

func Readable(body []byte) bool { return gjson.ValidBytes(body) }
