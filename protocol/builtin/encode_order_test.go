package builtin

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func orderedRequest() *canonical.Request {
	properties := map[string]any{}
	for _, key := range []string{"zeta", "alpha", "mu", "beta", "omega", "kappa", "delta", "sigma"} {
		properties[key] = map[string]any{"type": "string", "description": "field " + key}
	}
	schema := map[string]any{"type": "object", "properties": properties, "required": []any{"zeta", "alpha"}}
	req := &canonical.Request{
		Model:        "gpt-4o",
		MaxTokens:    256,
		Stream:       true,
		SystemPrompt: "You are a careful assistant.",
		Metadata:     map[string]string{"user_id": "u-1", "session": "s-1", "trace": "t-1", "app": "a-1"},
		Tools: []canonical.Tool{
			{Type: "function", Name: "lookup", Description: "Look a record up.", Parameters: schema},
			{Type: "function", Name: "store", Description: "Store a record.", Parameters: schema},
		},
		ToolChoice:     &canonical.ToolChoice{Type: "tool", Name: "lookup"},
		ResponseFormat: &canonical.ResponseFormat{Type: "json_schema", Name: "answer", Schema: schema},
		Messages: []canonical.Message{
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "Find record 7."}}},
			{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeToolCall,
				ToolCall: &canonical.ToolCall{ID: "call_1", Name: "lookup", Arguments: `{"zeta":"7","alpha":1}`}}}},
			{Role: canonical.RoleTool, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeToolResult,
				ToolResult: &canonical.ToolResult{ToolCallID: "call_1", Content: "record 7 is ready"}}}},
			{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "Store it."}}},
		},
	}
	req.Presence.Mark("generation.stop_sequences", "$.stop", canonical.PresenceKindEmptyArray)
	return req
}

func TestConversationRequestEncodingIsDeterministic(t *testing.T) {
	for _, name := range []string{"anthropic", "openaicompat", "openairesponses", "gemini"} {
		t.Run(name, func(t *testing.T) {
			adapter, ok := NewAdapter(name)
			if !ok {
				t.Fatalf("adapter %s is missing", name)
			}
			first, err := adapter.EncodeRequest(orderedRequest())
			if err != nil {
				t.Fatal(err)
			}
			for i := range 50 {
				again, err := adapter.EncodeRequest(orderedRequest())
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(again, first) {
					t.Fatalf("encoding %d differs:\n%s\n%s", i+2, first, again)
				}
			}
			if zeta, alpha := bytes.Index(first, []byte(`"zeta":{`)), bytes.Index(first, []byte(`"alpha":{`)); zeta < 0 || alpha < 0 || alpha > zeta {
				t.Fatalf("schema properties are not in name order: %s", first)
			}
		})
	}

	anthropic, _ := NewAdapter("anthropic")
	withDiagnostics := func() *canonical.Request {
		req := orderedRequest()
		req.ProviderScopedFields = map[string]any{"provider.anthropic.diagnostics": map[string]any{
			"tag": "a<b>&c", "level": "debug", "app": "rounds",
		}}
		return req
	}
	body, err := anthropic.EncodeRequest(withDiagnostics())
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		again, err := anthropic.EncodeRequest(withDiagnostics())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(again, body) {
			t.Fatalf("encodings with diagnostics differ:\n%s\n%s", body, again)
		}
	}
	if got := gjson.GetBytes(body, "diagnostics").Raw; got != `{"app":"rounds","level":"debug","tag":"a<b>&c"}` {
		t.Fatalf("diagnostics = %s", got)
	}
	var keys []string
	gjson.ParseBytes(body).ForEach(func(k, _ gjson.Result) bool { keys = append(keys, k.String()); return true })

	if got, want := strings.Join(keys, ","), "model,messages,system,stream,max_tokens,tools,tool_choice,metadata,output_config,stop_sequences,diagnostics"; got != want {
		t.Fatalf("top-level members %s, want %s", got, want)
	}
	if got := gjson.GetBytes(body, "messages.0").Raw; !strings.HasPrefix(got, `{"role":"user","content":[{"type":"text","text":`) {
		t.Fatalf("message member order: %s", got)
	}
	if got := gjson.GetBytes(body, "tool_choice").Raw; got != `{"type":"tool","name":"lookup"}` {
		t.Fatalf("tool_choice = %s", got)
	}
	if got := gjson.GetBytes(body, "stop_sequences").Raw; got != `[]` {
		t.Fatalf("the explicit empty stop_sequences = %s", got)
	}
}
