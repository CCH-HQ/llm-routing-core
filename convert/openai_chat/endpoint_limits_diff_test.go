// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

func TestFitsEndpoint_DifferentialEquivalence(t *testing.T) {
	endpoints := make([]string, 0, len(narrowerChatEndpoints)+4)
	endpoints = append(endpoints, "", "openai.conversation.chat_completions.create", infiniaiChatEndpoint, qianfanChatEndpoint)
	for ep := range narrowerChatEndpoints {
		endpoints = append(endpoints, ep)
	}

	largeB64 := string(bytes.Repeat([]byte("A"), 256<<10))

	cases := []struct {
		name string
		body string
	}{
		{name: "empty", body: ``},
		{name: "malformed_open", body: `{"model":"gpt-4o","messages":[`},
		{name: "malformed_garbage", body: `not json at all`},
		{name: "array_root", body: `[1,2,3]`},
		{name: "null_root", body: `null`},
		{name: "minimal_valid", body: `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`},
		{name: "all_common_fields", body: `{"model":"gpt-4o","stream":true,"max_tokens":1024,"max_completion_tokens":2048,"n":2,"stop":["\n","END"],"temperature":0.7,"top_p":0.9,"seed":42,"service_tier":"auto","store":true,"metadata":{"k":"v"},"parallel_tool_calls":false,"reasoning_effort":"high","frequency_penalty":0.1,"presence_penalty":0.2,"logit_bias":{"1":2},"logprobs":true,"top_logprobs":5,"user":"u1","verbosity":"low","messages":[{"role":"developer","content":"sys"},{"role":"user","content":"hi"}]}`},
		{name: "null_fields", body: `{"model":"gpt-4o","n":null,"stop":null,"tools":null,"tool_choice":null,"parallel_tool_calls":null,"max_tokens":null,"max_completion_tokens":null,"response_format":null,"audio":null,"modalities":null,"prediction":null,"stream_options":null,"reasoning_effort":null,"web_search_options":null,"messages":[{"role":"user","content":"hi"}]}`},
		{name: "tools_and_choices_auto", body: `{"model":"gpt-4o","tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object"},"strict":true}}],"tool_choice":"auto","parallel_tool_calls":true,"messages":[{"role":"user","content":"hi"}]}`},
		{name: "tools_and_choices_required", body: `{"model":"gpt-4o","tools":[{"type":"function","function":{"name":"f"}}],"tool_choice":"required","messages":[{"role":"user","content":"hi"}]}`},
		{name: "tools_and_choices_object", body: `{"model":"gpt-4o","tools":[{"type":"function","function":{"name":"f"}}],"tool_choice":{"type":"function","function":{"name":"f"}},"messages":[{"role":"user","content":"hi"}]}`},
		{name: "tools_custom", body: `{"model":"gpt-4o","tools":[{"type":"custom","custom":{"name":"c"}}],"messages":[{"role":"user","content":"hi"}]}`},
		{name: "response_format_json_schema", body: `{"model":"gpt-4o","response_format":{"type":"json_schema","json_schema":{"name":"s","schema":{"type":"object"}}},"messages":[{"role":"user","content":"hi"}]}`},
		{name: "response_format_json_object", body: `{"model":"gpt-4o","response_format":{"type":"json_object"},"messages":[{"role":"user","content":"hi"}]}`},
		{name: "audio_and_modalities", body: `{"model":"gpt-4o","modalities":["text","audio"],"audio":{"voice":"alloy","format":"wav"},"messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"abc","format":"wav"}}]}]}`},
		{name: "prediction_and_web_search", body: `{"model":"gpt-4o","prediction":{"type":"content","content":"hi"},"web_search_options":{"search_context_size":"low"},"messages":[{"role":"user","content":"hi"}]}`},
		{name: "image_data_jpeg", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,` + largeB64 + `","detail":"high"}}]}]}`},
		{name: "image_data_webp", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/webp;base64,` + largeB64 + `"}}]}]}`},
		{name: "image_data_gif", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/gif;base64,` + largeB64 + `"}}]}]}`},
		{name: "image_data_bmp", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/bmp;base64,` + largeB64 + `"}}]}]}`},
		{name: "image_data_svg", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/svg+xml;base64,PHN2Zz48L3N2Zz4="}}]}]}`},
		{name: "image_https_url", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/pic.png"}}]}]}`},
		{name: "image_string_shorthand", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":"https://example.com/pic.png"}]}]}`},
		{name: "image_file_part", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"file","file":{"file_data":"data:application/pdf;base64,AAAA","filename":"doc.pdf"}}]}]}`},
		{name: "video_url_part", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"video_url","video_url":{"url":"https://example.com/v.mp4"}}]}]}`},
		{name: "escaped_keys", body: `{"model":"gpt-4o","\u006d\u0065\u0073\u0073\u0061\u0067\u0065\u0073":[{"role":"developer","content":"sys"},{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/bmp;base64,AAAA"}}]}],"tool\u005fchoice":"required","parallel\u005ftool\u005fcalls":false}`},
		{name: "escaped_url", body: `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image\/bmp;base64,AAAA"}}]}]}`},
		{name: "assistant_tool_calls_and_tool_msg", body: `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"}}]},{"role":"tool","tool_call_id":"c1","content":[{"type":"text","text":"ok"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`},
		{name: "thinking_and_reasoning", body: `{"model":"gpt-4o","thinking":{"type":"enabled","budget_tokens":1024},"enable_thinking":true,"thinking_budget":1024,"reasoning":{"effort":"high"},"messages":[{"role":"user","content":"hi"}]}`},
		{name: "qianfan_stop_and_roles", body: `{"model":"ernie","stop":["a","b","c","d","e"],"n":3,"max_tokens":100,"messages":[{"role":"system","content":"s1"},{"role":"user","content":"u1"},{"role":"system","content":"s2"}]}`},
		{name: "infiniai_extra_fields", body: `{"model":"qwen","stream_options":{"include_usage":true,"continuous_usage_stats":true},"seed":1,"logprobs":true,"top_logprobs":2,"messages":[{"role":"user","content":"hi"}]}`},
		{name: "whitespace_and_newlines", body: "\n\t { \n \"model\" : \"gpt-4o\" , \"n\" : 2 , \"messages\" : [ { \"role\" : \"user\" , \"content\" : [ { \"type\" : \"image_url\" , \"image_url\" : { \"url\" : \"data:image/jpeg;base64,AAAA\" } } ] } ] } \n"},
	}

	// Deterministic randomized payloads covering combinations of features.
	rng := rand.New(rand.NewSource(20261224))
	roles := []string{"system", "developer", "user", "assistant", "tool"}
	urls := []string{
		"data:image/jpeg;base64,AAAA",
		"data:image/png;base64,AAAA",
		"data:image/webp;base64,AAAA",
		"data:image/gif;base64,AAAA",
		"data:image/bmp;base64,AAAA",
		"https://example.com/a.jpg",
		"http://example.com/a.jpg",
	}
	for i := range 100 {
		m := map[string]any{
			"model": "test-model",
		}
		if rng.Intn(2) == 0 {
			m["n"] = rng.Intn(4)
		}
		if rng.Intn(2) == 0 {
			m["parallel_tool_calls"] = rng.Intn(2) == 0
		}
		if rng.Intn(3) == 0 {
			m["reasoning_effort"] = []string{"none", "low", "medium", "high", "xhigh", "max"}[rng.Intn(6)]
		}
		if rng.Intn(3) == 0 {
			m["stop"] = []string{"a", "b", "c", "d", "e"}[:rng.Intn(6)]
		}
		if rng.Intn(3) == 0 {
			m["tool_choice"] = []any{"auto", "none", "required", map[string]any{"type": "function", "function": map[string]any{"name": "f"}}}[rng.Intn(4)]
		}
		if rng.Intn(3) == 0 {
			m["tools"] = []any{map[string]any{"type": "function", "function": map[string]any{"name": "f", "strict": rng.Intn(2) == 0}}}
		}
		if rng.Intn(4) == 0 {
			m["response_format"] = map[string]any{"type": []string{"text", "json_object", "json_schema"}[rng.Intn(3)]}
		}
		if rng.Intn(4) == 0 {
			m["service_tier"] = "flex"
		}
		if rng.Intn(4) == 0 {
			m["store"] = true
		}
		if rng.Intn(4) == 0 {
			m["max_completion_tokens"] = 512
		}
		if rng.Intn(4) == 0 {
			m["logprobs"] = true
			m["top_logprobs"] = 3
		}
		if rng.Intn(4) == 0 {
			m["seed"] = 99
		}
		numMsgs := 1 + rng.Intn(3)
		msgs := make([]any, 0, numMsgs)
		for range numMsgs {
			role := roles[rng.Intn(len(roles))]
			if rng.Intn(2) == 0 {
				msgs = append(msgs, map[string]any{"role": role, "content": "hello"})
			} else {
				parts := []any{
					map[string]any{"type": "text", "text": "hi"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": urls[rng.Intn(len(urls))]}},
				}
				if rng.Intn(5) == 0 {
					parts = append(parts, map[string]any{"type": "input_audio", "input_audio": map[string]any{"data": "AA", "format": "wav"}})
				}
				msgs = append(msgs, map[string]any{"role": role, "content": parts})
			}
		}
		m["messages"] = msgs
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		cases = append(cases, struct {
			name string
			body string
		}{name: "rand_" + string(rune('0'+i/10)) + string(rune('0'+i%10)), body: string(raw)})
	}

	for _, tc := range cases {
		raw := []byte(tc.body)
		doc, docErr := jsondoc.New(raw)
		docOK := docErr == nil
		for _, ep := range endpoints {
			want := fitsEndpointGJSON(ep, gjson.ParseBytes(raw))
			gotFast := fitsEndpointBytesFast(ep, raw)
			if gotFast != want {
				t.Fatalf("case %s endpoint %q: fitsEndpointBytesFast=%v, want %v\nbody=%s", tc.name, ep, gotFast, want, truncateBody(tc.body))
			}
			if docOK {
				gotDoc := FitsEndpointDoc(ep, doc)
				if gotDoc != want {
					t.Fatalf("case %s endpoint %q: FitsEndpointDoc=%v, want %v\nbody=%s", tc.name, ep, gotDoc, want, truncateBody(tc.body))
				}
			}
		}
	}
}

func truncateBody(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}
