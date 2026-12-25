// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/jsondoc"
)

func TestFitsEndpoint_DifferentialEquivalence(t *testing.T) {
	endpoints := make([]string, 0, len(narrowerEndpoints)+2)
	endpoints = append(endpoints, "", "anthropic.conversation.anthropic_messages.create")
	for ep := range narrowerEndpoints {
		endpoints = append(endpoints, ep)
	}

	largeB64 := string(bytes.Repeat([]byte("A"), 256<<10))

	cases := []struct {
		name string
		body string
	}{
		{name: "empty", body: ``},
		{name: "malformed", body: `{"model":"claude","messages":[`},
		{name: "array_root", body: `[1,2,3]`},
		{name: "null_root", body: `null`},
		{name: "minimal_valid", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"messages":[{"role":"user","content":"hi"}]}`},
		{name: "vertex_valid", body: `{"anthropic_version":"vertex-2023-10-16","max_tokens":1024,"messages":[{"role":"user","content":"hi"}]}`},
		{name: "vertex_count_tokens_valid", body: `{"anthropic_version":"vertex-2023-10-16","model":"claude-sonnet-4-20250514","messages":[{"role":"user","content":"hi"}]}`},
		{name: "vertex_count_tokens_at_model", body: `{"anthropic_version":"vertex-2023-10-16","model":"claude-sonnet-4@20250514","messages":[{"role":"user","content":"hi"}]}`},
		{name: "image_base64_jpeg", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"messages":[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"` + largeB64 + `"}}]}]}`},
		{name: "image_base64_bmp", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/bmp","data":"AAAA"}}]}]}`},
		{name: "image_url_https", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/pic.png"}}]}]}`},
		{name: "image_file_id", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"file","file_id":"file_123"}}]}]}`},
		{name: "document_pdf", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"AAAA"},"citations":{"enabled":true}}]}]}`},
		{name: "tool_result_nested_image", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"image","source":{"type":"base64","media_type":"image/webp","data":"` + largeB64 + `"}}]}]}]}`},
		{name: "tool_result_nested_url", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":[{"type":"image","source":{"type":"url","url":"https://example.com/a.jpg"}}]}]}]}`},
		{name: "tools_custom_and_server", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"tools":[{"name":"f","input_schema":{"type":"object"},"strict":true,"defer_loading":true,"cache_control":{"type":"ephemeral"}},{"type":"web_search_20250305","name":"web_search"}],"tool_choice":{"type":"any","disable_parallel_tool_use":true},"messages":[{"role":"user","content":"hi"}]}`},
		{name: "top_level_features", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"service_tier":"auto","speed":"fast","inference_geo":"us","container":"c1","mcp_servers":[{"type":"url","url":"https://mcp.example","name":"m"}],"context_management":{"edits":[]},"thinking":{"type":"adaptive"},"output_config":{"effort":"high","format":{"type":"json_schema","schema":{}}},"metadata":{"user_id":"u1"},"system":[{"type":"text","text":"sys","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"hi"}]}`},
		{name: "escaped_keys", body: `{"\u006d\u006f\u0064\u0065\u006c":"claude","max_tokens":1024,"\u006d\u0065\u0073\u0073\u0061\u0067\u0065\u0073":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https:\/\/example.com\/a.png"}}]}]}`},
		{name: "null_fields", body: `{"model":null,"anthropic_version":null,"service_tier":null,"tools":null,"tool_choice":null,"thinking":null,"output_config":null,"messages":[{"role":"user","content":"hi"}]}`},
		{name: "thinking_blocks", body: `{"model":"claude-sonnet-4-20250514","max_tokens":1024,"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"hmm","signature":"sig"},{"type":"redacted_thinking","data":"abc"},{"type":"server_tool_use","id":"s1","name":"web_search","input":{}}]}]}`},
	}

	rng := rand.New(rand.NewSource(20261225))
	mediaTypes := []string{"image/jpeg", "image/png", "image/webp", "image/gif", "image/bmp"}
	for i := range 80 {
		m := map[string]any{
			"max_tokens": 1024,
		}
		if rng.Intn(3) != 0 {
			m["model"] = "claude-sonnet-4-20250514"
		}
		if rng.Intn(3) == 0 {
			m["anthropic_version"] = "vertex-2023-10-16"
		}
		if rng.Intn(4) == 0 {
			m["service_tier"] = "auto"
		}
		if rng.Intn(4) == 0 {
			m["thinking"] = map[string]any{"type": []string{"enabled", "disabled", "adaptive"}[rng.Intn(3)], "budget_tokens": 1024}
		}
		if rng.Intn(4) == 0 {
			m["output_config"] = map[string]any{"effort": []string{"low", "medium", "high", "max"}[rng.Intn(4)]}
		}
		if rng.Intn(4) == 0 {
			m["tool_choice"] = map[string]any{"type": []string{"auto", "any", "none", "tool"}[rng.Intn(4)]}
		}
		if rng.Intn(4) == 0 {
			m["tools"] = []any{map[string]any{"name": "t", "input_schema": map[string]any{"type": "object"}, "strict": rng.Intn(2) == 0}}
		}
		var content any = "hello"
		if rng.Intn(2) == 0 {
			blocks := []any{map[string]any{"type": "text", "text": "look"}}
			if rng.Intn(2) == 0 {
				blocks = append(blocks, map[string]any{
					"type": "image",
					"source": map[string]any{
						"type":       "base64",
						"media_type": mediaTypes[rng.Intn(len(mediaTypes))],
						"data":       "AAAA",
					},
				})
			} else {
				blocks = append(blocks, map[string]any{
					"type": "image",
					"source": map[string]any{
						"type": "url",
						"url":  "https://example.com/pic.png",
					},
				})
			}
			content = blocks
		}
		m["messages"] = []any{map[string]any{"role": "user", "content": content}}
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
			var gotFast bool
			if l := narrowerEndpoints[ep]; l == nil {
				gotFast = true
			} else {
				gotFast = fitsEndpointBytesFast(ep, l, raw)
			}
			if gotFast != want {
				t.Fatalf("case %s endpoint %q: fitsEndpointBytesFast=%v, want %v\nbody=%s", tc.name, ep, gotFast, want, truncateAnthropicBody(tc.body))
			}
			if docOK {
				gotDoc := FitsEndpointDoc(ep, doc)
				if gotDoc != want {
					t.Fatalf("case %s endpoint %q: FitsEndpointDoc=%v, want %v\nbody=%s", tc.name, ep, gotDoc, want, truncateAnthropicBody(tc.body))
				}
			}
		}
	}
}

func truncateAnthropicBody(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}
