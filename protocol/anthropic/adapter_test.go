package anthropic

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestDecodeRequest_Simple(t *testing.T) {
	body := `{
		"model": "claude-sonnet-4-20250514",
		"max_tokens": 1024,
		"messages": [
			{"role": "user", "content": "Hello, Claude!"}
		]
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	if req.Model != "claude-sonnet-4-20250514" {
		t.Fatalf("Model = %q, want claude-sonnet-4-20250514", req.Model)
	}
	if req.MaxTokens != 1024 {
		t.Fatalf("MaxTokens = %d, want 1024", req.MaxTokens)
	}
	if req.ClientFormat != canonical.FormatAnthropic {
		t.Fatalf("ClientFormat = %q, want anthropic", req.ClientFormat)
	}
	if len(req.Messages) != 1 {
		t.Fatalf("len(Messages) = %d, want 1", len(req.Messages))
	}
	if req.Messages[0].Role != canonical.RoleUser {
		t.Fatalf("Messages[0].Role = %q, want user", req.Messages[0].Role)
	}
	if len(req.Messages[0].Content) != 1 {
		t.Fatalf("len(Content) = %d, want 1", len(req.Messages[0].Content))
	}
	if req.Messages[0].Content[0].Type != canonical.ContentTypeText {
		t.Fatalf("Content[0].Type = %q, want text", req.Messages[0].Content[0].Type)
	}
	if req.Messages[0].Content[0].Text != "Hello, Claude!" {
		t.Fatalf("Content[0].Text = %q, want 'Hello, Claude!'", req.Messages[0].Content[0].Text)
	}
}

func TestDecodeEncodeThinkingBlockSignature(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model":"deepseek-v4-pro",
		"max_tokens":64,
		"thinking":{"type":"enabled","budget_tokens":1024},
		"messages":[
			{"role":"user","content":"first"},
			{"role":"assistant","content":[
				{"type":"thinking","thinking":"hidden thought","signature":"sig_123"},
				{"type":"text","text":"answer"}
			]},
			{"role":"user","content":"second"}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Messages) != 3 || len(req.Messages[1].Content) != 2 {
		t.Fatalf("messages = %+v, want assistant thinking plus text", req.Messages)
	}
	block := req.Messages[1].Content[0]
	if block.Type != canonical.ContentTypeReasoning || block.Text != "hidden thought" || block.Reasoning == nil || block.Reasoning.Signature != "sig_123" {
		t.Fatalf("thinking block = %+v, want text and signature", block)
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw anthropicRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}
	var blocks []anthropicContentBlock
	if err := json.Unmarshal(raw.Messages[1].Content, &blocks); err != nil {
		t.Fatalf("unmarshal message content: %v", err)
	}
	if len(blocks) != 2 || blocks[0].Type != "thinking" || blockThinking(blocks[0]) != "hidden thought" || blocks[0].Signature != "sig_123" {
		t.Fatalf("encoded blocks = %+v, want thinking signature preserved", blocks)
	}
}

func TestDecodeNativeThinkingProvenanceAndReplay(t *testing.T) {
	const signed = `{"type":"thinking","thinking":"need the tool","signature":"opaque-signed"}`
	const redacted = `{"type":"redacted_thinking","data":"opaque-redacted"}`
	const tool = `{"type":"tool_use","id":"toolu_1","name":"lookup","input":{}}`
	const response = `{"id":"msg_1","type":"message","model":"claude-sonnet-4-5","content":[` + signed + `,` + redacted + `,` + tool + `],"stop_reason":"tool_use"}`
	for _, tc := range []struct{ endpoint, signer string }{
		{"anthropic.conversation.anthropic_messages.create", "anthropic"},
		{"amazon_bedrock.conversation.anthropic_messages.create~sigv4", "anthropic"},
		{"deepseek.conversation.anthropic_messages.create", ""},
	} {
		t.Run(tc.endpoint, func(t *testing.T) {
			a := &Adapter{endpoint: tc.endpoint}
			resp, err := a.DecodeResponse([]byte(response), nil)
			if err != nil {
				t.Fatal(err)
			}
			blocks := resp.Choices[0].Message.Content
			if blocks[0].Reasoning.SignatureNamespace != tc.signer || blocks[1].Reasoning.SignatureNamespace != tc.signer {
				t.Fatalf("thinking provenance = %+v, %+v", blocks[0].Reasoning, blocks[1].Reasoning)
			}
			wire, err := a.EncodeResponse(resp)
			if err != nil {
				t.Fatal(err)
			}
			var replay anthropicResponse
			if err := json.Unmarshal(wire, &replay); err != nil {
				t.Fatal(err)
			}
			if len(replay.Content) != 3 || replay.Content[0].Signature != "opaque-signed" || replay.Content[1].Data != "opaque-redacted" || replay.Content[2].ID != "toolu_1" {
				t.Fatalf("thinking or tool history changed on the native wire: %s", wire)
			}

			events, err := a.DecodeStreamEvent("content_block_delta", []byte(`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"opaque-signed"}}`))
			if err != nil {
				t.Fatal(err)
			}
			if len(events) != 1 || len(events[0].ReasoningDelta) != 1 || events[0].ReasoningDelta[0].Reasoning.SignatureNamespace != tc.signer {
				t.Fatalf("stream failed to preserve signer %q: %+v", tc.signer, events)
			}
		})
	}
}

func TestEncodeRequestDeepSeekV4ImageFallsBackToText(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:     "deepseek-v4-pro",
		MaxTokens: 64,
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
	var raw anthropicRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}
	var blocks []anthropicContentBlock
	if err := json.Unmarshal(raw.Messages[0].Content, &blocks); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if len(blocks) != 2 || blocks[1].Type != "text" || !strings.Contains(blocks[1].Text, "image input omitted") {
		t.Fatalf("blocks = %+v, want image text fallback", blocks)
	}
}

func TestDecodeRequest_WithSystem(t *testing.T) {
	t.Run("system as string", func(t *testing.T) {
		body := `{
			"model": "claude-sonnet-4-20250514",
			"max_tokens": 100,
			"system": "You are a helpful assistant.",
			"messages": [{"role": "user", "content": "Hi"}]
		}`

		a := NewAdapter()
		req, err := a.DecodeRequest([]byte(body), http.Header{})
		if err != nil {
			t.Fatalf("DecodeRequest: %v", err)
		}
		if req.SystemPrompt != "You are a helpful assistant." {
			t.Fatalf("SystemPrompt = %q, want 'You are a helpful assistant.'", req.SystemPrompt)
		}
	})

	t.Run("system as array of blocks", func(t *testing.T) {
		body := `{
			"model": "claude-sonnet-4-20250514",
			"max_tokens": 100,
			"system": [
				{"type": "text", "text": "Block one."},
				{"type": "text", "text": "Block two."}
			],
			"messages": [{"role": "user", "content": "Hi"}]
		}`

		a := NewAdapter()
		req, err := a.DecodeRequest([]byte(body), http.Header{})
		if err != nil {
			t.Fatalf("DecodeRequest: %v", err)
		}
		if len(req.SystemBlocks) != 2 {
			t.Fatalf("len(SystemBlocks) = %d, want 2", len(req.SystemBlocks))
		}
		if req.SystemBlocks[0].Text != "Block one." {
			t.Fatalf("SystemBlocks[0].Text = %q, want 'Block one.'", req.SystemBlocks[0].Text)
		}
		if req.SystemBlocks[1].Text != "Block two." {
			t.Fatalf("SystemBlocks[1].Text = %q, want 'Block two.'", req.SystemBlocks[1].Text)
		}
	})
}

func TestDecodeRequest_WithTools(t *testing.T) {
	body := `{
		"model": "claude-sonnet-4-20250514",
		"max_tokens": 100,
		"messages": [{"role": "user", "content": "What is the weather?"}],
		"tools": [
			{
				"name": "get_weather",
				"description": "Get current weather",
				"input_schema": {"type": "object", "properties": {"location": {"type": "string"}}}
			}
		],
		"tool_choice": {"type": "auto"}
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	if len(req.Tools) != 1 {
		t.Fatalf("len(Tools) = %d, want 1", len(req.Tools))
	}
	if req.Tools[0].Name != "get_weather" {
		t.Fatalf("Tools[0].Name = %q, want get_weather", req.Tools[0].Name)
	}
	if req.Tools[0].Description != "Get current weather" {
		t.Fatalf("Tools[0].Description = %q", req.Tools[0].Description)
	}

	if req.ToolChoice == nil {
		t.Fatal("ToolChoice is nil")
	}
	if req.ToolChoice.Type != "auto" {
		t.Fatalf("ToolChoice.Type = %q, want auto", req.ToolChoice.Type)
	}
}

func TestDecodeEncodeRequestMultimodalAndWebSearchTool(t *testing.T) {
	body := `{
		"model": "claude-opus-4-6",
		"max_tokens": 100,
		"messages": [{
			"role": "user",
			"content": [
				{"type":"text","text":"Describe the image and PDF."},
				{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}},
				{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQ="}}
			]
		}],
		"tools": [{
			"type": "web_search_20250305",
			"name": "web_search",
			"max_uses": 2,
			"allowed_domains": ["example.com"],
			"user_location": {"type":"approximate","city":"Hong Kong","country":"HK"}
		}]
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 3 {
		t.Fatalf("Messages = %+v, want three content blocks", req.Messages)
	}
	image := req.Messages[0].Content[1]
	if image.Type != canonical.ContentTypeImage || image.Image == nil || image.Image.MediaType != "image/png" || image.Image.Data == "" {
		t.Fatalf("image block = %+v, want decoded image data", image)
	}
	document := req.Messages[0].Content[2]
	if document.Type != canonical.ContentTypeDocument || document.Document == nil || document.Document.MediaType != "application/pdf" || document.Document.Data == "" {
		t.Fatalf("document block = %+v, want decoded PDF data", document)
	}
	if len(req.Tools) != 1 || req.Tools[0].Type != "web_search_20250305" || req.Tools[0].Name != "web_search" || req.Tools[0].Config["max_uses"] != 2 {
		t.Fatalf("Tools = %+v, want web_search_20250305 max_uses=2", req.Tools)
	}
	allowed, ok := req.Tools[0].Config["allowed_domains"].([]string)
	if !ok || len(allowed) != 1 || allowed[0] != "example.com" {
		t.Fatalf("allowed_domains = %+v, want example.com", req.Tools[0].Config["allowed_domains"])
	}
	location, ok := req.Tools[0].Config["user_location"].(map[string]any)
	if !ok || location["city"] != "Hong Kong" || location["country"] != "HK" {
		t.Fatalf("user_location = %+v, want Hong Kong/HK", req.Tools[0].Config["user_location"])
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Messages []struct {
			Content []struct {
				Type   string `json:"type"`
				Source struct {
					Type      string `json:"type"`
					MediaType string `json:"media_type"`
					Data      string `json:"data"`
				} `json:"source"`
			} `json:"content"`
		} `json:"messages"`
		Tools []struct {
			Type           string         `json:"type"`
			Name           string         `json:"name"`
			MaxUses        int            `json:"max_uses"`
			AllowedDomains []string       `json:"allowed_domains"`
			UserLocation   map[string]any `json:"user_location"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.Messages[0].Content[1].Type != "image" || raw.Messages[0].Content[1].Source.MediaType != "image/png" {
		t.Fatalf("encoded image = %+v", raw.Messages[0].Content[1])
	}
	if raw.Messages[0].Content[2].Type != "document" || raw.Messages[0].Content[2].Source.MediaType != "application/pdf" {
		t.Fatalf("encoded document = %+v", raw.Messages[0].Content[2])
	}
	if raw.Tools[0].Type != "web_search_20250305" || raw.Tools[0].Name != "web_search" || raw.Tools[0].MaxUses != 2 {
		t.Fatalf("encoded tools = %+v", raw.Tools)
	}
	if len(raw.Tools[0].AllowedDomains) != 1 || raw.Tools[0].AllowedDomains[0] != "example.com" {
		t.Fatalf("encoded allowed_domains = %+v", raw.Tools[0].AllowedDomains)
	}
	if raw.Tools[0].UserLocation["city"] != "Hong Kong" || raw.Tools[0].UserLocation["country"] != "HK" {
		t.Fatalf("encoded user_location = %+v", raw.Tools[0].UserLocation)
	}
}

func TestDecodeEncodeRequestReasoningThinking(t *testing.T) {
	body := `{
		"model": "claude-sonnet-4-20250514",
		"max_tokens": 1024,
		"thinking": {"type": "enabled", "budget_tokens": 4096},
		"messages": [
			{"role": "user", "content": "Hello, Claude!"}
		]
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning == nil {
		t.Fatal("Reasoning is nil, want decoded thinking config")
	}
	if req.Reasoning.Enabled == nil || !*req.Reasoning.Enabled {
		t.Fatalf("Reasoning.Enabled = %#v, want true", req.Reasoning.Enabled)
	}
	if req.Reasoning.BudgetTokens == nil || *req.Reasoning.BudgetTokens != 4096 {
		t.Fatalf("Reasoning.BudgetTokens = %#v, want 4096", req.Reasoning.BudgetTokens)
	}

	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-sonnet-4-20250514",
		MaxTokens: 1024,
		Reasoning: &canonical.ReasoningConfig{
			BudgetTokens: intPtr(8192),
		},
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking struct {
			Type         string `json:"type"`
			BudgetTokens int    `json:"budget_tokens"`
		} `json:"thinking"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.Thinking.Type != "enabled" {
		t.Fatalf("encoded thinking.type = %q, want enabled", raw.Thinking.Type)
	}
	if raw.Thinking.BudgetTokens != 8192 {
		t.Fatalf("encoded thinking.budget_tokens = %d, want 8192", raw.Thinking.BudgetTokens)
	}
}

func TestDecodeEncodeRequestAdaptiveThinking(t *testing.T) {
	body := `{
		"model": "claude-opus-4-6",
		"max_tokens": 1024,
		"thinking": {"type": "adaptive", "display": "summarized"},
		"messages": [
			{"role": "user", "content": "Hello, Claude!"}
		]
	}`

	a := NewAdapter()
	req, err := a.DecodeRequest([]byte(body), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning == nil {
		t.Fatal("Reasoning is nil, want decoded adaptive thinking config")
	}
	if req.Reasoning.Mode != "adaptive" {
		t.Fatalf("Reasoning.Mode = %q, want adaptive", req.Reasoning.Mode)
	}
	if req.Reasoning.Display != "summarized" {
		t.Fatalf("Reasoning.Display = %q, want summarized", req.Reasoning.Display)
	}
	if req.Reasoning.Enabled != nil {
		t.Fatalf("Reasoning.Enabled = %#v, want nil for adaptive mode", req.Reasoning.Enabled)
	}

	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "claude-opus-4-6",
		MaxTokens: 1024,
		Reasoning: &canonical.ReasoningConfig{
			Mode:         "adaptive",
			Display:      "summarized",
			BudgetTokens: intPtr(1024),
		},
		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Thinking struct {
			Type         string `json:"type"`
			Display      string `json:"display"`
			BudgetTokens int    `json:"budget_tokens"`
		} `json:"thinking"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.Thinking.Type != "adaptive" {
		t.Fatalf("encoded thinking.type = %q, want adaptive", raw.Thinking.Type)
	}
	if raw.Thinking.Display != "summarized" {
		t.Fatalf("encoded thinking.display = %q, want summarized", raw.Thinking.Display)
	}
	if raw.Thinking.BudgetTokens != 0 {
		t.Fatalf("encoded thinking.budget_tokens = %d, want omitted for adaptive", raw.Thinking.BudgetTokens)
	}
}

func TestEncodeResponse(t *testing.T) {
	resp := &canonical.Response{
		ID:    "msg_123",
		Model: "claude-sonnet-4-20250514",
		Choices: []canonical.Choice{
			{
				Index: 0,
				Message: canonical.Message{
					Role: canonical.RoleAssistant,
					Content: []canonical.ContentBlock{
						{Type: canonical.ContentTypeText, Text: "Hello!"},
					},
				},
			},
		},
		StopReason: canonical.StopReasonEnd,
		Usage: canonical.Usage{
			InputTokens:  10,
			OutputTokens: 5,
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

	// Check type is "message"
	var msgType string
	if err := json.Unmarshal(raw["type"], &msgType); err != nil {
		t.Fatalf("unmarshal type: %v", err)
	}
	if msgType != "message" {
		t.Fatalf("type = %q, want message", msgType)
	}

	// Check role
	var role string
	if err := json.Unmarshal(raw["role"], &role); err != nil {
		t.Fatalf("unmarshal role: %v", err)
	}
	if role != "assistant" {
		t.Fatalf("role = %q, want assistant", role)
	}

	// Check stop_reason mapped back
	var stopReason string
	if err := json.Unmarshal(raw["stop_reason"], &stopReason); err != nil {
		t.Fatalf("unmarshal stop_reason: %v", err)
	}
	if stopReason != "end_turn" {
		t.Fatalf("stop_reason = %q, want end_turn", stopReason)
	}

	// Check content
	var content []anthropicContentBlock
	if err := json.Unmarshal(raw["content"], &content); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if len(content) != 1 || content[0].Type != "text" || content[0].Text != "Hello!" {
		t.Fatalf("content = %+v, want [{type:text, text:Hello!}]", content)
	}

	// Check usage
	var usage anthropicUsage
	if err := json.Unmarshal(raw["usage"], &usage); err != nil {
		t.Fatalf("unmarshal usage: %v", err)
	}
	if usage.InputTokens != 10 || usage.OutputTokens != 5 {
		t.Fatalf("usage = %+v, want input=10, output=5", usage)
	}
}

func TestDecodeResponse(t *testing.T) {
	body := `{
		"id": "msg_abc",
		"type": "message",
		"role": "assistant",
		"content": [{"type": "text", "text": "Sure!"}],
		"model": "claude-sonnet-4-20250514",
		"stop_reason": "end_turn",
		"usage": {"input_tokens": 20, "output_tokens": 8}
	}`

	a := NewAdapter()
	resp, err := a.DecodeResponse([]byte(body), nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}

	if resp.ID != "msg_abc" {
		t.Fatalf("ID = %q, want msg_abc", resp.ID)
	}
	if resp.Model != "claude-sonnet-4-20250514" {
		t.Fatalf("Model = %q", resp.Model)
	}
	if resp.StopReason != canonical.StopReasonEnd {
		t.Fatalf("StopReason = %q, want %q", resp.StopReason, canonical.StopReasonEnd)
	}
	if resp.Usage.InputTokens != 20 {
		t.Fatalf("InputTokens = %d, want 20", resp.Usage.InputTokens)
	}
	if resp.Usage.OutputTokens != 8 {
		t.Fatalf("OutputTokens = %d, want 8", resp.Usage.OutputTokens)
	}
	if len(resp.Choices) != 1 {
		t.Fatalf("len(Choices) = %d, want 1", len(resp.Choices))
	}
	if resp.Choices[0].Message.Content[0].Text != "Sure!" {
		t.Fatalf("text = %q, want Sure!", resp.Choices[0].Message.Content[0].Text)
	}
}

func TestDecodeStreamEvent_TextDelta(t *testing.T) {
	data := `{"index":0,"delta":{"type":"text_delta","text":"Hello"}}`

	a := NewAdapter()
	evts, err := a.DecodeStreamEvent("content_block_delta", []byte(data))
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
	if evt.Index != 0 {
		t.Fatalf("Index = %d, want 0", evt.Index)
	}
}

func TestDecodeStreamEvent_RejectsMalformedControlAndUnknownPayloads(t *testing.T) {
	tests := []struct {
		name      string
		eventType string
		data      string
	}{
		{name: "ping malformed object", eventType: "ping", data: `{"type":"ping"`},
		{name: "message stop scalar", eventType: "message_stop", data: `"message_stop"`},
		{name: "unknown event malformed array", eventType: "future_event", data: `[{"type":"future_event"}`},
	}

	a := NewAdapter()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := a.DecodeStreamEvent(tt.eventType, []byte(tt.data)); err == nil {
				t.Fatal("DecodeStreamEvent error = nil, want malformed wire payload rejected")
			}
		})
	}
}

func intPtr(v int) *int {
	return &v
}

func TestEncodeRequest_MaxTokensDefault(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "claude-sonnet-4-20250514",

		Messages: []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hi"}},
		}},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw anthropicRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}
	if raw.MaxTokens < 1 {
		t.Fatalf("MaxTokens = %d, want ≥1（Anthropic 上游要求 max_tokens 必须≥1）", raw.MaxTokens)
	}
}

func TestEncodeResponse_StopReasonNonEmpty(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		ID:    "msg_test001",
		Model: "claude-sonnet-4-20250514",

		Choices: []canonical.Choice{{
			Index: 0,
			Message: canonical.Message{
				Role:    canonical.RoleAssistant,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "hello"}},
			},
		}},
		Usage: canonical.Usage{InputTokens: 5, OutputTokens: 3},
	}
	data, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var raw anthropicResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.StopReason == "" {
		t.Fatal("stop_reason 为空字符串，Anthropic SDK 依赖此字段判断终止条件")
	}
}

func TestEncodeResponse_IDHasPrefix(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		ID:    "",
		Model: "claude-sonnet-4-20250514",
		Choices: []canonical.Choice{{
			Index: 0,
			Message: canonical.Message{
				Role:    canonical.RoleAssistant,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "ok"}},
			},
		}},
		StopReason: canonical.StopReasonEnd,
	}
	data, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var raw anthropicResponse
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.ID == "" {
		t.Fatal("id 为空，Anthropic 协议要求 id 非空且具有 msg_ 前缀")
	}
	if !strings.HasPrefix(raw.ID, "msg_") {
		t.Fatalf("id = %q，期望 msg_ 前缀", raw.ID)
	}
}

func TestEncodeRequest_ToolCallAndToolResult(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model:     "claude-sonnet-4-20250514",
		MaxTokens: 256,
		Messages: []canonical.Message{
			{
				Role:    canonical.RoleUser,
				Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "查天气"}},
			},
			{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "我来查一下"},
					{
						Type: canonical.ContentTypeToolCall,
						ToolCall: &canonical.ToolCall{
							ID:        "tool_abc123",
							Name:      "get_weather",
							Arguments: `{"city":"Beijing"}`,
						},
					},
				},
			},
			{

				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{
						Type: canonical.ContentTypeToolResult,
						ToolResult: &canonical.ToolResult{
							ToolCallID: "tool_abc123",
							Content:    `{"temp":22,"weather":"sunny"}`,
							IsError:    false,
						},
					},
				},
			},
		},
		Tools: []canonical.Tool{{
			Type:        "function",
			Name:        "get_weather",
			Description: "查询天气",
			Parameters:  map[string]any{"type": "object"},
		}},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw anthropicRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}

	if len(raw.Messages) != 3 {
		t.Fatalf("Messages 数量 = %d，期望 3（user/assistant/user-tool_result）", len(raw.Messages))
	}

	if raw.Messages[1].Role != "assistant" {
		t.Fatalf("Messages[1].Role = %q，期望 assistant", raw.Messages[1].Role)
	}
	var assistantBlocks []anthropicContentBlock
	if err := json.Unmarshal(raw.Messages[1].Content, &assistantBlocks); err != nil {
		t.Fatalf("unmarshal assistant content: %v", err)
	}
	if len(assistantBlocks) != 2 {
		t.Fatalf("assistant content 块数 = %d，期望 2（text+tool_use）", len(assistantBlocks))
	}
	if assistantBlocks[0].Type != "text" {
		t.Fatalf("assistant blocks[0].Type = %q，期望 text", assistantBlocks[0].Type)
	}
	toolUseBlock := assistantBlocks[1]
	if toolUseBlock.Type != "tool_use" {
		t.Fatalf("assistant blocks[1].Type = %q，期望 tool_use", toolUseBlock.Type)
	}
	if toolUseBlock.ID != "tool_abc123" {
		t.Fatalf("tool_use.id = %q，期望 tool_abc123", toolUseBlock.ID)
	}
	if toolUseBlock.Name != "get_weather" {
		t.Fatalf("tool_use.name = %q，期望 get_weather", toolUseBlock.Name)
	}

	if raw.Messages[2].Role != "user" {
		t.Fatalf("Messages[2].Role = %q，期望 user（tool_result 在 Anthropic 里作为 user 发送）", raw.Messages[2].Role)
	}
	var toolResultBlocks []anthropicContentBlock
	if err := json.Unmarshal(raw.Messages[2].Content, &toolResultBlocks); err != nil {
		t.Fatalf("unmarshal tool_result content: %v", err)
	}
	if len(toolResultBlocks) != 1 {
		t.Fatalf("tool_result 消息块数 = %d，期望 1", len(toolResultBlocks))
	}
	trBlock := toolResultBlocks[0]
	if trBlock.Type != "tool_result" {
		t.Fatalf("tool_result block.Type = %q，期望 tool_result", trBlock.Type)
	}
	if trBlock.ToolUseID != "tool_abc123" {
		t.Fatalf("tool_result.tool_use_id = %q，期望 tool_abc123", trBlock.ToolUseID)
	}
}

func TestEncodeRequest_ImageContentBase64(t *testing.T) {
	a := NewAdapter()
	const testData = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="
	req := &canonical.Request{
		Model:     "claude-sonnet-4-20250514",
		MaxTokens: 64,
		Messages: []canonical.Message{{
			Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "这张图是什么颜色？"},
				{
					Type: canonical.ContentTypeImage,
					Image: &canonical.ImageContent{
						Data:      testData,
						MediaType: "image/png",
					},
				},
			},
		}},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw anthropicRequest
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v body=%s", err, encoded)
	}

	var blocks []anthropicContentBlock
	if err := json.Unmarshal(raw.Messages[0].Content, &blocks); err != nil {
		t.Fatalf("unmarshal content: %v", err)
	}
	if len(blocks) != 2 {
		t.Fatalf("content 块数 = %d，期望 2（text+image）", len(blocks))
	}
	imgBlock := blocks[1]
	if imgBlock.Type != "image" {
		t.Fatalf("blocks[1].Type = %q，期望 image", imgBlock.Type)
	}
	if imgBlock.Source == nil {
		t.Fatal("image block.source 为 nil，图片数据未传递到上游")
	}
	if imgBlock.Source.Type != "base64" {
		t.Fatalf("image block.source.type = %q，期望 base64", imgBlock.Source.Type)
	}
	if imgBlock.Source.MediaType != "image/png" {
		t.Fatalf("image block.source.media_type = %q，期望 image/png", imgBlock.Source.MediaType)
	}
	if imgBlock.Source.Data == "" {
		t.Fatal("image block.source.data 为空，base64 数据丢失")
	}
	if imgBlock.Source.Data != testData {
		t.Fatalf("image block.source.data 不匹配，base64 数据损坏")
	}
}

func TestEncodeStreamEvent_CompleteSequence(t *testing.T) {
	a := NewAdapter()

	enc := a.NewStreamEncoder()

	events := []*canonical.StreamEvent{
		{
			Type:           canonical.StreamEventStart,
			ResponseID:     "msg_cross_001",
			Model:          "some-model",
			SourceProtocol: "openaicompat",
		},
		{
			Type:           canonical.StreamEventStart,
			Index:          0,
			SourceProtocol: "openaicompat",
		},
		{
			Type:           canonical.StreamEventDelta,
			Index:          0,
			SourceProtocol: "openaicompat",
			Delta:          &canonical.StreamDelta{Text: "Hello"},
		},
		{
			Type:           canonical.StreamEventDelta,
			Index:          0,
			SourceProtocol: "openaicompat",
			Delta:          &canonical.StreamDelta{Text: " world"},
		},
		{
			Type:           canonical.StreamEventDone,
			SourceProtocol: "openaicompat",
			FinishReason:   "end_turn",
			Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonEnd},
			Usage:          &canonical.Usage{InputTokens: 10, OutputTokens: 5},
		},
	}

	var allEventNames []string
	for _, evt := range events {
		encoded, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("EncodeStreamEvents(%v): %v", evt.Type, err)
		}
		for _, e := range encoded {
			allEventNames = append(allEventNames, e.EventName)
		}
	}

	hasMessageStart := false
	hasContentBlockStart := false
	hasContentBlockDelta := false
	hasContentBlockStop := false
	hasMessageDelta := false
	hasMessageStop := false
	for _, name := range allEventNames {
		switch name {
		case "message_start":
			hasMessageStart = true
		case "content_block_start":
			hasContentBlockStart = true
		case "content_block_delta":
			hasContentBlockDelta = true
		case "content_block_stop":
			hasContentBlockStop = true
		case "message_delta":
			hasMessageDelta = true
		case "message_stop":
			hasMessageStop = true
		}
	}

	if !hasMessageStart {
		t.Errorf("缺少 message_start 事件（实际事件序列：%v）", allEventNames)
	}
	if !hasContentBlockStart {
		t.Errorf("缺少 content_block_start 事件（实际事件序列：%v）", allEventNames)
	}
	if !hasContentBlockDelta {
		t.Errorf("缺少 content_block_delta 事件（实际事件序列：%v）", allEventNames)
	}
	if !hasContentBlockStop {
		t.Errorf("缺少 content_block_stop 事件（实际事件序列：%v）", allEventNames)
	}
	if !hasMessageDelta {
		t.Errorf("缺少 message_delta 事件（实际事件序列：%v）", allEventNames)
	}
	if !hasMessageStop {
		t.Errorf("缺少 message_stop 事件（实际事件序列：%v）", allEventNames)
	}
}

func TestEncodeStreamEvent_CompleteSequence_ToolUse(t *testing.T) {
	a := NewAdapter()
	enc := a.NewStreamEncoder()

	events := []*canonical.StreamEvent{
		{
			Type:           canonical.StreamEventStart,
			ResponseID:     "msg_tool_stream_001",
			Model:          "some-model",
			SourceProtocol: "openaicompat",
		},
		{
			Type:           canonical.StreamEventStart,
			Index:          0,
			SourceProtocol: "openaicompat",
			Delta: &canonical.StreamDelta{
				ToolCall: &canonical.ToolCallDelta{
					ID:   "call_xyz789",
					Name: "get_weather",
				},
			},
		},
		{
			Type:           canonical.StreamEventDelta,
			Index:          0,
			SourceProtocol: "openaicompat",
			Delta: &canonical.StreamDelta{
				ToolCall: &canonical.ToolCallDelta{Arguments: `{"city`},
			},
		},
		{
			Type:           canonical.StreamEventDelta,
			Index:          0,
			SourceProtocol: "openaicompat",
			Delta: &canonical.StreamDelta{
				ToolCall: &canonical.ToolCallDelta{Arguments: `":"Beijing"}`},
			},
		},
		{
			Type:           canonical.StreamEventDone,
			SourceProtocol: "openaicompat",
			FinishReason:   "tool_use",
			Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonToolUse},
			Usage:          &canonical.Usage{InputTokens: 20, OutputTokens: 10},
		},
	}

	var allEventNames []string
	var allPayloads [][]byte
	for _, evt := range events {
		encoded, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("EncodeStreamEvents(%v): %v", evt.Type, err)
		}
		for _, e := range encoded {
			allEventNames = append(allEventNames, e.EventName)
			allPayloads = append(allPayloads, e.Data)
		}
	}

	for i, name := range allEventNames {
		if name != "content_block_start" {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(allPayloads[i], &payload); err != nil {
			continue
		}
		cb, ok := payload["content_block"].(map[string]any)
		if !ok || cb["type"] != "tool_use" {
			continue
		}
		if id, _ := cb["id"].(string); id == "" {
			t.Errorf("content_block_start(tool_use).id 为空，A4 bug 未修复")
		}
		if name, _ := cb["name"].(string); name == "" {
			t.Errorf("content_block_start(tool_use).name 为空，A4 bug 未修复")
		}
	}

	required := map[string]bool{
		"message_start":       false,
		"content_block_start": false,
		"content_block_delta": false,
		"content_block_stop":  false,
		"message_delta":       false,
		"message_stop":        false,
	}
	for _, name := range allEventNames {
		if _, ok := required[name]; ok {
			required[name] = true
		}
	}
	for name, found := range required {
		if !found {
			t.Errorf("缺少事件 %s（实际序列：%v）", name, allEventNames)
		}
	}
}

func TestEncodeStreamEvent_ToolUseIDAndName(t *testing.T) {
	a := NewAdapter()

	evt := &canonical.StreamEvent{
		Type:           canonical.StreamEventStart,
		Index:          0,
		SourceProtocol: "openaicompat",
		Delta: &canonical.StreamDelta{
			ToolCall: &canonical.ToolCallDelta{
				ID:   "call_abc123",
				Name: "get_weather",
			},
		},
	}

	evtName, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		t.Fatalf("EncodeStreamEvent: %v", err)
	}
	if evtName != "content_block_start" {
		t.Fatalf("event name = %q，期望 content_block_start", evtName)
	}

	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	contentBlock, ok := payload["content_block"].(map[string]any)
	if !ok {
		t.Fatalf("payload.content_block 类型错误：%T", payload["content_block"])
	}
	if contentBlock["type"] != "tool_use" {
		t.Fatalf("content_block.type = %v，期望 tool_use", contentBlock["type"])
	}
	if id, _ := contentBlock["id"].(string); id == "" {
		t.Fatal("content_block.id 为空，流式 tool_use 缺少 id")
	}
	if name, _ := contentBlock["name"].(string); name == "" {
		t.Fatal("content_block.name 为空，流式 tool_use 缺少 name")
	}
	if contentBlock["id"] != "call_abc123" {
		t.Fatalf("content_block.id = %v，期望 call_abc123", contentBlock["id"])
	}
	if contentBlock["name"] != "get_weather" {
		t.Fatalf("content_block.name = %v，期望 get_weather", contentBlock["name"])
	}
}

func TestDecodeStreamEvent_MessageStop(t *testing.T) {
	data := `{"type":"message_stop"}`

	a := NewAdapter()
	evts, err := a.DecodeStreamEvent("message_stop", []byte(data))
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

func TestDecodeStreamEvent_RealAnthropicUsageSnapshots(t *testing.T) {
	a := NewAdapter()

	startData := []byte(`{"type":"message_start","message":{"model":"claude-3-7-sonnet-20250219","id":"msg_01P7nF1bmxyzFZjF8zwbUDBM","type":"message","role":"assistant","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":394,"cache_creation_input_tokens":3,"cache_read_input_tokens":5,"output_tokens":1,"service_tier":"standard"}}}`)
	startEvts, err := a.DecodeStreamEvent("message_start", startData)
	if err != nil {
		t.Fatalf("DecodeStreamEvent(message_start): %v", err)
	}
	if len(startEvts) == 0 {
		t.Fatal("DecodeStreamEvent(message_start) returned 0 events")
	}
	start := startEvts[0]
	if start.Type != canonical.StreamEventStart {
		t.Fatalf("message_start Type = %q, want start", start.Type)
	}
	if start.Usage == nil {
		t.Fatal("message_start Usage is nil")
	}
	if start.ProviderResponseID != "msg_01P7nF1bmxyzFZjF8zwbUDBM" || start.Model != "claude-3-7-sonnet-20250219" {
		t.Fatalf("message_start finalization fields = response:%q model:%q", start.ProviderResponseID, start.Model)
	}

	if start.Usage.InputTokens != 402 || start.Usage.OutputTokens != 1 ||
		start.Usage.CacheWriteTokens != 3 || start.Usage.CacheReadTokens != 5 {
		t.Fatalf("message_start usage = %+v, want input=402 output=1 cache_write=3 cache_read=5", *start.Usage)
	}
	if start.Usage.TotalTokens != 0 {
		t.Fatalf("message_start TotalTokens = %d, want 0 because Anthropic did not provide an explicit total", start.Usage.TotalTokens)
	}

	deltaData := []byte(`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"input_tokens":394,"cache_creation_input_tokens":3,"cache_read_input_tokens":5,"output_tokens":79}}`)
	deltaEvts, err := a.DecodeStreamEvent("message_delta", deltaData)
	if err != nil {
		t.Fatalf("DecodeStreamEvent(message_delta): %v", err)
	}
	if len(deltaEvts) == 0 {
		t.Fatal("DecodeStreamEvent(message_delta) returned 0 events")
	}
	delta := deltaEvts[0]
	if delta.Type != canonical.StreamEventDelta {
		t.Fatalf("message_delta Type = %q, want delta", delta.Type)
	}
	if delta.Delta == nil || delta.Delta.StopReason != canonical.StopReasonToolUse {
		t.Fatalf("message_delta stop reason = %+v, want tool_use", delta.Delta)
	}
	if delta.Usage == nil {
		t.Fatal("message_delta Usage is nil")
	}
	if delta.Usage.InputTokens != 402 || delta.Usage.OutputTokens != 79 ||
		delta.Usage.CacheWriteTokens != 3 || delta.Usage.CacheReadTokens != 5 {
		t.Fatalf("message_delta usage = %+v, want input=402 output=79 cache_write=3 cache_read=5", *delta.Usage)
	}
	if delta.Usage.TotalTokens != 0 {
		t.Fatalf("message_delta TotalTokens = %d, want 0 because Anthropic did not provide an explicit total", delta.Usage.TotalTokens)
	}
}

func TestDecodeStreamEvent_AnthropicExplicitTotalTokens(t *testing.T) {
	a := NewAdapter()

	data := []byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":11,"output_tokens":7,"total_tokens":25}}`)
	evts, err := a.DecodeStreamEvent("message_delta", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent(message_delta): %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent(message_delta) returned 0 events")
	}
	evt := evts[0]
	if evt.Usage == nil {
		t.Fatal("Usage is nil")
	}
	if evt.Usage.InputTokens != 11 || evt.Usage.OutputTokens != 7 || evt.Usage.TotalTokens != 25 {
		t.Fatalf("usage = %+v, want input=11 output=7 explicit total=25", *evt.Usage)
	}
	if !evt.ExtractedMappings.Contains("usage.total_tokens") {
		t.Fatalf("extracted mappings = %+v, want usage.total_tokens marked", evt.ExtractedMappings.Entries)
	}
}

func TestRoundtrip(t *testing.T) {
	original := `{
		"model": "claude-sonnet-4-20250514",
		"max_tokens": 512,
		"stream": true,
		"system": "Be concise.",
		"messages": [
			{"role": "user", "content": "Hi"},
			{"role": "assistant", "content": [{"type": "text", "text": "Hey!"}]},
			{"role": "user", "content": "Bye"}
		],
		"tools": [
			{
				"name": "search",
				"description": "Search the web",
				"input_schema": {"type": "object"}
			}
		],
		"tool_choice": {"type": "auto"}
	}`

	a := NewAdapter()

	// Decode
	req, err := a.DecodeRequest([]byte(original), http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	// Encode back
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	// Decode again
	req2, err := a.DecodeRequest(encoded, http.Header{})
	if err != nil {
		t.Fatalf("re-DecodeRequest: %v", err)
	}

	// Verify key fields preserved
	if req2.Model != req.Model {
		t.Fatalf("Model changed: %q -> %q", req.Model, req2.Model)
	}
	if req2.MaxTokens != req.MaxTokens {
		t.Fatalf("MaxTokens changed: %d -> %d", req.MaxTokens, req2.MaxTokens)
	}
	if req2.Stream != req.Stream {
		t.Fatalf("Stream changed: %v -> %v", req.Stream, req2.Stream)
	}
	if req2.SystemPrompt != req.SystemPrompt {
		t.Fatalf("SystemPrompt changed: %q -> %q", req.SystemPrompt, req2.SystemPrompt)
	}
	if len(req2.Messages) != len(req.Messages) {
		t.Fatalf("Messages count changed: %d -> %d", len(req.Messages), len(req2.Messages))
	}
	if len(req2.Tools) != len(req.Tools) {
		t.Fatalf("Tools count changed: %d -> %d", len(req.Tools), len(req2.Tools))
	}
	if req2.Tools[0].Name != req.Tools[0].Name {
		t.Fatalf("Tool name changed: %q -> %q", req.Tools[0].Name, req2.Tools[0].Name)
	}
	if req2.ToolChoice == nil || req2.ToolChoice.Type != req.ToolChoice.Type {
		t.Fatalf("ToolChoice changed")
	}
}

func TestAdapterImplementsStreamEncoderFactory(t *testing.T) {
	var a protocol.Adapter = NewAdapter()
	factory, ok := a.(protocol.StreamEncoderFactory)
	if !ok {
		t.Fatal("anthropic *Adapter 未满足 protocol.StreamEncoderFactory,有状态流式编码不会生效")
	}
	enc := factory.NewStreamEncoder()
	if enc == nil {
		t.Fatal("NewStreamEncoder 返回 nil")
	}
	out, err := protocol.EncodePreparedStreamEvents(enc, &canonical.StreamEvent{
		Type:  canonical.StreamEventDelta,
		Delta: &canonical.StreamDelta{Text: "hi"},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	var names []string
	for _, e := range out {
		names = append(names, e.EventName)
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "message_start") || !strings.Contains(joined, "content_block_start") {
		t.Fatalf("首个 delta 应补 message_start + content_block_start,实际事件: %v", names)
	}
}

func TestStreamEncoder_C1_NoDuplicateContentBlockStart(t *testing.T) {
	a := NewAdapter()
	enc := a.NewStreamEncoder()

	events := []*canonical.StreamEvent{
		{
			Type:           canonical.StreamEventStart,
			ResponseID:     "msg_dup_test",
			Model:          "gpt-4o",
			SourceProtocol: "openairesponses",
		},
		{

			Type:           canonical.StreamEventStart,
			Index:          0,
			SourceProtocol: "openairesponses",
		},
		{
			Type:           canonical.StreamEventDelta,
			Index:          0,
			SourceProtocol: "openairesponses",
			Delta:          &canonical.StreamDelta{Text: "hello"},
		},
		{
			Type:           canonical.StreamEventDone,
			SourceProtocol: "openairesponses",
			FinishReason:   "end_turn",
		},
	}

	var allEvents []string
	for _, evt := range events {
		encoded, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("EncodeStreamEvents(%v index=%d): %v", evt.Type, evt.Index, err)
		}
		for _, e := range encoded {
			allEvents = append(allEvents, e.EventName)
		}
	}

	count := 0
	for _, name := range allEvents {
		if name == "content_block_start" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("content_block_start 出现 %d 次，期望恰好 1 次（实际事件序列: %v）", count, allEvents)
	}
}

func TestStreamEncoder_C1_ThreeStartsSameIndex(t *testing.T) {
	a := NewAdapter()
	enc := a.NewStreamEncoder()

	events := []*canonical.StreamEvent{
		// message-level start
		{Type: canonical.StreamEventStart, ResponseID: "r1", SourceProtocol: "openairesponses"},

		{Type: canonical.StreamEventStart, Index: 0, SourceProtocol: "openairesponses"},

		{Type: canonical.StreamEventStart, Index: 0, SourceProtocol: "openairesponses"},
		{Type: canonical.StreamEventDelta, Index: 0, Delta: &canonical.StreamDelta{Text: "x"}, SourceProtocol: "openairesponses"},
		{Type: canonical.StreamEventDone, SourceProtocol: "openairesponses"},
	}

	var names []string
	for _, evt := range events {
		out, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("EncodeStreamEvents: %v", err)
		}
		for _, e := range out {
			names = append(names, e.EventName)
		}
	}

	count := 0
	for _, n := range names {
		if n == "content_block_start" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("content_block_start 出现 %d 次，期望恰好 1 次（序列: %v）", count, names)
	}
}

func TestStreamEncoder_C2_GeminiTailEventsComplete(t *testing.T) {
	tests := []struct {
		name string
		done *canonical.StreamEvent
	}{
		{
			name: "done_with_delta_stop_reason",
			done: &canonical.StreamEvent{
				Type:           canonical.StreamEventDone,
				SourceProtocol: "gemini",
				Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonEnd},
			},
		},
		{
			name: "done_with_finish_reason_field",
			done: &canonical.StreamEvent{
				Type:           canonical.StreamEventDone,
				SourceProtocol: "gemini",
				FinishReason:   "end_turn",
			},
		},
		{
			name: "done_with_stop_stop_reason",

			done: &canonical.StreamEvent{
				Type:           canonical.StreamEventDone,
				SourceProtocol: "gemini",
				Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonStop},
			},
		},
		{
			name: "done_empty_no_delta",

			done: &canonical.StreamEvent{
				Type:           canonical.StreamEventDone,
				SourceProtocol: "gemini",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := NewAdapter()
			enc := a.NewStreamEncoder()

			_, err := protocol.EncodePreparedStreamEvents(enc, &canonical.StreamEvent{
				Type:           canonical.StreamEventDelta,
				Index:          0,
				SourceProtocol: "gemini",
				Delta:          &canonical.StreamDelta{Text: "partial"},
			})
			if err != nil {
				t.Fatalf("喂 delta: %v", err)
			}

			out, err := protocol.EncodePreparedStreamEvents(enc, tc.done)
			if err != nil {
				t.Fatalf("喂 done: %v", err)
			}

			var names []string
			for _, e := range out {
				names = append(names, e.EventName)
			}

			hasStop := false
			hasMsgDelta := false
			hasMsgStop := false
			for _, n := range names {
				switch n {
				case "content_block_stop":
					hasStop = true
				case "message_delta":
					hasMsgDelta = true
				case "message_stop":
					hasMsgStop = true
				}
			}
			if !hasStop {
				t.Errorf("缺少 content_block_stop（实际: %v）", names)
			}
			if !hasMsgDelta {
				t.Errorf("缺少 message_delta（实际: %v）", names)
			}
			if !hasMsgStop {
				t.Errorf("缺少 message_stop（实际: %v）", names)
			}
		})
	}
}

func TestStreamEncoder_C2_EmptyStreamTailComplete(t *testing.T) {
	a := NewAdapter()
	enc := a.NewStreamEncoder()

	out, err := protocol.EncodePreparedStreamEvents(enc, &canonical.StreamEvent{
		Type:           canonical.StreamEventDone,
		SourceProtocol: "gemini",
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents(done): %v", err)
	}

	var names []string
	for _, e := range out {
		names = append(names, e.EventName)
	}

	required := []string{"message_start", "message_delta", "message_stop"}
	for _, r := range required {
		found := false
		for _, n := range names {
			if n == r {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("空流 done 缺少 %s（实际: %v）", r, names)
		}
	}
}

func TestReverseMapStopReason_EndTurnMapping(t *testing.T) {
	tests := []struct {
		reason   canonical.StopReason
		wantWire string
	}{
		{canonical.StopReasonEnd, "end_turn"},
		{canonical.StopReasonStop, "end_turn"},
		{canonical.StopReasonMaxTokens, "max_tokens"},
		{canonical.StopReasonToolUse, "tool_use"},
	}
	for _, tc := range tests {
		got := reverseMapStopReason(tc.reason)
		if got != tc.wantWire {
			t.Errorf("reverseMapStopReason(%q) = %q，期望 %q", tc.reason, got, tc.wantWire)
		}
	}
}

func TestStreamEncoder_C3_StopReasonInMessageDelta(t *testing.T) {
	tests := []struct {
		name         string
		canonReason  canonical.StopReason
		finishReason string
		wantWire     string
	}{
		{"end_turn_from_delta", canonical.StopReasonEnd, "", "end_turn"},
		{"stop_from_delta", canonical.StopReasonStop, "", "end_turn"},
		{"max_tokens_from_delta", canonical.StopReasonMaxTokens, "", "max_tokens"},
		{"tool_use_from_delta", canonical.StopReasonToolUse, "", "tool_use"},
		{"end_turn_from_finish_reason", "", "end_turn", "end_turn"},
		{"stop_from_finish_reason", "", "stop", "end_turn"},
		{"empty_fallback", "", "", "end_turn"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := NewAdapter()
			enc := a.NewStreamEncoder()

			var deltaStop *canonical.StreamDelta
			if tc.canonReason != "" {
				deltaStop = &canonical.StreamDelta{StopReason: tc.canonReason}
			}
			done := &canonical.StreamEvent{
				Type:           canonical.StreamEventDone,
				SourceProtocol: "gemini",
				FinishReason:   tc.finishReason,
				Delta:          deltaStop,
			}
			out, err := protocol.EncodePreparedStreamEvents(enc, done)
			if err != nil {
				t.Fatalf("EncodeStreamEvents: %v", err)
			}

			for _, e := range out {
				if e.EventName != "message_delta" {
					continue
				}
				var payload map[string]any
				if err := json.Unmarshal(e.Data, &payload); err != nil {
					t.Fatalf("unmarshal message_delta: %v", err)
				}
				delta, _ := payload["delta"].(map[string]any)
				if delta == nil {
					t.Fatalf("message_delta.delta 为 nil")
				}
				gotReason, _ := delta["stop_reason"].(string)
				if gotReason != tc.wantWire {
					t.Errorf("message_delta.delta.stop_reason = %q，期望 %q", gotReason, tc.wantWire)
				}
				return
			}
			t.Error("未找到 message_delta 事件")
		})
	}
}

func TestDecodeStreamEvent_ToolUseStart_FillsToolCallDelta(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{
		"type": "content_block_start",
		"index": 1,
		"content_block": {
			"type": "tool_use",
			"id": "toolu_01XFDUDYJgAF3d8z67duFTWh",
			"name": "get_weather",
			"input": {}
		}
	}`)
	evts, err := a.DecodeStreamEvent("content_block_start", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]
	if evt.Type != canonical.StreamEventStart {
		t.Fatalf("Type = %q，期望 start", evt.Type)
	}

	if evt.Delta == nil || evt.Delta.ToolCall == nil {
		t.Fatal("Delta.ToolCall 为 nil，D-1 已知路径出错")
	}
	if evt.Delta.ToolCall.ID != "toolu_01XFDUDYJgAF3d8z67duFTWh" {
		t.Errorf("Delta.ToolCall.ID = %q，期望 toolu_01XFDUDYJgAF3d8z67duFTWh", evt.Delta.ToolCall.ID)
	}
	if evt.Delta.ToolCall.Name != "get_weather" {
		t.Errorf("Delta.ToolCall.Name = %q，期望 get_weather", evt.Delta.ToolCall.Name)
	}

	if len(evt.ToolCallDelta) == 0 {
		t.Fatal("ToolCallDelta 为空，D-1 修复不完整：EncodeStreamEvent 的 openaicompat 下游需要此字段")
	}
	if evt.ToolCallDelta[0].ID != "toolu_01XFDUDYJgAF3d8z67duFTWh" {
		t.Errorf("ToolCallDelta[0].ID = %q，期望 toolu_01XFDUDYJgAF3d8z67duFTWh", evt.ToolCallDelta[0].ID)
	}
	if evt.ToolCallDelta[0].Name != "get_weather" {
		t.Errorf("ToolCallDelta[0].Name = %q，期望 get_weather", evt.ToolCallDelta[0].Name)
	}
}

func TestDecodeStreamEvent_MessageStart_FillsModel(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{
		"type": "message_start",
		"message": {
			"id": "msg_01abc",
			"model": "claude-haiku-4-5-20251001",
			"type": "message",
			"role": "assistant",
			"content": [],
			"stop_reason": null,
			"usage": {"input_tokens": 10, "output_tokens": 0}
		}
	}`)
	evts, err := a.DecodeStreamEvent("message_start", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]
	if evt.Model != "claude-haiku-4-5-20251001" {
		t.Errorf("StreamEvent.Model = %q，期望 claude-haiku-4-5-20251001（D-2）", evt.Model)
	}
	if evt.ResponseID != "msg_01abc" {
		t.Errorf("StreamEvent.ResponseID = %q，期望 msg_01abc", evt.ResponseID)
	}
}

func TestStreamEncoder_D3_IndexConsistency(t *testing.T) {
	a := NewAdapter()
	enc := a.NewStreamEncoder()

	events := []*canonical.StreamEvent{
		{
			Type:           canonical.StreamEventDelta,
			Index:          2,
			SourceProtocol: "openaicompat",
			Delta:          &canonical.StreamDelta{Text: "hi"},
		},
		{
			Type:           canonical.StreamEventDone,
			SourceProtocol: "openaicompat",
			FinishReason:   "end_turn",
		},
	}

	type indexedEvent struct {
		name  string
		index int
	}

	var captured []indexedEvent
	for _, evt := range events {
		out, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("EncodeStreamEvents: %v", err)
		}
		for _, e := range out {
			var payload map[string]any
			if err := json.Unmarshal(e.Data, &payload); err == nil {
				idx := 0
				if v, ok := payload["index"].(float64); ok {
					idx = int(v)
				}
				captured = append(captured, indexedEvent{name: e.EventName, index: idx})
			}
		}
	}

	startIdx := -1
	stopIdx := -2
	deltaIdx := -3
	for _, e := range captured {
		switch e.name {
		case "content_block_start":
			startIdx = e.index
		case "content_block_stop":
			stopIdx = e.index
		case "content_block_delta":
			deltaIdx = e.index
		}
	}

	if startIdx != 0 {
		t.Errorf("content_block_start.index = %d，期望 0", startIdx)
	}
	if deltaIdx != 0 {
		t.Errorf("content_block_delta.index = %d，期望 0", deltaIdx)
	}
	if stopIdx != 0 {
		t.Errorf("content_block_stop.index = %d，期望 0（D-3：stop 应与内容帧 index 一致）", stopIdx)
	}
}

func TestStreamEncoder_C1_FullSequenceNoRepeatStart(t *testing.T) {
	a := NewAdapter()
	enc := a.NewStreamEncoder()

	events := []*canonical.StreamEvent{

		{Type: canonical.StreamEventStart, ResponseID: "resp_abc", Model: "gpt-5", SourceProtocol: "openairesponses"},

		{Type: canonical.StreamEventStart, Index: 0, SourceProtocol: "openairesponses"},

		{Type: canonical.StreamEventStart, Index: 0, SourceProtocol: "openairesponses"},

		{Type: canonical.StreamEventDelta, Index: 0, Delta: &canonical.StreamDelta{Text: "answer"}, SourceProtocol: "openairesponses"},
		// done
		{Type: canonical.StreamEventDone, SourceProtocol: "openairesponses", FinishReason: "end_turn",
			Usage: &canonical.Usage{InputTokens: 5, OutputTokens: 3}},
	}

	var allNames []string
	for _, evt := range events {
		out, err := protocol.EncodePreparedStreamEvents(enc, evt)
		if err != nil {
			t.Fatalf("EncodeStreamEvents(%v idx=%d): %v", evt.Type, evt.Index, err)
		}
		for _, e := range out {
			allNames = append(allNames, e.EventName)
		}
	}

	count := 0
	for _, n := range allNames {
		if n == "content_block_start" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("content_block_start 出现 %d 次，期望 1 次（BUG-8 复现测试）（序列: %v）", count, allNames)
	}

	required := []string{"content_block_stop", "message_delta", "message_stop"}
	for _, r := range required {
		found := false
		for _, n := range allNames {
			if n == r {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("缺少事件 %s（序列: %v）", r, allNames)
		}
	}
}

func TestStreamEncoderDoneWithInlineText(t *testing.T) {
	factory, ok := protocol.Adapter(NewAdapter()).(protocol.StreamEncoderFactory)
	if !ok {
		t.Fatal("anthropic Adapter 未实现 StreamEncoderFactory")
	}
	enc := factory.NewStreamEncoder()
	out, err := protocol.EncodePreparedStreamEvents(enc, &canonical.StreamEvent{
		Type:  canonical.StreamEventDone,
		Delta: &canonical.StreamDelta{Text: "1, 2, 3", StopReason: canonical.StopReasonEnd},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	var names []string
	var sawText bool
	for _, e := range out {
		names = append(names, e.EventName)
		if e.EventName == "content_block_delta" && strings.Contains(string(e.Data), "1, 2, 3") {
			sawText = true
		}
	}
	joined := strings.Join(names, ",")
	for _, want := range []string{"message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("缺事件 %s,实际 %v", want, names)
		}
	}
	if !sawText {
		t.Fatalf("content_block_delta 未含末尾文本,事件=%v", names)
	}
}
