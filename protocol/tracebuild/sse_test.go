// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func referenceParseSSE(wire []byte) []sseFrame {
	var (
		frames  []sseFrame
		event   string
		data    []string
		hasData bool
	)
	flush := func() {
		if hasData {
			frames = append(frames, sseFrame{Index: len(frames), Event: event, Data: strings.Join(data, "\n")})
		}
		event, data, hasData = "", nil, false
	}
	for _, raw := range bytes.Split(wire, []byte{'\n'}) {
		line := string(bytes.TrimRight(raw, "\r"))
		if line == "" {
			flush()
			continue
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			event = value
		case "data":
			data = append(data, value)
			hasData = true
		}
	}
	flush()
	return frames
}

var sseCases = map[string]string{
	"empty":               "",
	"single":              "data: {\"a\":1}\n\n",
	"no trailing blank":   "event: x\ndata: 1",
	"crlf":                "event: a\r\ndata: 1\r\n\r\nevent: b\r\ndata: 2\r\n\r\n",
	"multi data lines":    "data: line1\ndata: line2\ndata:line3\n\ndata: z\n\n",
	"comments and ping":   ": keepalive\n\n: ping\nevent: ping\n\ndata: x\n\n",
	"event without data":  "event: lonely\n\nevent: real\ndata: y\n\n",
	"field without colon": "data\nretry: 10\nid: 7\ndata: kept\n\n",
	"blank lines":         "\n\n\ndata: a\n\n\n\ndata: b\n\n",
	"double space":        "data:  two spaces\n\n",
	"many cr":             "data: x\r\r\n\r\n",
	"empty data":          "data:\n\ndata: \n\n",
	"colon in value":      "data: {\"url\":\"https://x\"}\n\n",
}

func TestParseSSEMatchesReference(t *testing.T) {
	for name, wire := range sseCases {
		got := parseSSE([]byte(wire))
		want := referenceParseSSE([]byte(wire))
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: parseSSE = %#v, want %#v", name, got, want)
		}
	}
	for _, rel := range []string{wireClaudeCodeStream + "/response.stream.sse",
		"openai/openai-compatible/conversation.chat_completion/stream/edge-tooluse-0001/response.stream.sse",
		"openai/openai-responses/conversation.responses/stream/happy-0001/response.stream.sse"} {
		wire := readWire(t, rel)
		if got, want := parseSSE(wire), referenceParseSSE(wire); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: parseSSE differs from the reference (%d vs %d frames)", rel, len(got), len(want))
		}
	}
}

func TestCountSSEEventsMatchesParse(t *testing.T) {
	for name, wire := range sseCases {
		if got, want := CountSSEEvents([]byte(wire)), len(referenceParseSSE([]byte(wire))); got != want {
			t.Errorf("%s: CountSSEEvents = %d, want %d", name, got, want)
		}
	}
	wire := []byte(strings.Repeat("data: {\"x\":1}\n\n", 1000))
	if allocs := testing.AllocsPerRun(10, func() { _ = CountSSEEvents(wire) }); allocs != 0 {
		t.Fatalf("CountSSEEvents allocated %v times", allocs)
	}
}

func TestStreamMergesOnceAndMatchesBuild(t *testing.T) {
	wire := readWire(t, "openai/openai-compatible/conversation.chat_completion/stream/edge-tooluse-0001/response.stream.sse")
	st := ParseStream(wire)
	first, err := st.Merge(formatOpenAIChat)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := st.Merge(formatOpenAIChat)
	if &first[0] != &second[0] {
		t.Fatal("merging the same format twice recomputed the result")
	}
	want, err := MergeStream(formatOpenAIChat, wire)
	if err != nil || !bytes.Equal(first, want) {
		t.Fatalf("Stream.Merge = %s, MergeStream = %s (%v)", first, want, err)
	}
	plain, err := Build(Input{Protocol: formatOpenAIChat, Frames: wire, StatusCode: 200})
	if err != nil {
		t.Fatal(err)
	}
	shared, err := Build(Input{Protocol: formatOpenAIChat, Frames: wire, Stream: st, StatusCode: 200})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plain, shared) {
		t.Fatalf("Build with a shared stream differs:\n%#v\n%#v", plain, shared)
	}
	if _, err := ParseStream(wire).Merge("unknown"); err == nil {
		t.Fatal("unsupported format merged")
	}
}

func TestSummarizeStreamBoundsWarnings(t *testing.T) {
	var b strings.Builder
	for i := range 500 {
		fmt.Fprintf(&b, "data: {not json %d\n\n", i)
	}
	trace, err := Build(Input{Protocol: formatOpenAIChat, Frames: []byte(b.String()), StatusCode: 200})
	if err != nil {
		t.Fatal(err)
	}
	decode := 0
	for _, w := range trace.Warnings {
		if strings.HasPrefix(w, "decode stream frame") {
			decode++
		}
	}
	if decode != maxStreamWarnings+1 {
		t.Fatalf("decode warnings = %d, want %d listed plus one summary: %v", decode, maxStreamWarnings, trace.Warnings)
	}
	summary := fmt.Sprintf("%d more frames failed to decode", 500-maxStreamWarnings)
	found := false
	for _, w := range trace.Warnings {
		found = found || strings.Contains(w, summary)
	}
	if !found {
		t.Fatalf("no summary warning %q in %v", summary, trace.Warnings)
	}
}
