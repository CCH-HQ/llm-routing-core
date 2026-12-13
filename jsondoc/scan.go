// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package jsondoc

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/bits"
	"slices"

	"github.com/buger/jsonparser"

	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

const skipStringBytes = 256

const linearNames = 16

const escapedEnd = 1 << 31

const (
	swarOnes  = 0x0101010101010101
	swarHighs = 0x8080808080808080
)

type Index struct {
	valid      bool
	rootObject bool
	duplicate  bool

	starts []int32
	ends   []uint32
}

func (x *Index) Valid() bool { return x.valid }

func (x *Index) RootObject() bool { return x.rootObject }

func (x *Index) Duplicate() bool { return x.duplicate }

// Spans handles spans.
func (x *Index) Spans() int { return len(x.starts) }

func (x *Index) span(start int) (end int, escaped, ok bool) {
	k, found := slices.BinarySearch(x.starts, int32(start)) // #nosec G115 -- validated or intentional usage
	if !found {
		return 0, false, false
	}
	e := x.ends[k]
	return int(e &^ escapedEnd), e&escapedEnd != 0, true
}

// Scan handles scan.
func Scan(raw []byte) *Index {
	if len(raw) > math.MaxInt32 {
		panic(fmt.Sprintf("jsondoc: document of %d bytes is larger than %d", len(raw), math.MaxInt32))
	}
	observeScan(raw)
	var names [64]string
	var frames [32]scanFrame
	s := scanner{
		data:   raw,
		names:  names[:0],
		starts: make([]int32, 0, len(raw)/4096+16),
		ends:   make([]uint32, 0, len(raw)/4096+16),
	}
	root := s.space(0)
	if !s.run(frames[:0]) {
		return &Index{}
	}
	return &Index{
		valid:      true,
		rootObject: s.data[root] == '{',
		duplicate:  s.dup,
		starts:     s.starts,
		ends:       s.ends,
	}
}

type scanFrame struct {
	slot int

	names  int
	seen   map[string]struct{}
	object bool
}

type scanner struct {
	data   []byte
	starts []int32
	ends   []uint32

	names  []string
	dup    bool
	keyBuf [128]byte
}

const (
	scanValue = iota
	scanAfter
	scanKey
)

func (s *scanner) run(stack []scanFrame) bool {
	data := s.data
	i := s.space(0)
	if i >= len(data) {
		return false
	}
	state := scanValue
	for {
		switch state {
		case scanValue:
			switch c := data[i]; c {
			case '{', '[':
				stack = append(stack, scanFrame{slot: s.open(i), names: len(s.names), object: c == '{'})
				i = s.space(i + 1)
				if i >= len(data) {
					return false
				}
				switch {
				case c == '{' && data[i] == '}', c == '[' && data[i] == ']':
					s.close(stack[len(stack)-1], i)
					stack = stack[:len(stack)-1]
					i++
					state = scanAfter
				case c == '{':
					state = scanKey
				}
				continue
			case '"':
				end, esc, ok := s.str(i + 1)
				if !ok {
					return false
				}
				if end-i >= skipStringBytes {
					s.starts = append(s.starts, int32(i)) // #nosec G115 -- validated or intentional usage
					s.ends = append(s.ends, endMark(end, esc))
				}
				i = end
			case 't':
				if i = s.lit(i+1, "rue"); i < 0 {
					return false
				}
			case 'f':
				if i = s.lit(i+1, "alse"); i < 0 {
					return false
				}
			case 'n':
				if i = s.lit(i+1, "ull"); i < 0 {
					return false
				}
			default:
				if c != '-' && (c < '0' || c > '9') {
					return false
				}
				if i = s.number(i); i < 0 {
					return false
				}
			}
			state = scanAfter
		case scanAfter:
			i = s.space(i)
			if len(stack) == 0 {
				return i == len(data)
			}
			if i >= len(data) {
				return false
			}
			top := &stack[len(stack)-1]
			switch data[i] {
			case ',':
				i = s.space(i + 1)
				if i >= len(data) {
					return false
				}
				if top.object {
					state = scanKey
				} else {
					state = scanValue
				}
				continue
			case '}':
				if !top.object {
					return false
				}
			case ']':
				if top.object {
					return false
				}
			default:
				return false
			}
			s.close(*top, i)
			stack = stack[:len(stack)-1]
			i++
		case scanKey:
			if data[i] != '"' {
				return false
			}
			end, esc, ok := s.str(i + 1)
			if !ok {
				return false
			}
			if !s.dup {
				s.name(&stack[len(stack)-1], i+1, end-1, esc)
			}
			i = s.space(end)
			if i >= len(data) || data[i] != ':' {
				return false
			}
			i = s.space(i + 1)
			if i >= len(data) {
				return false
			}
			state = scanValue
		}
	}
}

func endMark(end int, escaped bool) uint32 {
	e := uint32(end) // #nosec G115 -- validated or intentional usage
	if escaped {
		e |= escapedEnd
	}
	return e
}

func (s *scanner) open(i int) int {
	s.starts = append(s.starts, int32(i)) // #nosec G115 -- validated or intentional usage
	s.ends = append(s.ends, 0)
	return len(s.starts) - 1
}

func (s *scanner) close(f scanFrame, i int) {
	s.ends[f.slot] = uint32(i + 1) // #nosec G115 -- validated or intentional usage
	s.names = s.names[:f.names]
}

func (s *scanner) name(f *scanFrame, start, end int, escaped bool) {
	var name string
	if escaped {
		decoded, err := jsonparser.Unescape(s.data[start:end], s.keyBuf[:])
		if err != nil {
			panic(fmt.Sprintf("jsondoc: unescape a validated member name at %d: %v", start, err))
		}
		name = string(decoded)
	} else {
		name = jsonview.Of(s.data[start:end])
	}
	if f.seen != nil {
		if _, ok := f.seen[name]; ok {
			s.dup = true
			return
		}
		f.seen[name] = struct{}{}
		return
	}
	own := s.names[f.names:]
	for _, k := range own {
		if k == name {
			s.dup = true
			return
		}
	}
	if len(own) < linearNames {
		s.names = append(s.names, name)
		return
	}
	f.seen = make(map[string]struct{}, 2*len(own))
	for _, k := range own {
		f.seen[k] = struct{}{}
	}
	f.seen[name] = struct{}{}
}

func (s *scanner) space(i int) int {
	for i < len(s.data) {
		switch s.data[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

func special(w uint64) uint64 {
	q := w ^ (swarOnes * '"')
	b := w ^ (swarOnes * '\\')
	return ((q-swarOnes)&^q | (b-swarOnes)&^b | (w-swarOnes*0x20)&^w) & swarHighs
}

func (s *scanner) str(i int) (int, bool, bool) {
	data := s.data
	escaped := false
	for {
		for len(data)-i >= 8 {
			if m := special(binary.LittleEndian.Uint64(data[i:])); m != 0 {
				i += bits.TrailingZeros64(m) >> 3
				break
			}
			i += 8
		}
		for i < len(data) && data[i] >= ' ' && data[i] != '"' && data[i] != '\\' {
			i++
		}
		if i >= len(data) {
			return i, escaped, false
		}
		switch data[i] {
		case '"':
			return i + 1, escaped, true
		case '\\':
			escaped = true
			i++
			if i >= len(data) {
				return i, escaped, false
			}
			switch data[i] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
				i++
			case 'u':
				for range 4 {
					i++
					if i >= len(data) || !isHex(data[i]) {
						return i, escaped, false
					}
				}
				i++
			default:
				return i, escaped, false
			}
		default:
			return i, escaped, false
		}
	}
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
}

func (s *scanner) number(i int) int {
	data := s.data
	if data[i] == '-' {
		i++
		if i >= len(data) || data[i] < '0' || data[i] > '9' {
			return -1
		}
	}
	if data[i] == '0' {
		i++
	} else {
		for i < len(data) && data[i] >= '0' && data[i] <= '9' {
			i++
		}
	}
	if i < len(data) && data[i] == '.' {
		i++
		if i >= len(data) || data[i] < '0' || data[i] > '9' {
			return -1
		}
		for i < len(data) && data[i] >= '0' && data[i] <= '9' {
			i++
		}
	}
	if i < len(data) && (data[i] == 'e' || data[i] == 'E') {
		i++
		if i < len(data) && (data[i] == '+' || data[i] == '-') {
			i++
		}
		if i >= len(data) || data[i] < '0' || data[i] > '9' {
			return -1
		}
		for i < len(data) && data[i] >= '0' && data[i] <= '9' {
			i++
		}
	}
	return i
}

func (s *scanner) lit(i int, rest string) int {
	if len(s.data)-i >= len(rest) && string(s.data[i:i+len(rest)]) == rest {
		return i + len(rest)
	}
	return -1
}

func quoteOrBackslash(w uint64) uint64 {
	q := w ^ (swarOnes * '"')
	b := w ^ (swarOnes * '\\')
	return ((q-swarOnes)&^q | (b-swarOnes)&^b) & swarHighs
}

func quotedEnd(raw []byte, i int) (int, bool) {
	i++
	escaped := false
	for {
		for len(raw)-i >= 8 {
			if m := quoteOrBackslash(binary.LittleEndian.Uint64(raw[i:])); m != 0 {
				i += bits.TrailingZeros64(m) >> 3
				break
			}
			i += 8
		}
		for i < len(raw) && raw[i] != '"' && raw[i] != '\\' {
			i++
		}
		if i >= len(raw) {
			panic("jsondoc: unterminated string in a validated document")
		}
		if raw[i] == '"' {
			return i + 1, escaped
		}

		escaped = true
		i += 2
	}
}
