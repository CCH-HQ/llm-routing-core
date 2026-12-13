package protocol

import (
	"encoding/json"
	"testing"

	"github.com/bytedance/sonic"
)

func detectBodyWireHintSonicBaseline(body []byte) bodyWireHint {
	hint := bodyWireHint{Facts: map[string]string{}}
	if len(body) == 0 {
		return hint
	}
	var probe map[string]json.RawMessage
	if sonic.Unmarshal(body, &probe) != nil {
		hint.Evidence = []DetectionEvidence{{Source: "body", Kind: "invalid_json", Score: 0.1}}
		return hint
	}
	if rawModel, ok := probe["model"]; ok {
		var model string
		if sonic.Unmarshal(rawModel, &model) == nil {
			hint.Facts["request.model.name"] = model
		}
	}
	hasAnyKey := func(keys ...string) bool {
		for _, key := range keys {
			if _, ok := probe[key]; ok {
				return true
			}
		}
		return false
	}
	if _, hasInput := probe["input"]; hasInput {
		if hasAnyKey("encoding_format", "dimensions") {
			return strongBodyWireHint(hint.Facts, "openai_compatible", "embedding", "input+embedding_params", 10)
		}
		return strongBodyWireHint(hint.Facts, "openai_responses", "conversation", "input", 10)
	}
	if _, hasContents := probe["contents"]; hasContents {
		return strongBodyWireHint(hint.Facts, "google_gemini", "conversation", "contents", 10)
	}
	if _, hasPrompt := probe["prompt"]; hasPrompt {
		if hasAnyKey("duration_seconds", "duration", "resolution", "fps", "aspect_ratio") {
			return strongBodyWireHint(hint.Facts, "openai_compatible", "video", "prompt+video_params", 9)
		}
		if hasAnyKey("size", "quality", "style", "n", "background", "moderation", "output_format", "output_compression") {
			return strongBodyWireHint(hint.Facts, "openai_compatible", "image", "prompt+image_params", 9)
		}
	}
	_, hasMessages := probe["messages"]
	_, hasSystem := probe["system"]
	hasOpenAIMarkers := hasAnyKey("response_format", "max_completion_tokens", "tool_calls", "logprobs", "top_logprobs", "reasoning_effort", "service_tier", "prompt_cache_key", "prompt_cache_retention")
	if hasMessages && hasSystem && !hasOpenAIMarkers {
		return strongBodyWireHint(hint.Facts, "anthropic_messages", "conversation", "messages+anthropic_system", 9)
	}
	if hasMessages {
		if hasOpenAIMarkers {
			return strongBodyWireHint(hint.Facts, "openai_compatible", "conversation", "messages+openai_chat", 9)
		}
		hint.Weak = true
		hint.Score = 0.5
		hint.Evidence = []DetectionEvidence{{Source: "body", Kind: "weak_single_field", Detail: "messages", Score: 0.5}}
	}
	return hint
}

func BenchmarkDetectorBodyProfile(b *testing.B) {

	body := []byte(`{
		"model":"claude-3-5-sonnet-20241022",
		"stream":true,
		"max_tokens":2048,
		"temperature":0.7,
		"top_p":0.95,
		"system":"You are a helpful assistant.",
		"messages":[
			{"role":"user","content":"Please describe the system architecture."},
			{"role":"assistant","content":"Sure. The architecture consists of..."},
			{"role":"user","content":"What about scalability?"}
		],
		"metadata":{"user_id":"user-bench-001"},
		"tools":[
			{"name":"search","description":"web search","input_schema":{"type":"object"}},
			{"name":"calc","description":"calculator","input_schema":{"type":"object"}}
		]
	}`)

	b.Run("gjson_currentImpl", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			hint := detectBodyWireHint(body)
			if !hint.Strong || hint.RequestFormat != "anthropic_messages" {
				b.Fatalf("unexpected detection result: %+v", hint)
			}
		}
	})

	b.Run("sonic_baseline_unmarshal", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			hint := detectBodyWireHintSonicBaseline(body)
			if !hint.Strong || hint.RequestFormat != "anthropic_messages" {
				b.Fatalf("unexpected detection result: %+v", hint)
			}
		}
	})
}

func TestDetectBodyWireHintEquivalentToSonicBaseline(t *testing.T) {
	bodies := []struct {
		name string
		body string
	}{
		{"anthropic_messages_system", `{"model":"claude-3-5","messages":[{"role":"user","content":"hi"}],"system":"yo","max_tokens":256}`},
		{"openai_chat_with_marker", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"response_format":{"type":"json"}}`},
		{"openai_responses", `{"model":"gpt-5","input":"hi"}`},
		{"embedding", `{"model":"text-embedding-3","input":"hi","encoding_format":"float"}`},
		{"gemini_contents", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{"image_generate", `{"prompt":"a cat","size":"1024x1024"}`},
		{"video_generate", `{"prompt":"a movie","duration_seconds":5}`},
		{"weak_messages_only", `{"model":"x","messages":[{"role":"user","content":"hi"}]}`},
		{"empty_body", ``},
		{"invalid_json", `{not json`},
		{"unknown_shape", `{"foo":"bar"}`},
	}
	for _, b := range bodies {
		t.Run(b.name, func(t *testing.T) {
			got := detectBodyWireHint([]byte(b.body))
			want := detectBodyWireHintSonicBaseline([]byte(b.body))
			if got.RequestFormat != want.RequestFormat || got.EndpointType != want.EndpointType ||
				got.Score != want.Score || got.Strong != want.Strong || got.Weak != want.Weak {
				t.Errorf("hint mismatch:\n  gjson=%+v\n  sonic=%+v", got, want)
			}
			if got.Facts["request.model.name"] != want.Facts["request.model.name"] {
				t.Errorf("facts model mismatch: gjson=%q sonic=%q",
					got.Facts["request.model.name"], want.Facts["request.model.name"])
			}
		})
	}
}
