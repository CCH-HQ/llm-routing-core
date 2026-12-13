// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

var usageNumberSpellings = []string{
	"0", "-0", "7", "-5", "1.0", "-0.0", "1e3", "1E3", "1E+3", "7.5",
	"9223372036854775807", "9223372036854775808", "-9223372036854775808", "2147483648",
	"123456789012345678901234567890", "null", `"7"`, "true",
}

const (
	usageSlot  = "§USAGE§"
	numberSlot = "§N§"
)

type usageNumberTemplate struct {
	base   string
	usages []string
}

var usageNumberTemplates = map[string][]usageNumberTemplate{
	"anthropic": {
		{
			base: `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":` + usageSlot + `}`,
			usages: []string{
				`{"input_tokens":§N§,"output_tokens":3}`,
				`{"input_tokens":1,"output_tokens":§N§}`,
				`{"input_tokens":1,"output_tokens":3,"total_tokens":§N§}`,
				`{"input_tokens":1,"cache_creation_input_tokens":§N§}`,
				`{"input_tokens":1,"cache_read_input_tokens":§N§}`,
				`{"input_tokens":1,"cache_creation":{"ephemeral_5m_input_tokens":§N§,"ephemeral_1h_input_tokens":4}}`,
				`{"input_tokens":1,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":§N§}}`,
				`{"input_tokens":1,"server_tool_use":{"web_search_requests":§N§}}`,
				`{"input_tokens":1,"server_tool_use":{"web_fetch_requests":§N§}}`,
			},
		},
		{
			base: `{"id":"msg_1","content":[{"type":"text","text":"hi"}],"Usage":` + usageSlot + `}`,
			usages: []string{
				`{"INPUT_TOKENS":§N§,"Output_Tokens":3}`,
				`{"Cache_Creation":{"EPHEMERAL_1H_INPUT_TOKENS":§N§},"Server_Tool_Use":{"Web_Search_Requests":2}}`,
			},
		},
	},
	"openaicompat": {
		{
			base: `{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":` + usageSlot + `}`,
			usages: []string{
				`{"prompt_tokens":§N§,"completion_tokens":2,"total_tokens":3}`,
				`{"prompt_tokens":1,"completion_tokens":§N§,"total_tokens":3}`,
				`{"prompt_tokens":1,"completion_tokens":2,"total_tokens":§N§}`,
				`{"prompt_tokens":1,"prompt_tokens_details":{"cached_tokens":§N§}}`,
				`{"prompt_tokens":1,"prompt_tokens_details":{"audio_tokens":§N§}}`,
				`{"prompt_tokens":1,"prompt_tokens_details":{"image_tokens":§N§}}`,
				`{"completion_tokens":1,"completion_tokens_details":{"reasoning_tokens":§N§}}`,
				`{"completion_tokens":1,"completion_tokens_details":{"audio_tokens":§N§}}`,
			},
		},
		{
			base: `{"id":"c1","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"USAGE":` + usageSlot + `}`,
			usages: []string{
				`{"Prompt_Tokens":§N§,"COMPLETION_TOKENS":2}`,
				`{"Prompt_Tokens_Details":{"CACHED_TOKENS":§N§}}`,
			},
		},
	},
	"openairesponses": {
		{
			base: `{"id":"resp_1","object":"response","status":"completed","model":"m","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],"usage":` + usageSlot + `}`,
			usages: []string{
				`{"input_tokens":§N§,"output_tokens":2,"total_tokens":3}`,
				`{"input_tokens":1,"output_tokens":§N§,"total_tokens":3}`,
				`{"input_tokens":1,"output_tokens":2,"total_tokens":§N§}`,
				`{"input_tokens":1,"input_tokens_details":{"cached_tokens":§N§}}`,
				`{"input_tokens":1,"input_tokens_details":{"image_tokens":§N§}}`,
				`{"input_tokens":1,"input_tokens_details":{"audio_tokens":§N§}}`,
				`{"output_tokens":1,"output_tokens_details":{"reasoning_tokens":§N§}}`,
				`{"output_tokens":1,"output_tokens_details":{"audio_tokens":§N§}}`,
			},
		},
		{
			base: `{"id":"resp_1","status":"completed","output":[],"Usage":` + usageSlot + `}`,
			usages: []string{
				`{"INPUT_TOKENS":§N§,"Output_Tokens":2}`,
				`{"Output_Tokens_Details":{"REASONING_TOKENS":§N§}}`,
			},
		},
	},
	"gemini": {
		{
			base: `{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":` + usageSlot + `,"modelVersion":"g"}`,
			usages: []string{
				`{"promptTokenCount":§N§,"candidatesTokenCount":2,"totalTokenCount":3}`,
				`{"promptTokenCount":1,"candidatesTokenCount":§N§}`,
				`{"promptTokenCount":1,"totalTokenCount":§N§}`,
				`{"promptTokenCount":1,"cachedContentTokenCount":§N§}`,
				`{"promptTokenCount":1,"thoughtsTokenCount":§N§}`,
				`{"promptTokenCount":1,"toolUsePromptTokenCount":§N§}`,
				`{"promptTokenCount":1,"promptTokensDetails":[{"modality":"IMAGE","tokenCount":§N§}]}`,
				`{"promptTokenCount":1,"cacheTokensDetails":[{"modality":"AUDIO","tokenCount":§N§}]}`,
				`{"promptTokenCount":1,"candidatesTokensDetails":[{"modality":"IMAGE","tokenCount":§N§}]}`,
			},
		},
		{
			base: `{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]}}],"UsageMetadata":` + usageSlot + `}`,
			usages: []string{
				`{"PROMPTTOKENCOUNT":§N§,"CandidatesTokenCount":2}`,
				`{"PromptTokensDetails":[{"MODALITY":"IMAGE","TOKENCOUNT":§N§}]}`,
			},
		},
	},
}

func TestResponseFactsUsageNumberSpellingsMatchDecode(t *testing.T) {
	registry := NewRegistry()
	for name, templates := range usageNumberTemplates {
		adapter, ok := registry.Get(name)
		if !ok {
			t.Fatalf("missing adapter %s", name)
		}
		for _, tmpl := range templates {
			if strings.Count(tmpl.base, usageSlot) != 1 {
				t.Fatalf("%s: template must hold exactly one usage slot: %s", name, tmpl.base)
			}
			for _, usage := range tmpl.usages {
				if strings.Count(usage, numberSlot) != 1 {
					t.Fatalf("%s: usage template must hold exactly one number slot: %s", name, usage)
				}
				for _, number := range usageNumberSpellings {
					body := strings.Replace(strings.Replace(tmpl.base, usageSlot, usage, 1), numberSlot, number, 1)
					handled, diff := protocoltest.CompareResponseFacts(adapter, []byte(body), http.Header{})
					if diff != "" {
						t.Errorf("%s: %s", name, diff)
						continue
					}
					if !handled {
						t.Errorf("%s: facts reader declined a readable response without duplicate keys: %s", name, body)
					}
				}
			}
		}
	}
}
