package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestToolResultImageRoundTrip(t *testing.T) {
	body := `{"model":"claude-x","max_tokens":64,"messages":[
		{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"screenshot","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[
			{"type":"text","text":"before"},
			{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}},
			{"type":"text","text":"after"}
		]}]}]}`
	req, err := NewAdapter().DecodeRequest([]byte(body), nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	result := req.Messages[1].Content[0].ToolResult
	if result == nil || result.Content != "before\nafter" || len(result.Parts) != 3 {
		t.Fatalf("tool result=%+v", result)
	}
	if img := result.Parts[1].Image; result.Parts[1].Type != canonical.ContentTypeImage || img == nil || img.Data != "iVBORw0KGgo=" || img.MediaType != "image/png" {
		t.Fatalf("image part=%+v", result.Parts[1])
	}

	encoded, err := NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	var out struct {
		Messages []struct {
			Content []struct {
				Type    string          `json:"type"`
				Content json.RawMessage `json:"content"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	var parts []struct {
		Type   string `json:"type"`
		Text   string `json:"text"`
		Source *struct {
			Type      string `json:"type"`
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
		} `json:"source"`
	}
	if err := json.Unmarshal(out.Messages[1].Content[0].Content, &parts); err != nil {
		t.Fatalf("tool_result content is not a block array: %s", out.Messages[1].Content[0].Content)
	}
	if len(parts) != 3 || parts[0].Text != "before" || parts[1].Type != "image" || parts[1].Source == nil ||
		parts[1].Source.Data != "iVBORw0KGgo=" || parts[1].Source.MediaType != "image/png" || parts[2].Text != "after" {
		t.Fatalf("tool_result content=%s", out.Messages[1].Content[0].Content)
	}
}

func TestToolResultTextOnlyStaysString(t *testing.T) {
	body := `{"model":"claude-x","max_tokens":64,"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[{"type":"text","text":"a"},{"type":"text","text":"b"}]}]}]}`
	req, err := NewAdapter().DecodeRequest([]byte(body), nil)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	result := req.Messages[0].Content[0].ToolResult
	if result.Content != "a\nb" || len(result.Parts) != 0 {
		t.Fatalf("tool result=%+v", result)
	}
}
