// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

type Frame struct {
	Event string

	HasEvent bool

	Data string

	DataLines []string
	Comments  []string
	Other     []string

	Terminated bool
}

// JSON handles JSON.
func (f Frame) JSON() gjson.Result {
	if !gjson.Valid(f.Data) {
		return gjson.Result{}
	}
	return gjson.Parse(f.Data)
}

func (f Frame) IsDone() bool { return len(f.DataLines) > 0 && strings.TrimSpace(f.Data) == "[DONE]" }

// ParseSSE parses SSE from its wire or text representation.
func ParseSSE(body []byte) []Frame {
	var frames []Frame
	var cur Frame
	open := false
	flush := func(terminated bool) {
		if open {
			cur.Terminated = terminated
			frames = append(frames, cur)
		}
		cur, open = Frame{}, false
	}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	lines := strings.Split(text, "\n")

	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	for _, line := range lines {
		if line == "" {
			flush(true)
			continue
		}
		open = true
		switch {
		case strings.HasPrefix(line, ":"):
			cur.Comments = append(cur.Comments, line)
		case strings.HasPrefix(line, "data:"):
			value := strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " ")
			if len(cur.DataLines) > 0 {
				cur.Data += "\n"
			}
			cur.Data += value
			cur.DataLines = append(cur.DataLines, line)
		case strings.HasPrefix(line, "event:"):
			cur.Event = strings.TrimPrefix(strings.TrimPrefix(line, "event:"), " ")
			cur.HasEvent = true
		default:
			cur.Other = append(cur.Other, line)
		}
	}
	flush(false)
	return frames
}

func dataFrames(frames []Frame) []Frame {
	out := make([]Frame, 0, len(frames))
	for _, f := range frames {
		if len(f.DataLines) > 0 && !f.IsDone() {
			out = append(out, f)
		}
	}
	return out
}

func streamFrames(x Exchange) []Frame { return ParseSSE(x.Body) }

func bodyJSON(x Exchange) (gjson.Result, error) {
	if !gjson.ValidBytes(x.Body) {
		return gjson.Result{}, fmt.Errorf("body is not JSON: %s", clip(string(x.Body)))
	}
	return gjson.ParseBytes(x.Body), nil
}

func looksLikeSSE(body []byte) bool {
	trimmed := bytes.TrimLeft(body, " \t\r\n")
	return bytes.HasPrefix(trimmed, []byte("data:")) || bytes.HasPrefix(trimmed, []byte("event:")) || bytes.HasPrefix(trimmed, []byte(":"))
}

func isInteger(v gjson.Result) bool {
	return v.Type == gjson.Number && !strings.ContainsAny(v.Raw, ".eE")
}

func isString(v gjson.Result) bool { return v.Type == gjson.String }

func isJSONObjectText(s string) bool {
	return gjson.Valid(s) && gjson.Parse(s).IsObject()
}

func clip(s string) string {
	const limit = 240
	if len(s) <= limit {
		return s
	}
	return s[:limit] + "…"
}

func eachFrame(frames []Frame, check func(i int, f Frame) error) error {
	for i, f := range frames {
		if err := check(i, f); err != nil {
			return fmt.Errorf("frame %d: %w", i, err)
		}
	}
	return nil
}
