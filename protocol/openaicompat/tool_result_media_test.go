package openaicompat

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestToolMessageImagePartsDecodeInOrder(t *testing.T) {
	body := `{"model":"gpt-4o","messages":[
		{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"shot","arguments":"{}"}}]},
		{"role":"tool","tool_call_id":"call_1","content":[{"type":"text","text":"done"},{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}]}]}`
	req, err := NewAdapter().DecodeRequest([]byte(body), nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	var result *canonical.ToolResult
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if block.ToolResult != nil {
				result = block.ToolResult
			}
		}
	}
	if result == nil || result.Content != "done" || len(result.Parts) != 2 || result.Parts[1].Image == nil ||
		result.Parts[1].Image.URL != "data:image/png;base64,iVBORw0KGgo=" {
		t.Fatalf("tool result=%+v", result)
	}
}

func TestToolResultMediaEncodesAsPlaceholderText(t *testing.T) {
	a := NewAdapter()
	if !a.OmitsToolResultMedia() {
		t.Fatal("openaicompat must declare tool result media omission")
	}
	req := &canonical.Request{
		Model: "gpt-4o",
		Messages: []canonical.Message{{
			Role: canonical.RoleTool,
			Content: []canonical.ContentBlock{{
				Type: canonical.ContentTypeToolResult,
				ToolResult: canonical.NewToolResult("call_1", []canonical.ContentBlock{
					{Type: canonical.ContentTypeText, Text: "before"},
					{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{Data: "iVBORw0KGgo=", MediaType: "image/png"}},
					{Type: canonical.ContentTypeDocument, Document: &canonical.DocumentContent{Data: "JVBERi0=", MediaType: "application/pdf"}},
				}, "", false),
			}},
		}},
	}
	encoded, err := a.EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var out struct {
		Messages []struct {
			Role       string `json:"role"`
			ToolCallID string `json:"tool_call_id"`
			Content    string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, encoded)
	}
	want := "before\n" + chatToolResultImageOmitted + "\n" + chatToolResultDocumentOmitted
	if len(out.Messages) != 1 || out.Messages[0].Role != "tool" || out.Messages[0].ToolCallID != "call_1" || out.Messages[0].Content != want {
		t.Fatalf("messages=%+v", out.Messages)
	}
}
