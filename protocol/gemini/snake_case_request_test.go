// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package gemini

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

const (
	geminiCamelRequest = `{"systemInstruction":{"parts":[{"text":"You catalog teapots for a small museum."}]},` +
		`"contents":[{"role":"user","parts":[{"text":"Which teapot is in the photo?"},{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"lookup_teapot","args":{"shelf_id":"A_1","max_results":2}},"thoughtSignature":"c2lnLXRlYXBvdA=="}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"lookup_teapot","response":{"teapot_name":"brass lamp teapot","in_stock":true}}}]}],` +
		`"tools":[{"functionDeclarations":[{"name":"lookup_teapot","description":"Find a teapot on a shelf.","parameters":{"type":"object","properties":{"shelf_id":{"type":"string"}}}}]}],` +
		`"toolConfig":{"functionCallingConfig":{"mode":"ANY"}},` +
		`"generationConfig":{"maxOutputTokens":256,"temperature":0.4,"topP":0.9,"topK":20,"stopSequences":["END_OF_SHELF"],"responseMimeType":"application/json","responseSchema":{"type":"object","properties":{"teapot_name":{"type":"string"}}},"thinkingConfig":{"thinkingBudget":512,"includeThoughts":true}},` +
		`"safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],"cachedContent":"cachedContents/teapot-shelf"}`
	geminiSnakeRequest = `{"system_instruction":{"parts":[{"text":"You catalog teapots for a small museum."}]},` +
		`"contents":[{"role":"user","parts":[{"text":"Which teapot is in the photo?"},{"inline_data":{"mime_type":"image/png","data":"iVBORw0KGgo="}}]},` +
		`{"role":"model","parts":[{"function_call":{"name":"lookup_teapot","args":{"shelf_id":"A_1","max_results":2}},"thought_signature":"c2lnLXRlYXBvdA=="}]},` +
		`{"role":"user","parts":[{"function_response":{"name":"lookup_teapot","response":{"teapot_name":"brass lamp teapot","in_stock":true}}}]}],` +
		`"tools":[{"function_declarations":[{"name":"lookup_teapot","description":"Find a teapot on a shelf.","parameters":{"type":"object","properties":{"shelf_id":{"type":"string"}}}}]}],` +
		`"tool_config":{"function_calling_config":{"mode":"ANY"}},` +
		`"generation_config":{"max_output_tokens":256,"temperature":0.4,"top_p":0.9,"top_k":20,"stop_sequences":["END_OF_SHELF"],"response_mime_type":"application/json","response_schema":{"type":"object","properties":{"teapot_name":{"type":"string"}}},"thinking_config":{"thinking_budget":512,"include_thoughts":true}},` +
		`"safety_settings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],"cached_content":"cachedContents/teapot-shelf"}`

	geminiMixedRequest = `{"systemInstruction":{"parts":[{"text":"You catalog teapots for a small museum."}]},` +
		`"contents":[{"role":"user","parts":[{"text":"Which teapot is in the photo?"},{"inlineData":{"mime_type":"image/png","data":"iVBORw0KGgo="}}]},` +
		`{"role":"model","parts":[{"functionCall":{"name":"lookup_teapot","args":{"shelf_id":"A_1","max_results":2}},"thought_signature":"c2lnLXRlYXBvdA=="}]},` +
		`{"role":"user","parts":[{"functionResponse":{"name":"lookup_teapot","response":{"teapot_name":"brass lamp teapot","in_stock":true}}}]}],` +
		`"tools":[{"function_declarations":[{"name":"lookup_teapot","description":"Find a teapot on a shelf.","parameters":{"type":"object","properties":{"shelf_id":{"type":"string"}}}}]}],` +
		`"toolConfig":{"function_calling_config":{"mode":"ANY"}},` +
		`"generationConfig":{"max_output_tokens":256,"temperature":0.4,"top_p":0.9,"topK":20,"stop_sequences":["END_OF_SHELF"],"response_mime_type":"application/json","responseSchema":{"type":"object","properties":{"teapot_name":{"type":"string"}}},"thinking_config":{"thinkingBudget":512,"include_thoughts":true}},` +
		`"safety_settings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],"cachedContent":"cachedContents/teapot-shelf"}`
)

func geminiSnakeCaseHeaders() http.Header {
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.5-pro:generateContent")
	return headers
}

func TestDecodeRequestSnakeCaseMatchesCamelTwin(t *testing.T) {
	adapter := NewAdapter()
	want, err := adapter.DecodeRequest([]byte(geminiCamelRequest), geminiSnakeCaseHeaders())
	if err != nil {
		t.Fatalf("DecodeRequest(camelCase): %v", err)
	}
	for name, body := range map[string]string{"snake_case": geminiSnakeRequest, "mixed": geminiMixedRequest} {
		t.Run(name, func(t *testing.T) {
			got, err := adapter.DecodeRequest([]byte(body), geminiSnakeCaseHeaders())
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if got.SystemPrompt != "You catalog teapots for a small museum." {
				t.Errorf("SystemPrompt = %q", got.SystemPrompt)
			}
			if got.MaxTokens != 256 || got.Temperature == nil || *got.Temperature != 0.4 || got.TopP == nil || *got.TopP != 0.9 || len(got.Stop) != 1 {
				t.Errorf("sampling: MaxTokens = %d, Temperature = %v, TopP = %v, Stop = %v", got.MaxTokens, got.Temperature, got.TopP, got.Stop)
			}
			if got.Cache.ResourceID != "cachedContents/teapot-shelf" {
				t.Errorf("Cache.ResourceID = %q", got.Cache.ResourceID)
			}
			if got.ToolChoice == nil || got.ToolChoice.Type != "any" {
				t.Errorf("ToolChoice = %+v, want any", got.ToolChoice)
			}
			if len(got.Tools) != 1 || got.Tools[0].Name != "lookup_teapot" {
				t.Errorf("Tools = %+v", got.Tools)
			}
			if got.ResponseFormat == nil || got.Reasoning == nil {
				t.Errorf("ResponseFormat = %+v, Reasoning = %+v, want both set", got.ResponseFormat, got.Reasoning)
			}
			if len(got.UnknownFields) != 0 {
				t.Errorf("UnknownFields = %+v, want none: every key is an official field", got.UnknownFields)
			}
			for field, pair := range map[string][2]any{
				"Messages":             {got.Messages, want.Messages},
				"Tools":                {got.Tools, want.Tools},
				"ToolChoice":           {got.ToolChoice, want.ToolChoice},
				"ResponseFormat":       {got.ResponseFormat, want.ResponseFormat},
				"Reasoning":            {got.Reasoning, want.Reasoning},
				"SystemInstruction":    {got.SystemInstruction, want.SystemInstruction},
				"ProviderScopedFields": {got.ProviderScopedFields, want.ProviderScopedFields},
				"FieldAudit":           {got.FieldAudit, want.FieldAudit},
			} {
				if !reflect.DeepEqual(pair[0], pair[1]) {
					t.Errorf("%s differs from the camelCase twin\n got %+v\nwant %+v", field, pair[0], pair[1])
				}
			}
		})
	}
}

func TestRequestViewSnakeCaseMatchesCamelTwin(t *testing.T) {
	adapter := NewAdapter()
	want := adapter.ReadRequestView([]byte(geminiCamelRequest), geminiSnakeCaseHeaders())
	for name, body := range map[string]string{"snake_case": geminiSnakeRequest, "mixed": geminiMixedRequest} {
		t.Run(name, func(t *testing.T) {
			raw := []byte(body)
			if diff := protocoltest.CompareRequestView(adapter, raw, geminiSnakeCaseHeaders(), geminiViewOptions); diff != "" {
				t.Fatal(diff)
			}
			got := adapter.ReadRequestView(raw, geminiSnakeCaseHeaders())
			if string(raw) != body {
				t.Fatalf("the request body was rewritten: %s", raw)
			}
			if got.SystemPrompt.String() != "You catalog teapots for a small museum." {
				t.Errorf("SystemPrompt = %q", got.SystemPrompt.String())
			}
			if len(got.Tools) != 1 || got.Tools[0].Name != "lookup_teapot" {
				t.Errorf("Tools = %+v", got.Tools)
			}
			if len(got.Messages) != len(want.Messages) {
				t.Fatalf("Messages = %d, want %d", len(got.Messages), len(want.Messages))
			}
			for i := range got.Messages {
				if len(got.Messages[i].Blocks) != len(want.Messages[i].Blocks) {
					t.Fatalf("message %d has %d blocks, want %d", i, len(got.Messages[i].Blocks), len(want.Messages[i].Blocks))
				}
				for j, block := range got.Messages[i].Blocks {
					twin := want.Messages[i].Blocks[j]
					if block.Type != twin.Type || block.Text.String() != twin.Text.String() ||
						(block.ToolCall == nil) != (twin.ToolCall == nil) || (block.ToolResult == nil) != (twin.ToolResult == nil) || (block.Image == nil) != (twin.Image == nil) {
						t.Errorf("message %d block %d = %+v, want %+v", i, j, block, twin)
					}
				}
			}
		})
	}
}

func TestUnknownRequestMembersSnakeCase(t *testing.T) {
	adapter := NewAdapter()
	for name, body := range map[string]string{"camelCase": geminiCamelRequest, "snake_case": geminiSnakeRequest, "mixed": geminiMixedRequest} {
		if unknown := adapter.UnknownRequestMembers([]byte(body)); len(unknown) != 0 {
			t.Errorf("%s: unknown members = %v, want none", name, unknown)
		}
	}
	unknown := adapter.UnknownRequestMembers([]byte(`{"system_instruction":{"parts":[{"text":"Catalog the teapots."}]},"future_knob":1,"contents":[]}`))
	if !reflect.DeepEqual(unknown, []string{"future_knob"}) {
		t.Errorf("unknown members = %v, want [future_knob]", unknown)
	}
}

func TestDecodeCountTokensSnakeCaseMatchesCamelTwin(t *testing.T) {
	adapter := NewAdapter()
	decode := func(body string) *canonical.Request {
		req := &canonical.Request{}
		handled, err := adapter.DecodeOperationRequestContent(operationTokenCountCreate, []byte(body), req)
		if err != nil || !handled {
			t.Fatalf("DecodeOperationRequestContent(%s) = %v, %v", body, handled, err)
		}
		return req
	}
	camel := decode(`{"generateContentRequest":{"model":"models/gemini-2.5-pro","systemInstruction":{"parts":[{"text":"You catalog teapots."}]},"contents":[{"role":"user","parts":[{"text":"Count this lamp."}]}],"tools":[{"functionDeclarations":[{"name":"lookup_teapot"}]}]}}`)
	snake := decode(`{"generate_content_request":{"model":"models/gemini-2.5-pro","system_instruction":{"parts":[{"text":"You catalog teapots."}]},"contents":[{"role":"user","parts":[{"text":"Count this lamp."}]}],"tools":[{"function_declarations":[{"name":"lookup_teapot"}]}]}}`)
	if snake.Model != "gemini-2.5-pro" || snake.SystemPrompt != "You catalog teapots." || len(snake.Tools) != 1 {
		t.Fatalf("snake_case countTokens request: Model = %q, SystemPrompt = %q, Tools = %+v", snake.Model, snake.SystemPrompt, snake.Tools)
	}
	if !reflect.DeepEqual(snake.Messages, camel.Messages) || !reflect.DeepEqual(snake.Tools, camel.Tools) || snake.SystemPrompt != camel.SystemPrompt || snake.Model != camel.Model {
		t.Fatalf("decoded request differs from the camelCase twin\n got %+v\nwant %+v", snake, camel)
	}
}
