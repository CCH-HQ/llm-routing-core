// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"bytes"
)

type sseFrame struct {
	Index int
	Event string
	Data  string
}

func parseSSE(wire []byte) []sseFrame {
	var (
		frames  []sseFrame
		event   string
		first   []byte
		joined  []byte
		lines   int
		hasData bool
	)
	flush := func() {
		if hasData {
			data := string(first)
			if lines > 1 {
				data = string(joined)
			}
			frames = append(frames, sseFrame{Index: len(frames), Event: event, Data: data})
		}
		event, first, joined, lines, hasData = "", nil, joined[:0], 0, false
	}
	for rest := wire; ; {
		raw := rest
		next := bytes.IndexByte(rest, '\n')
		if next >= 0 {
			raw, rest = rest[:next], rest[next+1:]
		}
		line := bytes.TrimRight(raw, "\r")
		switch {
		case len(line) == 0:
			flush()
		case line[0] == ':':
		default:
			if colon := bytes.IndexByte(line, ':'); colon >= 0 {
				value := bytes.TrimPrefix(line[colon+1:], []byte{' '})
				switch string(line[:colon]) {
				case "event":
					event = string(value)
				case "data":
					lines++
					hasData = true
					switch lines {
					case 1:
						first = value
					case 2:
						joined = append(append(append(joined[:0], first...), '\n'), value...)
					default:
						joined = append(append(joined, '\n'), value...)
					}
				}
			}
		}
		if next < 0 {
			break
		}
	}
	flush()
	return frames
}

// CountSSEEvents handles count SSE events.
func CountSSEEvents(wire []byte) int {
	n := 0
	hasData := false
	for rest := wire; ; {
		raw := rest
		next := bytes.IndexByte(rest, '\n')
		if next >= 0 {
			raw, rest = rest[:next], rest[next+1:]
		}
		line := bytes.TrimRight(raw, "\r")
		switch {
		case len(line) == 0:
			if hasData {
				n++
			}
			hasData = false
		case bytes.HasPrefix(line, []byte("data:")):
			hasData = true
		}
		if next < 0 {
			break
		}
	}
	if hasData {
		n++
	}
	return n
}

type Stream struct {
	wire   []byte
	parsed bool
	frames []sseFrame
	merged map[string]mergeResult
}

type mergeResult struct {
	body   []byte
	events []Block
	err    error
}

// ParseStream parses stream from its wire or text representation.
func ParseStream(wire []byte) *Stream {
	return &Stream{wire: wire}
}

func (s *Stream) sseFrames() []sseFrame {
	if !s.parsed {
		s.frames, s.parsed = parseSSE(s.wire), true
	}
	return s.frames
}

// Len handles len.
func (s *Stream) Len() int { return len(s.sseFrames()) }

// Merge handles merge.
func (s *Stream) Merge(protocol string) ([]byte, error) {
	body, _, err := s.merge(protocol)
	return body, err
}

func (s *Stream) merge(protocol string) ([]byte, []Block, error) {
	if err := checkMergeProtocol(protocol); err != nil {
		return nil, nil, err
	}
	if r, ok := s.merged[protocol]; ok {
		return r.body, r.events, r.err
	}
	body, events, err := mergeParsed(protocol, s.sseFrames(), s.wire)
	if s.merged == nil {
		s.merged = map[string]mergeResult{}
	}
	s.merged[protocol] = mergeResult{body: body, events: events, err: err}
	return body, events, err
}
