// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/geminiinteractions"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

type citationClientSpec struct {
	name     string
	endpoint string
	inner    func() protocol.Adapter
}

var allCitationClients = []citationClientSpec{
	{name: "anthropic_messages", endpoint: "anthropic.conversation.anthropic_messages.create", inner: func() protocol.Adapter { return anthropic.NewAdapter() }},
	{name: "openai_chat", endpoint: "openai.conversation.chat_completions.create", inner: func() protocol.Adapter { return openaicompat.NewAdapter() }},
	{name: "openai_responses", endpoint: "openai.conversation.responses.create", inner: func() protocol.Adapter { return openairesponses.NewAdapter() }},
	{name: "xai_responses", endpoint: "xai.conversation.responses.create", inner: func() protocol.Adapter { return openairesponses.NewAdapter() }},
	{name: "google_generate_content", endpoint: "google.conversation.gemini_generate_content.create", inner: func() protocol.Adapter { return gemini.NewAdapter() }},
	{name: "google_interactions", endpoint: "google.conversation.interactions.create", inner: func() protocol.Adapter { return geminiinteractions.NewAdapter() }},
}

func bindCitationClient(t *testing.T, spec citationClientSpec) *Adapter {
	t.Helper()
	return bindTo(t, spec.inner(), spec.endpoint)
}

func decodeSSEIntoEvents(t *testing.T, dec protocol.StreamEventDecoder, sse string) []*canonical.StreamEvent {
	t.Helper()
	var out []*canonical.StreamEvent
	for _, block := range strings.Split(strings.TrimSpace(sse), "\n\n") {
		var eventType string
		var dataLines []string
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.HasPrefix(line, "event:"):
				eventType = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			case strings.HasPrefix(line, "data:"):
				dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		if len(dataLines) == 0 {
			continue
		}
		evts, err := dec.DecodeStreamEvent(eventType, []byte(strings.Join(dataLines, "\n")))
		if err != nil {
			t.Fatalf("decode frame %q: %v", block, err)
		}
		out = append(out, evts...)
	}
	return out
}

func encodeStreamEvents(t *testing.T, enc protocol.StreamEncoder, evts []*canonical.StreamEvent) (string, []canonical.FieldAuditEntry) {
	t.Helper()
	var buf bytes.Buffer
	var audits []canonical.FieldAuditEntry
	for _, evt := range evts {
		cp := *evt
		prepared, err := enc.PrepareStreamEvents(&cp)
		if err != nil {
			t.Fatalf("encode stream %s: %v", cp.Type, err)
		}
		audits = append(audits, cp.FieldAudit...)
		for _, frame := range prepared.Events() {
			if frame.EventName != "" {
				buf.WriteString("event: " + frame.EventName + "\n")
			}
			buf.WriteString("data: " + string(frame.Data) + "\n\n")
		}
		prepared.Commit()
	}
	return buf.String(), audits
}

func parseSSEFrames(sse string) []gjson.Result {
	var frames []gjson.Result
	for _, line := range strings.Split(sse, "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data: "))
		if payload == "" || payload == "[DONE]" || !gjson.Valid(payload) {
			continue
		}
		frames = append(frames, gjson.Parse(payload))
	}
	return frames
}

func TestCitationEmojiCJKMatrix6x6(t *testing.T) {

	const (
		prefixText = "前缀🌍："
		citedSeg   = "纽约今天晴🚀18°C"
		suffixText = "，完毕。"
		fullText   = prefixText + citedSeg + suffixText
		primaryURL = "https://weather.example.com/nyc"
		extraURL   = "https://extra.example.com/unreferenced"
	)

	type upstreamCase struct {
		name      string
		spec      citationClientSpec
		body      string
		sse       string
		hasExtra  bool
		anthropic bool
	}

	upstreams := []upstreamCase{
		{
			name:     "google_generate_content",
			spec:     allCitationClients[4],
			hasExtra: true,
			body: `{
				"responseId": "gem_1",
				"modelVersion": "gemini-2.5-pro",
				"candidates": [{
					"index": 0,
					"finishReason": "STOP",
					"content": {"role": "model", "parts": [{"text": "前缀🌍：纽约今天晴🚀18°C，完毕。"}]},
					"groundingMetadata": {
						"groundingChunks": [
							{"web": {"uri": "https://weather.example.com/nyc", "title": "NYC Weather"}},
							{"web": {"uri": "https://extra.example.com/unreferenced", "title": "Extra Source"}}
						],
						"groundingSupports": [{
							"segment": {"startIndex": 13, "endIndex": 37, "text": "纽约今天晴🚀18°C"},
							"groundingChunkIndices": [0]
						}]
					}
				}],
				"usageMetadata": {"promptTokenCount": 10, "candidatesTokenCount": 20, "totalTokenCount": 30}
			}`,
			sse: strings.Join([]string{
				`data: {"responseId":"gem_1","modelVersion":"gemini-2.5-pro","candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"前缀🌍：纽约今天晴🚀18°C，完毕。"}]}}]}`,
				`data: {"responseId":"gem_1","modelVersion":"gemini-2.5-pro","candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[{"text":""}]},"groundingMetadata":{"groundingChunks":[{"web":{"uri":"https://weather.example.com/nyc","title":"NYC Weather"}},{"web":{"uri":"https://extra.example.com/unreferenced","title":"Extra Source"}}],"groundingSupports":[{"segment":{"startIndex":13,"endIndex":37,"text":"纽约今天晴🚀18°C"},"groundingChunkIndices":[0]}]}}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":20,"totalTokenCount":30}}`,
			}, "\n\n"),
		},
		{
			name: "openai_responses",
			spec: allCitationClients[2],
			body: `{
				"id": "resp_1", "object": "response", "created_at": 1700000000, "model": "gpt-4.1", "status": "completed",
				"output": [{
					"id": "msg_1", "type": "message", "role": "assistant", "status": "completed",
					"content": [{
						"type": "output_text",
						"text": "前缀🌍：纽约今天晴🚀18°C，完毕。",
						"annotations": [{"type": "url_citation", "url": "https://weather.example.com/nyc", "title": "NYC Weather", "start_index": 4, "end_index": 14}],
						"logprobs": []
					}]
				}],
				"usage": {"input_tokens": 10, "output_tokens": 20, "total_tokens": 30}
			}`,
			sse: strings.Join([]string{
				`event: response.created` + "\n" + `data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-4.1","created_at":1700000000,"status":"in_progress"}}`,
				`event: response.output_item.added` + "\n" + `data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","status":"in_progress","content":[]}}`,
				`event: response.content_part.added` + "\n" + `data: {"type":"response.content_part.added","output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":"","annotations":[]}}`,
				`event: response.output_text.delta` + "\n" + `data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"前缀🌍：纽约今天晴🚀18°C，完毕。"}`,
				`event: response.output_text.annotation.added` + "\n" + `data: {"type":"response.output_text.annotation.added","output_index":0,"content_index":0,"annotation_index":0,"item_id":"msg_1","annotation":{"type":"url_citation","url":"https://weather.example.com/nyc","title":"NYC Weather","start_index":4,"end_index":14}}`,
				`event: response.completed` + "\n" + `data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-4.1","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"前缀🌍：纽约今天晴🚀18°C，完毕。","annotations":[{"type":"url_citation","url":"https://weather.example.com/nyc","title":"NYC Weather","start_index":4,"end_index":14}]}]}],"usage":{"input_tokens":10,"output_tokens":20,"total_tokens":30}}}`,
			}, "\n\n"),
		},
		{
			name: "openai_chat",
			spec: allCitationClients[1],
			body: `{
				"id": "chatcmpl_1", "object": "chat.completion", "created": 1700000000, "model": "gpt-4o-search-preview",
				"choices": [{
					"index": 0, "finish_reason": "stop",
					"message": {
						"role": "assistant",
						"content": "前缀🌍：纽约今天晴🚀18°C，完毕。",
						"annotations": [{"type": "url_citation", "url_citation": {"url": "https://weather.example.com/nyc", "title": "NYC Weather", "start_index": 4, "end_index": 14}}]
					}
				}],
				"usage": {"prompt_tokens": 10, "completion_tokens": 20, "total_tokens": 30}
			}`,
			sse: strings.Join([]string{
				`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o-search-preview","choices":[{"index":0,"delta":{"role":"assistant","content":"前缀🌍：纽约今天晴🚀18°C，完毕。"},"finish_reason":null}]}`,
				`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o-search-preview","choices":[{"index":0,"delta":{"annotations":[{"type":"url_citation","url_citation":{"url":"https://weather.example.com/nyc","title":"NYC Weather","start_index":4,"end_index":14}}]},"finish_reason":null}]}`,
				`data: {"id":"chatcmpl_1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o-search-preview","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":20,"total_tokens":30}}`,
				`data: [DONE]`,
			}, "\n\n"),
		},
		{
			name: "xai_responses",
			spec: allCitationClients[3],
			body: `{
				"id": "xai_1", "object": "response", "created_at": 1700000000, "model": "grok-4", "status": "completed",
				"output": [{
					"id": "msg_x1", "type": "message", "role": "assistant", "status": "completed",
					"content": [{
						"type": "output_text",
						"text": "前缀🌍：纽约今天晴🚀18°C，完毕。",
						"annotations": [{"type": "url_citation", "url": "https://weather.example.com/nyc", "title": "NYC Weather", "start_index": 4, "end_index": 14}]
					}]
				}],
				"usage": {"input_tokens": 10, "output_tokens": 20, "total_tokens": 30}
			}`,
			sse: strings.Join([]string{
				`event: response.created` + "\n" + `data: {"type":"response.created","response":{"id":"xai_1","model":"grok-4","created_at":1700000000,"status":"in_progress"}}`,
				`event: response.output_text.delta` + "\n" + `data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_x1","delta":"前缀🌍：纽约今天晴🚀18°C，完毕。"}`,
				`event: response.output_text.annotation.added` + "\n" + `data: {"type":"response.output_text.annotation.added","output_index":0,"content_index":0,"annotation_index":0,"item_id":"msg_x1","annotation":{"type":"url_citation","url":"https://weather.example.com/nyc","title":"NYC Weather","start_index":4,"end_index":14}}`,
				`event: response.completed` + "\n" + `data: {"type":"response.completed","response":{"id":"xai_1","model":"grok-4","status":"completed","output":[],"usage":{"input_tokens":10,"output_tokens":20,"total_tokens":30}}}`,
			}, "\n\n"),
		},
		{
			name: "google_interactions",
			spec: allCitationClients[5],
			body: `{
				"id": "v1_int_1", "object": "interaction", "model": "gemini-2.5-pro", "status": "completed",
				"created": "2026-01-01T00:00:00Z", "updated": "2026-01-01T00:00:01Z",
				"steps": [{
					"type": "model_output",
					"content": [{
						"type": "text",
						"text": "前缀🌍：纽约今天晴🚀18°C，完毕。",
						"annotations": [{"type": "url_citation", "url": "https://weather.example.com/nyc", "title": "NYC Weather", "start_index": 13, "end_index": 37}]
					}]
				}],
				"usage": {"total_input_tokens": 10, "total_output_tokens": 20, "total_tokens": 30}
			}`,
			sse: strings.Join([]string{
				`event: interaction.created` + "\n" + `data: {"event_type":"interaction.created","interaction":{"id":"v1_int_1","model":"gemini-2.5-pro","status":"in_progress","created":"2026-01-01T00:00:00Z"}}`,
				`event: step.start` + "\n" + `data: {"event_type":"step.start","index":0,"step":{"type":"model_output"}}`,
				`event: step.delta` + "\n" + `data: {"event_type":"step.delta","index":0,"delta":{"type":"text","text":"前缀🌍：纽约今天晴🚀18°C，完毕。"}}`,
				`event: step.delta` + "\n" + `data: {"event_type":"step.delta","index":0,"delta":{"type":"text_annotation_delta","annotations":[{"type":"url_citation","url":"https://weather.example.com/nyc","title":"NYC Weather","start_index":13,"end_index":37}]}}`,
				`event: step.stop` + "\n" + `data: {"event_type":"step.stop","index":0}`,
				`event: interaction.completed` + "\n" + `data: {"event_type":"interaction.completed","interaction":{"id":"v1_int_1","model":"gemini-2.5-pro","status":"completed","usage":{"total_input_tokens":10,"total_output_tokens":20,"total_tokens":30}}}`,
			}, "\n\n"),
		},
		{
			name:      "anthropic_messages",
			spec:      allCitationClients[0],
			anthropic: true,
			body: `{
				"id": "msg_ant_1", "type": "message", "role": "assistant", "model": "claude-sonnet-4-5",
				"stop_reason": "end_turn", "stop_sequence": null,
				"content": [
					{"type": "text", "text": "前缀🌍：", "citations": null},
					{"type": "text", "text": "纽约今天晴🚀18°C", "citations": [{
						"type": "web_search_result_location",
						"url": "https://weather.example.com/nyc",
						"title": "NYC Weather",
						"cited_text": "NYC 18C sunny",
						"encrypted_index": "EqQBCgIYAxIv"
					}]},
					{"type": "text", "text": "，完毕。", "citations": null}
				],
				"usage": {"input_tokens": 10, "output_tokens": 20}
			}`,
			sse: strings.Join([]string{
				`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg_ant_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"output_tokens":0}}}`,
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":"","citations":null}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"前缀🌍："}}`,
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":0}`,
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":"","citations":null}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"纽约今天晴🚀18°C"}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":1,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","url":"https://weather.example.com/nyc","title":"NYC Weather","cited_text":"NYC 18C sunny","encrypted_index":"EqQBCgIYAxIv"}}}`,
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":1}`,
				`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":2,"content_block":{"type":"text","text":"","citations":null}}`,
				`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"，完毕。"}}`,
				`event: content_block_stop` + "\n" + `data: {"type":"content_block_stop","index":2}`,
				`event: message_delta` + "\n" + `data: {"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":20}}`,
				`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
			}, "\n\n"),
		},
	}

	for _, up := range upstreams {
		for _, cl := range allCitationClients {
			t.Run(up.name+"_to_"+cl.name+"_json", func(t *testing.T) {
				upAdapter := bindCitationClient(t, up.spec)
				resp, err := upAdapter.DecodeResponse([]byte(up.body), nil)
				if err != nil {
					t.Fatalf("DecodeResponse: %v", err)
				}
				clAdapter := bindCitationClient(t, cl)
				outBytes, err := clAdapter.EncodeResponse(resp)
				if err != nil {
					t.Fatalf("EncodeResponse: %v", err)
				}
				verifyClientJSONCitation(t, cl.name, outBytes, resp.FieldAudit, fullText, citedSeg, primaryURL, extraURL, up.hasExtra, up.anthropic)
			})

			t.Run(up.name+"_to_"+cl.name+"_stream", func(t *testing.T) {
				upAdapter := bindCitationClient(t, up.spec)
				dec := upAdapter.NewStreamDecoder()
				evts := decodeSSEIntoEvents(t, dec, up.sse)
				clAdapter := bindCitationClient(t, cl)
				sseOut, audits := encodeStreamEvents(t, clAdapter.NewStreamEncoder(), evts)
				verifyClientStreamCitation(t, cl.name, sseOut, audits, fullText, citedSeg, primaryURL, extraURL, up.hasExtra, up.anthropic)
			})
		}
	}
}

func verifyClientJSONCitation(t *testing.T, client string, body []byte, audits []canonical.FieldAuditEntry, fullText, citedSeg, primaryURL, extraURL string, wantExtra, fromAnthropic bool) {
	t.Helper()
	doc := gjson.ParseBytes(body)
	switch client {
	case "openai_chat":
		text := doc.Get("choices.0.message.content").String()
		if text != fullText {
			t.Fatalf("chat content = %q, want %q", text, fullText)
		}
		anns := doc.Get("choices.0.message.annotations").Array()
		if len(anns) < 1 {
			t.Fatalf("missing chat annotations: %s", body)
		}
		uc := anns[0].Get("url_citation")
		s, e := int(uc.Get("start_index").Int()), int(uc.Get("end_index").Int())
		runes := []rune(text)
		if uc.Get("url").String() != primaryURL || s != 4 || e != 14 || string(runes[s:e]) != citedSeg {
			t.Fatalf("chat url_citation = %s (slice=%q), want [4,14) %q", uc.Raw, string(runes[s:e]), citedSeg)
		}
		if wantExtra {
			if len(anns) != 2 || anns[1].Get("url_citation.url").String() != extraURL {
				t.Fatalf("expected unreferenced chunk preserved in chat annotations: %s", body)
			}
			es, ee := int(anns[1].Get("url_citation.start_index").Int()), int(anns[1].Get("url_citation.end_index").Int())
			if es != ee {
				t.Fatalf("unreferenced chunk span = [%d,%d), want zero-width", es, ee)
			}
		}
	case "openai_responses", "xai_responses":
		part := doc.Get("output.#(type==\"message\").content.0")
		text := part.Get("text").String()
		if text != fullText {
			t.Fatalf("%s text = %q, want %q", client, text, fullText)
		}
		anns := part.Get("annotations").Array()
		if len(anns) < 1 {
			t.Fatalf("%s missing annotations: %s", client, body)
		}
		s, e := int(anns[0].Get("start_index").Int()), int(anns[0].Get("end_index").Int())
		runes := []rune(text)
		if anns[0].Get("url").String() != primaryURL || s != 4 || e != 14 || string(runes[s:e]) != citedSeg {
			t.Fatalf("%s annotation = %s (slice=%q), want [4,14) %q", client, anns[0].Raw, string(runes[s:e]), citedSeg)
		}
		if wantExtra && (len(anns) != 2 || anns[1].Get("url").String() != extraURL || anns[1].Get("start_index").Int() != anns[1].Get("end_index").Int()) {
			t.Fatalf("%s unreferenced chunk not preserved cleanly: %s", client, body)
		}
	case "google_generate_content":
		gm := doc.Get("candidates.0.groundingMetadata")
		chunks := gm.Get("groundingChunks").Array()
		supports := gm.Get("groundingSupports").Array()
		if len(chunks) < 1 || len(supports) != 1 {
			t.Fatalf("gemini groundingMetadata = %s", gm.Raw)
		}
		seg := supports[0].Get("segment")
		s, e := int(seg.Get("startIndex").Int()), int(seg.Get("endIndex").Int())
		if s != 13 || e != 37 || seg.Get("text").String() != citedSeg || fullText[s:e] != citedSeg {
			t.Fatalf("gemini segment = %s, want [13,37) %q", seg.Raw, citedSeg)
		}
		if wantExtra && len(chunks) != 2 {
			t.Fatalf("gemini dropped unreferenced groundingChunk: %s", gm.Raw)
		}
	case "google_interactions":
		var foundPrimary, foundExtra bool
		for _, blk := range doc.Get("steps.0.content").Array() {
			bText := blk.Get("text").String()
			for _, a := range blk.Get("annotations").Array() {
				u := a.Get("url").String()
				s, e := int(a.Get("start_index").Int()), int(a.Get("end_index").Int())
				switch u {
				case primaryURL:
					foundPrimary = true
					if s < 0 || e > len(bText) || bText[s:e] != citedSeg {
						t.Fatalf("interactions annotation = %s on block %q", a.Raw, bText)
					}
				case extraURL:
					foundExtra = true
					if s != e {
						t.Fatalf("interactions extra URL span = [%d,%d), want zero-width", s, e)
					}
				}
			}
		}
		if !foundPrimary || (wantExtra && !foundExtra) {
			t.Fatalf("interactions missing expected annotations (primary=%v extra=%v): %s", foundPrimary, foundExtra, body)
		}
	case "anthropic_messages":
		if fromAnthropic {
			cited := doc.Get("content.1")
			if cited.Get("text").String() != citedSeg || cited.Get("citations.0.encrypted_index").String() != "EqQBCgIYAxIv" {
				t.Fatalf("same-format anthropic citation lost: %s", body)
			}
			if len(audits) != 0 {
				t.Fatalf("unexpected lossy audit on native anthropic citation: %+v", audits)
			}
			return
		}
		for _, blk := range doc.Get("content").Array() {
			if cits := blk.Get("citations"); cits.IsArray() && len(cits.Array()) > 0 {
				t.Fatalf("foreign citation must not fabricate unreplayable anthropic citations: %s", body)
			}
		}
		if !hasLossyAudit(audits, "content[].citations") {
			t.Fatalf("expected lossy FieldAudit on content[].citations for foreign citation, got %+v", audits)
		}
	}
}

func verifyClientStreamCitation(t *testing.T, client, sse string, audits []canonical.FieldAuditEntry, fullText, citedSeg, primaryURL, extraURL string, wantExtra, fromAnthropic bool) {
	t.Helper()
	frames := parseSSEFrames(sse)
	switch client {
	case "openai_chat":
		var text strings.Builder
		var anns []gjson.Result
		for _, f := range frames {
			text.WriteString(f.Get("choices.0.delta.content").String())
			anns = append(anns, f.Get("choices.0.delta.annotations").Array()...)
		}
		if text.String() != fullText || len(anns) < 1 {
			t.Fatalf("chat stream text=%q anns=%d\n%s", text.String(), len(anns), sse)
		}
		uc := anns[0].Get("url_citation")
		s, e := int(uc.Get("start_index").Int()), int(uc.Get("end_index").Int())
		if uc.Get("url").String() != primaryURL || s != 4 || e != 14 || string([]rune(text.String())[s:e]) != citedSeg {
			t.Fatalf("chat stream citation = %s", uc.Raw)
		}
		if wantExtra && (len(anns) != 2 || anns[1].Get("url_citation.url").String() != extraURL) {
			t.Fatalf("chat stream dropped extra URL:\n%s", sse)
		}
	case "openai_responses", "xai_responses":
		var anns []gjson.Result
		var finalText string
		for _, f := range frames {
			if f.Get("type").String() == "response.output_text.annotation.added" {
				anns = append(anns, f.Get("annotation"))
			}
			if f.Get("type").String() == "response.completed" {
				finalText = f.Get("response.output.#(type==\"message\").content.0.text").String()
			}
		}
		if finalText != fullText || len(anns) < 1 {
			t.Fatalf("%s stream finalText=%q anns=%d\n%s", client, finalText, len(anns), sse)
		}
		s, e := int(anns[0].Get("start_index").Int()), int(anns[0].Get("end_index").Int())
		if anns[0].Get("url").String() != primaryURL || s != 4 || e != 14 || string([]rune(finalText)[s:e]) != citedSeg {
			t.Fatalf("%s stream annotation = %s", client, anns[0].Raw)
		}
		if wantExtra && (len(anns) != 2 || anns[1].Get("url").String() != extraURL) {
			t.Fatalf("%s stream dropped extra URL:\n%s", client, sse)
		}
	case "google_generate_content":
		last := frames[len(frames)-1]
		gm := last.Get("candidates.0.groundingMetadata")
		seg := gm.Get("groundingSupports.0.segment")
		if int(seg.Get("startIndex").Int()) != 13 || int(seg.Get("endIndex").Int()) != 37 || seg.Get("text").String() != citedSeg {
			t.Fatalf("gemini stream groundingMetadata = %s\n%s", gm.Raw, sse)
		}
		if wantExtra && len(gm.Get("groundingChunks").Array()) != 2 {
			t.Fatalf("gemini stream dropped extra groundingChunk: %s", gm.Raw)
		}
	case "google_interactions":
		var text strings.Builder
		var anns []gjson.Result
		for _, f := range frames {
			if f.Get("event_type").String() != "step.delta" {
				continue
			}
			d := f.Get("delta")
			switch d.Get("type").String() {
			case "text":
				text.WriteString(d.Get("text").String())
			case "text_annotation_delta":
				anns = append(anns, d.Get("annotations").Array()...)
			case "text_annotation":
				t.Fatalf("interactions stream emitted legacy delta.type=text_annotation instead of text_annotation_delta:\n%s", sse)
			}
		}
		if text.String() != fullText || len(anns) < 1 {
			t.Fatalf("interactions stream text=%q anns=%d\n%s", text.String(), len(anns), sse)
		}
		s, e := int(anns[0].Get("start_index").Int()), int(anns[0].Get("end_index").Int())
		if anns[0].Get("url").String() != primaryURL || s != 13 || e != 37 || fullText[s:e] != citedSeg {
			t.Fatalf("interactions stream annotation = %s", anns[0].Raw)
		}
		if wantExtra && (len(anns) != 2 || anns[1].Get("url").String() != extraURL) {
			t.Fatalf("interactions stream dropped extra URL:\n%s", sse)
		}
	case "anthropic_messages":
		var citDeltas []gjson.Result
		for _, f := range frames {
			if f.Get("type").String() == "content_block_delta" && f.Get("delta.type").String() == "citations_delta" {
				citDeltas = append(citDeltas, f.Get("delta.citation"))
			}
		}
		if fromAnthropic {
			if len(citDeltas) != 1 || citDeltas[0].Get("encrypted_index").String() != "EqQBCgIYAxIv" {
				t.Fatalf("same-format anthropic stream citation lost:\n%s", sse)
			}
			if len(audits) != 0 {
				t.Fatalf("unexpected lossy audit on native anthropic stream citation: %+v", audits)
			}
			return
		}
		if len(citDeltas) != 0 {
			t.Fatalf("foreign stream citation must not fabricate anthropic citations_delta:\n%s", sse)
		}
		if !hasLossyAudit(audits, "content[].citations") {
			t.Fatalf("expected stream lossy FieldAudit on content[].citations, got %+v", audits)
		}
	}
}

func hasLossyAudit(audits []canonical.FieldAuditEntry, wirePath string) bool {
	for _, a := range audits {
		if a.Kind == canonical.FieldAuditKindLossy && a.Direction == "response" && a.WirePath == wirePath {
			return true
		}
	}
	return false
}

func TestDocumentAndFileCitationsPreservedOrAudited(t *testing.T) {

	antRaw := json.RawMessage(`{"type":"char_location","cited_text":"quoted doc","document_index":0,"document_title":"Spec PDF","start_char_index":0,"end_char_index":10}`)
	makeAntDocResp := func() *canonical.Response {
		return &canonical.Response{
			ID: "msg_doc", Model: "claude-sonnet-4-5", StopReason: canonical.StopReasonEnd,
			Choices: []canonical.Choice{{Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{
				Type: "text", Text: "See Spec PDF.",
				Citations: []canonical.Citation{{Type: "char_location", Title: "Spec PDF", CitedText: "quoted doc", SourceProtocol: "anthropic", Raw: antRaw}},
			}}}}},
		}
	}
	for _, cl := range allCitationClients {
		t.Run("anthropic_char_location_to_"+cl.name, func(t *testing.T) {
			resp := makeAntDocResp()
			body, err := bindCitationClient(t, cl).EncodeResponse(resp)
			if err != nil {
				t.Fatal(err)
			}
			if cl.name == "anthropic_messages" {
				if got := gjson.GetBytes(body, "content.0.citations.0.type").String(); got != "char_location" {
					t.Fatalf("anthropic native char_location lost: %s", body)
				}
				if len(resp.FieldAudit) != 0 {
					t.Fatalf("unexpected audit on same-format char_location: %+v", resp.FieldAudit)
				}
			} else if len(resp.FieldAudit) == 0 || resp.FieldAudit[0].Kind != canonical.FieldAuditKindLossy {
				t.Fatalf("%s expected lossy FieldAudit for foreign char_location, got %+v", cl.name, resp.FieldAudit)
			}

			evts := []*canonical.StreamEvent{
				{Type: canonical.StreamEventStart, ResponseID: "msg_doc", Model: "claude-sonnet-4-5"},
				{Type: canonical.StreamEventDelta, Delta: &canonical.StreamDelta{Text: "See Spec PDF."}},
				{Type: canonical.StreamEventDelta, Citations: []canonical.Citation{{Type: "char_location", Title: "Spec PDF", CitedText: "quoted doc", SourceProtocol: "anthropic", Raw: antRaw}}},
				{Type: canonical.StreamEventDone, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonEnd}, FinishReason: "end_turn"},
			}
			sse, audits := encodeStreamEvents(t, bindCitationClient(t, cl).NewStreamEncoder(), evts)
			if cl.name == "anthropic_messages" {
				if !strings.Contains(sse, `"type":"char_location"`) || len(audits) != 0 {
					t.Fatalf("anthropic stream lost char_location or recorded audit (%+v):\n%s", audits, sse)
				}
			} else if len(audits) == 0 || audits[0].Kind != canonical.FieldAuditKindLossy {
				t.Fatalf("%s stream expected lossy FieldAudit for foreign char_location, got %+v", cl.name, audits)
			}
		})
	}

	fileRaw := json.RawMessage(`{"type":"file_citation","file_id":"file_abc","filename":"report.pdf","index":5}`)
	makeFileResp := func() *canonical.Response {
		return &canonical.Response{
			ID: "resp_file", Model: "gpt-4.1", StopReason: canonical.StopReasonEnd,
			Choices: []canonical.Choice{{Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{
				Type: "text", Text: "From report.",
				Citations: []canonical.Citation{{Type: "file_citation", Title: "report.pdf", SourceProtocol: "openairesponses", Raw: fileRaw}},
			}}}}},
		}
	}
	for _, cl := range allCitationClients {
		t.Run("openai_file_citation_to_"+cl.name, func(t *testing.T) {
			resp := makeFileResp()
			body, err := bindCitationClient(t, cl).EncodeResponse(resp)
			if err != nil {
				t.Fatal(err)
			}
			if cl.name == "openai_responses" {
				if got := gjson.GetBytes(body, "output.0.content.0.annotations.0.type").String(); got != "file_citation" {
					t.Fatalf("openai_responses lost file_citation: %s", body)
				}
				if len(resp.FieldAudit) != 0 {
					t.Fatalf("unexpected audit on same-format file_citation: %+v", resp.FieldAudit)
				}
			} else if len(resp.FieldAudit) == 0 || resp.FieldAudit[0].Kind != canonical.FieldAuditKindLossy {
				t.Fatalf("%s expected lossy FieldAudit for file_citation, got %+v (body=%s)", cl.name, resp.FieldAudit, body)
			}

			evts := []*canonical.StreamEvent{
				{Type: canonical.StreamEventStart, ResponseID: "resp_file", Model: "gpt-4.1"},
				{Type: canonical.StreamEventDelta, Delta: &canonical.StreamDelta{Text: "From report."}},
				{Type: canonical.StreamEventDelta, Citations: []canonical.Citation{{Type: "file_citation", Title: "report.pdf", SourceProtocol: "openairesponses", Raw: fileRaw}}},
				{Type: canonical.StreamEventDone, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonEnd}, FinishReason: "stop"},
			}
			sse, audits := encodeStreamEvents(t, bindCitationClient(t, cl).NewStreamEncoder(), evts)
			if cl.name == "openai_responses" {
				if !strings.Contains(sse, `"type":"file_citation"`) || len(audits) != 0 {
					t.Fatalf("openai_responses stream lost file_citation or recorded audit (%+v):\n%s", audits, sse)
				}
			} else if len(audits) == 0 || audits[0].Kind != canonical.FieldAuditKindLossy {
				t.Fatalf("%s stream expected lossy FieldAudit for file_citation, got %+v", cl.name, audits)
			}
		})
	}
}
