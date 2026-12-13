// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"strings"
	"testing"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func TestMessage_DecodeByRole(t *testing.T) {
	var r LanguageRequest
	if err := json.Unmarshal([]byte(languageRequestJSON), &r); err != nil {
		t.Fatal(err)
	}
	if len(r.Prompt) != 4 {
		t.Fatalf("prompt has %d messages", len(r.Prompt))
	}
	sys, user, asst, tool := r.Prompt[0], r.Prompt[1], r.Prompt[2], r.Prompt[3]
	if sys.System != "be terse" || sys.Ext == nil || sys.Ext.SystemBlock == nil {
		t.Fatalf("system message: %+v", sys)
	}
	if len(user.User) != 2 || user.User[1].Data == nil || user.User[1].Data.Type != v4.SharedFileDataTypeURL {
		t.Fatalf("user parts: %+v", user.User)
	}
	if user.Ext == nil || user.Ext.MessageSource == nil || user.Ext.MessageSource.SourceRole != "developer" {
		t.Fatalf("user ext: %+v", user.Ext)
	}
	if len(asst.Assistant) != 5 {
		t.Fatalf("assistant parts: %d", len(asst.Assistant))
	}
	rf, err := asst.Assistant[1].FileData()
	if err != nil || rf.Type != v4.SharedFileDataTypeData || rf.Data != "iVBORw0K" {
		t.Fatalf("reasoning-file data: %+v, %v", rf, err)
	}
	f, err := asst.Assistant[3].FileData()
	if err != nil || f.Type != v4.SharedFileDataTypeText || *f.Text != "inline" {
		t.Fatalf("file data: %+v, %v", f, err)
	}
	if string(asst.Assistant[4].Input) != `{"q": "go", "limit": 5}` {
		t.Fatalf("tool-call input: %s", asst.Assistant[4].Input)
	}
	if asst.Assistant[2].Ext == nil || len(asst.Assistant[2].Ext.Citation) != 1 {
		t.Fatalf("citation ext: %+v", asst.Assistant[2].Ext)
	}
	parts, err := ToolResultContent(tool.Tool[0].Output)
	if err != nil || len(parts) != 2 || parts[1].Data.Type != v4.SharedFileDataTypeReference {
		t.Fatalf("tool result content: %+v, %v", parts, err)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	out, err := json.Marshal(&r)
	if err != nil {
		t.Fatal(err)
	}
	semanticJSONEqual(t, []byte(languageRequestJSON), out)
}

func TestMessage_V4RoundTrip(t *testing.T) {
	var r LanguageRequest
	if err := json.Unmarshal([]byte(languageRequestJSON), &r); err != nil {
		t.Fatal(err)
	}
	opts, err := r.CallOptions()
	if err != nil {
		t.Fatal(err)
	}
	if err := opts.Validate(); err != nil {
		t.Fatalf("V4 call options: %v", err)
	}
	for i, m := range opts.Prompt {
		if strings.Contains(string(m.Content), `"ext"`) {
			t.Fatalf("prompt[%d] carries ext into V4: %s", i, m.Content)
		}
	}
	back, err := LanguageRequestFromCallOptions(opts)
	if err != nil {
		t.Fatal(err)
	}
	if back.LanguageModelCallOptions.Prompt != nil {
		t.Fatal("embedded V4 prompt must stay nil")
	}
	if got := back.Prompt[2].Assistant[4].ToolCallID; got == nil || *got != "call_1" {
		t.Fatalf("tool-call id lost: %v", got)
	}
	if back.Prompt[2].Assistant[2].Ext != nil {
		t.Fatal("part ext must not survive the V4 round trip")
	}
	if r.Prompt[2].Assistant[2].Ext == nil {
		t.Fatal("CallOptions must not strip ext from the source request")
	}
}

func TestMessage_Validate(t *testing.T) {
	text := "x"
	userPart := UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: &text}}
	cases := []struct {
		name string
		msg  Message
		want string
	}{
		{"mixed", Message{Role: v4.LanguageModelMessageRoleSystem, System: "s", User: []UserPart{userPart}}, "content for role user is set"},
		{"unknown role", Message{Role: "model"}, "unknown value"},
		{"reasoning-file reference", Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: []AssistantPart{{
			LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
				Type: v4.LanguageModelMessageAssistantContentTypeReasoningFile, MediaType: &text,
				Data: json.RawMessage(`{"type":"reference","reference":{"openai":"f"}}`),
			},
		}}}, "not allowed"},
	}
	for _, c := range cases {
		err := c.msg.Validate()
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: got %v, want error containing %q", c.name, err, c.want)
		}
	}
	if err := (&Message{Role: v4.LanguageModelMessageRoleUser, User: []UserPart{userPart}}).Validate(); err != nil {
		t.Fatalf("valid user message: %v", err)
	}
	if _, err := json.Marshal(Message{Role: "model"}); err == nil {
		t.Fatal("marshal must reject an unknown role")
	}
	var m Message
	if err := json.Unmarshal([]byte(`{"role":"user","content":"plain"}`), &m); err == nil {
		t.Fatal("a string content on a user message must fail to decode")
	}
}

func TestMessage_EmptyPartsWriteArray(t *testing.T) {
	out, err := json.Marshal(Message{Role: v4.LanguageModelMessageRoleAssistant})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"role":"assistant","content":[]}` {
		t.Fatalf("got %s", out)
	}
}

func TestAssistantPart_SetFileData(t *testing.T) {
	url := "https://example.com/x.png"
	p := AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeFile}}
	if err := p.SetFileData(v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &url}); err != nil {
		t.Fatal(err)
	}
	d, err := p.FileData()
	if err != nil || *d.URL != url {
		t.Fatalf("got %+v, %v", d, err)
	}
	if _, err := (&AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText}}).FileData(); err == nil {
		t.Fatal("a text part has no file data")
	}
}
