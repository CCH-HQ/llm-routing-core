// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package audioformat

import (
	"bytes"
	"fmt"
	"strings"

	sse "github.com/tmaxmax/go-sse"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const MaxSSEEventBytes = 32 << 20

// SSEFrames handles SSE frames.
func SSEFrames(body []byte) ([]structure.Frame, error) {
	var out []structure.Frame
	for ev, err := range sse.Read(bytes.NewReader(body), &sse.ReadConfig{MaxEventSize: MaxSSEEventBytes}) {
		if err != nil {
			return nil, fmt.Errorf("read the SSE response: %w", err)
		}
		out = append(out, structure.Frame{Event: ev.Type, Data: []byte(ev.Data)})
	}
	return out, nil
}

// IsSSE reports whether the condition for is SSE holds.
func IsSSE(contentType string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(contentType)), "text/event-stream")
}

const SSEMediaType = "text/event-stream"

// WriteSSE handles write SSE.
func WriteSSE(frames []structure.Frame) ([]byte, error) {
	var b bytes.Buffer
	for _, f := range frames {
		m := &sse.Message{}
		if f.Event != "" {
			t, err := sse.NewType(f.Event)
			if err != nil {
				return nil, fmt.Errorf("write the SSE event %q: %w", f.Event, err)
			}
			m.Type = t
		}
		m.AppendData(string(f.Data))
		if _, err := m.WriteTo(&b); err != nil {
			return nil, fmt.Errorf("write the SSE event: %w", err)
		}
	}
	return b.Bytes(), nil
}
