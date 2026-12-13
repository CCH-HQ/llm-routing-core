package openairesponses

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeRequest_InputContentString(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model":"claude-haiku-4-5-20251001",
		"include":[],
		"input":[{"content":"say K","role":"user"}],
		"tools":[]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest with string content: %v", err)
	}
	if len(req.Messages) != 1 {
		t.Fatalf("Messages = %d, want 1", len(req.Messages))
	}
	msg := req.Messages[0]
	if msg.Role != canonical.RoleUser {
		t.Fatalf("Role = %q, want user", msg.Role)
	}
	if len(msg.Content) != 1 {
		t.Fatalf("Content blocks = %d, want 1", len(msg.Content))
	}
	if msg.Content[0].Type != canonical.ContentTypeText {
		t.Fatalf("Content[0].Type = %q, want text", msg.Content[0].Type)
	}
	if msg.Content[0].Text != "say K" {
		t.Fatalf("Content[0].Text = %q, want %q", msg.Content[0].Text, "say K")
	}
}

func TestDecodeRequest_InputContentStringMulti(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{
		"model":"claude-haiku-4-5-20251001",
		"input":[
			{"role":"user","content":"first"},
			{"role":"assistant","content":"ack"},
			{"role":"user","content":"second"}
		]
	}`)
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest multi-turn string: %v", err)
	}
	if len(req.Messages) != 3 {
		t.Fatalf("Messages = %d, want 3", len(req.Messages))
	}
	wantTexts := []string{"first", "ack", "second"}
	wantRoles := []canonical.Role{canonical.RoleUser, canonical.RoleAssistant, canonical.RoleUser}
	for i, msg := range req.Messages {
		if msg.Role != wantRoles[i] {
			t.Errorf("Messages[%d].Role = %q, want %q", i, msg.Role, wantRoles[i])
		}
		if len(msg.Content) != 1 || msg.Content[0].Text != wantTexts[i] {
			t.Errorf("Messages[%d].Content = %+v, want text %q", i, msg.Content, wantTexts[i])
		}
	}
}
