// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses_test

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const responsesRequest = `{
  "model": "gpt-5",
  "instructions": "You are Codex.",
  "store": false,
  "input": [
    {"role": "user", "content": [{"type": "input_text", "text": "fix a.go"}, {"type": "input_image", "image_url": "data:image/png;base64,AAAA", "detail": "high"}]},
    {"type": "reasoning", "id": "rs_1", "summary": [{"type": "summary_text", "text": "look first"}], "encrypted_content": "enc"},
    {"type": "function_call", "id": "fc_1", "call_id": "call_1", "name": "shell", "arguments": "{\"cmd\":\"cat a.go\"}"},
    {"type": "function_call_output", "call_id": "call_1", "output": "package a"},
    {"role": "assistant", "content": [{"type": "output_text", "text": "done"}]}
  ],
  "tools": [{"type": "function", "name": "shell", "description": "run", "parameters": {"type": "object", "properties": {"cmd": {"type": "string"}}}, "strict": false}, {"type": "web_search"}],
  "tool_choice": "auto",
  "reasoning": {"effort": "high", "summary": "auto"},
  "text": {"format": {"type": "json_schema", "name": "out", "schema": {"type": "object"}, "strict": true}}
}`

func TestResponsesRequestRoundTrip(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "gpt-5", ClientCodec: "openai_responses"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(responsesRequest)})
	if err != nil {
		t.Fatal(err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("canonical request invalid: %v", err)
	}
	w, warnings, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %+v", warnings)
	}
	out := gjson.ParseBytes(w.Body)

	if out.Get("input.0.role").String() != "developer" || out.Get("input.0.content").String() != "You are Codex." {
		t.Fatalf("instructions: %s", out.Get("input").Raw)
	}
	in := gjson.Parse(responsesRequest)
	for i, want := range []string{"input.0", "input.1", "input.2", "input.3"} {
		got := out.Get("input." + string(rune('1'+i)))
		if !jsonEqual(t, in.Get(want).Raw, got.Raw) {
			t.Fatalf("%s differs:\n in %s\nout %s", want, in.Get(want).Raw, got.Raw)
		}
	}

	if out.Get("store").Exists() {
		t.Fatalf("store must not be forwarded: %s", w.Body)
	}
	for _, p := range []string{"tools", "tool_choice", "reasoning", "text"} {
		if !jsonEqual(t, in.Get(p).Raw, out.Get(p).Raw) {
			t.Fatalf("%s differs:\n in %s\nout %s", p, in.Get(p).Raw, out.Get(p).Raw)
		}
	}
	if out.Get("include.0").String() != "reasoning.encrypted_content" {
		t.Fatalf("store=false reasoning models include encrypted reasoning: %s", w.Body)
	}
}

func TestResponsesToolOutputContentRoundTrip(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	output := `[{"type":"input_text","text":"map"},{"type":"input_image","image_url":"data:image/png;base64,AAAA","detail":"low"},` +
		`{"type":"input_image","file_id":"file_1"},{"type":"input_file","filename":"r.pdf","file_data":"data:application/pdf;base64,BBBB"},` +
		`{"type":"input_file","file_url":"https://example.com/r.pdf"}]`
	body := `{"model":"gpt-4.1","input":[{"role":"user","content":"q"},` +
		`{"type":"function_call","call_id":"call_1","name":"map","arguments":"{}"},` +
		`{"type":"function_call_output","call_id":"call_1","output":` + output + `}]}`
	call := structure.Call{Model: "gpt-4.1", ClientCodec: "openai_responses"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("canonical request invalid: %v", err)
	}
	w, warnings, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %+v", warnings)
	}
	if got := gjson.GetBytes(w.Body, "input.2.output").Raw; !jsonEqual(t, output, got) {
		t.Fatalf("tool output differs:\n in %s\nout %s", output, got)
	}
}

func TestResponsesItemReferenceIsCarriedForResponses(t *testing.T) {
	e := convert.NewDefault()
	codec, err := e.Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "gpt-5", ClientCodec: "openai_responses"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(`{"input":[{"type":"item_reference","id":"msg_1"},{"role":"user","content":"next"}]}`)})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	w, _, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if got := gjson.GetBytes(w.Body, `input.#(type=="item_reference").id`).String(); got != "msg_1" {
		t.Fatalf("item_reference not carried: %s", w.Body)
	}
}

func TestResponsesParallelToolCallsRoundTrip(t *testing.T) {
	e := convert.NewDefault()
	for _, tc := range []struct {
		codec, namespace, model, endpoint string
	}{
		{"openai_responses", "openai", "gpt-4.1", "openai.conversation.responses.create"},
		{"xai_responses", "xai", "grok-4", "xai.conversation.responses.create"},
	} {
		c, err := e.Codec(tc.codec)
		if err != nil {
			t.Fatal(err)
		}
		call := structure.Call{Model: tc.model, Endpoint: tc.endpoint, ClientCodec: tc.codec}
		for _, body := range []string{
			`{"model":"` + tc.model + `","input":[{"role":"user","content":"lamp brightness?"}],"parallel_tool_calls":false}`,
			`{"model":"` + tc.model + `","input":[{"role":"user","content":"weather?"}],"parallel_tool_calls":true,"tools":[{"type":"function","name":"get_weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}]}`,
		} {
			want := gjson.Get(body, "parallel_tool_calls").Raw
			req, _, err := c.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
			if err != nil {
				t.Fatalf("%s decode: %v", tc.codec, err)
			}
			if got := gjson.GetBytes(req.Language.ProviderOptions[tc.namespace], "parallelToolCalls").Raw; got != want {
				t.Fatalf("%s providerOptions.%s.parallelToolCalls = %s, want %s", tc.codec, tc.namespace, got, want)
			}
			w, _, err := c.EncodeRequest(call, req)
			if err != nil {
				t.Fatalf("%s encode: %v", tc.codec, err)
			}
			if got := gjson.GetBytes(w.Body, "parallel_tool_calls").Raw; got != want {
				t.Fatalf("%s wire parallel_tool_calls = %s, want %s; body=%s", tc.codec, got, want, w.Body)
			}
		}
	}
}

func jsonEqual(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatalf("%s: %v", a, err)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		return false
	}
	xa, _ := json.Marshal(x)
	ya, _ := json.Marshal(y)
	return string(xa) == string(ya)
}

func TestResponsesInputImageCarriesDetail(t *testing.T) {
	eng := convert.NewDefault()
	chat, err := eng.Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	responses, err := eng.Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, image, want string }{
		{"data url without detail", `{"url":"data:image/png;base64,iVBORw0KGgo="}`, "auto"},
		{"https url without detail", `{"url":"https://example.com/teapot.png"}`, "auto"},
		{"client detail is kept", `{"url":"https://example.com/teapot.png","detail":"low"}`, "low"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"text","text":"What is on the shelf?"},{"type":"image_url","image_url":` + tc.image + `}]}]}`
			req, _, err := chat.DecodeRequest(structure.Call{Model: "gpt-4o", ClientCodec: "openai_chat"}, &structure.Wire{Body: []byte(body)})
			if err != nil {
				t.Fatal(err)
			}
			w, _, err := responses.EncodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.responses.create", ClientCodec: "openai_chat"}, req)
			if err != nil {
				t.Fatal(err)
			}
			part := gjson.GetBytes(w.Body, "input.0.content.1")
			if part.Get("type").String() != "input_image" || part.Get("detail").String() != tc.want {
				t.Fatalf("input_image = %s, want detail %q", part.Raw, tc.want)
			}
		})
	}
}

func TestResponsesDeveloperMessageMetadataRoundTrip(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"gpt-5.4","input":[` +
		`{"type":"message","role":"developer","id":"dev_1","content":[{"type":"input_text","text":"You are Codex."}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["model.base_instructions"]},"metadata":{"source":"codex"}},` +
		`{"type":"message","role":"developer","content":[{"type":"input_text","text":"Workspace rules."}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["host_skills.instructions","permissions.instructions"]}},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}],"internal_chat_message_metadata_passthrough":{"content_item_kinds":["user.prompt"]}}` +
		`]}`
	call := structure.Call{Model: "gpt-5.4", Endpoint: "openai.conversation.responses.create", ClientCodec: "openai_responses"}
	req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if err := req.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	w, warnings, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %+v", warnings)
	}
	out := gjson.ParseBytes(w.Body)
	if out.Get("instructions").Exists() {
		t.Fatalf("developer items should stay in input[] instead of instructions: %s", w.Body)
	}
	input := out.Get("input").Array()
	if len(input) != 3 {
		t.Fatalf("input len = %d, want 3: %s", len(input), w.Body)
	}
	if input[0].Get("role").String() != "developer" ||
		input[0].Get("id").String() != "dev_1" ||
		input[0].Get("content.0.text").String() != "You are Codex." ||
		input[0].Get("internal_chat_message_metadata_passthrough.content_item_kinds.0").String() != "model.base_instructions" ||
		input[0].Get("metadata.source").String() != "codex" {
		t.Fatalf("input[0] mismatch: %s", input[0].Raw)
	}
	if input[1].Get("role").String() != "developer" ||
		input[1].Get("internal_chat_message_metadata_passthrough.content_item_kinds").Raw != `["host_skills.instructions","permissions.instructions"]` {
		t.Fatalf("input[1] mismatch: %s", input[1].Raw)
	}
	if input[2].Get("role").String() != "user" ||
		input[2].Get("internal_chat_message_metadata_passthrough.content_item_kinds.0").String() != "user.prompt" {
		t.Fatalf("input[2] mismatch: %s", input[2].Raw)
	}
}

func TestResponsesInlineAssistantItemsPreventsItemReferenceCollapse(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"gpt-4o","input":[` +
		`{"role":"user","content":"q1"},` +
		`{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"think"}],"encrypted_content":"enc_blob"},` +
		`{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"turn1 answer"}]},` +
		`{"role":"user","content":"q2"}` +
		`]}`
	baseCall := structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.responses.create", ClientCodec: "openai_responses"}
	req, _, err := codec.DecodeRequest(baseCall, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	inlineCall := baseCall
	inlineCall.InlineAssistantItems = true
	w, _, err := codec.EncodeRequest(inlineCall, req)
	if err != nil {
		t.Fatalf("encode inline: %v", err)
	}
	if ref := gjson.GetBytes(w.Body, `input.#(type=="item_reference")`); ref.Exists() {
		t.Fatalf("InlineAssistantItems=true must not collapse assistant items into item_reference: %s", w.Body)
	}
	if got := gjson.GetBytes(w.Body, `input.#(role=="assistant").content`).String(); got != "turn1 answer" {
		t.Fatalf("assistant content = %q, want %q; body=%s", got, "turn1 answer", w.Body)
	}
	if got := gjson.GetBytes(w.Body, `input.#(type=="reasoning").encrypted_content`).String(); got != "enc_blob" {
		t.Fatalf("reasoning encrypted_content = %q, want enc_blob; body=%s", got, w.Body)
	}
	if gjson.GetBytes(w.Body, "store").Exists() {
		t.Fatalf("InlineAssistantItems=true must not fabricate store field: %s", w.Body)
	}
	if gjson.GetBytes(w.Body, "include").Exists() {
		t.Fatalf("InlineAssistantItems=true must not fabricate include field: %s", w.Body)
	}
}

func TestStatelessResponsesEndpointsEncodeInlineHistory(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.responses.create", ClientCodec: "openai_responses"}
	for _, store := range []string{"", `"store":true,`} {
		req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(`{` + store + `"input":[
			{"role":"user","content":"q1"},
			{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"answer"}]},
			{"role":"user","content":"q2"}
		]}`)})
		if err != nil {
			t.Fatal(err)
		}
		for _, endpoint := range []string{
			"mistral.conversation.responses.create",
			"ollama.conversation.responses.create",
			"together.conversation.responses.create",
			"fireworks.conversation.responses.create",
			"deepinfra.conversation.responses.create",
			"huggingface.conversation.responses.create",
			"amazon_bedrock.conversation.responses.create",
			"amazon_bedrock.conversation.responses.create~sigv4",
		} {
			t.Run(endpoint+"/"+store, func(t *testing.T) {
				target := call
				target.Endpoint = endpoint
				wire, _, err := codec.EncodeRequest(target, req)
				if err != nil {
					t.Fatal(err)
				}
				if gjson.GetBytes(wire.Body, `input.#(type=="item_reference")`).Exists() ||
					gjson.GetBytes(wire.Body, `input.#(role=="assistant").content`).String() != "answer" ||
					gjson.GetBytes(wire.Body, "store").Bool() {
					t.Fatalf("stateless endpoint requires inline history: %s", wire.Body)
				}
			})
		}
	}
}

func TestResponsesReasoningContextAndGenerateSummaryRoundTrip(t *testing.T) {
	codec, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("full reasoning with context and generate_summary", func(t *testing.T) {
		body := `{"model":"gpt-5","store":false,"reasoning":{"effort":"high","summary":"auto","context":"all_turns","generate_summary":"concise"},"input":[{"role":"user","content":"hi"}]}`
		call := structure.Call{Model: "gpt-5", ClientCodec: "openai_responses"}
		req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		w, warnings, err := codec.EncodeRequest(call, req)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		if len(warnings) != 0 {
			t.Fatalf("warnings: %+v", warnings)
		}
		if got := gjson.GetBytes(w.Body, "reasoning.effort").String(); got != "high" {
			t.Fatalf("reasoning.effort = %q, want high; body=%s", got, w.Body)
		}
		if got := gjson.GetBytes(w.Body, "reasoning.summary").String(); got != "auto" {
			t.Fatalf("reasoning.summary = %q, want auto; body=%s", got, w.Body)
		}
		if got := gjson.GetBytes(w.Body, "reasoning.context").String(); got != "all_turns" {
			t.Fatalf("reasoning.context = %q, want all_turns; body=%s", got, w.Body)
		}
		if got := gjson.GetBytes(w.Body, "reasoning.generate_summary").String(); got != "concise" {
			t.Fatalf("reasoning.generate_summary = %q, want concise; body=%s", got, w.Body)
		}
	})

	t.Run("null effort with context all_turns", func(t *testing.T) {
		body := `{"model":"gpt-5","reasoning":{"effort":null,"context":"all_turns"},"input":[{"role":"user","content":"hi"}]}`
		call := structure.Call{Model: "gpt-5", ClientCodec: "openai_responses"}
		req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		w, _, err := codec.EncodeRequest(call, req)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		if got := gjson.GetBytes(w.Body, "reasoning.context").String(); got != "all_turns" {
			t.Fatalf("reasoning.context = %q, want all_turns; body=%s", got, w.Body)
		}
		if gjson.GetBytes(w.Body, "reasoning.effort").Exists() {
			t.Fatalf("reasoning.effort must not be fabricated when input effort was null; body=%s", w.Body)
		}
	})

	t.Run("non-reasoning model keeps explicit responses reasoning context", func(t *testing.T) {
		body := `{"model":"gpt-4.1","reasoning":{"effort":null,"context":"all_turns"},"input":[{"role":"user","content":"hi"}]}`
		call := structure.Call{Model: "gpt-4.1", ClientCodec: "openai_responses"}
		req, _, err := codec.DecodeRequest(call, &structure.Wire{Body: []byte(body)})
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		w, _, err := codec.EncodeRequest(call, req)
		if err != nil {
			t.Fatalf("encode: %v", err)
		}
		if got := gjson.GetBytes(w.Body, "reasoning.context").String(); got != "all_turns" {
			t.Fatalf("reasoning.context = %q, want all_turns on non-reasoning model; body=%s", got, w.Body)
		}
	})

	t.Run("response providerMetadata reasoningContext round-trip", func(t *testing.T) {
		respBody := `{"id":"resp_1","object":"response","status":"completed","model":"gpt-5","reasoning":{"context":"all_turns"},"output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`
		call := structure.Call{Model: "gpt-5", ClientCodec: "openai_responses"}
		resp, _, err := codec.DecodeResponse(call, &structure.Wire{Body: []byte(respBody)})
		if err != nil {
			t.Fatalf("decode response: %v", err)
		}
		w, _, err := codec.EncodeResponse(call, resp)
		if err != nil {
			t.Fatalf("encode response: %v", err)
		}
		if got := gjson.GetBytes(w.Body, "reasoning.context").String(); got != "all_turns" {
			t.Fatalf("encoded response reasoning.context = %q, want all_turns; body=%s", got, w.Body)
		}
	})
}
