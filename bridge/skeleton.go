// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

const (
	skeletonMinString = 256
	skeletonKeep      = 64
)

var contentRoots = map[string][]string{
	"anthropic":       {"messages", "system"},
	"openaicompat":    {"messages"},
	"openairesponses": {"input", "instructions"},
	"gemini":          {"contents", "systemInstruction"},
}

var contentKeys = map[string]bool{
	"text": true, "content": true, "data": true, "thinking": true, "signature": true,
	"encrypted_content": true, "output": true, "file_data": true, "url": true, "image_url": true,
}

// SkeletonBody returns a content-shortened copy of body for audit metadata decoding,
// or body unchanged when shortening does not apply.
func SkeletonBody(adapter string, body []byte) []byte {
	return skeletonBody(adapter, body)
}

func skeletonBody(adapter string, body []byte) []byte {
	roots := contentRoots[adapter]
	if len(roots) == 0 || len(body) < skeletonMinString {
		return body
	}
	s := &skeleton{in: body, roots: roots}
	if !s.run() || !s.shortened {
		return body
	}
	return s.out
}

type skeleton struct {
	in        []byte
	pos       int
	out       []byte
	roots     []string
	shortened bool
}

func (s *skeleton) run() bool {
	s.out = make([]byte, 0, len(s.in)/4+1024)
	s.space()
	if s.pos >= len(s.in) || s.in[s.pos] != '{' {
		return false
	}
	if !s.object(0, false, "") {
		return false
	}
	s.space()
	return s.pos == len(s.in)
}

func (s *skeleton) space() {
	start := s.pos
	for s.pos < len(s.in) {
		switch s.in[s.pos] {
		case ' ', '\t', '\n', '\r':
			s.pos++
		default:
			s.out = append(s.out, s.in[start:s.pos]...)
			return
		}
	}
	s.out = append(s.out, s.in[start:s.pos]...)
}

func (s *skeleton) value(depth int, inContent bool, key string) bool {
	if s.pos >= len(s.in) || depth > 1000 {
		return false
	}
	switch s.in[s.pos] {
	case '{':
		return s.object(depth, inContent, key)
	case '[':
		return s.array(depth, inContent)
	case '"':
		start := s.pos
		if !s.skipString() {
			return false
		}
		raw := s.in[start:s.pos]
		if inContent && contentKeys[key] && len(raw) >= skeletonMinString {
			s.out = append(s.out, shortString(raw)...)
			s.shortened = true
			return true
		}
		s.out = append(s.out, raw...)
		return true
	default:
		start := s.pos
		for s.pos < len(s.in) {
			switch s.in[s.pos] {
			case ',', '}', ']', ' ', '\t', '\n', '\r':
				s.out = append(s.out, s.in[start:s.pos]...)
				return s.pos > start
			}
			s.pos++
		}
		return false
	}
}

func (s *skeleton) object(depth int, inContent bool, _ string) bool {
	s.out = append(s.out, '{')
	s.pos++
	s.space()
	if s.pos < len(s.in) && s.in[s.pos] == '}' {
		s.out = append(s.out, '}')
		s.pos++
		return true
	}
	for {
		if s.pos >= len(s.in) || s.in[s.pos] != '"' {
			return false
		}
		start := s.pos
		if !s.skipString() {
			return false
		}
		rawKey := s.in[start:s.pos]
		s.out = append(s.out, rawKey...)
		key := string(rawKey[1 : len(rawKey)-1])
		if bytes.IndexByte(rawKey, '\\') >= 0 {

			if err := json.Unmarshal(rawKey, &key); err != nil {
				return false
			}
		}
		s.space()
		if s.pos >= len(s.in) || s.in[s.pos] != ':' {
			return false
		}
		s.out = append(s.out, ':')
		s.pos++
		s.space()
		childContent := inContent
		if depth == 0 {
			childContent = false
			for _, r := range s.roots {
				if key == r {
					childContent = true
				}
			}
		}
		if !s.value(depth+1, childContent, key) {
			return false
		}
		s.space()
		if s.pos >= len(s.in) {
			return false
		}
		switch s.in[s.pos] {
		case ',':
			s.out = append(s.out, ',')
			s.pos++
			s.space()
		case '}':
			s.out = append(s.out, '}')
			s.pos++
			return true
		default:
			return false
		}
	}
}

func (s *skeleton) array(depth int, inContent bool) bool {
	s.out = append(s.out, '[')
	s.pos++
	s.space()
	if s.pos < len(s.in) && s.in[s.pos] == ']' {
		s.out = append(s.out, ']')
		s.pos++
		return true
	}
	for {
		if !s.value(depth+1, inContent, "") {
			return false
		}
		s.space()
		if s.pos >= len(s.in) {
			return false
		}
		switch s.in[s.pos] {
		case ',':
			s.out = append(s.out, ',')
			s.pos++
			s.space()
		case ']':
			s.out = append(s.out, ']')
			s.pos++
			return true
		default:
			return false
		}
	}
}

func (s *skeleton) skipString() bool {
	i := s.pos + 1
	for i < len(s.in) {
		switch s.in[i] {
		case '\\':
			i += 2
		case '"':
			s.pos = i + 1
			return true
		default:
			i++
		}
	}
	return false
}

func shortString(raw []byte) []byte {
	body := raw[1 : len(raw)-1]
	cut := 0
	for cut < len(body) && cut < skeletonKeep {
		if body[cut] == '\\' {
			n := 2
			if cut+1 < len(body) && body[cut+1] == 'u' {
				n = 6

				if cut+6 <= len(body) && isHighSurrogate(body[cut+2:cut+6]) {
					n = 12
				}
			}
			if cut+n > skeletonKeep || cut+n > len(body) {
				break
			}
			cut += n
			continue
		}
		_, size := utf8.DecodeRune(body[cut:])
		if cut+size > skeletonKeep {
			break
		}
		cut += size
	}
	out := make([]byte, 0, cut+2)
	out = append(out, '"')
	out = append(out, body[:cut]...)
	return append(out, '"')
}

func isHighSurrogate(hex []byte) bool {
	return len(hex) == 4 && (hex[0] == 'd' || hex[0] == 'D') && (hex[1] >= '8' && hex[1] <= '9' || hex[1] >= 'a' && hex[1] <= 'b' || hex[1] >= 'A' && hex[1] <= 'B')
}
