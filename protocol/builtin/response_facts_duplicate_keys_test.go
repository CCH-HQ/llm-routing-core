// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"net/http"
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestPropertyResponseFactsWithDuplicateKeysMatchDecode(t *testing.T) {
	registry := NewRegistry()
	declined, runs := 0, 0
	rapid.Check(t, func(rt *rapid.T) {
		format := rapid.SampledFrom(protocoltest.ResponseFormats()).Draw(rt, "format")
		adapter, ok := registry.Get(format.Adapter)
		if !ok {
			rt.Fatalf("missing adapter %s", format.Adapter)
		}
		body := protocoltest.InjectDuplicateKey(rt, "dup", format.Generate(rt))
		handled, diff := protocoltest.CompareResponseFacts(adapter, body, nil)
		if diff != "" {
			rt.Fatal(diff)
		}
		runs++
		if !handled {
			declined++
		}
	})
	t.Logf("response: %d of %d generated duplicate-key bodies declined", declined, runs)
	if runs > 0 && declined == 0 {
		t.Fatalf("no generated duplicate-key response was declined (%d runs): the branch exercised nothing", runs)
	}
}

func TestResponseFactsDeclineDuplicateKeys(t *testing.T) {
	registry := NewRegistry()
	cases := map[string][]struct{ name, body string }{
		"anthropic": {
			{"model_wrong_type_first", `{"id":"msg_1","type":"message","role":"assistant","model":5,"model":"m","content":[{"type":"text","text":"x"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":2}}`},
			{"usage_input_wrong_type_first", `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"x"}],"stop_reason":"end_turn","usage":{"input_tokens":"1","input_tokens":1,"output_tokens":2}}`},
			{"usage_object_merge", `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"x"}],"stop_reason":"end_turn","usage":{"input_tokens":7},"usage":{"output_tokens":2}}`},
		},
		"openaicompat": {
			{"model_wrong_type_first", `{"id":"c1","object":"chat.completion","model":5,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`},
		},
		"openairesponses": {
			{"model_wrong_type_first", `{"id":"r1","object":"response","status":"completed","model":5,"model":"m","output":[],"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`},
		},
		"gemini": {
			{"model_version_wrong_type_first", `{"candidates":[{"content":{"role":"model","parts":[{"text":"x"}]},"finishReason":"STOP"}],"modelVersion":5,"modelVersion":"m","usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3}}`},
			{"usage_metadata_object_merge", `{"candidates":[{"content":{"role":"model","parts":[{"text":"x"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":9},"usageMetadata":{"candidatesTokenCount":2}}`},
		},
	}
	for name, list := range cases {
		adapter, ok := registry.Get(name)
		if !ok {
			t.Fatalf("missing adapter %s", name)
		}
		reader := adapter.(protocol.ResponseFactsReader)
		for _, c := range list {
			t.Run(name+"/"+c.name, func(t *testing.T) {
				resp, handled, err := reader.ReadResponseFacts([]byte(c.body), http.Header{})
				if handled || resp != nil || err != nil {
					t.Fatalf("handled=%v resp=%v err=%v, want fallback to DecodeResponse", handled, resp != nil, err)
				}
			})
		}
	}
}
