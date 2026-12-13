// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package gemini

import (
	"encoding/json"
	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
)

func TestDecodeEncodeResponse(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.0-flash:generateContent")
	body := []byte(`{"contents":[{"role":"user","parts":[{"text":"hello"}]}],"systemInstruction":{"parts":[{"text":"be brief"}]},"generationConfig":{"maxOutputTokens":64}}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Model != "gemini-2.0-flash" {
		t.Fatalf("Model = %q, want gemini-2.0-flash", req.Model)
	}
	if req.SystemPrompt != "be brief" {
		t.Fatalf("SystemPrompt = %q, want be brief", req.SystemPrompt)
	}
	if len(req.Messages) != 2 || req.Messages[0].Role != canonical.RoleSystemInstruction || !req.Messages[0].Synthetic || req.Messages[1].Role != canonical.RoleUser {
		t.Fatalf("Messages = %+v, want synthetic system instruction plus one user message", req.Messages)
	}

	respBody := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello from gemini"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":3,"totalTokenCount":7}}`)
	resp, err := a.DecodeResponse(respBody, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if got := resp.Choices[0].Message.Content[0].Text; got != "hello from gemini" {
		t.Fatalf("text = %q, want hello from gemini", got)
	}
}

func TestDecodeEncodeThoughtParts(t *testing.T) {
	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(`{
		"contents":[{"role":"model","parts":[{"thought":true,"text":"hidden thought"},{"text":"visible answer"}]}],
		"generationConfig":{"thinkingConfig":{"includeThoughts":true}}
	}`), http.Header{"X-Gateway-Request-Path": []string{"/v1beta/models/gemini-2.5-pro:generateContent"}})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 2 {
		t.Fatalf("messages = %+v, want thought plus text", req.Messages)
	}
	if req.Messages[0].Content[0].Type != canonical.ContentTypeReasoning || req.Messages[0].Content[0].Text != "hidden thought" {
		t.Fatalf("thought block = %+v, want reasoning", req.Messages[0].Content[0])
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw geminiRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}
	if len(raw.Contents) != 1 || len(raw.Contents[0].Parts) != 2 || !raw.Contents[0].Parts[0].Thought || raw.Contents[0].Parts[0].Text != "hidden thought" {
		t.Fatalf("encoded contents = %+v, want thought part preserved", raw.Contents)
	}
}

func TestEncodeImageGenerateContentAddsImageModalities(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         "conversation.gemini_generate_content.create",
		InboundEndpointType: "conversation",
		Model:               "gemini-3.1-flash-image-preview",
		Image: &canonical.ImageRequest{
			Prompt: "draw a red cube",
			SourceImages: []canonical.MediaRef{{
				Kind:     canonical.MediaKindImage,
				Inline:   []byte("img"),
				MIMEType: "image/png",
			}},
			Size: "1024x1024",
		},
	}
	data, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw geminiRequest
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal request: %v body=%s", err, data)
	}
	if raw.GenerationConfig == nil || !containsString(raw.GenerationConfig.ResponseModalities, "IMAGE") {
		t.Fatalf("generationConfig = %+v, want IMAGE modality", raw.GenerationConfig)
	}
	if raw.GenerationConfig.ImageConfig == nil || raw.GenerationConfig.ImageConfig.AspectRatio != "1:1" {
		t.Fatalf("imageConfig = %+v, want 1:1 aspect ratio", raw.GenerationConfig.ImageConfig)
	}
	if len(raw.Contents) != 1 || len(raw.Contents[0].Parts) != 2 || raw.Contents[0].Parts[1].InlineData == nil {
		t.Fatalf("contents = %+v, want prompt plus inline image", raw.Contents)
	}
}

func TestDecodeGeminiPredictImageRequest(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/imagen-4:predict")
	body := []byte(`{"instances":[{"prompt":"turn it blue","referenceImages":[{"referenceImage":{"bytesBase64Encoded":"aW1n","mimeType":"image/png"}}]}],"parameters":{"sampleCount":1,"aspectRatio":"1:1"}}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.InboundEndpointType != "image" || req.OperationID != "image.edit" || req.Image == nil {
		t.Fatalf("operation/Image = %s/%s/%+v, want image.edit", req.InboundEndpointType, req.OperationID, req.Image)
	}
	if req.Model != "imagen-4" || req.Image.Prompt != "turn it blue" || len(req.Image.SourceImages) != 1 || string(req.Image.SourceImages[0].Inline) != "img" {
		t.Fatalf("model/Image = %s/%+v, want model prompt reference", req.Model, req.Image)
	}
}

func TestEncodeGeminiPredictImageResponse(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		Resource: canonical.CanonicalResource{OperationID: "image.generate"},
		Choices: []canonical.Choice{{
			Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{
				Type:  canonical.ContentTypeImage,
				Image: &canonical.ImageContent{Data: "data:image/png;base64,aW1n", MediaType: "image/png"},
			}}},
		}},
	}
	data, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var raw geminiImagePredictResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal predict response: %v body=%s", err, data)
	}
	if len(raw.Predictions) != 1 || raw.Predictions[0].BytesBase64Encoded != "aW1n" {
		t.Fatalf("predictions = %+v, want image bytes", raw.Predictions)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func TestDecodeRequest_StreamAndResponseFormat(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.0-flash:streamGenerateContent")
	body := []byte(`{
		"contents":[{"role":"user","parts":[{"text":"hello"}]}],
		"generationConfig":{"responseMimeType":"application/json","responseSchema":{"type":"object"}}
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if !req.Stream {
		t.Fatal("Stream = false, want true")
	}
	if req.ResponseFormat == nil || req.ResponseFormat.Type != "json_schema" {
		t.Fatalf("ResponseFormat = %+v, want json_schema", req.ResponseFormat)
	}
}

func TestDecodeRequestCachedContentMapsCanonicalCacheFacts(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.0-flash:generateContent")
	bodyA := []byte(`{
		"cachedContent":"cachedContents/cache-alpha",
		"contents":[{"role":"user","parts":[{"text":"hello"}]}]
	}`)
	reqA, err := a.DecodeRequest(bodyA, headers)
	if err != nil {
		t.Fatalf("DecodeRequest A: %v", err)
	}
	if reqA.Cache.ResourceID != "cachedContents/cache-alpha" {
		t.Fatalf("Cache.ResourceID = %q, want cachedContent fact", reqA.Cache.ResourceID)
	}
	if !reqA.ExtractedMappings.Contains("cache.resource_id") {
		t.Fatalf("ExtractedMappings = %+v, want cachedContent cache.resource_id mapping", reqA.ExtractedMappings)
	}
	if len(reqA.UnknownFields) != 0 {
		t.Fatalf("UnknownFields = %+v, cachedContent should be known cache fact", reqA.UnknownFields)
	}

}

func TestDecodeRequestToolConfigFunctionCallingMode(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.0-flash:generateContent")
	body := []byte(`{
		"contents":[{"role":"user","parts":[{"text":"hello"}]}],
		"tools":[{"functionDeclarations":[{"name":"get_weather","parameters":{"type":"OBJECT"}}]}],
		"toolConfig":{"functionCallingConfig":{"mode":"AUTO"}}
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.ToolChoice == nil || req.ToolChoice.Type != "auto" {
		t.Fatalf("ToolChoice = %+v, want auto", req.ToolChoice)
	}
	if len(req.UnknownFields) != 0 {
		t.Fatalf("UnknownFields = %+v, toolConfig should be known", req.UnknownFields)
	}
	if !req.Presence.ContainsKind("tool.choice", canonical.PresenceKindNonEmptyObject) {
		t.Fatalf("Presence = %+v, want tool.choice", req.Presence.Entries)
	}
	if len(req.Tools) != 1 || req.Tools[0].Parameters["type"] != "object" {
		t.Fatalf("Tools = %+v, want normalized JSON Schema type object", req.Tools)
	}
}

func TestDecodeEncodeRequestInlineMultimodalParts(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.0-flash:generateContent")
	body := []byte(`{
		"contents":[{"role":"user","parts":[
			{"text":"Describe these files"},
			{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}},
			{"inlineData":{"mimeType":"application/pdf","data":"JVBERi0xLjQ="}}
		]}]
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 3 {
		t.Fatalf("Messages = %+v, want text, image, document", req.Messages)
	}
	if req.Messages[0].Content[1].Image == nil || req.Messages[0].Content[1].Image.MediaType != "image/png" {
		t.Fatalf("image content = %+v, want inline image", req.Messages[0].Content[1])
	}
	if req.Messages[0].Content[2].Document == nil || req.Messages[0].Content[2].Document.MediaType != "application/pdf" {
		t.Fatalf("document content = %+v, want inline PDF", req.Messages[0].Content[2])
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Contents []struct {
			Parts []geminiPart `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.Contents[0].Parts[1].InlineData == nil || raw.Contents[0].Parts[1].InlineData.MimeType != "image/png" {
		t.Fatalf("encoded image part = %+v", raw.Contents[0].Parts[1])
	}
	if raw.Contents[0].Parts[2].InlineData == nil || raw.Contents[0].Parts[2].InlineData.MimeType != "application/pdf" {
		t.Fatalf("encoded PDF part = %+v", raw.Contents[0].Parts[2])
	}
}

func TestDecodeEncodeRequestGoogleSearchTool(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.0-flash:generateContent")
	body := []byte(`{
		"contents":[{"role":"user","parts":[{"text":"Use Google Search for current facts."}]}],
		"tools":[{
			"googleSearch":{
				"searchTypes":{"webSearch":{}},
				"excludeDomains":["example.com"]
			}
		}]
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Tools) != 1 || req.Tools[0].Type != "web_search_20250305" || req.Tools[0].Name != "web_search" {
		t.Fatalf("Tools = %+v, want canonical web search tool", req.Tools)
	}
	blocked, ok := req.Tools[0].Config["blocked_domains"].([]string)
	if !ok || len(blocked) != 1 || blocked[0] != "example.com" {
		t.Fatalf("blocked_domains = %+v, want example.com", req.Tools[0].Config["blocked_domains"])
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Tools []geminiTool `json:"tools"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if len(raw.Tools) != 1 || raw.Tools[0].GoogleSearch == nil || len(raw.Tools[0].GoogleSearch.ExcludeDomains) != 1 || raw.Tools[0].GoogleSearch.ExcludeDomains[0] != "example.com" {
		t.Fatalf("encoded tools = %+v, want googleSearch excludeDomains", raw.Tools)
	}
}

func TestDecodeEncodeRequestReasoningThinkingConfig(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.0-flash:generateContent")

	body := []byte(`{
		"contents":[{"role":"user","parts":[{"text":"hello"}]}],
		"generationConfig":{"thinkingConfig":{"thinkingBudget":4096,"thinkingLevel":"high","includeThoughts":true}}
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning == nil {
		t.Fatal("Reasoning is nil, want decoded thinking config")
	}
	if req.Reasoning.BudgetTokens == nil || *req.Reasoning.BudgetTokens != 4096 {
		t.Fatalf("Reasoning.BudgetTokens = %#v, want 4096", req.Reasoning.BudgetTokens)
	}
	if req.Reasoning.ThinkingLevel != "high" {
		t.Fatalf("Reasoning.ThinkingLevel = %q, want high (wire-form preserved)", req.Reasoning.ThinkingLevel)
	}
	if req.Reasoning.Effort != "high" {
		t.Fatalf("Reasoning.Effort = %q, want canonical high (derived from thinkingLevel)", req.Reasoning.Effort)
	}
	if req.Reasoning.IncludeThoughts == nil || !*req.Reasoning.IncludeThoughts {
		t.Fatalf("Reasoning.IncludeThoughts = %#v, want true", req.Reasoning.IncludeThoughts)
	}

	encoded, err := a.EncodeRequest(&canonical.Request{
		Model: "gemini-2.0-flash",
		Reasoning: &canonical.ReasoningConfig{
			BudgetTokens:    intPtr(8192),
			ThinkingLevel:   "medium",
			IncludeThoughts: boolPtr(true),
		},
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello"}},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		GenerationConfig struct {
			ThinkingConfig struct {
				ThinkingBudget  *int   `json:"thinkingBudget"`
				ThinkingLevel   string `json:"thinkingLevel"`
				IncludeThoughts *bool  `json:"includeThoughts"`
			} `json:"thinkingConfig"`
		} `json:"generationConfig"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.GenerationConfig.ThinkingConfig.ThinkingBudget == nil || *raw.GenerationConfig.ThinkingConfig.ThinkingBudget != 8192 {
		t.Fatalf("encoded thinkingBudget = %#v, want 8192", raw.GenerationConfig.ThinkingConfig.ThinkingBudget)
	}

	if raw.GenerationConfig.ThinkingConfig.ThinkingLevel != "MEDIUM" {
		t.Fatalf("encoded thinkingLevel = %q, want MEDIUM (SCREAMING_SNAKE_CASE)", raw.GenerationConfig.ThinkingConfig.ThinkingLevel)
	}
	if raw.GenerationConfig.ThinkingConfig.IncludeThoughts == nil || !*raw.GenerationConfig.ThinkingConfig.IncludeThoughts {
		t.Fatalf("encoded includeThoughts = %#v, want true", raw.GenerationConfig.ThinkingConfig.IncludeThoughts)
	}
}

func TestDecodeEncodeRequestReasoningThinkingBudgetZero(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.0-flash:generateContent")
	body := []byte(`{
		"contents":[{"role":"user","parts":[{"text":"hello"}]}],
		"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning == nil {
		t.Fatal("Reasoning is nil, want decoded thinking config")
	}
	if req.Reasoning.BudgetTokens == nil || *req.Reasoning.BudgetTokens != 0 {
		t.Fatalf("Reasoning.BudgetTokens = %#v, want explicit 0", req.Reasoning.BudgetTokens)
	}

	encoded, err := a.EncodeRequest(&canonical.Request{
		Model: "gemini-2.0-flash",
		Reasoning: &canonical.ReasoningConfig{
			BudgetTokens: intPtr(0),
		},
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello"}},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		GenerationConfig struct {
			ThinkingConfig struct {
				ThinkingBudget *int `json:"thinkingBudget"`
			} `json:"thinkingConfig"`
		} `json:"generationConfig"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.GenerationConfig.ThinkingConfig.ThinkingBudget == nil || *raw.GenerationConfig.ThinkingConfig.ThinkingBudget != 0 {
		t.Fatalf("encoded thinkingBudget = %#v, want explicit 0", raw.GenerationConfig.ThinkingConfig.ThinkingBudget)
	}
}

func TestGeminiStreamEvents(t *testing.T) {
	a := NewAdapter()
	textEvts, err := a.DecodeStreamEvent("", []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]}}]}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(text): %v", err)
	}
	if len(textEvts) == 0 {
		t.Fatal("DecodeStreamEvent(text) returned 0 events")
	}
	textEvt := textEvts[0]
	if textEvt.Type != canonical.StreamEventDelta || textEvt.Delta == nil || textEvt.Delta.Text != "hello" {
		t.Fatalf("text evt = %+v, want text delta", textEvt)
	}

	doneEvts, err := a.DecodeStreamEvent("", []byte(`{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3}}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(done): %v", err)
	}
	if len(doneEvts) == 0 {
		t.Fatal("DecodeStreamEvent(done) returned 0 events")
	}
	doneEvt := doneEvts[0]
	if doneEvt.Type != canonical.StreamEventDone || doneEvt.Usage == nil || doneEvt.Usage.TotalTokens != 3 {
		t.Fatalf("done evt = %+v, want done with usage", doneEvt)
	}
	// : STOP → end_turn
	if doneEvt.Delta == nil || doneEvt.Delta.StopReason != canonical.StopReasonEnd {
		t.Errorf("done evt StopReason = %+v, want end_turn (B-1)", doneEvt.Delta)
	}
}

func intPtr(v int) *int {
	return &v
}

func boolPtr(v bool) *bool {
	return &v
}

func TestDecodeRequest_FunctionCallHasStableID(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.5-pro:generateContent")
	body := []byte(`{
		"contents":[
			{"role":"user","parts":[{"text":"Get weather in Berlin."}]},
			{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Berlin"}}}]}
		]
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	var toolCallBlocks []canonical.ContentBlock
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeToolCall {
				toolCallBlocks = append(toolCallBlocks, block)
			}
		}
	}
	if len(toolCallBlocks) == 0 {
		t.Fatal("没有解析到 ToolCall block")
	}
	tc := toolCallBlocks[0].ToolCall
	if tc == nil {
		t.Fatal("ToolCall 为 nil")
	}
	if tc.ID == "" {
		t.Error("ToolCall.ID 为空，应为非空稳定 ID")
	}
	if tc.Name != "get_weather" {
		t.Errorf("ToolCall.Name = %q，want get_weather", tc.Name)
	}

	req2, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest 2: %v", err)
	}
	var tc2 *canonical.ToolCall
	for _, msg := range req2.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeToolCall && block.ToolCall != nil {
				tc2 = block.ToolCall
				break
			}
		}
	}
	if tc2 == nil {
		t.Fatal("第二次 decode 没有 ToolCall")
	}
	if tc.ID != tc2.ID {
		t.Errorf("ID 不稳定：第一次=%q 第二次=%q", tc.ID, tc2.ID)
	}
}

func TestDecodeRequest_FunctionResponseUsesMatchingID(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.5-pro:generateContent")

	body := []byte(`{
		"contents":[
			{"role":"user","parts":[{"text":"Get weather in Berlin. Use get_weather tool."}]},
			{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Berlin"}}}]},
			{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"content":"Cloudy 18C"}}}]}
		],
		"tools":[{"functionDeclarations":[{"name":"get_weather","description":"Get current weather","parameters":{"type":"OBJECT"}}]}]
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	var toolCallID, toolResultID string
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			switch block.Type {
			case canonical.ContentTypeToolCall:
				if block.ToolCall != nil {
					toolCallID = block.ToolCall.ID
				}
			case canonical.ContentTypeToolResult:
				if block.ToolResult != nil {
					toolResultID = block.ToolResult.ToolCallID
				}
			}
		}
	}
	if toolCallID == "" {
		t.Error("ToolCall.ID 为空")
	}
	if toolResultID == "" {
		t.Error("ToolResult.ToolCallID 为空")
	}
	if toolCallID != toolResultID {
		t.Errorf("ToolCall.ID=%q 与 ToolResult.ToolCallID=%q 不匹配，导致后续对话无法引用工具结果", toolCallID, toolResultID)
	}
}

func TestDecodeRequest_FunctionResponseContent(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.5-pro:generateContent")
	body := []byte(`{
		"contents":[
			{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"content":"Cloudy 18C","temp":18}}}]}
		]
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	var tr *canonical.ToolResult
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeToolResult && block.ToolResult != nil {
				tr = block.ToolResult
			}
		}
	}
	if tr == nil {
		t.Fatal("没有解析到 ToolResult")
	}
	if tr.Content == "" {
		t.Error("ToolResult.Content 为空")
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(tr.Content), &parsed); err != nil {
		t.Errorf("ToolResult.Content 不是合法 JSON：%v content=%q", err, tr.Content)
	}
}

func TestEncodeResponse_ToolCallHasNonEmptyID(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		StopReason: canonical.StopReasonToolUse,
		Choices: []canonical.Choice{{
			Message: canonical.Message{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{{
					Type: canonical.ContentTypeToolCall,
					ToolCall: &canonical.ToolCall{
						ID:        "toolu_123",
						Name:      "get_weather",
						Arguments: `{"city":"Berlin"}`,
					},
				}},
			},
		}},
		Usage: canonical.Usage{InputTokens: 10, OutputTokens: 5},
	}
	data, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var raw geminiResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, data)
	}
	if len(raw.Candidates) == 0 {
		t.Fatal("candidates 为空")
	}
	parts := raw.Candidates[0].Content.Parts
	if len(parts) == 0 {
		t.Fatal("parts 为空")
	}
	fc := parts[0].FunctionCall
	if fc == nil {
		t.Fatal("FunctionCall 为 nil")
	}
	if fc.Name != "get_weather" {
		t.Errorf("FunctionCall.Name = %q，want get_weather", fc.Name)
	}
	if fc.Args == nil {
		t.Error("FunctionCall.Args 为 nil")
	}
}

func TestDecodeRequest_InlineDataImageBase64Preserved(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.5-pro:generateContent")

	base64Data := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	body, _ := json.Marshal(map[string]any{
		"contents": []any{
			map[string]any{
				"role": "user",
				"parts": []any{
					map[string]any{
						"inline_data": map[string]any{
							"mime_type": "image/png",
							"data":      base64Data,
						},
					},
					map[string]any{"text": "Is there an image? Say yes or no only."},
				},
			},
		},
	})
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	var imageBlock *canonical.ContentBlock
	for _, msg := range req.Messages {
		for i, block := range msg.Content {
			if block.Type == canonical.ContentTypeImage {
				b := msg.Content[i]
				imageBlock = &b
				break
			}
		}
	}
	if imageBlock == nil {
		t.Fatal("没有解析到 Image block")
	}
	img := imageBlock.Image
	if img == nil {
		t.Fatal("ImageContent 为 nil")
	}
	if img.Data == "" {
		t.Error("ImageContent.Data 为空，base64 数据丢失")
	}
	if img.Data != base64Data {
		t.Errorf("ImageContent.Data = %q，want %q", img.Data, base64Data)
	}
	if img.MediaType != "image/png" {
		t.Errorf("ImageContent.MediaType = %q，want image/png", img.MediaType)
	}
}

func TestDecodeRequest_InlineDataCamelCaseKeys(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/gemini-2.5-pro:generateContent")
	base64Data := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

	body := []byte(`{"contents":[{"role":"user","parts":[
		{"inlineData":{"mimeType":"image/png","data":"` + base64Data + `"}},
		{"text":"Describe the image."}
	]}]}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	var img *canonical.ImageContent
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeImage && block.Image != nil {
				img = block.Image
				break
			}
		}
	}
	if img == nil {
		t.Fatal("没有解析到 ImageContent")
	}
	if img.Data != base64Data {
		t.Errorf("Data = %q，want %q", img.Data, base64Data)
	}
	if img.MediaType != "image/png" {
		t.Errorf("MediaType = %q，want image/png", img.MediaType)
	}
}

func TestEncodeResponse_FinishReasonMapping(t *testing.T) {
	a := NewAdapter()
	cases := []struct {
		stopReason canonical.StopReason
		wantFinish string
	}{
		{canonical.StopReasonEnd, "STOP"},
		{canonical.StopReasonStop, "STOP_SEQUENCE"},
		{canonical.StopReasonMaxTokens, "MAX_TOKENS"},
		{canonical.StopReasonToolUse, "STOP"},
	}
	for _, tc := range cases {
		resp := &canonical.Response{
			StopReason: tc.stopReason,
			Choices: []canonical.Choice{{
				Message: canonical.Message{
					Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello"}},
				},
			}},
		}
		data, err := a.EncodeResponse(resp)
		if err != nil {
			t.Fatalf("EncodeResponse(%s): %v", tc.stopReason, err)
		}
		var raw geminiResponse
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatalf("unmarshal(%s): %v", tc.stopReason, err)
		}
		if len(raw.Candidates) == 0 {
			t.Fatalf("(%s) candidates 为空", tc.stopReason)
		}
		if raw.Candidates[0].FinishReason != tc.wantFinish {
			t.Errorf("(%s) FinishReason = %q，want %q", tc.stopReason, raw.Candidates[0].FinishReason, tc.wantFinish)
		}
	}
}

func TestDecodeResponse_FinishReasonToStopReason(t *testing.T) {
	a := NewAdapter()
	cases := []struct {
		finishReason string
		wantStop     canonical.StopReason
	}{
		{"STOP", canonical.StopReasonEnd},
		{"STOP_SEQUENCE", canonical.StopReasonStop},
		{"MAX_TOKENS", canonical.StopReasonMaxTokens},
		{"", canonical.StopReasonEnd},
		{"OTHER", canonical.StopReasonEnd},
	}
	for _, tc := range cases {
		body := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"` + tc.finishReason + `"}]}`)
		if tc.finishReason == "" {
			body = []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]}}]}`)
		}
		resp, err := a.DecodeResponse(body, http.Header{})
		if err != nil {
			t.Fatalf("DecodeResponse(%s): %v", tc.finishReason, err)
		}
		if resp.StopReason != tc.wantStop {
			t.Errorf("(%s) StopReason = %q，want %q", tc.finishReason, resp.StopReason, tc.wantStop)
		}
	}
}

func TestEncodeResponse_IDFromCanonical(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		ID:         "msg_abc123",
		StopReason: canonical.StopReasonEnd,
		Choices: []canonical.Choice{{
			Message: canonical.Message{
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello"}},
			},
		}},
	}
	data, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}

	if len(data) == 0 {
		t.Fatal("EncodeResponse 返回空数据")
	}
	var raw geminiResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, data)
	}
	if len(raw.Candidates) == 0 {
		t.Fatal("candidates 为空")
	}
}

func TestDecodeResponse_IDGenerated(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":3,"totalTokenCount":7}}`)
	resp, err := a.DecodeResponse(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.ID == "" {
		t.Error("Response.ID 为空，应生成非空 ID（BUG D3）")
	}
}

func TestDecodeStreamEvent_FunctionCallHasID(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"search","args":{"q":"Berlin weather"}}}]}}]}`)
	evts, err := a.DecodeStreamEvent("", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]
	if evt.Type != canonical.StreamEventDelta {
		t.Fatalf("Type = %s，want delta", evt.Type)
	}
	if evt.Delta == nil || evt.Delta.ToolCall == nil {
		t.Fatal("Delta.ToolCall 为 nil")
	}
	if evt.Delta.ToolCall.ID == "" {
		t.Error("ToolCallDelta.ID 为空，应为非空稳定 ID")
	}
	if evt.Delta.ToolCall.Name != "search" {
		t.Errorf("ToolCallDelta.Name = %q，want search", evt.Delta.ToolCall.Name)
	}

	if len(evt.ToolCallDelta) == 0 || evt.ToolCallDelta[0].ID == "" {
		t.Error("ToolCallDelta slice 中 ID 为空")
	}
}

func TestEncodeDecodeStreamEvent_RoundTrip(t *testing.T) {
	a := NewAdapter()

	textEvt := &canonical.StreamEvent{
		Type: canonical.StreamEventDelta,
		Delta: &canonical.StreamDelta{
			Text: "hello world",
		},
	}
	_, encoded, err := a.EncodeStreamEvent(textEvt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent(text delta): %v", err)
	}
	decodedEvts, err := a.DecodeStreamEvent("", encoded)
	if err != nil {
		t.Fatalf("DecodeStreamEvent(text delta): %v", err)
	}
	if len(decodedEvts) == 0 {
		t.Fatal("DecodeStreamEvent(text delta) returned 0 events")
	}
	decoded := decodedEvts[0]
	if decoded.Type != canonical.StreamEventDelta {
		t.Errorf("text delta round-trip: Type = %s，want delta", decoded.Type)
	}
	if decoded.Delta == nil || decoded.Delta.Text != "hello world" {
		t.Errorf("text delta round-trip: Delta = %+v，want text=hello world", decoded.Delta)
	}

	doneEvt := &canonical.StreamEvent{
		Type: canonical.StreamEventDone,
		Delta: &canonical.StreamDelta{
			StopReason: canonical.StopReasonEnd,
		},
		Usage: &canonical.Usage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15},
	}
	_, encodedDone, err := a.EncodeStreamEvent(doneEvt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent(done): %v", err)
	}
	decodedDoneEvts, err := a.DecodeStreamEvent("", encodedDone)
	if err != nil {
		t.Fatalf("DecodeStreamEvent(done): %v", err)
	}
	if len(decodedDoneEvts) == 0 {
		t.Fatal("DecodeStreamEvent(done) returned 0 events")
	}
	decodedDone := decodedDoneEvts[0]
	if decodedDone.Type != canonical.StreamEventDone {
		t.Errorf("done round-trip: Type = %s，want done", decodedDone.Type)
	}
	if decodedDone.Usage == nil || decodedDone.Usage.TotalTokens != 15 {
		t.Errorf("done round-trip: Usage = %+v，want TotalTokens=15", decodedDone.Usage)
	}
}

func TestEncodeStreamEvent_ToolCallDelta(t *testing.T) {
	a := NewAdapter()
	evt := &canonical.StreamEvent{
		Type: canonical.StreamEventDelta,
		Delta: &canonical.StreamDelta{
			ToolCall: &canonical.ToolCallDelta{
				ID:        "call_abc",
				Name:      "get_weather",
				Arguments: `{"city":"Berlin"}`,
			},
		},
	}
	_, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent: %v", err)
	}
	var raw geminiResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, data)
	}
	if len(raw.Candidates) == 0 || len(raw.Candidates[0].Content.Parts) == 0 {
		t.Fatal("candidates/parts 为空")
	}
	fc := raw.Candidates[0].Content.Parts[0].FunctionCall
	if fc == nil {
		t.Fatal("FunctionCall 为 nil")
	}
	if fc.Name != "get_weather" {
		t.Errorf("FunctionCall.Name = %q，want get_weather", fc.Name)
	}
}

func TestEncodeStreamEvent_ErrorEvent(t *testing.T) {
	cases := []struct {
		errType    string
		wantCode   int
		wantStatus string
	}{
		{errType: "upstream_error", wantCode: 503, wantStatus: "UNAVAILABLE"},
		{errType: "", wantCode: 503, wantStatus: "UNAVAILABLE"},
		{errType: "overloaded_error", wantCode: 503, wantStatus: "UNAVAILABLE"},
		{errType: "api_error", wantCode: 500, wantStatus: "INTERNAL"},
		{errType: "rate_limit_error", wantCode: 429, wantStatus: "RESOURCE_EXHAUSTED"},
		{errType: "RESOURCE_EXHAUSTED", wantCode: 429, wantStatus: "RESOURCE_EXHAUSTED"},
		{errType: "invalid_request_error", wantCode: 400, wantStatus: "INVALID_ARGUMENT"},
		{errType: "timeout_error", wantCode: 504, wantStatus: "DEADLINE_EXCEEDED"},
	}
	for _, tc := range cases {
		t.Run(tc.errType, func(t *testing.T) {
			_, data, err := NewAdapter().EncodeStreamEvent(&canonical.StreamEvent{
				Type:  canonical.StreamEventError,
				Error: &canonical.StreamError{Type: tc.errType, Message: "upstream stream failed after response started"},
			})
			if err != nil {
				t.Fatalf("EncodeStreamEvent(error): %v", err)
			}
			var raw struct {
				Error *struct {
					Code    int    `json:"code"`
					Message string `json:"message"`
					Status  string `json:"status"`
				} `json:"error"`
				PromptFeedback any `json:"promptFeedback"`
			}
			if err := json.Unmarshal(data, &raw); err != nil {
				t.Fatalf("unmarshal error event: %v body=%s", err, data)
			}
			if raw.PromptFeedback != nil || raw.Error == nil {
				t.Fatalf("body = %s, want an error object and no promptFeedback", data)
			}
			if raw.Error.Code != tc.wantCode || raw.Error.Status != tc.wantStatus || raw.Error.Message != "upstream stream failed after response started" {
				t.Fatalf("error = %+v, want code %d status %s", *raw.Error, tc.wantCode, tc.wantStatus)
			}
		})
	}
}

func TestEncodeStreamEvent_BlockedErrorEvent(t *testing.T) {
	_, data, err := NewAdapter().EncodeStreamEvent(&canonical.StreamEvent{
		Type: canonical.StreamEventError,
		Error: &canonical.StreamError{
			Type:        "upstream_error",
			Message:     "Request blocked by the upstream provider's safety system.",
			BlockReason: "PROHIBITED_CONTENT",
		},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvent(error): %v", err)
	}
	want := `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT","blockReasonMessage":"Request blocked by the upstream provider's safety system."}}`
	if string(data) != want {
		t.Fatalf("body = %s, want %s", data, want)
	}
}

func TestDecodeStreamEvent_PromptBlockedRoundTrip(t *testing.T) {
	a := NewAdapter()
	events, err := a.DecodeStreamEvent("", []byte(`{"promptFeedback":{"blockReason":"SAFETY"}}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(events) != 1 || events[0].Type != canonical.StreamEventError || events[0].Error.BlockReason != "SAFETY" {
		t.Fatalf("events = %+v, want one error event with block reason SAFETY", events)
	}
	_, data, err := a.EncodeStreamEvent(&canonical.StreamEvent{Type: canonical.StreamEventError, Error: events[0].Error})
	if err != nil {
		t.Fatalf("EncodeStreamEvent: %v", err)
	}
	if string(data) != `{"promptFeedback":{"blockReason":"SAFETY"}}` {
		t.Fatalf("body = %s, want the upstream block reason only", data)
	}
}

func TestEncodeStreamEvent_StartEventHasNoFrame(t *testing.T) {
	_, data, err := NewAdapter().EncodeStreamEvent(&canonical.StreamEvent{Type: canonical.StreamEventStart})
	if err != nil || data != nil {
		t.Fatalf("start event = (%q, %v), want no frame and no error", data, err)
	}
}

func TestEncodeStreamEvents_DoneEvent(t *testing.T) {
	a := NewAdapter()
	evt := &canonical.StreamEvent{
		Type: canonical.StreamEventDone,
		Delta: &canonical.StreamDelta{
			StopReason: canonical.StopReasonEnd,
		},
		Usage: &canonical.Usage{InputTokens: 5, OutputTokens: 3, TotalTokens: 8},
	}
	events, err := a.EncodeStreamEvents(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	if len(events) == 0 {
		t.Fatal("EncodeStreamEvents 返回空列表")
	}
	var raw geminiResponse
	if err := json.Unmarshal(events[0].Data, &raw); err != nil {
		t.Fatalf("unmarshal done event: %v", err)
	}
	if len(raw.Candidates) == 0 || raw.Candidates[0].FinishReason == "" {
		t.Error("done 事件缺少 finishReason")
	}
	if raw.UsageMetadata == nil || raw.UsageMetadata.TotalTokenCount != 8 {
		t.Errorf("done 事件 usage = %+v，want TotalTokenCount=8", raw.UsageMetadata)
	}
}

func TestDecodeRequest_MultiTurnToolConversation(t *testing.T) {
	a := NewAdapter()
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1beta/models/claude-haiku-4-5-20251001:generateContent")
	body := []byte(`{
		"contents":[
			{"role":"user","parts":[{"text":"Get weather in Berlin. Use get_weather tool."}]},
			{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"Berlin"}}}]},
			{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"content":"Cloudy 18C"}}}]}
		],
		"tools":[{"functionDeclarations":[{"name":"get_weather","description":"Get current weather","parameters":{"type":"OBJECT","properties":{"city":{"type":"STRING"}},"required":["city"]}}]}]
	}`)
	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	var (
		userTexts   int
		toolCalls   []*canonical.ToolCall
		toolResults []*canonical.ToolResult
	)
	for _, msg := range req.Messages {
		if msg.Synthetic {
			continue
		}
		for _, block := range msg.Content {
			switch block.Type {
			case canonical.ContentTypeText:
				userTexts++
			case canonical.ContentTypeToolCall:
				if block.ToolCall != nil {
					toolCalls = append(toolCalls, block.ToolCall)
				}
			case canonical.ContentTypeToolResult:
				if block.ToolResult != nil {
					toolResults = append(toolResults, block.ToolResult)
				}
			}
		}
	}

	if userTexts == 0 {
		t.Error("没有 user 文本消息")
	}
	if len(toolCalls) != 1 {
		t.Errorf("toolCalls count = %d，want 1", len(toolCalls))
	}
	if len(toolResults) != 1 {
		t.Errorf("toolResults count = %d，want 1", len(toolResults))
	}

	if len(toolCalls) > 0 && len(toolResults) > 0 {
		if toolCalls[0].ID == "" {
			t.Error("ToolCall.ID 为空")
		}
		if toolResults[0].ToolCallID == "" {
			t.Error("ToolResult.ToolCallID 为空")
		}
		if toolCalls[0].ID != toolResults[0].ToolCallID {
			t.Errorf("ID 不匹配：ToolCall.ID=%q ToolResult.ToolCallID=%q", toolCalls[0].ID, toolResults[0].ToolCallID)
		}
	}

	if len(req.Tools) != 1 || req.Tools[0].Name != "get_weather" {
		t.Errorf("Tools = %+v，want 1 get_weather tool", req.Tools)
	}
}

func TestDecodeFinishReason_STOPMapsToEndTurn(t *testing.T) {
	if got := decodeFinishReason("STOP"); got != canonical.StopReasonEnd {
		t.Errorf("decodeFinishReason(STOP) = %q, want end_turn", got)
	}
}

func TestDecodeFinishReason_StopSequenceMapsToStop(t *testing.T) {
	if got := decodeFinishReason("STOP_SEQUENCE"); got != canonical.StopReasonStop {
		t.Errorf("decodeFinishReason(STOP_SEQUENCE) = %q, want stop", got)
	}
}

func TestEncodeFinishReason_EndTurnMapsToSTOP(t *testing.T) {
	if got := encodeFinishReason(canonical.StopReasonEnd); got != "STOP" {
		t.Errorf("encodeFinishReason(end_turn) = %q, want STOP", got)
	}
}

func TestEncodeFinishReason_StopMapsToStopSequence(t *testing.T) {
	if got := encodeFinishReason(canonical.StopReasonStop); got != "STOP_SEQUENCE" {
		t.Errorf("encodeFinishReason(stop) = %q, want STOP_SEQUENCE", got)
	}
}

func TestDecodeStreamEvent_STOPFinishReasonIsEndTurn(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":3,"totalTokenCount":8}}`)
	evts, err := a.DecodeStreamEvent("", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]
	if evt.Type != canonical.StreamEventDone {
		t.Fatalf("Type = %s, want done", evt.Type)
	}
	if evt.Delta == nil || evt.Delta.StopReason != canonical.StopReasonEnd {
		t.Errorf("Delta.StopReason = %+v, want end_turn (B-1)", evt.Delta)
	}
}

func TestEncodeStreamEvent_DoneWithNilDeltaProducesFinishReason(t *testing.T) {
	a := NewAdapter()
	evt := &canonical.StreamEvent{
		Type:         canonical.StreamEventDone,
		FinishReason: "end_turn",

		Delta: nil,
	}
	_, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("done 帧编码为空")
	}
	var raw geminiResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, data)
	}
	if len(raw.Candidates) == 0 || raw.Candidates[0].FinishReason == "" {
		t.Errorf("done 帧缺少 finishReason（B-2）: candidates=%+v", raw.Candidates)
	}
}

func TestEncodeStreamEvent_DoneWithEmptyDeltaStopReasonProducesFinishReason(t *testing.T) {
	a := NewAdapter()
	evt := &canonical.StreamEvent{
		Type:         canonical.StreamEventDone,
		FinishReason: "end_turn",
		Delta:        &canonical.StreamDelta{},
	}
	_, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent: %v", err)
	}
	var raw geminiResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, data)
	}
	if len(raw.Candidates) == 0 || raw.Candidates[0].FinishReason == "" {
		t.Errorf("done 帧缺少 finishReason（B-2）: candidates=%+v", raw.Candidates)
	}
}

func TestDecodeStreamEvent_ModelVersionFilled(t *testing.T) {
	a := NewAdapter()

	data := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]}}],"modelVersion":"gemini-2.5-flash-001"}`)
	evts, err := a.DecodeStreamEvent("", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]
	if evt.Model != "gemini-2.5-flash-001" {
		t.Errorf("StreamEvent.Model = %q, want gemini-2.5-flash-001 (D-2)", evt.Model)
	}
}

func TestDecodeStreamEvent_ModelVersionFilledOnDoneFrame(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"totalTokenCount":3},"modelVersion":"gemini-2.5-pro-001"}`)
	evts, err := a.DecodeStreamEvent("", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]
	if evt.Model != "gemini-2.5-pro-001" {
		t.Errorf("StreamEvent.Model = %q, want gemini-2.5-pro-001 (D-2)", evt.Model)
	}
}

func TestDecodeStreamEvent_TextWithFinishReasonProducesDone(t *testing.T) {
	a := NewAdapter()
	chunk := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"1, 2, 3"}]},"finishReason":"STOP"}],"modelVersion":"gemini-2.5-flash"}`)
	evts, err := a.DecodeStreamEvent("", chunk)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) != 2 {
		t.Fatalf("DecodeStreamEvent returned %d events, want text + done", len(evts))
	}
	if evts[0].Type != canonical.StreamEventDelta || evts[0].Delta == nil || evts[0].Delta.Text != "1, 2, 3" {
		t.Fatalf("first event = %+v, want text '1, 2, 3'", evts[0])
	}
	if evts[1].Type != canonical.StreamEventDone || evts[1].Delta == nil || evts[1].Delta.StopReason != canonical.StopReasonEnd {
		t.Fatalf("second event = %+v, want Done end_turn", evts[1])
	}
}

func TestGeminiParallelFunctionCalls(t *testing.T) {
	a := NewAdapter()
	chunk := []byte(`{
		"candidates":[{
			"content":{
				"role":"model",
				"parts":[
					{"functionCall":{"name":"get_weather","args":{"city":"Berlin"}}},
					{"functionCall":{"name":"get_time","args":{"tz":"UTC"}}}
				]
			}
		}]
	}`)
	evts, err := a.DecodeStreamEvent("", chunk)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}

	var names []string
	for _, evt := range evts {
		if evt == nil || evt.Delta == nil || evt.Delta.ToolCall == nil {
			continue
		}
		names = append(names, evt.Delta.ToolCall.Name)
	}
	if len(names) != 2 {
		t.Fatalf("解析出 %d 个 tool call,期望 2 (PA3:并行 functionCall 不能被覆盖); evts=%+v", len(names), evts)
	}
	wantSet := map[string]bool{"get_weather": true, "get_time": true}
	for _, name := range names {
		if !wantSet[name] {
			t.Errorf("意外的 tool call name=%q,want get_weather / get_time", name)
		}
		delete(wantSet, name)
	}
	if len(wantSet) > 0 {
		t.Errorf("缺失 tool call: %+v", wantSet)
	}
}

func TestGeminiParallelFunctionCallsWithFinishReason(t *testing.T) {
	a := NewAdapter()
	chunk := []byte(`{
		"candidates":[{
			"content":{
				"role":"model",
				"parts":[
					{"functionCall":{"name":"alpha","args":{"x":1}}},
					{"functionCall":{"name":"beta","args":{"y":2}}}
				]
			},
			"finishReason":"STOP"
		}],
		"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4,"totalTokenCount":7}
	}`)
	evts, err := a.DecodeStreamEvent("", chunk)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) < 3 {
		t.Fatalf("evts len = %d, want >=3 (两 tool call delta + 一 Done); evts=%+v", len(evts), evts)
	}

	last := evts[len(evts)-1]
	if last.Type != canonical.StreamEventDone {
		t.Fatalf("末尾事件 Type = %v, want StreamEventDone", last.Type)
	}

	for i := 0; i < len(evts)-1; i++ {
		if evts[i].Type == canonical.StreamEventDone {
			t.Fatalf("evts[%d].Type = Done, 期望出现在最后一个事件", i)
		}
	}
}

func TestCanonicalUsageFromGeminiPopulatesDocumentInputTokens(t *testing.T) {
	t.Parallel()
	u := canonicalUsageFromGemini(&geminiUsageMetadata{
		PromptTokenCount: 150,
		TotalTokenCount:  180,
		PromptTokensDetails: []geminiModalityTokenCount{
			{Modality: "TEXT", TokenCount: 30},
			{Modality: "DOCUMENT", TokenCount: 120},
		},
	}, nil)
	require.EqualValues(t, 120, u.DocumentInputTokens)
}
