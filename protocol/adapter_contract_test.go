package protocol_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestAdaptersEncodeRequestPreservesExplicitPresentEmptyValues(t *testing.T) {
	tests := []struct {
		name    string
		adapter protocol.Adapter
		headers http.Header
		body    []byte
		assert  func(t *testing.T, encoded []byte)
	}{
		{
			name:    "openai responses preserves false zero empty objects and arrays",
			adapter: openairesponses.NewAdapter(),
			body: []byte(`{
				"model":"gpt-5",
				"input":"",
				"instructions":"",
				"stream":false,
				"max_output_tokens":0,
				"metadata":{},
				"conversation":{"id":""},
				"prompt_cache_key":"",
				"previous_response_id":"",
				"prompt_cache_retention":"",
				"service_tier":"",
				"tools":[],
				"reasoning":{"effort":"","summary":""},
				"text":{"format":{}}
			}`),
			assert: func(t *testing.T, encoded []byte) {
				t.Helper()
				obj := decodeObjectForPresenceTest(t, encoded)
				assertJSONPathValueForPresenceTest(t, obj, []string{"stream"}, false)
				assertJSONPathValueForPresenceTest(t, obj, []string{"max_output_tokens"}, float64(0))
				assertJSONPathValueForPresenceTest(t, obj, []string{"instructions"}, "")
				assertJSONPathKindForPresenceTest(t, obj, []string{"metadata"}, "object")
				assertJSONPathValueForPresenceTest(t, obj, []string{"conversation", "id"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"prompt_cache_key"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"previous_response_id"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"prompt_cache_retention"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"service_tier"}, "")
				assertJSONPathKindForPresenceTest(t, obj, []string{"tools"}, "array")
				assertJSONPathValueForPresenceTest(t, obj, []string{"reasoning", "effort"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"reasoning", "summary"}, "")
				assertJSONPathKindForPresenceTest(t, obj, []string{"text", "format"}, "object")
			},
		},
		{
			name:    "openai compatible preserves stream false zero stop tools response format and null message content",
			adapter: openaicompat.NewAdapter(),
			body: []byte(`{
				"model":"gpt-4o",
				"messages":[{"role":"assistant","content":null,"tool_calls":[]}],
				"stream":false,
				"max_tokens":0,
				"stop":[],
				"tools":[],
				"metadata":{},
				"prompt_cache_key":"",
				"prompt_cache_retention":"",
				"service_tier":"",
				"response_format":{}
			}`),
			assert: func(t *testing.T, encoded []byte) {
				t.Helper()
				obj := decodeObjectForPresenceTest(t, encoded)
				assertJSONPathValueForPresenceTest(t, obj, []string{"stream"}, false)
				assertJSONPathValueForPresenceTest(t, obj, []string{"max_tokens"}, float64(0))
				assertJSONPathKindForPresenceTest(t, obj, []string{"stop"}, "array")
				assertJSONPathKindForPresenceTest(t, obj, []string{"tools"}, "array")
				assertJSONPathKindForPresenceTest(t, obj, []string{"metadata"}, "object")
				assertJSONPathValueForPresenceTest(t, obj, []string{"prompt_cache_key"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"prompt_cache_retention"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"service_tier"}, "")
				assertJSONPathKindForPresenceTest(t, obj, []string{"response_format"}, "object")
				messages, ok := obj["messages"].([]any)
				if !ok || len(messages) != 1 {
					t.Fatalf("messages = %#v, want one explicitly empty assistant message", obj["messages"])
				}
				message, ok := messages[0].(map[string]any)
				if !ok {
					t.Fatalf("messages[0] = %#v, want object", messages[0])
				}
				if _, ok := message["content"]; !ok || message["content"] != nil {
					t.Fatalf("messages[0].content = %#v present=%v, want explicit null", message["content"], ok)
				}
				assertJSONPathKindForPresenceTest(t, message, []string{"tool_calls"}, "array")
			},
		},
		{
			name:    "anthropic preserves disabled zero thinking and empty request fields",
			adapter: anthropic.NewAdapter(),

			body: []byte(`{
				"model":"claude-sonnet",
				"messages":[],
				"system":"",
				"stream":false,
				"max_tokens":0,
				"stop_sequences":[],
				"thinking":{"type":"disabled","budget_tokens":0},
				"tools":[],
				"metadata":{},
				"cache_control":{"ttl":""},
				"output_config":{"format":{}},
				"service_tier":""
			}`),
			assert: func(t *testing.T, encoded []byte) {
				t.Helper()
				obj := decodeObjectForPresenceTest(t, encoded)
				assertJSONPathValueForPresenceTest(t, obj, []string{"stream"}, false)
				assertJSONPathValueForPresenceTest(t, obj, []string{"max_tokens"}, float64(0))
				assertJSONPathValueForPresenceTest(t, obj, []string{"system"}, "")
				assertJSONPathKindForPresenceTest(t, obj, []string{"messages"}, "array")
				assertJSONPathKindForPresenceTest(t, obj, []string{"stop_sequences"}, "array")
				assertJSONPathKindForPresenceTest(t, obj, []string{"tools"}, "array")
				assertJSONPathKindForPresenceTest(t, obj, []string{"metadata"}, "object")
				assertJSONPathValueForPresenceTest(t, obj, []string{"cache_control", "ttl"}, "")
				assertJSONPathKindForPresenceTest(t, obj, []string{"output_config", "format"}, "object")
				assertJSONPathValueForPresenceTest(t, obj, []string{"service_tier"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"thinking", "type"}, "disabled")
				assertJSONPathValueForPresenceTest(t, obj, []string{"thinking", "budget_tokens"}, float64(0))
			},
		},
		{
			name:    "gemini preserves generation zero empty arrays objects cached content and empty system text",
			adapter: gemini.NewAdapter(),
			headers: http.Header{"X-Gateway-Request-Path": []string{"/v1beta/models/gemini-2.5-pro:generateContent"}},
			body: []byte(`{
				"contents":[],
				"tools":[],
				"cachedContent":"",
				"serviceTier":"",
				"systemInstruction":{"parts":[{"text":""}]},
				"generationConfig":{
					"temperature":0,
					"topP":0,
					"maxOutputTokens":0,
					"stopSequences":[],
					"responseMimeType":"",
					"responseSchema":{},
					"thinkingConfig":{"thinkingBudget":0,"thinkingLevel":"","includeThoughts":false}
				}
			}`),
			assert: func(t *testing.T, encoded []byte) {
				t.Helper()
				obj := decodeObjectForPresenceTest(t, encoded)
				assertJSONPathKindForPresenceTest(t, obj, []string{"contents"}, "array")
				assertJSONPathKindForPresenceTest(t, obj, []string{"tools"}, "array")
				assertJSONPathValueForPresenceTest(t, obj, []string{"cachedContent"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"serviceTier"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"systemInstruction", "parts", "0", "text"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"generationConfig", "temperature"}, float64(0))
				assertJSONPathValueForPresenceTest(t, obj, []string{"generationConfig", "topP"}, float64(0))
				assertJSONPathValueForPresenceTest(t, obj, []string{"generationConfig", "maxOutputTokens"}, float64(0))
				assertJSONPathKindForPresenceTest(t, obj, []string{"generationConfig", "stopSequences"}, "array")
				assertJSONPathValueForPresenceTest(t, obj, []string{"generationConfig", "responseMimeType"}, "")
				assertJSONPathKindForPresenceTest(t, obj, []string{"generationConfig", "responseSchema"}, "object")
				assertJSONPathValueForPresenceTest(t, obj, []string{"generationConfig", "thinkingConfig", "thinkingBudget"}, float64(0))
				assertJSONPathValueForPresenceTest(t, obj, []string{"generationConfig", "thinkingConfig", "thinkingLevel"}, "")
				assertJSONPathValueForPresenceTest(t, obj, []string{"generationConfig", "thinkingConfig", "includeThoughts"}, false)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := tt.adapter.DecodeRequest(tt.body, tt.headers)
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			encoded, err := tt.adapter.EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			tt.assert(t, encoded)
		})
	}
}

func TestCanonicalSemanticBytesRecordPresentEmptyValueKinds(t *testing.T) {
	adapter := gemini.NewAdapter()
	headers := http.Header{"X-Gateway-Request-Path": []string{"/v1beta/models/gemini-2.5-pro:generateContent"}}
	req, err := adapter.DecodeRequest([]byte(`{
		"contents":[],
		"tools":[],
		"cachedContent":"",
		"generationConfig":{
			"maxOutputTokens":0,
			"stopSequences":[],
			"responseSchema":{},
			"thinkingConfig":{"thinkingBudget":0,"includeThoughts":false}
		}
	}`), headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	for _, want := range []struct {
		mapping string
		kind    canonical.PresenceKind
	}{
		{"conversation.messages", canonical.PresenceKindEmptyArray},
		{"tool.definitions", canonical.PresenceKindEmptyArray},
		{"cache.resource_id", canonical.PresenceKindEmptyString},
		{"generation.max_output_tokens", canonical.PresenceKindZero},
		{"generation.stop_sequences", canonical.PresenceKindEmptyArray},
		{"response.schema", canonical.PresenceKindEmptyObject},
		{"reasoning.budget_tokens", canonical.PresenceKindZero},
		{"reasoning.include_thoughts", canonical.PresenceKindFalse},
	} {
		if !req.Presence.ContainsKind(want.mapping, want.kind) {
			t.Fatalf("presence for %s = %+v, want kind %s", want.mapping, req.Presence, want.kind)
		}
	}
}

func TestAdaptersMarkRecognizedPublicEmptyValuesExtracted(t *testing.T) {
	tests := []struct {
		name     string
		adapter  protocol.Adapter
		headers  http.Header
		body     []byte
		mappings []string
	}{
		{
			name:    "openai responses",
			adapter: openairesponses.NewAdapter(),
			body: []byte(`{
				"model":"",
				"input":"",
				"stream":false,
				"temperature":0,
				"top_p":0,
				"max_output_tokens":0,
				"metadata":{},
				"conversation":{"id":""},
				"prompt_cache_key":"",
				"previous_response_id":"",
				"prompt_cache_retention":"",
				"service_tier":"",
				"tools":[],
				"text":{"format":{}},
				"reasoning":{"effort":"","summary":""}
			}`),
			mappings: []string{
				"request.model.name",
				"conversation.messages",
				"stream.enabled",
				"generation.temperature",
				"generation.top_p",
				"generation.max_output_tokens",
				"request.metadata",
				"session.id",
				"cache.prompt_cache_key",
				"session.previous_response_id",
				"cache.prompt_cache_retention",
				"request.service_tier",
				"tool.definitions",
				"response.format",
				"reasoning.effort",
				"reasoning.summary",
			},
		},
		{
			name:    "openai compatible",
			adapter: openaicompat.NewAdapter(),
			body: []byte(`{
				"model":"",
				"messages":[{"role":"assistant","content":null,"tool_calls":[]}],
				"stream":false,
				"temperature":0,
				"top_p":0,
				"max_tokens":0,
				"stop":[],
				"tools":[],
				"tool_choice":"none",
				"metadata":{},
				"prompt_cache_key":"",
				"prompt_cache_retention":"",
				"service_tier":"",
				"response_format":{}
			}`),
			mappings: []string{
				"request.model.name",
				"conversation.messages",
				"message.role",
				"message.content",
				"tool.call",
				"stream.enabled",
				"generation.temperature",
				"generation.top_p",
				"generation.max_output_tokens",
				"generation.stop_sequences",
				"tool.definitions",
				"tool.choice",
				"request.metadata",
				"cache.prompt_cache_key",
				"cache.prompt_cache_retention",
				"request.service_tier",
				"response.format",
			},
		},
		{
			name:    "anthropic",
			adapter: anthropic.NewAdapter(),
			headers: http.Header{"Anthropic-Version": []string{"2023-06-01"}, "Anthropic-Beta": []string{""}},
			body: []byte(`{
				"model":"",
				"messages":[],
				"system":"",
				"stream":false,
				"max_tokens":0,
				"temperature":0,
				"top_p":0,
				"stop_sequences":[],
				"thinking":{"type":"disabled","budget_tokens":0},
				"tools":[],
				"metadata":{},
				"container":"",
				"cache_control":{"ttl":""},
				"output_config":{"format":{}},
				"service_tier":""
			}`),

			mappings: []string{
				"request.model.name",
				"conversation.messages",
				"conversation.system_instruction",
				"stream.enabled",
				"generation.max_output_tokens",
				"generation.temperature",
				"generation.top_p",
				"generation.stop_sequences",
				"reasoning.enabled",
				"reasoning.budget_tokens",
				"tool.definitions",
				"request.metadata",
				"cache.prompt_cache_retention",
				"response.format",
				"request.service_tier",
				"header.provider_protocol",
			},
		},
		{
			name:    "gemini",
			adapter: gemini.NewAdapter(),
			headers: http.Header{"X-Gateway-Request-Path": []string{"/v1beta/models/:generateContent"}},
			body: []byte(`{
				"contents":[],
				"tools":[],
				"serviceTier":"",
				"systemInstruction":{"parts":[{"text":""}]},
				"generationConfig":{
					"temperature":0,
					"topP":0,
					"maxOutputTokens":0,
					"stopSequences":[],
					"responseMimeType":"",
					"responseSchema":{},
					"thinkingConfig":{"thinkingBudget":0,"thinkingLevel":"","includeThoughts":false}
				}
			}`),
			mappings: []string{
				"request.model.name",
				"conversation.messages",
				"tool.definitions",
				"request.service_tier",
				"conversation.system_instruction",
				"generation.temperature",
				"generation.top_p",
				"generation.max_output_tokens",
				"generation.stop_sequences",
				"response.mime_type",
				"response.schema",
				"reasoning.budget_tokens",
				"reasoning.thinking_level",
				"reasoning.include_thoughts",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := tt.adapter.DecodeRequest(tt.body, tt.headers)
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			for _, mapping := range tt.mappings {
				if !req.ExtractedMappings.Contains(mapping) {
					t.Fatalf("%s missing extracted mapping %q; got %+v", tt.name, mapping, req.ExtractedMappings)
				}
			}
		})
	}
}

func TestConversationAdaptersDefaultToStrictTransformPolicy(t *testing.T) {
	tests := []struct {
		name    string
		adapter protocol.Adapter
		headers http.Header
		body    []byte
	}{
		{
			name:    "openai responses",
			adapter: openairesponses.NewAdapter(),
			body:    []byte(`{"model":"gpt-5","input":"hi"}`),
		},
		{
			name:    "openai compatible",
			adapter: openaicompat.NewAdapter(),
			body:    []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`),
		},
		{
			name:    "anthropic",
			adapter: anthropic.NewAdapter(),
			body:    []byte(`{"model":"claude-sonnet","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`),
		},
		{
			name:    "gemini",
			adapter: gemini.NewAdapter(),
			headers: http.Header{"X-Gateway-Request-Path": []string{"/v1beta/models/gemini-2.5-pro:generateContent"}},
			body:    []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := tt.adapter.DecodeRequest(tt.body, tt.headers)
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if !req.ConversionPolicy.DropUnknownWithWarn {
				t.Fatalf("ConversionPolicy = %+v, want drop unknown warnings", req.ConversionPolicy)
			}
			if req.ProviderScopedFields == nil {
				t.Fatalf("ProviderScopedFields is nil, want initialized map")
			}
		})
	}
}

func TestAdaptersRoundTripRequestResponseAndStreamWithExtractedMappings(t *testing.T) {
	tests := []struct {
		name        string
		adapter     protocol.Adapter
		headers     http.Header
		requestBody []byte
		response    *canonical.Response
		streamEvent []byte
		eventType   string
	}{
		{
			name:        "openai responses",
			adapter:     openairesponses.NewAdapter(),
			requestBody: []byte(`{"model":"gpt-5","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}],"instructions":"be brief","stream":true,"reasoning":{"effort":"low"},"tools":[]}`),
			response:    responseFixture(),
			eventType:   "response.output_text.delta",
			streamEvent: []byte(`{"type":"response.output_text.delta","delta":"hello","output_index":0,"content_index":0}`),
		},
		{
			name:        "openai compatible",
			adapter:     openaicompat.NewAdapter(),
			requestBody: []byte(`{"model":"gpt-4o","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hi"}],"stream":true,"tools":[]}`),
			response:    responseFixture(),
			streamEvent: []byte(`{"id":"chatcmpl","object":"chat.completion.chunk","model":"gpt-4o","choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}]}`),
		},
		{
			name:        "anthropic",
			adapter:     anthropic.NewAdapter(),
			requestBody: []byte(`{"model":"claude-sonnet","max_tokens":8,"system":"be brief","messages":[{"role":"user","content":"hi"}],"stream":true,"thinking":{"type":"enabled","budget_tokens":1024}}`),
			response:    responseFixture(),
			eventType:   "content_block_delta",
			streamEvent: []byte(`{"index":0,"delta":{"type":"thinking_delta","thinking":"reasoning"}}`),
		},
		{
			name:        "gemini",
			adapter:     gemini.NewAdapter(),
			headers:     http.Header{"X-Gateway-Request-Path": []string{"/v1beta/models/gemini-2.5-pro:streamGenerateContent"}},
			requestBody: []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"systemInstruction":{"parts":[{"text":"be brief"}]},"generationConfig":{"thinkingConfig":{"thinkingBudget":1024}}}`),
			response:    responseFixture(),
			streamEvent: []byte(`{"candidates":[{"content":{"role":"model","parts":[{"thought":true,"text":"reasoning"}]}}]}`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := tt.adapter.DecodeRequest(tt.requestBody, tt.headers)
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			encoded, err := tt.adapter.EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			req2, err := tt.adapter.DecodeRequest(encoded, tt.headers)
			if err != nil {
				t.Fatalf("DecodeRequest(encoded): %v; encoded=%s", err, encoded)
			}
			if req2.Model != req.Model {
				t.Fatalf("model round trip = %q, want %q", req2.Model, req.Model)
			}
			if !req.ExtractedMappings.Contains("request.model.name") {
				t.Fatalf("request extracted mappings = %+v, want model", req.ExtractedMappings)
			}

			respData, err := tt.adapter.EncodeResponse(tt.response)
			if err != nil {
				t.Fatalf("EncodeResponse: %v", err)
			}
			resp, err := tt.adapter.DecodeResponse(respData, http.Header{})
			if err != nil {
				t.Fatalf("DecodeResponse: %v; body=%s", err, respData)
			}
			if !resp.ExtractedMappings.Contains("usage.input_tokens") || !resp.ExtractedMappings.Contains("provider.response.id") {
				t.Fatalf("response extracted mappings = %+v, want usage/provider response id", resp.ExtractedMappings)
			}

			evts, err := tt.adapter.DecodeStreamEvent(tt.eventType, tt.streamEvent)
			if err != nil {
				t.Fatalf("DecodeStreamEvent: %v", err)
			}
			if len(evts) == 0 {
				t.Fatalf("DecodeStreamEvent returned 0 events")
			}
			evt := evts[0]
			if evt.Type != canonical.StreamEventDelta {
				t.Fatalf("stream event type = %q, want delta", evt.Type)
			}
			if tt.name == "anthropic" || tt.name == "gemini" {
				if len(evt.ReasoningDelta) == 0 {
					t.Fatalf("stream event = %+v, want reasoning delta", evt)
				}
			}
			if !evt.ExtractedMappings.Contains("stream.event") {
				t.Fatalf("stream extracted mappings = %+v, want stream.event", evt.ExtractedMappings)
			}
			_, encodedEvent, err := tt.adapter.EncodeStreamEvent(evt)
			if err != nil {
				t.Fatalf("EncodeStreamEvent: %v", err)
			}
			if len(encodedEvent) > 0 && !json.Valid(encodedEvent) && string(encodedEvent) != "[DONE]" {
				t.Fatalf("encoded event is not JSON or [DONE]: %q", string(encodedEvent))
			}
		})
	}
}

func TestUnknownProviderScopedPolicyAudit(t *testing.T) {
	req, err := openaicompat.NewAdapter().DecodeRequest([]byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"x_experimental":true,"store":false,"service_tier":"auto"}`), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.UnknownFields) == 0 {
		t.Fatalf("UnknownFields = %+v, want x_experimental diagnostic", req.UnknownFields)
	}
	if _, ok := req.ProviderScopedFields["provider.openai.store"]; !ok {
		t.Fatalf("ProviderScopedFields = %+v, want provider.openai.store=false", req.ProviderScopedFields)
	}
	if !req.ExtractedMappings.Contains("request.service_tier") || req.ServiceTier != "auto" {
		t.Fatalf("service tier mapping = %q/%+v, want public request.service_tier", req.ServiceTier, req.ExtractedMappings)
	}
	if !req.ConversionPolicy.DropUnknownWithWarn {
		t.Fatalf("ConversionPolicy = %+v, want unknown drop warning policy", req.ConversionPolicy)
	}

	geminiReq, err := gemini.NewAdapter().DecodeRequest([]byte(`{
		"contents":[{"role":"user","parts":[{"text":"hi"}]}],
		"safetySettings":[{"category":"HARM_CATEGORY_DANGEROUS_CONTENT","threshold":"BLOCK_ONLY_HIGH"}],
		"generationConfig":{"topK":12,"responseJsonSchema":{"type":"object"}}
	}`), http.Header{})
	if err != nil {
		t.Fatalf("gemini DecodeRequest: %v", err)
	}
	if len(geminiReq.UnknownFields) != 0 {
		t.Fatalf("Gemini UnknownFields = %+v, want official SDK fields recognized", geminiReq.UnknownFields)
	}
	if _, ok := geminiReq.ProviderScopedFields["provider.google.safety_settings"]; !ok {
		t.Fatalf("Gemini ProviderScopedFields = %+v, want safety_settings", geminiReq.ProviderScopedFields)
	}
	if _, ok := geminiReq.ProviderScopedFields["provider.google.top_k"]; !ok {
		t.Fatalf("Gemini ProviderScopedFields = %+v, want top_k", geminiReq.ProviderScopedFields)
	}
	if !geminiReq.ExtractedMappings.Contains("response.schema") || geminiReq.ResponseFormat == nil {
		t.Fatalf("Gemini response schema mapping missing: format=%+v mappings=%+v", geminiReq.ResponseFormat, geminiReq.ExtractedMappings)
	}
}

func TestAdaptersCaptureUnknownValuesAndDuplicateJSONReplayUnsafe(t *testing.T) {
	tests := []struct {
		name    string
		adapter protocol.Adapter
		headers http.Header
		body    []byte
	}{
		{
			name:    "openai compatible",
			adapter: openaicompat.NewAdapter(),
			body:    []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"x_experimental":{"flag":true},"x_experimental":{"flag":false}}`),
		},
		{
			name:    "openai responses",
			adapter: openairesponses.NewAdapter(),
			body:    []byte(`{"model":"gpt-5","input":"hello","x_experimental":{"flag":true},"x_experimental":{"flag":false}}`),
		},
		{
			name:    "anthropic",
			adapter: anthropic.NewAdapter(),
			body:    []byte(`{"model":"claude-sonnet-4-20250514","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"x_experimental":{"flag":true},"x_experimental":{"flag":false}}`),
		},
		{
			name:    "gemini",
			adapter: gemini.NewAdapter(),
			headers: http.Header{"X-Gateway-Request-Path": []string{"/v1beta/models/gemini-2.0-flash:generateContent"}},
			body:    []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"xExperimental":{"flag":true},"xExperimental":{"flag":false}}`),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := tt.adapter.DecodeRequest(tt.body, tt.headers)
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if !req.HasUnsafeReplayReason("replay_unsafe_duplicate_json_key") {
				t.Fatalf("UnsafeReplayReasons = %+v, want duplicate-key marker", req.UnsafeReplayReasons)
			}
			if len(req.UnknownFields) == 0 {
				t.Fatalf("UnknownFields = %+v, want unknown diagnostic with value", req.UnknownFields)
			}
			var unknown canonical.UnknownField
			for _, field := range req.UnknownFields {
				if field.WireName != "" {
					unknown = field
					break
				}
			}
			if unknown.WireName == "" || unknown.Value == nil {
				t.Fatalf("UnknownFields = %+v, want raw value retained for envelope hashing", req.UnknownFields)
			}
			if unknown.SDKType == "" || unknown.InboundRequestFormat == "" || unknown.EndpointType == "" || unknown.Operation == "" {
				t.Fatalf("unknown field = %+v, want sdk/format/endpoint/operation facts", unknown)
			}
		})
	}
}

func decodeObjectForPresenceTest(t *testing.T, data []byte) map[string]any {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		t.Fatalf("unmarshal %s: %v", data, err)
	}
	return obj
}

func assertJSONPathKindForPresenceTest(t *testing.T, root map[string]any, path []string, kind string) {
	t.Helper()
	value, ok := jsonPathValueForPresenceTest(root, path)
	if !ok {
		t.Fatalf("path %v missing in %#v", path, root)
	}
	switch kind {
	case "array":
		if _, ok := value.([]any); !ok {
			t.Fatalf("path %v = %#v, want array", path, value)
		}
	case "object":
		if _, ok := value.(map[string]any); !ok {
			t.Fatalf("path %v = %#v, want object", path, value)
		}
	default:
		t.Fatalf("unsupported kind assertion %q", kind)
	}
}

func assertJSONPathValueForPresenceTest(t *testing.T, root map[string]any, path []string, want any) {
	t.Helper()
	value, ok := jsonPathValueForPresenceTest(root, path)
	if !ok {
		t.Fatalf("path %v missing in %#v", path, root)
	}
	if value != want {
		t.Fatalf("path %v = %#v, want %#v", path, value, want)
	}
}

func jsonPathValueForPresenceTest(root any, path []string) (any, bool) {
	current := root
	for _, segment := range path {
		switch typed := current.(type) {
		case map[string]any:
			next, ok := typed[segment]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			if segment != "0" {
				return nil, false
			}
			if len(typed) == 0 {
				return nil, false
			}
			current = typed[0]
		default:
			return nil, false
		}
	}
	return current, true
}

func responseFixture() *canonical.Response {
	return &canonical.Response{
		ID:                 "resp_1",
		Model:              "model-1",
		ProviderResponseID: "provider_resp_1",
		Choices: []canonical.Choice{{
			Index: 0,
			Message: canonical.Message{
				Role:    canonical.RoleAssistant,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello"}},
			},
		}},
		Usage: canonical.Usage{
			InputTokens:  1,
			OutputTokens: 2,
			TotalTokens:  3,
		},
		StopReason: canonical.StopReasonEnd,
	}
}
