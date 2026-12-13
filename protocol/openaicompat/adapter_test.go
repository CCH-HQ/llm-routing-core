package openaicompat

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeRequest_Simple(t *testing.T) {
	body := `{
		"model": "gpt-4o",
		"messages": [
			{"role": "user", "content": "Hello!"}
		],
		"max_tokens": 256
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	if req.Model != "gpt-4o" {
		t.Fatalf("Model = %q, want gpt-4o", req.Model)
	}
	if req.MaxTokens != 256 {
		t.Fatalf("MaxTokens = %d, want 256", req.MaxTokens)
	}
	if req.ClientFormat != canonical.FormatOpenAI {
		t.Fatalf("ClientFormat = %q, want openai", req.ClientFormat)
	}
	if len(req.Messages) != 1 {
		t.Fatalf("len(Messages) = %d, want 1", len(req.Messages))
	}
	if req.Messages[0].Role != canonical.RoleUser {
		t.Fatalf("Role = %q, want user", req.Messages[0].Role)
	}
	if req.Messages[0].Content[0].Text != "Hello!" {
		t.Fatalf("Text = %q, want Hello!", req.Messages[0].Content[0].Text)
	}
}

func TestDecodeEncodeReasoningContent(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model":"deepseek-v4-flash",
		"reasoning_effort":"low",
		"messages":[
			{"role":"user","content":"first"},
			{"role":"assistant","content":"answer","reasoning_content":"hidden thought"},
			{"role":"user","content":"second"}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Messages) != 3 || len(req.Messages[1].Content) != 2 {
		t.Fatalf("messages = %+v, want assistant text plus reasoning content", req.Messages)
	}
	reasoning := req.Messages[1].Content[1]
	if reasoning.Type != canonical.ContentTypeReasoning || reasoning.Text != "hidden thought" || reasoning.Reasoning == nil || reasoning.Reasoning.Text != "hidden thought" {
		t.Fatalf("reasoning block = %+v, want hidden thought", reasoning)
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw oaiRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}
	if raw.Messages[1].ReasoningContent != "hidden thought" {
		t.Fatalf("reasoning_content = %q, want hidden thought; body=%s", raw.Messages[1].ReasoningContent, encoded)
	}
}

func TestEncodeDeepSeekV4ReasoningAddsBlankAssistantHistory(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:     "deepseek-v4-pro",
		MaxTokens: 32,
		Reasoning: &canonical.ReasoningConfig{
			Effort: "low",
		},
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "first"}}},
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "answer"}}},
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "second"}}},
		},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw oaiRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}
	if raw.Messages[1].Role != "assistant" || raw.Messages[1].ReasoningContent != " " {
		t.Fatalf("assistant history = %+v, want blank reasoning_content for deepseek v4 reasoning; body=%s", raw.Messages[1], encoded)
	}
}

func TestEncodeRequestDeveloperRoleAndRawImageForChatCompatibility(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "qwen3.6-plus",
		Messages: []canonical.Message{
			{Role: canonical.RoleDeveloper, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "follow policy"}}},
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "describe"},
				{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{Data: "aW1n", MediaType: "image/png"}},
			}},
		},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw oaiRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}
	if raw.Messages[0].Role != "system" {
		t.Fatalf("developer role encoded as %q, want system", raw.Messages[0].Role)
	}
	var parts []oaiContentPart
	if err := json.Unmarshal(raw.Messages[1].Content, &parts); err != nil {
		t.Fatalf("unmarshal content parts: %v", err)
	}
	if len(parts) != 2 || parts[1].ImageURL == nil || parts[1].ImageURL.URL != "data:image/png;base64,aW1n" {
		t.Fatalf("content parts = %+v, want data URL image", parts)
	}
}

func TestEncodeRequestDeepSeekV4ImageFallsBackToText(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "deepseek-v4-flash",
		Messages: []canonical.Message{{
			Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "describe"},
				{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{Data: "aW1n", MediaType: "image/png"}},
			},
		}},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw oaiRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}
	var content string
	if err := json.Unmarshal(raw.Messages[0].Content, &content); err != nil {
		t.Fatalf("content = %s, want string fallback: %v", raw.Messages[0].Content, err)
	}
	if !strings.Contains(content, "image input omitted") {
		t.Fatalf("content = %q, want image omitted fallback", content)
	}
}

func TestDecodeImageGenerationRequest(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/images/generations")
	body := []byte(`{"model":"gpt-image-1","prompt":"draw a red cube","size":"1024x1024","n":1}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.InboundEndpointType != "image" || req.OperationID != "image.generate" || req.Operation != canonical.OperationGenerate {
		t.Fatalf("operation facts = endpoint %s opID %s op %s", req.InboundEndpointType, req.OperationID, req.Operation)
	}
	if req.Image == nil || req.Image.Prompt != "draw a red cube" || req.Image.Size != "1024x1024" || req.Image.OutputCount() != 1 {
		t.Fatalf("Image = %+v, want prompt/size/count", req.Image)
	}
	if len(req.Messages) != 1 || req.Messages[0].Content[0].Text != "draw a red cube" {
		t.Fatalf("Messages = %+v, want prompt projected to user text", req.Messages)
	}
	if !req.ExtractedMappings.Contains("content.text") || !req.ExtractedMappings.Contains("request.model.name") {
		t.Fatalf("ExtractedMappings = %+v, want prompt/model mappings", req.ExtractedMappings)
	}
}

func TestDecodeImageEditMultipartRequest(t *testing.T) {
	a := NewAdapter()
	buf := bytes.NewBuffer(nil)
	writer := multipart.NewWriter(buf)
	_ = writer.WriteField("model", "gpt-image-1")
	_ = writer.WriteField("prompt", "turn it blue")
	part, err := writer.CreateFormFile("image", "ref.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write([]byte("png-bytes"))
	if err := writer.Close(); err != nil {
		t.Fatalf("Close multipart: %v", err)
	}
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/images/edits")
	headers.Set("Content-Type", writer.FormDataContentType())
	req, err := a.DecodeRequest(buf.Bytes(), headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.OperationID != "image.edit" || req.Image == nil || len(req.Image.SourceImages) != 1 {
		t.Fatalf("operation/Image = %s/%+v, want image.edit with one reference", req.OperationID, req.Image)
	}
	if ref := req.Image.SourceImages[0]; string(ref.Inline) != "png-bytes" || ref.MIMEType != "image/png" || ref.Filename != "ref.png" {
		t.Fatalf("reference image = %+v, want raw png bytes named ref.png", ref)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 2 {
		t.Fatalf("Messages = %+v, want prompt plus reference image", req.Messages)
	}
	if img := req.Messages[0].Content[1].Image; img == nil || !strings.HasPrefix(img.Data, "data:image/png;base64,") {
		t.Fatalf("message image = %+v, want image/png data URL", img)
	}
}

func TestDecodeImageVariationMultipartRequest(t *testing.T) {
	a := NewAdapter()
	buf := bytes.NewBuffer(nil)
	writer := multipart.NewWriter(buf)
	_ = writer.WriteField("model", "dall-e-2")
	part, err := writer.CreateFormFile("image", "ref.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = part.Write([]byte("png-bytes"))
	if err := writer.Close(); err != nil {
		t.Fatalf("Close multipart: %v", err)
	}
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/images/variations")
	headers.Set("Content-Type", writer.FormDataContentType())
	req, err := a.DecodeRequest(buf.Bytes(), headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.OperationID != "image.variation" || req.Image == nil || req.Image.Verb != canonical.ImageVerbVariation || len(req.Image.SourceImages) != 1 {
		t.Fatalf("operation/Image = %s/%+v, want image.variation with one source image", req.OperationID, req.Image)
	}
	if req.Image.Prompt != "" {
		t.Fatalf("variation prompt = %q, want none", req.Image.Prompt)
	}
	if req.Image.SourceImages[0].MIMEType != "image/png" {
		t.Fatalf("source media type = %q, want image/png", req.Image.SourceImages[0].MIMEType)
	}
}

func TestEncodeImagesResponse(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		Resource: canonical.CanonicalResource{OperationID: "image.generate"},
		Choices: []canonical.Choice{{
			Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "refined prompt"},
				{
					Type:  canonical.ContentTypeImage,
					Image: &canonical.ImageContent{Data: "data:image/png;base64,aW1n", MediaType: "image/png"},
				},
			}},
		}},
	}
	data, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var raw oaiImagesResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal images response: %v body=%s", err, data)
	}
	if len(raw.Data) != 1 || raw.Data[0].B64JSON != "aW1n" {
		t.Fatalf("images data = %+v, want b64 payload", raw.Data)
	}
	if raw.Data[0].RevisedPrompt != "refined prompt" {
		t.Fatalf("revised prompt = %q, want refined prompt on image payload", raw.Data[0].RevisedPrompt)
	}
}

func TestDecodeRequest_SystemRole(t *testing.T) {
	body := `{
		"model": "gpt-4o",
		"messages": [
			{"role": "system", "content": "You are helpful."},
			{"role": "user", "content": "Hi"}
		]
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	if req.SystemPrompt != "You are helpful." {
		t.Fatalf("SystemPrompt = %q, want 'You are helpful.'", req.SystemPrompt)
	}
	if len(req.Messages) != 2 {
		t.Fatalf("len(Messages) = %d, want 2 (synthetic system instruction plus user)", len(req.Messages))
	}
	if req.Messages[0].Role != canonical.RoleSystemInstruction || !req.Messages[0].Synthetic {
		t.Fatalf("Messages[0] = %+v, want synthetic system_instruction projection", req.Messages[0])
	}
	if req.Messages[1].Role != canonical.RoleUser {
		t.Fatalf("Messages[1].Role = %q, want user", req.Messages[1].Role)
	}
}

func TestDecodeRequest_ToolCalls(t *testing.T) {
	body := `{
		"model": "gpt-4o",
		"messages": [
			{"role": "user", "content": "What is the weather?"},
			{
				"role": "assistant",
				"content": null,
				"tool_calls": [
					{
						"id": "call_123",
						"type": "function",
						"function": {
							"name": "get_weather",
							"arguments": "{\"location\":\"NYC\"}"
						}
					}
				]
			}
		]
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	if len(req.Messages) != 2 {
		t.Fatalf("len(Messages) = %d, want 2", len(req.Messages))
	}

	assistantMsg := req.Messages[1]
	if assistantMsg.Role != canonical.RoleAssistant {
		t.Fatalf("Role = %q, want assistant", assistantMsg.Role)
	}

	if len(assistantMsg.Content) != 1 {
		t.Fatalf("len(Content) = %d, want 1", len(assistantMsg.Content))
	}
	tc := assistantMsg.Content[0]
	if tc.Type != canonical.ContentTypeToolCall {
		t.Fatalf("Type = %q, want tool_call", tc.Type)
	}
	if tc.ToolCall == nil {
		t.Fatal("ToolCall is nil")
	}
	if tc.ToolCall.ID != "call_123" {
		t.Fatalf("ToolCall.ID = %q, want call_123", tc.ToolCall.ID)
	}
	if tc.ToolCall.Name != "get_weather" {
		t.Fatalf("ToolCall.Name = %q, want get_weather", tc.ToolCall.Name)
	}
	if tc.ToolCall.Arguments != `{"location":"NYC"}` {
		t.Fatalf("ToolCall.Arguments = %q", tc.ToolCall.Arguments)
	}
}

func TestDecodeEncodeRequestReasoningEffort(t *testing.T) {
	body := `{
		"model": "gpt-4o",
		"messages": [
			{"role": "user", "content": "Think briefly."}
		],
		"reasoning_effort": "high"
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning == nil {
		t.Fatal("Reasoning is nil, want decoded reasoning_effort")
	}
	if req.Reasoning.Effort != "high" {
		t.Fatalf("Reasoning.Effort = %q, want high", req.Reasoning.Effort)
	}
	if !req.Presence.ContainsKind("reasoning.effort", canonical.PresenceKindNonEmptyString) {
		t.Fatalf("Presence missing reasoning.effort: %+v", req.Presence.Entries)
	}
	if len(req.UnknownFields) != 0 {
		t.Fatalf("UnknownFields = %+v, reasoning_effort should be known", req.UnknownFields)
	}

	encoded, err := a.EncodeRequest(&canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "Think briefly."}},
		}},
		Reasoning: &canonical.ReasoningConfig{Effort: "low"},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		ReasoningEffort string `json:"reasoning_effort"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.ReasoningEffort != "low" {
		t.Fatalf("encoded reasoning_effort = %q, want low", raw.ReasoningEffort)
	}
}

func TestDecodeRequest_ContentPartsAndResponseFormat(t *testing.T) {
	body := `{
		"model": "gpt-4o",
		"messages": [
			{
				"role": "user",
				"content": [
					{"type":"text","text":"Describe this image"},
					{"type":"image_url","image_url":{"url":"https://example.com/cat.png"}}
				]
			}
		],
		"response_format": {
			"type": "json_schema",
			"json_schema": {
				"name": "animal_card",
				"schema": {"type":"object"},
				"strict": true
			}
		}
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 2 {
		t.Fatalf("Messages = %+v, want one multipart message", req.Messages)
	}
	if req.Messages[0].Content[1].Type != canonical.ContentTypeImage {
		t.Fatalf("Content[1].Type = %q, want image", req.Messages[0].Content[1].Type)
	}
	if req.Messages[0].Content[1].Image == nil || req.Messages[0].Content[1].Image.URL != "https://example.com/cat.png" {
		t.Fatalf("image = %+v, want image url", req.Messages[0].Content[1].Image)
	}
	if req.ResponseFormat == nil || req.ResponseFormat.Type != "json_schema" || req.ResponseFormat.Name != "animal_card" || !req.ResponseFormat.Strict {
		t.Fatalf("ResponseFormat = %+v, want json_schema config", req.ResponseFormat)
	}
}

func TestDecodeEncodeRequestFileContentPart(t *testing.T) {
	body := `{
		"model": "gpt-4o",
		"messages": [{
			"role": "user",
			"content": [
				{"type":"text","text":"Summarize this PDF"},
				{"type":"file","file":{"filename":"sample.pdf","file_data":"data:application/pdf;base64,JVBERi0xLjQ="}}
			]
		}]
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 2 {
		t.Fatalf("Messages = %+v, want text plus document", req.Messages)
	}
	doc := req.Messages[0].Content[1]
	if doc.Type != canonical.ContentTypeDocument || doc.Document == nil || doc.Document.Name != "sample.pdf" || doc.Document.MediaType != "application/pdf" {
		t.Fatalf("document = %+v, want decoded PDF file part", doc)
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Messages []struct {
			Content []struct {
				Type string `json:"type"`
				File struct {
					Filename string `json:"filename"`
					FileData string `json:"file_data"`
				} `json:"file"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.Messages[0].Content[1].Type != "file" || raw.Messages[0].Content[1].File.Filename != "sample.pdf" || raw.Messages[0].Content[1].File.FileData == "" {
		t.Fatalf("encoded file content = %+v", raw.Messages[0].Content[1])
	}
}

func TestDecodeEncodeRequestWebSearchOptions(t *testing.T) {
	body := `{
		"model":"gpt-4o-search-preview",
		"messages":[{"role":"user","content":"latest Hong Kong weather"}],
		"web_search_options":{
			"search_context_size":"low",
			"user_location":{
				"type":"approximate",
				"approximate":{"city":"Hong Kong","country":"HK","timezone":"Asia/Hong_Kong"}
			}
		}
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Tools) != 1 || req.Tools[0].Type != "web_search_20250305" || req.Tools[0].Name != "web_search" {
		t.Fatalf("Tools = %+v, want canonical web search tool", req.Tools)
	}
	location, ok := req.Tools[0].Config["user_location"].(map[string]any)
	if !ok || location["city"] != "Hong Kong" || location["country"] != "HK" {
		t.Fatalf("user_location = %+v, want flattened approximate location", req.Tools[0].Config["user_location"])
	}
	if len(req.UnknownFields) != 0 {
		t.Fatalf("UnknownFields = %+v, web_search_options should be known", req.UnknownFields)
	}
	if !req.Presence.ContainsKind("tool.web_search", canonical.PresenceKindNonEmptyObject) {
		t.Fatalf("Presence = %+v, want tool.web_search", req.Presence.Entries)
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		WebSearchOptions map[string]any `json:"web_search_options"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	userLocation, ok := raw.WebSearchOptions["user_location"].(map[string]any)
	if !ok || userLocation["type"] != "approximate" {
		t.Fatalf("encoded user_location = %+v", raw.WebSearchOptions["user_location"])
	}
	approximate, ok := userLocation["approximate"].(map[string]any)
	if !ok || approximate["city"] != "Hong Kong" || approximate["country"] != "HK" {
		t.Fatalf("encoded approximate location = %+v", userLocation["approximate"])
	}
}

func TestEncodeResponse(t *testing.T) {
	resp := &canonical.Response{
		ID:    "chatcmpl-abc",
		Model: "gpt-4o",
		Choices: []canonical.Choice{
			{
				Index: 0,
				Message: canonical.Message{
					Role: canonical.RoleAssistant,
					Content: []canonical.ContentBlock{
						{Type: canonical.ContentTypeText, Text: "Hi there!"},
					},
				},
			},
		},
		StopReason: canonical.StopReasonEnd,
		Usage: canonical.Usage{
			InputTokens:  15,
			OutputTokens: 7,
		},
	}

	a := NewAdapter()
	data, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	// Check object type
	var object string
	if err := json.Unmarshal(raw["object"], &object); err != nil {
		t.Fatalf("unmarshal object: %v", err)
	}
	if object != "chat.completion" {
		t.Fatalf("object = %q, want chat.completion", object)
	}

	// Check choices
	var choices []oaiChoice
	if err := json.Unmarshal(raw["choices"], &choices); err != nil {
		t.Fatalf("unmarshal choices: %v", err)
	}
	if len(choices) != 1 {
		t.Fatalf("len(choices) = %d, want 1", len(choices))
	}
	if choices[0].FinishReason != "stop" {
		t.Fatalf("finish_reason = %q, want stop", choices[0].FinishReason)
	}

	// Verify content
	var content string
	if err := json.Unmarshal(choices[0].Message.Content, &content); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if content != "Hi there!" {
		t.Fatalf("content = %q, want 'Hi there!'", content)
	}

	// Check usage
	var usage oaiUsage
	if err := json.Unmarshal(raw["usage"], &usage); err != nil {
		t.Fatalf("unmarshal usage: %v", err)
	}
	if usage.PromptTokens != 15 {
		t.Fatalf("prompt_tokens = %d, want 15", usage.PromptTokens)
	}
	if usage.CompletionTokens != 7 {
		t.Fatalf("completion_tokens = %d, want 7", usage.CompletionTokens)
	}
	if usage.TotalTokens != 22 {
		t.Fatalf("total_tokens = %d, want 22", usage.TotalTokens)
	}
}

func TestEncodeRequest_ResponseFormat(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello"}},
		}},
		ResponseFormat: &canonical.ResponseFormat{
			Type:   "json_schema",
			Name:   "answer",
			Strict: true,
			Schema: map[string]any{"type": "object"},
		},
	}
	data, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		ResponseFormat struct {
			Type       string `json:"type"`
			JSONSchema struct {
				Name   string         `json:"name"`
				Schema map[string]any `json:"schema"`
				Strict bool           `json:"strict"`
			} `json:"json_schema"`
		} `json:"response_format"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.ResponseFormat.Type != "json_schema" || raw.ResponseFormat.JSONSchema.Name != "answer" || !raw.ResponseFormat.JSONSchema.Strict {
		t.Fatalf("encoded response_format = %+v, want json_schema/answer/strict", raw.ResponseFormat)
	}
}

func TestDecodeStreamEvent_Delta(t *testing.T) {
	chunk := `{
		"id": "chatcmpl-xyz",
		"object": "chat.completion.chunk",
		"created": 1700000000,
		"model": "gpt-4o",
		"choices": [{
			"index": 0,
			"delta": {"content": "Hello"},
			"finish_reason": null
		}]
	}`

	a := NewAdapter()
	evts, err := a.DecodeStreamEvent("", []byte(chunk))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]

	if evt.Type != canonical.StreamEventDelta {
		t.Fatalf("Type = %q, want delta", evt.Type)
	}
	if evt.Delta == nil {
		t.Fatal("Delta is nil")
	}
	if evt.Delta.Text != "Hello" {
		t.Fatalf("Delta.Text = %q, want Hello", evt.Delta.Text)
	}
}

func TestDecodeStreamEvent_Done(t *testing.T) {
	a := NewAdapter()
	evts, err := a.DecodeStreamEvent("", []byte("[DONE]"))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]

	if evt.Type != canonical.StreamEventDone {
		t.Fatalf("Type = %q, want done", evt.Type)
	}
}

func TestDecodeStreamEvent_FinishUsageAndIndexes(t *testing.T) {
	chunk := `{
		"id": "chatcmpl-finish",
		"object": "chat.completion.chunk",
		"created": 1700000000,
		"model": "gpt-4o",
		"choices": [{
			"index": 3,
			"delta": {},
			"finish_reason": "length"
		}],
		"usage": {
			"prompt_tokens": 4,
			"completion_tokens": 5,
			"total_tokens": 9
		}
	}`

	a := NewAdapter()
	evts, err := a.DecodeStreamEvent("", []byte(chunk))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]
	if evt.Type != canonical.StreamEventDelta {
		t.Fatalf("Type = %q, want delta", evt.Type)
	}
	if evt.Index != 3 || evt.ContentIndex != 3 || evt.OutputIndex != 3 {
		t.Fatalf("indexes = index:%d content:%d output:%d, want 3/3/3", evt.Index, evt.ContentIndex, evt.OutputIndex)
	}
	if evt.ResponseID != "chatcmpl-finish" || evt.ProviderResponseID != "chatcmpl-finish" || evt.Model != "gpt-4o" {
		t.Fatalf("finalization fields = response:%q provider:%q model:%q, want chatcmpl-finish/gpt-4o", evt.ResponseID, evt.ProviderResponseID, evt.Model)
	}
	if evt.Delta == nil || evt.Delta.StopReason != canonical.StopReasonMaxTokens {
		t.Fatalf("stop reason = %+v, want max tokens", evt.Delta)
	}
	if evt.Usage == nil || evt.Usage.InputTokens != 4 || evt.Usage.OutputTokens != 5 || evt.Usage.TotalTokens != 9 {
		t.Fatalf("usage = %+v, want 4/5/9", evt.Usage)
	}
}

func TestDecodeRequest_ToolMessageContentString(t *testing.T) {
	body := `{
		"model":"gpt-4o",
		"messages":[
			{"role":"user","content":"What is the weather?"},
			{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Beijing\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"Sunny, 25°C"}
		]
	}`
	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	last := req.Messages[len(req.Messages)-1]
	if len(last.Content) != 1 {
		t.Fatalf("tool message content blocks = %d, want 1", len(last.Content))
	}
	tr := last.Content[0]
	if tr.Type != canonical.ContentTypeToolResult {
		t.Fatalf("ContentType = %q, want tool_result", tr.Type)
	}
	if tr.ToolResult == nil {
		t.Fatal("ToolResult is nil")
	}
	if tr.ToolResult.ToolCallID != "call_1" {
		t.Fatalf("ToolCallID = %q, want call_1", tr.ToolResult.ToolCallID)
	}
	if tr.ToolResult.Content != "Sunny, 25°C" {
		t.Fatalf("Content = %q, want Sunny, 25°C", tr.ToolResult.Content)
	}
}

func TestDecodeRequest_ToolMessageContentArray(t *testing.T) {
	body := `{
		"model":"gpt-4o",
		"messages":[
			{"role":"user","content":"What is the weather?"},
			{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"Beijing\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":[{"type":"text","text":"Sunny, 25°C"}]}
		]
	}`
	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest 数组形态 content 应返回 nil error，got: %v", err)
	}
	last := req.Messages[len(req.Messages)-1]
	if len(last.Content) != 1 {
		t.Fatalf("tool message content blocks = %d, want 1", len(last.Content))
	}
	tr := last.Content[0]
	if tr.Type != canonical.ContentTypeToolResult {
		t.Fatalf("ContentType = %q, want tool_result", tr.Type)
	}
	if tr.ToolResult == nil {
		t.Fatal("ToolResult is nil")
	}
	if tr.ToolResult.ToolCallID != "call_1" {
		t.Fatalf("ToolCallID = %q, want call_1", tr.ToolResult.ToolCallID)
	}
	if tr.ToolResult.Content != "Sunny, 25°C" {
		t.Fatalf("Content = %q, want Sunny, 25°C", tr.ToolResult.Content)
	}
}

func TestDecodeRequest_ToolMessageContentArrayMultiPart(t *testing.T) {
	body := `{
		"model":"gpt-4o",
		"messages":[
			{"role":"user","content":"list files"},
			{"role":"assistant","content":null,"tool_calls":[{"id":"call_2","type":"function","function":{"name":"list_dir","arguments":"{\"path\":\"/tmp\"}"}}]},
			{"role":"tool","tool_call_id":"call_2","content":[{"type":"text","text":"Allowed dirs:\n/tmp/abc"},{"type":"text","text":"\n/tmp/def"}]}
		]
	}`
	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest 多段数组形态 content 应返回 nil error，got: %v", err)
	}
	last := req.Messages[len(req.Messages)-1]
	if len(last.Content) != 1 {
		t.Fatalf("tool message content blocks = %d, want 1 merged block", len(last.Content))
	}
	tr := last.Content[0]
	if tr.Type != canonical.ContentTypeToolResult {
		t.Fatalf("ContentType = %q, want tool_result", tr.Type)
	}
	if tr.ToolResult.ToolCallID != "call_2" {
		t.Fatalf("ToolCallID = %q, want call_2", tr.ToolResult.ToolCallID)
	}
	if !strings.Contains(tr.ToolResult.Content, "/tmp/abc") || !strings.Contains(tr.ToolResult.Content, "/tmp/def") {
		t.Fatalf("Content = %q, want both /tmp/abc and /tmp/def", tr.ToolResult.Content)
	}
}

func TestEncodeStreamEvent_ChoicesNeverNull(t *testing.T) {
	a := NewAdapter()

	cases := []struct {
		name string
		evt  *canonical.StreamEvent
	}{
		{
			name: "纯文本增量",
			evt: &canonical.StreamEvent{
				Type:  canonical.StreamEventDelta,
				Model: "gpt-4o",
				Delta: &canonical.StreamDelta{Text: "Hello"},
			},
		},
		{
			name: "仅 usage 无内容",
			evt: &canonical.StreamEvent{
				Type:  canonical.StreamEventDelta,
				Model: "gpt-4o",
				Usage: &canonical.Usage{InputTokens: 10, OutputTokens: 5},
			},
		},
		{
			name: "无内容无 usage",
			evt: &canonical.StreamEvent{
				Type:  canonical.StreamEventDelta,
				Model: "gpt-4o",
			},
		},
		{
			name: "finish_reason stop",
			evt: &canonical.StreamEvent{
				Type:  canonical.StreamEventDelta,
				Model: "gpt-4o",
				Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonEnd},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, data, err := a.EncodeStreamEvent(tc.evt)
			if err != nil {
				t.Fatalf("EncodeStreamEvent: %v", err)
			}
			if data == nil {
				t.Skip("跳过 nil data（ping 等非内容事件合法跳过）")
			}
			var raw map[string]json.RawMessage
			if err := json.Unmarshal(data, &raw); err != nil {
				t.Fatalf("unmarshal: %v body=%s", err, data)
			}
			choicesRaw, ok := raw["choices"]
			if !ok {
				t.Fatalf("choices 字段不存在，body=%s", data)
			}
			if string(choicesRaw) == "null" {
				t.Fatalf("choices = null，OpenAI 规范要求非 null，body=%s", data)
			}
		})
	}
}

func TestEncodeStreamEvent_ModelNonEmpty(t *testing.T) {
	a := NewAdapter()
	evt := &canonical.StreamEvent{
		Type:  canonical.StreamEventDelta,
		Model: "claude-haiku-4-5",
		Delta: &canonical.StreamDelta{Text: "Hi"},
	}
	_, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var model string
	if err := json.Unmarshal(raw["model"], &model); err != nil {
		t.Fatalf("unmarshal model: %v", err)
	}
	if model == "" {
		t.Fatalf("model 为空字符串，期望 claude-haiku-4-5")
	}
}

func TestEncodeStreamEvent_ToolCallDelta_ViaToolCallDelta(t *testing.T) {
	a := NewAdapter()
	evt := &canonical.StreamEvent{
		Type:  canonical.StreamEventDelta,
		Model: "claude-haiku-4-5",

		ToolCallDelta: []canonical.ToolCallDelta{
			{ID: "tool_abc", Name: "read_file", Arguments: `{"path":"/tmp/a"}`},
		},
	}
	_, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent: %v", err)
	}
	var chunk oaiStreamChunk
	if err := json.Unmarshal(data, &chunk); err != nil {
		t.Fatalf("unmarshal chunk: %v body=%s", err, data)
	}
	if len(chunk.Choices) == 0 {
		t.Fatalf("choices 为空，期望有 tool_call choice")
	}
	if len(chunk.Choices[0].Delta.ToolCalls) == 0 {
		t.Fatalf("tool_calls 为空")
	}
	tc := chunk.Choices[0].Delta.ToolCalls[0]
	if tc.ID != "tool_abc" {
		t.Fatalf("tool_call id = %q, want tool_abc", tc.ID)
	}
	if tc.Function.Name != "read_file" {
		t.Fatalf("tool_call name = %q, want read_file", tc.Function.Name)
	}
	if tc.Function.Arguments != `{"path":"/tmp/a"}` {
		t.Fatalf("tool_call arguments = %q, want json", tc.Function.Arguments)
	}
}

func TestEncodeStreamEvent_ToolCallDelta_ViaDelta(t *testing.T) {
	a := NewAdapter()
	evt := &canonical.StreamEvent{
		Type:  canonical.StreamEventDelta,
		Model: "gpt-4o",
		Delta: &canonical.StreamDelta{
			ToolCall: &canonical.ToolCallDelta{
				ID:        "call_xyz",
				Name:      "get_weather",
				Arguments: `{"city":"NYC"}`,
			},
		},
	}
	_, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent: %v", err)
	}
	var chunk oaiStreamChunk
	if err := json.Unmarshal(data, &chunk); err != nil {
		t.Fatalf("unmarshal chunk: %v body=%s", err, data)
	}
	if len(chunk.Choices) == 0 {
		t.Fatalf("choices 为空")
	}
	if len(chunk.Choices[0].Delta.ToolCalls) == 0 {
		t.Fatalf("tool_calls 为空")
	}
	tc := chunk.Choices[0].Delta.ToolCalls[0]
	if tc.ID != "call_xyz" {
		t.Fatalf("tool_call id = %q, want call_xyz", tc.ID)
	}
	if tc.Function.Name != "get_weather" {
		t.Fatalf("tool_call name = %q, want get_weather", tc.Function.Name)
	}
}

func TestDecodeStreamEvent_ToolCallsChunk(t *testing.T) {
	chunk := `{
		"id":"chatcmpl-abc",
		"object":"chat.completion.chunk",
		"created":1700000000,
		"model":"gpt-4o",
		"choices":[{
			"index":0,
			"delta":{
				"tool_calls":[{"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":"}}]
			},
			"finish_reason":null
		}]
	}`
	a := NewAdapter()
	evts, err := a.DecodeStreamEvent("", []byte(chunk))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]
	if evt.Delta == nil || evt.Delta.ToolCall == nil {
		t.Fatal("Delta.ToolCall is nil")
	}
	if evt.Delta.ToolCall.ID != "call_1" {
		t.Fatalf("ToolCall.ID = %q, want call_1", evt.Delta.ToolCall.ID)
	}
	if evt.Delta.ToolCall.Name != "get_weather" {
		t.Fatalf("ToolCall.Name = %q, want get_weather", evt.Delta.ToolCall.Name)
	}
	if len(evt.ToolCallDelta) == 0 {
		t.Fatal("ToolCallDelta 应同时被填充（为跨协议 encode 提供数据）")
	}
	if evt.ToolCallDelta[0].ID != "call_1" || evt.ToolCallDelta[0].Name != "get_weather" {
		t.Fatalf("ToolCallDelta[0] = %+v, want id=call_1 name=get_weather", evt.ToolCallDelta[0])
	}
}

func TestEncodeStreamEvent_StartEvent(t *testing.T) {
	a := NewAdapter()
	evt := &canonical.StreamEvent{
		Type:  canonical.StreamEventStart,
		Model: "gpt-4o",
	}
	_, data, err := a.EncodeStreamEvent(evt)
	if err != nil || data != nil {
		t.Fatalf("start event = (%q, %v), want no frame and no error", data, err)
	}
}

func TestEncodeStreamEvent_PingEventSkipped(t *testing.T) {
	a := NewAdapter()
	evt := &canonical.StreamEvent{
		Type: canonical.StreamEventPing,
	}
	eventName, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent ping: %v", err)
	}
	if data != nil {
		t.Fatalf("ping 事件期望 data=nil，got %s (eventName=%q)", data, eventName)
	}
}

func TestDecodeEncodeStream_ToolCallRoundtrip(t *testing.T) {
	a := NewAdapter()

	inChunk := `{
		"id":"chatcmpl-tc1",
		"object":"chat.completion.chunk",
		"created":1700000001,
		"model":"gpt-4o",
		"choices":[{
			"index":0,
			"delta":{"tool_calls":[{"id":"call_99","type":"function","function":{"name":"search","arguments":""}}]},
			"finish_reason":null
		}]
	}`
	evts, err := a.DecodeStreamEvent("", []byte(inChunk))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]

	_, outData, err := a.EncodeStreamEvent(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent: %v", err)
	}
	var outChunk oaiStreamChunk
	if err := json.Unmarshal(outData, &outChunk); err != nil {
		t.Fatalf("unmarshal re-encoded chunk: %v body=%s", err, outData)
	}
	if len(outChunk.Choices) == 0 {
		t.Fatalf("re-encoded choices 为空")
	}
	tcs := outChunk.Choices[0].Delta.ToolCalls
	if len(tcs) == 0 {
		t.Fatalf("re-encoded tool_calls 为空")
	}
	if tcs[0].ID != "call_99" {
		t.Fatalf("re-encoded tool_call id = %q, want call_99", tcs[0].ID)
	}
	if tcs[0].Function.Name != "search" {
		t.Fatalf("re-encoded tool_call name = %q, want search", tcs[0].Function.Name)
	}
}

func TestEncodeStreamEventsDoneWithInlineText(t *testing.T) {
	a := NewAdapter()
	out, err := a.EncodeStreamEvents(&canonical.StreamEvent{
		Type:  canonical.StreamEventDone,
		Model: "m",
		Delta: &canonical.StreamDelta{Text: "1, 2, 3", StopReason: canonical.StopReasonEnd},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	var sawContent, sawDone bool
	for _, e := range out {
		s := string(e.Data)
		if strings.Contains(s, "1, 2, 3") {
			sawContent = true
		}
		if s == "[DONE]" {
			sawDone = true
		}
	}
	if !sawContent {
		t.Fatalf("Done 帧未产含末尾文本的 content chunk; out len=%d", len(out))
	}
	if !sawDone {
		t.Fatalf("缺 [DONE]")
	}
}

func TestOpenAICompatParallelToolCalls(t *testing.T) {
	chunk := `{
		"id":"chatcmpl-parallel",
		"object":"chat.completion.chunk",
		"created":1700000000,
		"model":"gpt-4o",
		"choices":[{
			"index":0,
			"delta":{
				"tool_calls":[
					{"id":"call_a","type":"function","function":{"name":"get_weather","arguments":"{\"city\":\"NY\"}"}},
					{"id":"call_b","type":"function","function":{"name":"get_time","arguments":"{\"tz\":\"UTC\"}"}}
				]
			},
			"finish_reason":null
		}]
	}`
	a := NewAdapter()
	evts, err := a.DecodeStreamEvent("", []byte(chunk))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	var ids []string
	for _, evt := range evts {
		if evt == nil || evt.Delta == nil || evt.Delta.ToolCall == nil {
			continue
		}
		ids = append(ids, evt.Delta.ToolCall.ID)
	}
	if len(ids) != 2 {
		t.Fatalf("解析出 %d 个 tool_call,期望 2 (PA3 兼修:并行 tool_calls 不能被覆盖); evts=%+v", len(ids), evts)
	}
	wantSet := map[string]bool{"call_a": true, "call_b": true}
	for _, id := range ids {
		if !wantSet[id] {
			t.Errorf("意外的 tool_call id=%q,want call_a / call_b", id)
		}
		delete(wantSet, id)
	}
	if len(wantSet) > 0 {
		t.Errorf("缺失 tool_call: %+v", wantSet)
	}
}

func TestRoundTripGeminiToOpenAICompat(t *testing.T) {

	a := NewAdapter()
	events := []*canonical.StreamEvent{
		{
			Type:  canonical.StreamEventDelta,
			Model: "gemini-2.5-flash",
			Delta: &canonical.StreamDelta{
				ToolCall: &canonical.ToolCallDelta{
					ID:        "call_alpha",
					Name:      "alpha",
					Arguments: `{"x":1}`,
				},
			},
			ToolCallDelta: []canonical.ToolCallDelta{{ID: "call_alpha", Name: "alpha", Arguments: `{"x":1}`}},
		},
		{
			Type:  canonical.StreamEventDelta,
			Model: "gemini-2.5-flash",
			Delta: &canonical.StreamDelta{
				ToolCall: &canonical.ToolCallDelta{
					ID:        "call_beta",
					Name:      "beta",
					Arguments: `{"y":2}`,
				},
			},
			ToolCallDelta: []canonical.ToolCallDelta{{ID: "call_beta", Name: "beta", Arguments: `{"y":2}`}},
		},
	}
	var sawNames []string
	for _, evt := range events {
		_, data, err := a.EncodeStreamEvent(evt)
		if err != nil {
			t.Fatalf("EncodeStreamEvent: %v", err)
		}
		var chunkOut oaiStreamChunk
		if err := json.Unmarshal(data, &chunkOut); err != nil {
			t.Fatalf("unmarshal encoded chunk: %v body=%s", err, data)
		}
		if len(chunkOut.Choices) == 0 || len(chunkOut.Choices[0].Delta.ToolCalls) == 0 {
			t.Fatalf("encoded chunk 无 tool_calls: %s", data)
		}
		for _, tc := range chunkOut.Choices[0].Delta.ToolCalls {
			sawNames = append(sawNames, tc.Function.Name)
		}
	}
	if len(sawNames) != 2 {
		t.Fatalf("跨协议输出 tool call 数 = %d, want 2; names=%v", len(sawNames), sawNames)
	}
	wantSet := map[string]bool{"alpha": true, "beta": true}
	for _, n := range sawNames {
		if !wantSet[n] {
			t.Errorf("意外的 tool_call name=%q,want alpha / beta", n)
		}
		delete(wantSet, n)
	}
	if len(wantSet) > 0 {
		t.Errorf("缺失 tool_call: %+v", wantSet)
	}
}
