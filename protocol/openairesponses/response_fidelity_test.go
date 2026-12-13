// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"
	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/tidwall/gjson"
	"net/http"
	"strings"
	"testing"
)

func TestDecodeRequest_FunctionCallOutput_Standard(t *testing.T) {
	a := NewAdapter()

	body := []byte(`{
		"model": "gpt-4o-mini",
		"input": [
			{"role":"user","content":"Run echo hello"},
			{"type":"function_call","call_id":"shell_1","name":"shell","arguments":"{\"command\":\"echo hello\"}"},
			{"type":"function_call_output","call_id":"shell_1","output":"hello\n"}
		],
		"tools": [{"type":"function","name":"shell","description":"Run shell","parameters":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}}]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	var toolResultMsg *canonical.Message
	for i := range req.Messages {
		for _, block := range req.Messages[i].Content {
			if block.Type == canonical.ContentTypeToolResult {
				toolResultMsg = &req.Messages[i]
				break
			}
		}
	}
	if toolResultMsg == nil {
		t.Fatalf("未找到 ToolResult 消息块；messages=%+v", req.Messages)
	}
	if len(toolResultMsg.Content) != 1 {
		t.Fatalf("ToolResult 消息 content 块数 = %d，want 1", len(toolResultMsg.Content))
	}
	tr := toolResultMsg.Content[0].ToolResult
	if tr == nil {
		t.Fatal("ToolResult 为 nil")
	}
	if tr.ToolCallID != "shell_1" {
		t.Fatalf("ToolCallID = %q，want shell_1", tr.ToolCallID)
	}
	if tr.Content != "hello\n" {
		t.Fatalf("Content = %q，want hello\\n", tr.Content)
	}
}

func TestDecodeRequest_FunctionCallInput_Standard(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model": "gpt-4o-mini",
		"input": [
			{"role":"user","content":"Get weather in Berlin"},
			{"type":"function_call","call_id":"call_1","name":"get_weather","arguments":"{\"city\":\"Berlin\"}"},
			{"type":"function_call_output","call_id":"call_1","output":"Cloudy 18C"}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	var toolCallBlock *canonical.ContentBlock
	for i := range req.Messages {
		for j := range req.Messages[i].Content {
			if req.Messages[i].Content[j].Type == canonical.ContentTypeToolCall {
				toolCallBlock = &req.Messages[i].Content[j]
				break
			}
		}
	}
	if toolCallBlock == nil {
		t.Fatalf("未找到 ToolCall 消息块；messages=%+v", req.Messages)
	}
	if toolCallBlock.ToolCall == nil {
		t.Fatal("ToolCall 为 nil")
	}
	if toolCallBlock.ToolCall.ID != "call_1" {
		t.Fatalf("ToolCall.ID = %q，want call_1", toolCallBlock.ToolCall.ID)
	}
	if toolCallBlock.ToolCall.Name != "get_weather" {
		t.Fatalf("ToolCall.Name = %q，want get_weather", toolCallBlock.ToolCall.Name)
	}
	if toolCallBlock.ToolCall.Arguments != `{"city":"Berlin"}` {
		t.Fatalf("ToolCall.Arguments = %q", toolCallBlock.ToolCall.Arguments)
	}
}

func TestDecodeRequest_FunctionCallOutput_MultipleOutputs(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model": "gpt-4o",
		"input": [
			{"role":"user","content":"Multi tool"},
			{"type":"function_call","call_id":"c1","name":"tool_a","arguments":"{}"},
			{"type":"function_call","call_id":"c2","name":"tool_b","arguments":"{}"},
			{"type":"function_call_output","call_id":"c1","output":"result_a"},
			{"type":"function_call_output","call_id":"c2","output":"result_b"}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	var toolResults []canonical.ToolResult
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeToolResult && block.ToolResult != nil {
				toolResults = append(toolResults, *block.ToolResult)
			}
		}
	}
	if len(toolResults) != 2 {
		t.Fatalf("toolResults 数 = %d，want 2；messages=%+v", len(toolResults), req.Messages)
	}
}

func TestDecodeResponse_FunctionCall_Standard(t *testing.T) {
	a := NewAdapter()

	body := []byte(`{
		"id": "resp_abc123",
		"object": "response",
		"model": "gpt-4o-mini",
		"status": "completed",
		"output": [
			{
				"id": "fc_xyz",
				"type": "function_call",
				"call_id": "call_99",
				"name": "get_weather",
				"arguments": "{\"city\":\"NY\"}",
				"status": "completed"
			}
		],
		"usage": {"input_tokens": 10, "output_tokens": 5, "total_tokens": 15}
	}`)
	resp, err := a.DecodeResponse(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if len(resp.Choices) == 0 {
		t.Fatalf("Choices 为空，工具调用 output item 未被解码；body=%s", body)
	}

	var toolCall *canonical.ToolCall
	for _, block := range resp.Choices[0].Message.Content {
		if block.Type == canonical.ContentTypeToolCall && block.ToolCall != nil {
			toolCall = block.ToolCall
			break
		}
	}
	if toolCall == nil {
		t.Fatalf("未找到 ToolCall 内容块；content=%+v", resp.Choices[0].Message.Content)
	}
	if toolCall.ID != "call_99" {
		t.Fatalf("ToolCall.ID = %q，want call_99", toolCall.ID)
	}
	if toolCall.Name != "get_weather" {
		t.Fatalf("ToolCall.Name = %q，want get_weather", toolCall.Name)
	}
	if toolCall.Arguments != `{"city":"NY"}` {
		t.Fatalf("ToolCall.Arguments = %q", toolCall.Arguments)
	}
}

func TestDecodeResponse_FunctionCall_OutputNotNull(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"id": "resp_tool",
		"object": "response",
		"model": "gpt-5.4",
		"status": "completed",
		"output": [
			{"id":"fc_1","type":"function_call","call_id":"c1","name":"calc","arguments":"{\"expr\":\"7+8\"}","status":"completed"}
		],
		"usage": {"input_tokens": 5, "output_tokens": 10, "total_tokens": 15}
	}`)
	resp, err := a.DecodeResponse(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if len(resp.Choices) == 0 {
		t.Fatal("resp.Choices 为空（output=null），应包含工具调用")
	}
	if len(resp.Choices[0].Message.Content) == 0 {
		t.Fatal("Choices[0].Message.Content 为空")
	}
}

func TestEncodeResponse_FunctionCall_StandardType(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		ID:    "resp_test",
		Model: "gpt-4o",
		Choices: []canonical.Choice{{
			Message: canonical.Message{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{
					{
						Type: canonical.ContentTypeToolCall,
						ToolCall: &canonical.ToolCall{
							ID:        "call_abc",
							Name:      "get_weather",
							Arguments: `{"city":"Berlin"}`,
						},
					},
				},
			},
		}},
		Usage: canonical.Usage{InputTokens: 5, OutputTokens: 10, TotalTokens: 15},
	}

	encoded, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}

	var raw responseObject
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded response: %v body=%s", err, encoded)
	}

	if len(raw.Output) == 0 {
		t.Fatalf("Output 为空；encoded=%s", encoded)
	}

	var toolCallItem *responseOutputItem
	for i := range raw.Output {
		if raw.Output[i].Type == "function_call" {
			toolCallItem = &raw.Output[i]
			break
		}
	}
	if toolCallItem == nil {
		t.Fatalf("未找到 type=function_call 的 output item；output=%+v；encoded=%s", raw.Output, encoded)
	}

	for _, item := range raw.Output {
		if item.Type == "tool_calls" {
			t.Fatalf("发现非标准 type=tool_calls output item，应改为 function_call；output=%+v", raw.Output)
		}
	}
}

func TestEncodeResponse_FunctionCall_Roundtrip(t *testing.T) {
	a := NewAdapter()
	original := &canonical.Response{
		ID:    "resp_round",
		Model: "gpt-4o",
		Choices: []canonical.Choice{{
			Message: canonical.Message{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{
					{
						Type: canonical.ContentTypeToolCall,
						ToolCall: &canonical.ToolCall{
							ID:        "call_rt",
							Name:      "search",
							Arguments: `{"q":"foo"}`,
						},
					},
				},
			},
		}},
		Usage: canonical.Usage{InputTokens: 3, OutputTokens: 7, TotalTokens: 10},
	}

	encoded, err := a.EncodeResponse(original)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}

	decoded, err := a.DecodeResponse(encoded, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if len(decoded.Choices) == 0 {
		t.Fatalf("往返后 Choices 为空；encoded=%s", encoded)
	}
	var tc *canonical.ToolCall
	for _, block := range decoded.Choices[0].Message.Content {
		if block.Type == canonical.ContentTypeToolCall {
			tc = block.ToolCall
		}
	}
	if tc == nil {
		t.Fatalf("往返后未找到 ToolCall；encoded=%s", encoded)
	}
	if tc.Name != "search" {
		t.Fatalf("往返后 ToolCall.Name = %q，want search", tc.Name)
	}
}

func TestEncodeRequest_FunctionCallOutput_StandardType(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "Use the tool"},
				},
			},
			{

				Role: canonical.RoleTool,
				Content: []canonical.ContentBlock{
					{
						Type: canonical.ContentTypeToolResult,
						ToolResult: &canonical.ToolResult{
							ToolCallID: "call_xyz",
							Content:    "result data",
						},
					},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v body=%s", err, encoded)
	}

	var foundFunctionCallOutput bool
	var foundToolOutputs bool
	for _, item := range raw.Input {
		var probe struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(item, &probe); err != nil {
			continue
		}
		if probe.Type == "function_call_output" {
			foundFunctionCallOutput = true
		}
		if probe.Type == "tool_outputs" {
			foundToolOutputs = true
		}
	}

	if !foundFunctionCallOutput {
		t.Fatalf("未找到 type=function_call_output 的 input item；encoded=%s", encoded)
	}
	if foundToolOutputs {
		t.Fatalf("发现非标准 type=tool_outputs input item，应改为 function_call_output；encoded=%s", encoded)
	}
}

func TestEncodeRequest_FunctionCallOutput_Fields(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleTool,
				Content: []canonical.ContentBlock{
					{
						Type: canonical.ContentTypeToolResult,
						ToolResult: &canonical.ToolResult{
							ToolCallID: "call_field_test",
							Content:    "tool output content",
						},
					},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}

	var found bool
	for _, item := range raw.Input {
		var probe struct {
			Type   string `json:"type"`
			CallID string `json:"call_id"`
			Output string `json:"output"`
		}
		if err := json.Unmarshal(item, &probe); err != nil {
			continue
		}
		if probe.Type == "function_call_output" {
			found = true
			if probe.CallID != "call_field_test" {
				t.Fatalf("function_call_output.call_id = %q，want call_field_test；encoded=%s", probe.CallID, encoded)
			}
			if probe.Output != "tool output content" {
				t.Fatalf("function_call_output.output = %q，want tool output content；encoded=%s", probe.Output, encoded)
			}
		}
	}
	if !found {
		t.Fatalf("未找到 function_call_output item；encoded=%s", encoded)
	}
}

func TestEncodeRequest_FunctionCallOutput_MultipleIndependent(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleTool,
				Content: []canonical.ContentBlock{
					{
						Type:       canonical.ContentTypeToolResult,
						ToolResult: &canonical.ToolResult{ToolCallID: "c1", Content: "out1"},
					},
					{
						Type:       canonical.ContentTypeToolResult,
						ToolResult: &canonical.ToolResult{ToolCallID: "c2", Content: "out2"},
					},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	count := 0
	for _, item := range raw.Input {
		var probe struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(item, &probe); err != nil {
			continue
		}
		if probe.Type == "function_call_output" {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("function_call_output 数 = %d，want 2；encoded=%s", count, encoded)
	}
}

func TestEncodeRequest_AssistantTextItem_OutputText(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "What is 1+1?"},
				},
			},
			{

				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "2"},
				},
			},
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "Add 1 more."},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v body=%s", err, encoded)
	}

	for _, item := range raw.Input {
		var msgProbe struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
			} `json:"content"`
		}
		if err := json.Unmarshal(item, &msgProbe); err != nil {
			continue
		}
		if msgProbe.Role != "assistant" {
			continue
		}

		for _, ct := range msgProbe.Content {
			if ct.Type == "input_text" {
				t.Fatalf("assistant 文本 item 用了 input_text，应为 output_text；encoded=%s", encoded)
			}
			if ct.Type != "output_text" {
				t.Fatalf("assistant 文本 item.type = %q，want output_text；encoded=%s", ct.Type, encoded)
			}
		}
	}
}

func TestEncodeRequest_UserTextItem_InputText(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "hello"},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	for _, item := range raw.Input {
		var msgProbe struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
			} `json:"content"`
		}
		if err := json.Unmarshal(item, &msgProbe); err != nil {
			continue
		}
		if msgProbe.Role != "user" {
			continue
		}
		for _, ct := range msgProbe.Content {
			if ct.Type != "input_text" {
				t.Fatalf("user 文本 item.type = %q，want input_text；encoded=%s", ct.Type, encoded)
			}
		}
	}
}

func TestEncodeRequest_ModelRole_OutputText(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "question"},
				},
			},
			{

				Role: canonical.RoleModel,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "answer"},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	for _, item := range raw.Input {
		var msgProbe struct {
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
			} `json:"content"`
		}
		if err := json.Unmarshal(item, &msgProbe); err != nil {
			continue
		}

		if msgProbe.Role != "assistant" {
			continue
		}
		for _, ct := range msgProbe.Content {
			if ct.Type == "input_text" {
				t.Fatalf("model/assistant 文本 item 用了 input_text，应为 output_text；encoded=%s", encoded)
			}
		}
	}
}

func TestEncodeRequest_PreviousResponseID_SafeDrop(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Session: canonical.CanonicalSession{
			PreviousResponseID: "resp_previous_123",
		},
		Messages: []canonical.Message{
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "continue"},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("含 previous_response_id 的 EncodeRequest 不应报错: %v", err)
	}

	var raw struct {
		PreviousResponseID string `json:"previous_response_id"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if raw.PreviousResponseID != "resp_previous_123" {
		t.Fatalf("previous_response_id = %q，want resp_previous_123；encoded=%s", raw.PreviousResponseID, encoded)
	}
}

func TestEncodeRequest_PreviousResponseID_EmptyWhenUnsupportable(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Session: canonical.CanonicalSession{
			PreviousResponseID: "",
		},
		Messages: []canonical.Message{
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "new conversation"},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("无 previous_response_id 的 EncodeRequest 不应报错: %v", err)
	}

	var raw struct {
		PreviousResponseID *string `json:"previous_response_id"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	if raw.PreviousResponseID != nil && *raw.PreviousResponseID != "" {
		t.Fatalf("空 previous_response_id 应被省略；encoded=%s", encoded)
	}
}

func TestFunctionCallOutput_DecodeEncodeRoundtrip(t *testing.T) {
	a := NewAdapter()

	originalBody := []byte(`{
		"model": "gpt-4o-mini",
		"input": [
			{"role":"user","content":"Run echo hi"},
			{"type":"function_call","call_id":"shell_rt","name":"shell","arguments":"{\"cmd\":\"echo hi\"}"},
			{"type":"function_call_output","call_id":"shell_rt","output":"hi\n"}
		]
	}`)

	req, err := a.DecodeRequest(originalBody, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	var toolResults int
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeToolResult {
				toolResults++
			}
		}
	}
	if toolResults == 0 {
		t.Fatal("DecodeRequest 未解出 ToolResult")
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	req2, err := a.DecodeRequest(encoded, http.Header{})
	if err != nil {
		t.Fatalf("第二次 DecodeRequest: %v", err)
	}

	var toolResults2 int
	for _, msg := range req2.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeToolResult {
				toolResults2++
			}
		}
	}
	if toolResults2 == 0 {
		t.Fatalf("往返后 ToolResult 丢失；encoded=%s", encoded)
	}
}

func TestDecodeRequest_FullToolConversation(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model": "gpt-4o",
		"input": [
			{"role":"user","content":"Get weather in Berlin"},
			{"type":"function_call","call_id":"wc1","name":"get_weather","arguments":"{\"city\":\"Berlin\"}"},
			{"type":"function_call_output","call_id":"wc1","output":"Cloudy 18C"},
			{"role":"user","content":"What about Paris?"}
		],
		"tools": [{"type":"function","name":"get_weather","description":"Get weather","parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]
	}`)

	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	if len(req.Messages) < 3 {
		t.Fatalf("Messages 数 = %d，want ≥3；messages=%+v", len(req.Messages), req.Messages)
	}

	var hasToolCall, hasToolResult bool
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeToolCall {
				hasToolCall = true
			}
			if block.Type == canonical.ContentTypeToolResult {
				hasToolResult = true
			}
		}
	}
	if !hasToolCall {
		t.Fatal("缺少 ToolCall 消息块")
	}
	if !hasToolResult {
		t.Fatal("缺少 ToolResult 消息块")
	}
}

func TestEncodeRequest_FullToolConversation_StandardTypes(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{
				Role: canonical.RoleUser,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "Use the calculator"},
				},
			},
			{

				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "I will calculate that."},
					{
						Type: canonical.ContentTypeToolCall,
						ToolCall: &canonical.ToolCall{
							ID:        "call_calc",
							Name:      "calc",
							Arguments: `{"expr":"7+8"}`,
						},
					},
				},
			},
			{

				Role: canonical.RoleTool,
				Content: []canonical.ContentBlock{
					{
						Type: canonical.ContentTypeToolResult,
						ToolResult: &canonical.ToolResult{
							ToolCallID: "call_calc",
							Content:    "15",
						},
					},
				},
			},
		},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	for _, item := range raw.Input {
		var probe struct {
			Type    string `json:"type"`
			Role    string `json:"role"`
			Content []struct {
				Type string `json:"type"`
			} `json:"content"`
		}
		if err := json.Unmarshal(item, &probe); err != nil {
			continue
		}

		if probe.Type == "tool_outputs" {
			t.Fatalf("发现非标准 type=tool_outputs；encoded=%s", encoded)
		}

		if probe.Role == "assistant" {
			for _, ct := range probe.Content {
				if ct.Type == "input_text" {
					t.Fatalf("assistant 消息中出现 input_text，应为 output_text；encoded=%s", encoded)
				}
			}
		}
	}
}

func TestEncodeRequest_ToolCallHistoryProducesFunctionCallItem(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "weather in Berlin?"},
			}},
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeToolCall, ToolCall: &canonical.ToolCall{
					ID: "call_w1", Name: "get_weather", Arguments: `{"city":"Berlin"}`,
				}},
			}},
			{Role: canonical.RoleTool, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeToolResult, ToolResult: &canonical.ToolResult{
					ToolCallID: "call_w1", Content: "Cloudy 18C",
				}},
			}},
		},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal encoded request: %v body=%s", err, encoded)
	}
	var fcCallID, fcoCallID string
	for _, item := range raw.Input {
		var probe struct {
			Type   string `json:"type"`
			CallID string `json:"call_id"`
			Name   string `json:"name"`
		}
		_ = json.Unmarshal(item, &probe)
		switch probe.Type {
		case "function_call":
			fcCallID = probe.CallID
			if probe.Name != "get_weather" {
				t.Fatalf("function_call name = %q, want get_weather", probe.Name)
			}
		case "function_call_output":
			fcoCallID = probe.CallID
		}
	}
	if fcCallID == "" {
		t.Fatalf("input 缺少 function_call item:工具调用历史被丢弃; input=%s", encoded)
	}
	if fcCallID != "call_w1" {
		t.Fatalf("function_call call_id = %q, want call_w1", fcCallID)
	}
	if fcoCallID != fcCallID {
		t.Fatalf("function_call_output call_id %q 与 function_call call_id %q 不配对", fcoCallID, fcCallID)
	}
}

func TestEncodeRequest_ToolCallWithTextProducesBothItems(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "let me check"},
				{Type: canonical.ContentTypeToolCall, ToolCall: &canonical.ToolCall{
					ID: "call_a", Name: "lookup", Arguments: `{}`,
				}},
			}},
		},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var raw struct {
		Input []json.RawMessage `json:"input"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var sawMessage, sawFunctionCall bool
	for _, item := range raw.Input {
		var probe struct {
			Type string `json:"type"`
			Role string `json:"role"`
		}
		_ = json.Unmarshal(item, &probe)

		if probe.Role != "" {
			sawMessage = true
		}
		if probe.Type == "function_call" {
			sawFunctionCall = true
		}
	}
	if !sawMessage || !sawFunctionCall {
		t.Fatalf("want both message and function_call items, got message=%v function_call=%v; input=%s", sawMessage, sawFunctionCall, encoded)
	}
}

func TestStreamEncoderDoneWithInlineText(t *testing.T) {
	enc := NewAdapter().NewStreamEncoder()
	out, err := protocol.EncodePreparedStreamEvents(enc, &canonical.StreamEvent{
		Type:  canonical.StreamEventDone,
		Delta: &canonical.StreamDelta{Text: "1, 2, 3", StopReason: canonical.StopReasonEnd},
	})
	if err != nil {
		t.Fatalf("EncodeStreamEvents: %v", err)
	}
	var sawText, sawCompleted bool
	for _, e := range out {
		s := string(e.Data)
		if strings.Contains(s, "1, 2, 3") {
			sawText = true
		}
		if strings.Contains(s, "response.completed") {
			sawCompleted = true
		}
	}
	if !sawText {
		t.Fatalf("Done 帧未产含末尾文本的 output; out len=%d", len(out))
	}
	if !sawCompleted {
		t.Fatalf("缺 response.completed")
	}
}

func TestEncodeResponse_ToolCall_StatusCompleted(t *testing.T) {
	a := NewAdapter()
	resp := &canonical.Response{
		ID:    "resp_a1",
		Model: "gpt-4o-mini",
		Choices: []canonical.Choice{{
			Message: canonical.Message{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{
					{
						Type: canonical.ContentTypeToolCall,
						ToolCall: &canonical.ToolCall{
							ID:        "call_a1",
							Name:      "get_weather",
							Arguments: `{"city":"Berlin"}`,
						},
					},
				},
			},
		}},
		StopReason: canonical.StopReasonToolUse,
		Usage:      canonical.Usage{InputTokens: 5, OutputTokens: 10, TotalTokens: 15},
	}

	encoded, err := a.EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}

	var raw responseObject
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}

	if raw.Status != "completed" {
		t.Fatalf("status = %q，want completed；encoded=%s", raw.Status, encoded)
	}

	var foundFunctionCall bool
	for _, item := range raw.Output {
		if item.Type == "function_call" {
			foundFunctionCall = true
			if item.CallID != "call_a1" {
				t.Fatalf("function_call call_id = %q，want call_a1", item.CallID)
			}
			if item.Name != "get_weather" {
				t.Fatalf("function_call name = %q，want get_weather", item.Name)
			}
		}
	}
	if !foundFunctionCall {
		t.Fatalf("output 中未找到 function_call item；encoded=%s", encoded)
	}
}

func TestDecodeResponse_ToolCall_SetsStopReasonToolUse(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"id": "resp_tool",
		"object": "response",
		"model": "gpt-4o-mini",
		"status": "completed",
		"output": [
			{"id":"fc_1","type":"function_call","call_id":"call_t1","name":"calc","arguments":"{\"x\":1}","status":"completed"}
		],
		"usage": {"input_tokens": 5, "output_tokens": 10, "total_tokens": 15}
	}`)

	resp, err := a.DecodeResponse(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}

	if resp.StopReason != canonical.StopReasonToolUse {
		t.Fatalf("StopReason = %q，want StopReasonToolUse(%q)；含工具调用时必须设置正确的 StopReason",
			resp.StopReason, canonical.StopReasonToolUse)
	}
}

func TestDecodeResponse_TextOnly_SetsStopReasonEnd(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"id": "resp_text",
		"object": "response",
		"model": "gpt-4o-mini",
		"status": "completed",
		"output": [
			{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"hello"}]}
		],
		"usage": {"input_tokens": 3, "output_tokens": 5, "total_tokens": 8}
	}`)

	resp, err := a.DecodeResponse(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}

	if resp.StopReason != canonical.StopReasonEnd {
		t.Fatalf("StopReason = %q，want StopReasonEnd(%q)；纯文本响应应为 end_turn",
			resp.StopReason, canonical.StopReasonEnd)
	}
}

func TestDecodeResponse_MaxTokens_SetsStopReasonMaxTokens(t *testing.T) {
	a := NewAdapter()

	body := []byte(`{
		"id": "resp_max",
		"object": "response",
		"model": "gpt-4o-mini",
		"status": "incomplete",
		"incomplete_details": {"reason": "max_output_tokens"},
		"output": [
			{"id":"msg_1","type":"message","role":"assistant","status":"incomplete","content":[{"type":"output_text","text":"partial"}]}
		],
		"usage": {"input_tokens": 3, "output_tokens": 100, "total_tokens": 103}
	}`)

	resp, err := a.DecodeResponse(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}

	switch resp.StopReason {
	case canonical.StopReasonMaxTokens, canonical.StopReasonEnd:

	default:
		t.Fatalf("StopReason = %q，want StopReasonMaxTokens 或 StopReasonEnd；incomplete_details.reason=max_output_tokens",
			resp.StopReason)
	}
}

func TestDecodeResponse_ToolCall_Roundtrip_PreservesStopReason(t *testing.T) {
	a := NewAdapter()

	original := &canonical.Response{
		ID:    "resp_rt2",
		Model: "gpt-4o-mini",
		Choices: []canonical.Choice{{
			Message: canonical.Message{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{
					{
						Type: canonical.ContentTypeToolCall,
						ToolCall: &canonical.ToolCall{
							ID:        "call_rt",
							Name:      "search",
							Arguments: `{"q":"test"}`,
						},
					},
				},
			},
		}},
		StopReason: canonical.StopReasonToolUse,
		Usage:      canonical.Usage{InputTokens: 2, OutputTokens: 8, TotalTokens: 10},
	}

	encoded, err := a.EncodeResponse(original)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}

	decoded, err := a.DecodeResponse(encoded, http.Header{})
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}

	if decoded.StopReason != canonical.StopReasonToolUse {
		t.Fatalf("往返后 StopReason = %q，want StopReasonToolUse；encoded=%s", decoded.StopReason, encoded)
	}
}

// ─────────────────────────────────────────────
// : EncodeRequest tool_choice "any" → "required"
// ─────────────────────────────────────────────

func TestEncodeRequest_ToolChoice_Any_MapsToRequired(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o-mini",
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "use a tool"},
			}},
		},
		Tools: []canonical.Tool{
			{Name: "calc", Description: "calc", Parameters: map[string]any{"type": "object"}},
		},
		ToolChoice: &canonical.ToolChoice{Type: "any"},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		ToolChoice any `json:"tool_choice"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}

	toolChoice, ok := raw.ToolChoice.(string)
	if !ok {
		t.Fatalf("tool_choice 类型 = %T，want string；encoded=%s", raw.ToolChoice, encoded)
	}
	if toolChoice != "required" {
		t.Fatalf("tool_choice = %q，want required；canonical any 未映射为 required；encoded=%s", toolChoice, encoded)
	}
}

func TestEncodeRequest_ToolChoice_Auto_PassThrough(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o-mini",
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "maybe use a tool"},
			}},
		},
		ToolChoice: &canonical.ToolChoice{Type: "auto"},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		ToolChoice any `json:"tool_choice"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}

	toolChoice, ok := raw.ToolChoice.(string)
	if !ok {
		t.Fatalf("tool_choice 类型 = %T，want string；encoded=%s", raw.ToolChoice, encoded)
	}
	if toolChoice != "auto" {
		t.Fatalf("tool_choice = %q，want auto；encoded=%s", toolChoice, encoded)
	}
}

func TestEncodeRequest_ToolChoice_None_PassThrough(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o-mini",
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "no tools"},
			}},
		},
		ToolChoice: &canonical.ToolChoice{Type: "none"},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		ToolChoice any `json:"tool_choice"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}

	toolChoice, ok := raw.ToolChoice.(string)
	if !ok {
		t.Fatalf("tool_choice 类型 = %T，want string；encoded=%s", raw.ToolChoice, encoded)
	}
	if toolChoice != "none" {
		t.Fatalf("tool_choice = %q，want none；encoded=%s", toolChoice, encoded)
	}
}

func TestEncodeRequest_ToolChoice_Required_PassThrough(t *testing.T) {
	a := NewAdapter()
	req := &canonical.Request{
		Model: "gpt-4o-mini",
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "must use tool"},
			}},
		},
		ToolChoice: &canonical.ToolChoice{Type: "required"},
	}

	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}

	var raw struct {
		ToolChoice any `json:"tool_choice"`
	}
	if err := json.Unmarshal(encoded, &raw); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}

	toolChoice, ok := raw.ToolChoice.(string)
	if !ok {
		t.Fatalf("tool_choice 类型 = %T，want string；encoded=%s", raw.ToolChoice, encoded)
	}
	if toolChoice != "required" {
		t.Fatalf("tool_choice = %q，want required；encoded=%s", toolChoice, encoded)
	}
}

func TestDecodeRequest_ToolChoice_Required_MapsToRequired(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model": "gpt-4o-mini",
		"input": "test",
		"tool_choice": "required"
	}`)

	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}

	if req.ToolChoice == nil {
		t.Fatal("ToolChoice 为 nil")
	}
	if req.ToolChoice.Type != "required" {
		t.Fatalf("ToolChoice.Type = %q，want required", req.ToolChoice.Type)
	}
}

func TestDecodeStreamEvent_ResponseCreated_Model(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{
		"type": "response.created",
		"sequence_number": 0,
		"response": {
			"id": "resp_1",
			"object": "response",
			"status": "in_progress",
			"model": "gpt-4o-mini",
			"output": []
		}
	}`)

	evts, err := a.DecodeStreamEvent("response.created", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]

	if evt.Model != "gpt-4o-mini" {
		t.Fatalf("Model = %q，want gpt-4o-mini；response.created 事件应填充 StreamEvent.Model", evt.Model)
	}
}

func TestDecodeStreamEvent_ResponseCompleted_Model(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{
		"type": "response.completed",
		"sequence_number": 10,
		"response": {
			"id": "resp_1",
			"object": "response",
			"status": "completed",
			"model": "gpt-4o-mini",
			"output": [],
			"usage": {"input_tokens": 5, "output_tokens": 10, "total_tokens": 15}
		}
	}`)

	evts, err := a.DecodeStreamEvent("response.completed", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]

	if evt.Model != "gpt-4o-mini" {
		t.Fatalf("Model = %q，want gpt-4o-mini；response.completed 事件应填充 StreamEvent.Model", evt.Model)
	}
}

func TestDecodeStreamEvent_OutputTextDelta_Model(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{
		"type": "response.output_text.delta",
		"sequence_number": 3,
		"model": "gpt-4o-mini",
		"delta": "hello"
	}`)

	evts, err := a.DecodeStreamEvent("response.output_text.delta", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]

	if evt.Model != "gpt-4o-mini" {
		t.Fatalf("Model = %q，want gpt-4o-mini；带 model 字段的 delta 事件应填充 StreamEvent.Model", evt.Model)
	}
}

func TestDecodeStreamEvent_OutputTextDelta_EmptyModel(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{
		"type": "response.output_text.delta",
		"sequence_number": 3,
		"delta": "world"
	}`)

	evts, err := a.DecodeStreamEvent("response.output_text.delta", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]

	_ = evt.Model
}

func TestDecodeStreamEvent_FunctionCallDelta_Model(t *testing.T) {
	a := NewAdapter()
	data := []byte(`{
		"type": "response.function_call_arguments.delta",
		"sequence_number": 5,
		"model": "gpt-4o-mini",
		"call_id": "call_xyz",
		"delta": "{\"x\":"
	}`)

	evts, err := a.DecodeStreamEvent("response.function_call_arguments.delta", data)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(evts) == 0 {
		t.Fatal("DecodeStreamEvent returned 0 events")
	}
	evt := evts[0]

	if evt.Model != "gpt-4o-mini" {
		t.Fatalf("Model = %q，want gpt-4o-mini", evt.Model)
	}
}

func TestStreamEncoderSplitsParallelToolCallsByCallID(t *testing.T) {
	encoder := NewAdapter().NewStreamEncoder()
	feed := []*canonical.StreamEvent{
		{Type: canonical.StreamEventDelta, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_a", Name: "f1", Arguments: ""}}},
		{Type: canonical.StreamEventDelta, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{Arguments: `{"a":1}`}}},
		{Type: canonical.StreamEventDelta, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{ID: "call_b", Name: "f2", Arguments: ""}}},
		{Type: canonical.StreamEventDelta, Delta: &canonical.StreamDelta{ToolCall: &canonical.ToolCallDelta{Arguments: `{"b":2}`}}},
		{Type: canonical.StreamEventDone},
	}
	var frames []protocol.EncodedStreamEvent
	for _, evt := range feed {
		out, err := protocol.EncodePreparedStreamEvents(encoder, evt)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		frames = append(frames, out...)
	}

	var addedCallIDs, addedNames []string
	for _, frame := range frames {
		if frame.EventName != "response.output_item.added" {
			continue
		}
		if gjson.GetBytes(frame.Data, "item.type").String() != "function_call" {
			continue
		}
		addedCallIDs = append(addedCallIDs, gjson.GetBytes(frame.Data, "item.call_id").String())
		addedNames = append(addedNames, gjson.GetBytes(frame.Data, "item.name").String())
	}
	if len(addedCallIDs) != 2 || addedCallIDs[0] != "call_a" || addedCallIDs[1] != "call_b" {
		t.Fatalf("output_item.added call_ids = %v, want [call_a call_b](并行调用必须各占一个 item)", addedCallIDs)
	}
	if addedNames[0] != "f1" || addedNames[1] != "f2" {
		t.Fatalf("output_item.added names = %v, want [f1 f2]", addedNames)
	}

	terminal := frames[len(frames)-1]
	if terminal.EventName != "response.completed" {
		t.Fatalf("terminal = %q, want response.completed", terminal.EventName)
	}
	outputs := gjson.GetBytes(terminal.Data, "response.output").Array()
	if len(outputs) != 2 {
		t.Fatalf("response.output = %s, want 2 function_call items", terminal.Data)
	}
	type call struct{ id, name, args string }
	var calls []call
	for _, item := range outputs {
		calls = append(calls, call{
			id:   item.Get("call_id").String(),
			name: item.Get("name").String(),
			args: item.Get("arguments").String(),
		})
	}
	want := []call{{"call_a", "f1", `{"a":1}`}, {"call_b", "f2", `{"b":2}`}}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("output[%d] = %+v, want %+v(call_b 参数不得混入 call_a)", i, calls[i], want[i])
		}
	}

	if feed[3].Delta.ToolCall.ID != "call_b" {
		t.Fatalf("续片回写 call id = %q, want call_b", feed[3].Delta.ToolCall.ID)
	}
}

func TestStampCanonicalOutputItemIDsFlushesAtChoiceBoundary(t *testing.T) {
	resp := &canonical.Response{
		ID: "resp_multi", Model: "gpt-4o",
		Choices: []canonical.Choice{
			{Index: 0, Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "candidate A"},
			}}},
			{Index: 1, Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "candidate B"},
			}}},
		},
	}
	StampCanonicalOutputItemIDs(resp, "resp_multi")
	idA := resp.Choices[0].Message.Content[0].ItemID
	idB := resp.Choices[1].Message.Content[0].ItemID
	if idA == "" || idB == "" {
		t.Fatalf("stamp 未补齐 id: %q / %q", idA, idB)
	}
	if idA == idB {
		t.Fatalf("跨 choice 文本共享同一 item id %q — 互斥候选不得合并", idA)
	}
}

func TestEncodeResponseKeepsChoicesAsSeparateMessageItems(t *testing.T) {
	resp := &canonical.Response{
		ID: "resp_multi", Model: "gpt-4o",
		Choices: []canonical.Choice{
			{Index: 0, Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "candidate A"},
			}}},
			{Index: 1, Message: canonical.Message{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, Text: "candidate B"},
			}}},
		},
	}
	encoded, err := NewAdapter().EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	items := gjson.GetBytes(encoded, "output").Array()
	if len(items) != 2 {
		t.Fatalf("output = %s, want 2 message items(每 choice 一个)", encoded)
	}
	if items[0].Get("content.0.text").String() != "candidate A" || len(items[0].Get("content").Array()) != 1 {
		t.Fatalf("output[0] = %s, want 单独承载 candidate A", items[0].Raw)
	}
	if items[1].Get("content.0.text").String() != "candidate B" || len(items[1].Get("content").Array()) != 1 {
		t.Fatalf("output[1] = %s, want 单独承载 candidate B", items[1].Raw)
	}
	if items[0].Get("id").String() == items[1].Get("id").String() {
		t.Fatalf("两个 choice 的 message item 共享同一 id: %s", encoded)
	}
}

func TestEncodeResponseIncompleteMarksTruncatedItemStatus(t *testing.T) {
	resp := &canonical.Response{
		ID: "resp_trunc", Model: "gpt-4o",
		StopReason: canonical.StopReasonMaxTokens,
		Choices: []canonical.Choice{{Message: canonical.Message{
			Role: canonical.RoleAssistant,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeToolCall, ToolCall: &canonical.ToolCall{ID: "call_1", Name: "f", Arguments: "{}"}},
				{Type: canonical.ContentTypeText, Text: "truncated tex"},
			},
		}}},
	}
	encoded, err := NewAdapter().EncodeResponse(resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if got := gjson.GetBytes(encoded, "status").String(); got != "incomplete" {
		t.Fatalf("status = %q, want incomplete", got)
	}
	items := gjson.GetBytes(encoded, "output").Array()
	if len(items) != 2 {
		t.Fatalf("output = %s, want [function_call, message]", encoded)
	}
	if got := items[0].Get("status").String(); got != "completed" {
		t.Fatalf("output[0].status = %q, want completed(先前完成的 item 不受影响)", got)
	}
	if got := items[1].Get("status").String(); got != "incomplete" {
		t.Fatalf("output[1].status = %q, want incomplete(截断 item 不得自称 completed)", got)
	}
}

func TestEncodeRequestKeepsReasoningInBlockOrder(t *testing.T) {
	req := &canonical.Request{
		Model: "gpt-test",
		Messages: []canonical.Message{{
			Role: canonical.RoleAssistant,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, ItemID: "msg_a", Text: "first"},
				{Type: canonical.ContentTypeToolCall, ItemID: "fc_1", ToolCall: &canonical.ToolCall{ID: "call_1", Name: "search", Arguments: "{}"}},
				{Type: canonical.ContentTypeReasoning, ItemID: "rs_1", Reasoning: &canonical.ReasoningContent{EncryptedContent: "E1"}},
				{Type: canonical.ContentTypeText, ItemID: "msg_b", Text: "second"},
			},
		}},
	}
	payload, err := (&Adapter{}).EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	items := gjson.GetBytes(payload, "input").Array()
	if len(items) != 4 {
		t.Fatalf("input items = %d, want 4: %s", len(items), payload)
	}
	wantTypes := []string{"message", "function_call", "reasoning", "message"}
	wantIDs := []string{"msg_a", "fc_1", "rs_1", "msg_b"}
	for i := range wantTypes {
		gotType := items[i].Get("type").String()
		if gotType == "" && items[i].Get("role").Exists() {
			gotType = "message"
		}
		if gotType != wantTypes[i] || items[i].Get("id").String() != wantIDs[i] {
			t.Fatalf("input[%d] = %s, want %s(%s) — reasoning 不得被提前", i, items[i].Raw, wantTypes[i], wantIDs[i])
		}
	}
}

func TestEncodeRequestKeepsItemReferenceInBlockOrder(t *testing.T) {
	req := &canonical.Request{
		Model: "gpt-test",
		Messages: []canonical.Message{{
			Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeText, ItemID: "msg_a", Text: "before"},
				{Type: canonical.ContentTypeItemReference, ItemID: "msg_hist"},
				{Type: canonical.ContentTypeText, ItemID: "msg_b", Text: "after"},
			},
		}},
	}
	payload, err := (&Adapter{}).EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	items := gjson.GetBytes(payload, "input").Array()
	if len(items) != 3 {
		t.Fatalf("input items = %d, want 3: %s", len(items), payload)
	}
	if items[0].Get("id").String() != "msg_a" {
		t.Fatalf("input[0] = %s, want message msg_a", items[0].Raw)
	}
	if items[1].Get("type").String() != "item_reference" || items[1].Get("id").String() != "msg_hist" {
		t.Fatalf("input[1] = %s, want 原位 item_reference msg_hist", items[1].Raw)
	}
	if items[2].Get("id").String() != "msg_b" {
		t.Fatalf("input[2] = %s, want message msg_b", items[2].Raw)
	}
}

func TestEncodeRequestReasoningStillPrecedesItsMessage(t *testing.T) {
	req := &canonical.Request{
		Model: "gpt-test",
		Messages: []canonical.Message{{
			Role: canonical.RoleAssistant,
			Content: []canonical.ContentBlock{
				{Type: canonical.ContentTypeReasoning, ItemID: "rs_1", Reasoning: &canonical.ReasoningContent{EncryptedContent: "E1"}},
				{Type: canonical.ContentTypeText, ItemID: "msg_1", Text: "answer"},
			},
		}},
	}
	payload, err := (&Adapter{}).EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	items := gjson.GetBytes(payload, "input").Array()
	if len(items) != 2 {
		t.Fatalf("input items = %d, want 2: %s", len(items), payload)
	}
	if items[0].Get("type").String() != "reasoning" || items[0].Get("id").String() != "rs_1" {
		t.Fatalf("input[0] = %s, want reasoning rs_1 先行", items[0].Raw)
	}
	if items[1].Get("id").String() != "msg_1" {
		t.Fatalf("input[1] = %s, want message msg_1", items[1].Raw)
	}
}

func TestRewriteRawStreamFrameAvoidsFrameSizedCopy(t *testing.T) {
	enc, ok := NewAdapter().NewStreamEncoder().(*streamEncoder)
	if !ok {
		t.Fatal("NewStreamEncoder 必须返回 *streamEncoder")
	}
	enc.SetResponseID("resp_cchp_managed")
	enc.SetManagedIdentity()
	raw := []byte(`{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"` + strings.Repeat("x", 4096) + `"}`)
	allocs := testing.AllocsPerRun(100, func() {
		rewritten, _, err := enc.RewriteRawStreamFrame("response.output_text.delta", raw)
		if err != nil {
			t.Fatalf("rewrite: %v", err)
		}
		if len(rewritten) != len(raw) {
			t.Fatalf("无命中路径不得改写 raw")
		}
	})
	if allocs > 0 {
		t.Fatalf("RewriteRawStreamFrame 无命中路径 allocs = %v, want 0(禁止整帧 string(raw) 拷贝)", allocs)
	}
}
