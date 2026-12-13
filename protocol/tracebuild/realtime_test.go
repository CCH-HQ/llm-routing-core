// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tracebuild

import (
	"encoding/json"
	"strings"
	"testing"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestRealtimeTimelineEndpointsHaveCodecs(t *testing.T) {
	checked := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		coverage, ok := CoverageFor(ep.Operation)
		if !ok || coverage != CoverageTimeline {
			continue
		}
		checked++
		trace, err := Build(Input{CatalogEndpointID: ep.Key})
		if err != nil {
			t.Errorf("%s: %v", ep.Key, err)
			continue
		}
		if trace.Format != ep.Format {
			t.Errorf("%s: trace format = %q, want the endpoint format %q", ep.Key, trace.Format, ep.Format)
		}
	}
	if checked == 0 {
		t.Fatal("no timeline endpoints in the catalog")
	}
}

func TestRealtimeTraceByProtocolName(t *testing.T) {
	trace, err := Build(Input{Protocol: formatGeminiLive, Frames: []byte(`{"at":"2026-10-05T08:00:00Z","dir":"server","type":"text","text":"{\"setupComplete\":{}}"}` + "\n")})
	if err != nil {
		t.Fatal(err)
	}
	if trace.Format != formatGeminiLive || len(trace.Events) != 1 || trace.Events[0].Type != "session_ready" {
		t.Fatalf("trace = %+v", trace)
	}
}

func eventData(t *testing.T, e Event) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(e.Data, &m); err != nil {
		t.Fatalf("event %d data: %v", e.Index, err)
	}
	return m
}

func TestRealtimeTraceTimelineAcrossFormats(t *testing.T) {
	cases := []struct {
		name, endpoint, dir string
		format              string
		wantTypes           []string
		wantText            map[BlockType]string
		input, output       int64
	}{
		{
			name: "openai", endpoint: "openai.realtime.session.connect", dir: "realtime_openai", format: "openai_realtime",
			wantTypes: []string{"session_update", "session_ready", "input_audio_append", "tool_call", "response_done", "audio_delta", "marker", "error"},
			wantText:  map[BlockType]string{BlockUserInput: "What is my horoscope? I am an aquarius.", BlockAssistantText: "You will soon meet a new friend."},
			input:     660, output: 90,
		},
		{
			name: "gemini", endpoint: "google.realtime.connect", dir: "realtime_gemini_live", format: "google_gemini_live",
			wantTypes: []string{"session_update", "session_ready", "input_audio_append", "input_transcript_delta", "tool_call", "tool_result", "audio_delta", "usage_snapshot", "marker", "gap", "go_away", "resumption_handle"},
			wantText:  map[BlockType]string{BlockUserInput: "What time is it in Paris?", BlockAssistantText: "It is 10:00 in Paris."},

			input: 86, output: 25,
		},
		{
			name: "dashscope inference", endpoint: "dashscope.realtime.session.connect~inference", dir: "realtime_dashscope_inference", format: "dashscope_inference",
			wantTypes: []string{"session_update", "session_ready", "input_audio_append", "input_transcript_delta", "input_transcript_done", "activity_end", "session_closed"},
			wantText:  map[BlockType]string{BlockUserInput: "好，我知道了。"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := goldenCase{endpoint: c.endpoint, dir: c.dir}.input(t)
			trace, err := Build(in)
			if err != nil {
				t.Fatal(err)
			}
			if trace.Format != c.format || trace.Coverage != CoverageTimeline {
				t.Fatalf("format = %q coverage = %q", trace.Format, trace.Coverage)
			}
			seen := map[string]bool{}
			for _, e := range trace.Events {
				seen[e.Type] = true
				if strings.Contains(e.Text, "cchp-audio:") {
					t.Errorf("event %d text carries an audio reference: %q", e.Index, e.Text)
				}
				data := eventData(t, e)
				switch e.Type {
				case "input_audio_append", "audio_delta":
					if _, ok := data["audio"]; !ok {
						t.Errorf("audio event %d has no audio spans: %s", e.Index, e.Data)
					}
					if !strings.Contains(e.Text, "bytes") {
						t.Errorf("audio event %d text = %q", e.Index, e.Text)
					}
				case "marker", "gap":
					if e.Direction != realtimeDirSession {
						t.Errorf("%s event direction = %q", e.Type, e.Direction)
					}
				default:
					if data["wireType"] == nil {
						t.Errorf("event %d (%s) has no wire type", e.Index, e.Type)
					}
				}
			}
			for _, want := range c.wantTypes {
				if !seen[want] {
					t.Errorf("timeline lacks %s events", want)
				}
			}
			for blockType, text := range c.wantText {
				found := false
				for _, b := range append(append([]Block{}, trace.Request...), trace.Response...) {
					if b.Type == blockType && b.Text == text {
						found = true
					}
					if strings.Contains(b.Text, "cchp-audio:") {
						t.Errorf("block %s carries an audio reference", b.Path)
					}
				}
				if !found {
					t.Errorf("no %s block with text %q", blockType, text)
				}
			}
			if c.input == 0 && c.output == 0 {
				if trace.Usage != nil {
					t.Errorf("usage = %+v, want none (duration-metered format)", trace.Usage)
				}
				return
			}
			if trace.Usage == nil || trace.Usage.InputTokens != c.input || trace.Usage.OutputTokens != c.output {
				t.Errorf("usage = %+v, want input %d output %d", trace.Usage, c.input, c.output)
			}
		})
	}
}

func TestRealtimeTraceDurationUsageOnEvents(t *testing.T) {
	trace, err := Build(goldenCase{endpoint: "dashscope.realtime.session.connect~inference", dir: "realtime_dashscope_inference"}.input(t))
	if err != nil {
		t.Fatal(err)
	}
	var millis []float64
	for _, e := range trace.Events {
		if u, ok := eventData(t, e)["usage"].(map[string]any); ok {
			millis = append(millis, u["AudioInputMillis"].(float64))
		}
	}
	if len(millis) != 2 || millis[0] != 3000 || millis[1] != 2000 {
		t.Fatalf("per-sentence audio millis = %v", millis)
	}
}

func TestRealtimeTraceMalformedFrameContinues(t *testing.T) {
	frames := strings.Join([]string{
		`{"at":"t0","dir":"client","type":"binary","binary":"AAECAw=="}`,
		`not a capture line`,
		`{"at":"t1","dir":"server","type":"text","text":"{\"type\":\"session.created\",\"session\":{\"model\":\"gpt-realtime\"}}"}`,
	}, "\n")
	trace, err := Build(Input{CatalogEndpointID: "openai.realtime.session.connect", Frames: []byte(frames)})
	if err != nil {
		t.Fatal(err)
	}
	if len(trace.Events) != 2 || trace.Events[0].Type != "malformed" || trace.Events[1].Type != "session_ready" {
		t.Fatalf("events = %+v", trace.Events)
	}
	if trace.Events[1].Path != "frames[2]" {
		t.Fatalf("path of the frame after a bad line = %q", trace.Events[1].Path)
	}
	if len(trace.Warnings) != 2 {
		t.Fatalf("warnings = %v", trace.Warnings)
	}
}
