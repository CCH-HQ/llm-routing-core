package openairesponses

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestDecodeEncodeResponse(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"model":"gpt-5","input":"hello","instructions":"be brief"}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Model != "gpt-5" {
		t.Fatalf("Model = %q, want gpt-5", req.Model)
	}
	if len(req.Messages) != 2 || req.Messages[0].Role != canonical.RoleSystemInstruction || !req.Messages[0].Synthetic || req.Messages[1].Role != canonical.RoleUser {
		t.Fatalf("Messages = %+v, want synthetic system instruction plus one user message", req.Messages)
	}
	if req.SystemPrompt != "be brief" {
		t.Fatalf("SystemPrompt = %q, want be brief", req.SystemPrompt)
	}

	respBody := []byte(`{"id":"resp_123","object":"response","model":"gpt-5","status":"completed","output":[{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hi there"}]}],"usage":{"input_tokens":3,"output_tokens":2,"total_tokens":5}}`)
	resp, err := a.DecodeResponse(respBody, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if len(resp.Choices) != 1 {
		t.Fatalf("len(Choices) = %d, want 1", len(resp.Choices))
	}
	if got := resp.Choices[0].Message.Content[0].Text; got != "hi there" {
		t.Fatalf("text = %q, want hi there", got)
	}
}

func TestDecodeRequest_StreamAndResponseFormat(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model":"gpt-5",
		"input":"hello",
		"stream":true,
		"text":{"format":{"type":"json_schema","json_schema":{"name":"answer","schema":{"type":"object"},"strict":true}}}
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if !req.Stream {
		t.Fatal("Stream = false, want true")
	}
	if req.ResponseFormat == nil || req.ResponseFormat.Type != "json_schema" || req.ResponseFormat.Name != "answer" {
		t.Fatalf("ResponseFormat = %+v, want json_schema answer", req.ResponseFormat)
	}
}

func TestEncodeDecodeResponseImageGenerationCall(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeResponse(&canonical.Response{
		ID:    "resp_123",
		Model: "gpt-5",
		Choices: []canonical.Choice{{
			Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{
				Type:  canonical.ContentTypeImage,
				Image: &canonical.ImageContent{Data: "data:image/png;base64,aW1n", MediaType: "image/png"},
			}}},
		}},
		Usage: canonical.Usage{InputTokens: 1, OutputTokens: 2, TotalTokens: 3},
	})
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	var raw responseObject
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal response: %v body=%s", err, encoded)
	}
	if len(raw.Output) != 1 || raw.Output[0].Type != "image_generation_call" || raw.Output[0].Result != "aW1n" {
		t.Fatalf("Output = %+v, want image_generation_call result", raw.Output)
	}

	decoded, err := a.DecodeResponse(encoded, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if len(decoded.Choices) != 1 || len(decoded.Choices[0].Message.Content) != 1 || decoded.Choices[0].Message.Content[0].Image == nil {
		t.Fatalf("decoded Choices = %+v, want image content", decoded.Choices)
	}
}

func TestDecodeEncodeRequestReasoning(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"model":"gpt-5","input":"hello","reasoning":{"effort":"high","summary":"auto"}}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning == nil {
		t.Fatal("Reasoning is nil, want decoded request reasoning config")
	}
	if req.Reasoning.Effort != "high" {
		t.Fatalf("Reasoning.Effort = %q, want high", req.Reasoning.Effort)
	}
	if req.Reasoning.Summary != "auto" {
		t.Fatalf("Reasoning.Summary = %q, want auto", req.Reasoning.Summary)
	}

	encoded, err := a.EncodeRequest(&canonical.Request{
		Model: "gpt-5",
		Reasoning: &canonical.ReasoningConfig{
			Effort:  "medium",
			Summary: "concise",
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
		Reasoning struct {
			Effort  string `json:"effort"`
			Summary string `json:"summary"`
		} `json:"reasoning"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.Reasoning.Effort != "medium" {
		t.Fatalf("encoded reasoning.effort = %q, want medium", raw.Reasoning.Effort)
	}
	if raw.Reasoning.Summary != "concise" {
		t.Fatalf("encoded reasoning.summary = %q, want concise", raw.Reasoning.Summary)
	}
}

func TestDecodeRequestFlatFunctionTool(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model":"gpt-5",
		"input":"hello",
		"tools":[{
			"type":"function",
			"name":"get_weather",
			"description":"Return weather.",
			"parameters":{"type":"object","properties":{"location":{"type":"string"}}}
		}],
		"tool_choice":"auto"
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Tools) != 1 {
		t.Fatalf("len(Tools) = %d, want 1", len(req.Tools))
	}
	if req.Tools[0].Name != "get_weather" || req.Tools[0].Description != "Return weather." {
		t.Fatalf("Tool = %+v, want decoded flat function tool", req.Tools[0])
	}
	if req.Tools[0].Parameters["type"] != "object" {
		t.Fatalf("Tool.Parameters = %+v, want schema", req.Tools[0].Parameters)
	}
	if req.ToolChoice == nil || req.ToolChoice.Type != "auto" {
		t.Fatalf("ToolChoice = %+v, want auto", req.ToolChoice)
	}
}

func TestDecodeEncodeRequestMultimodalInput(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model":"gpt-5",
		"input":[{
			"role":"user",
			"content":[
				{"type":"input_text","text":"Describe these files"},
				{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgo="},
				{"type":"input_file","filename":"sample.pdf","file_data":"data:application/pdf;base64,JVBERi0xLjQ="}
			]
		}]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Messages) != 1 || len(req.Messages[0].Content) != 3 {
		t.Fatalf("Messages = %+v, want three content blocks", req.Messages)
	}
	if req.Messages[0].Content[1].Image == nil || req.Messages[0].Content[1].Image.URL == "" {
		t.Fatalf("image content = %+v, want input_image", req.Messages[0].Content[1])
	}
	if req.Messages[0].Content[2].Document == nil || req.Messages[0].Content[2].Document.Name != "sample.pdf" || req.Messages[0].Content[2].Document.MediaType != "application/pdf" {
		t.Fatalf("document content = %+v, want input_file PDF", req.Messages[0].Content[2])
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Input []struct {
			Content []responseContentItem `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if raw.Input[0].Content[1].Type != "input_image" || raw.Input[0].Content[1].ImageURL == "" {
		t.Fatalf("encoded image item = %+v", raw.Input[0].Content[1])
	}
	if raw.Input[0].Content[2].Type != "input_file" || raw.Input[0].Content[2].Filename != "sample.pdf" || raw.Input[0].Content[2].FileData == "" {
		t.Fatalf("encoded file item = %+v", raw.Input[0].Content[2])
	}
}

func TestDecodeEncodeRequestWebSearchTool(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model":"gpt-5",
		"input":"Use web search for a current answer.",
		"tools":[{
			"type":"web_search",
			"search_context_size":"low",
			"filters":{"allowed_domains":["example.com"]},
			"user_location":{"type":"approximate","city":"Hong Kong","country":"HK"}
		}]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if len(req.Tools) != 1 || req.Tools[0].Type != "web_search_20250305" || req.Tools[0].Name != "web_search" {
		t.Fatalf("Tools = %+v, want canonical web search tool", req.Tools)
	}
	if got := req.Tools[0].Config["source_type"]; got != "web_search" {
		t.Fatalf("source_type = %v, want web_search", got)
	}
	allowed, ok := req.Tools[0].Config["allowed_domains"].([]string)
	if !ok || len(allowed) != 1 || allowed[0] != "example.com" {
		t.Fatalf("allowed_domains = %+v, want example.com", req.Tools[0].Config["allowed_domains"])
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Tools []responseTool `json:"tools"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v", err)
	}
	if len(raw.Tools) != 1 || raw.Tools[0].Type != "web_search" || raw.Tools[0].SearchContextSize != "low" {
		t.Fatalf("encoded tools = %+v, want web_search", raw.Tools)
	}
	if got := raw.Tools[0].Filters["allowed_domains"]; got == nil {
		t.Fatalf("encoded filters = %+v, want allowed_domains", raw.Tools[0].Filters)
	}
}

func TestResponsesStreamFailedKeepsUpstreamError(t *testing.T) {
	evts, err := NewAdapter().DecodeStreamEvent("response.failed",
		[]byte(`{"type":"response.failed","response":{"id":"r","status":"failed","error":{"code":"server_error","message":"upstream overloaded"}}}`))
	if err != nil || len(evts) != 1 {
		t.Fatalf("decode = %v, %v", evts, err)
	}
	if got := evts[0].Error; evts[0].Type != canonical.StreamEventError || got == nil || got.Type != "server_error" || got.Message != "upstream overloaded" {
		t.Fatalf("error event = %+v / %+v, want server_error / upstream overloaded", evts[0], got)
	}
}

func TestResponsesStreamContextOverflowRoundTrip(t *testing.T) {
	const code = "context_length_exceeded"
	a := NewAdapter()
	for _, tc := range []struct{ event, data string }{
		{"response.failed", `{"type":"response.failed","response":{"id":"resp_overflow","status":"failed","error":{"code":"context_length_exceeded","message":"too much input"}}}`},
		{"error", `{"type":"error","code":"context_length_exceeded","message":"too much input"}`},
		{"error", `{"type":"error","error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"too much input"}}`},
	} {
		t.Run(tc.data, func(t *testing.T) {
			raw := []byte(tc.data)
			fast, ok := a.NewStreamFrameReader().ReadStreamFrame(tc.event, raw)
			if !ok || fast.Error == nil || fast.Error.Code != code {
				t.Fatalf("frame facts = %+v, want %s", fast, code)
			}
			decoded, err := a.DecodeStreamEvent(tc.event, raw)
			if err != nil || len(decoded) != 1 || decoded[0].Error == nil || decoded[0].Error.Code != code {
				t.Fatalf("decode = %+v, %v, want %s", decoded, err, code)
			}
			evt := &canonical.StreamEvent{Type: canonical.StreamEventError, Error: &canonical.StreamError{
				Type: "invalid_request_error", Code: code, Message: decoded[0].Error.Message,
			}}
			frames, err := protocol.EncodePreparedStreamEvents(a.NewStreamEncoder(), evt)
			if err != nil || len(frames) != 1 {
				t.Fatalf("encode = %+v, %v, want one terminal", frames, err)
			}
			name, data, err := a.EncodeStreamEvent(evt)
			if err != nil {
				t.Fatal(err)
			}
			for _, frame := range []protocol.EncodedStreamEvent{frames[0], {EventName: name, Data: data}} {
				if frame.EventName != "response.failed" || gjson.GetBytes(frame.Data, "response.error.code").String() != code ||
					gjson.GetBytes(frame.Data, "response.error.message").String() != "too much input" {
					t.Fatalf("terminal = %s %s", frame.EventName, frame.Data)
				}
			}
		})
	}
}

func TestResponsesStreamEvents(t *testing.T) {
	a := NewAdapter()

	startEvts, err := a.DecodeStreamEvent("", []byte(`{"type":"response.created"}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(start): %v", err)
	}
	if len(startEvts) == 0 {
		t.Fatal("DecodeStreamEvent(start) returned 0 events")
	}
	startEvt := startEvts[0]
	if startEvt.Type != canonical.StreamEventStart {
		t.Fatalf("start evt = %q, want start", startEvt.Type)
	}

	textEvts, err := a.DecodeStreamEvent("", []byte(`{"type":"response.output_text.delta","delta":"hello"}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(text): %v", err)
	}
	if len(textEvts) == 0 {
		t.Fatal("DecodeStreamEvent(text) returned 0 events")
	}
	textEvt := textEvts[0]
	if textEvt.Delta == nil || textEvt.Delta.Text != "hello" {
		t.Fatalf("text evt = %+v, want hello", textEvt)
	}

	toolEvts, err := a.DecodeStreamEvent("", []byte(`{"type":"response.function_call_arguments.delta","call_id":"call_1","name":"get_weather","arguments_delta":"{\"city\":\"NY\"}"}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(tool): %v", err)
	}
	if len(toolEvts) == 0 {
		t.Fatal("DecodeStreamEvent(tool) returned 0 events")
	}
	toolEvt := toolEvts[0]
	if toolEvt.Delta == nil || toolEvt.Delta.ToolCall == nil || toolEvt.Delta.ToolCall.ID != "call_1" {
		t.Fatalf("tool evt = %+v, want tool call delta", toolEvt)
	}

	doneEvts, err := a.DecodeStreamEvent("", []byte(`{"type":"response.completed","response":{"id":"resp_done","model":"gpt-5-final","usage":{"input_tokens":2,"output_tokens":3,"total_tokens":5}}}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(done): %v", err)
	}
	if len(doneEvts) == 0 {
		t.Fatal("DecodeStreamEvent(done) returned 0 events")
	}
	doneEvt := doneEvts[0]
	if doneEvt.Type != canonical.StreamEventDone || doneEvt.Usage == nil || doneEvt.Usage.TotalTokens != 5 {
		t.Fatalf("done evt = %+v, want usage total=5", doneEvt)
	}
	if doneEvt.ProviderResponseID != "resp_done" || doneEvt.Model != "gpt-5-final" {
		t.Fatalf("done finalization fields = response:%q model:%q", doneEvt.ProviderResponseID, doneEvt.Model)
	}
}

func TestResponsesStreamEventIndexesAndFinalization(t *testing.T) {
	a := NewAdapter()

	textEvts, err := a.DecodeStreamEvent("", []byte(`{
		"type":"response.output_text.delta",
		"response_id":"resp_123",
		"item_id":"msg_456",
		"output_index":2,
		"content_index":3,
		"sequence_number":42,
		"delta":"indexed"
	}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent(text): %v", err)
	}
	if len(textEvts) == 0 {
		t.Fatal("DecodeStreamEvent(text) returned 0 events")
	}
	textEvt := textEvts[0]
	if textEvt.ResponseID != "resp_123" || textEvt.ItemID != "msg_456" {
		t.Fatalf("ids = response:%q item:%q, want resp_123/msg_456", textEvt.ResponseID, textEvt.ItemID)
	}
	if textEvt.OutputIndex != 2 || textEvt.ContentIndex != 3 || textEvt.SequenceNumber != 42 {
		t.Fatalf("indexes = output:%d content:%d sequence:%d, want 2/3/42", textEvt.OutputIndex, textEvt.ContentIndex, textEvt.SequenceNumber)
	}

	encodedName, encoded, err := a.EncodeStreamEvent(&canonical.StreamEvent{
		Type:           canonical.StreamEventDone,
		ResponseID:     "resp_final",
		OutputIndex:    7,
		ContentIndex:   8,
		SequenceNumber: 99,
		FinishReason:   string(canonical.StopReasonEnd),
		Delta:          &canonical.StreamDelta{StopReason: canonical.StopReasonEnd},
		Usage:          &canonical.Usage{InputTokens: 1, OutputTokens: 2, TotalTokens: 3},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvent(done): %v", err)
	}
	if encodedName != "response.completed" {
		t.Fatalf("event name = %q, want response.completed", encodedName)
	}
	var raw map[string]any
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded: %v", err)
	}
	if raw["response_id"] != "resp_final" || raw["output_index"].(float64) != 7 || raw["content_index"].(float64) != 8 || raw["sequence_number"].(float64) != 99 {
		t.Fatalf("encoded terminal metadata = %s, want response/id/index fields", encoded)
	}
	if raw["finish_reason"] != "stop" {
		t.Fatalf("finish_reason = %v, want stop; encoded=%s", raw["finish_reason"], encoded)
	}
}
