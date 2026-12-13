// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions_test

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	codecID   = "google_interactions"
	createKey = "google.conversation.interactions.create"
	model     = "gemini-3-flash-preview"
)

const documentedRequest = `{
  "model": "gemini-3-flash-preview",
  "system_instruction": "Answer briefly.",
  "tools": [
    {"type": "function", "name": "get_weather", "description": "Current weather", "parameters": {"type": "object", "properties": {"city": {"type": "string"}}, "required": ["city"]}},
    {"type": "google_search"}
  ],
  "generation_config": {"temperature": 0.3, "max_output_tokens": 256, "thinking_level": "low"},
  "input": [
    {"type": "user_input", "content": [{"type": "text", "text": "Weather where this photo was taken?"}, {"type": "image", "mime_type": "image/png", "uri": "https://example.com/paris.png"}]},
    {"type": "thought", "summary": [{"type": "text", "text": "The photo shows Paris."}], "signature": "c2lnLTE="},
    {"type": "function_call", "id": "call_1", "name": "get_weather", "arguments": {"city": "Paris"}, "signature": "c2lnLTI="},
    {"type": "user_input", "content": [{"type": "function_result", "call_id": "call_1", "name": "get_weather", "result": "18 C, light rain"}]}
  ]
}`

func codec(t *testing.T, id string) *convert.Codec {
	t.Helper()
	c, err := convert.NewDefault().Codec(id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func decodeRequest(t *testing.T, id, endpoint, body string) *composite.Request {
	t.Helper()
	req, _, err := codec(t, id).DecodeRequest(structure.Call{Model: model, Endpoint: endpoint, ClientCodec: id}, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatalf("decode %s request: %v", id, err)
	}
	return req
}

func encodeRequest(t *testing.T, id, endpoint, clientCodec string, req *composite.Request, streaming bool) gjson.Result {
	t.Helper()
	wire, _, err := codec(t, id).EncodeRequest(structure.Call{Model: model, WriteModel: true, Endpoint: endpoint, ClientCodec: clientCodec, Streaming: streaming}, req)
	if err != nil {
		t.Fatalf("encode %s request: %v", id, err)
	}
	return gjson.ParseBytes(wire.Body)
}

func TestRequestRoundTrip(t *testing.T) {
	req := decodeRequest(t, codecID, createKey, documentedRequest)
	prompt := req.Language.Prompt
	if len(prompt) != 4 || prompt[0].Role != v4.LanguageModelMessageRoleSystem || prompt[0].System != "Answer briefly." {
		t.Fatalf("prompt = %+v", prompt)
	}
	if len(prompt[1].User) != 2 || prompt[2].Role != v4.LanguageModelMessageRoleAssistant || prompt[3].Role != v4.LanguageModelMessageRoleTool {
		t.Fatalf("roles = %+v", prompt)
	}
	out := encodeRequest(t, codecID, createKey, codecID, req, false)
	if out.Get("system_instruction").String() != "Answer briefly." || out.Get("model").String() != model {
		t.Fatalf("top level: %s", out.Raw)
	}
	steps := out.Get("input").Array()
	if len(steps) != 5 {
		t.Fatalf("steps: %s", out.Get("input").Raw)
	}
	if steps[0].Get("type").String() != "user_input" || steps[0].Get("content.1.uri").String() != "https://example.com/paris.png" || steps[0].Get("content.1.mime_type").String() != "image/png" {
		t.Fatalf("user step: %s", steps[0].Raw)
	}
	if steps[1].Get("type").String() != "thought" || steps[1].Get("signature").String() != "c2lnLTE=" {
		t.Fatalf("thought step: %s", steps[1].Raw)
	}
	if steps[2].Get("type").String() != "thought" || steps[2].Get("signature").String() != "c2lnLTI=" || steps[2].Get("summary").Exists() {
		t.Fatalf("the function call signature precedes the call: %s", steps[2].Raw)
	}
	if steps[3].Get("type").String() != "function_call" || steps[3].Get("id").String() != "call_1" || steps[3].Get("arguments.city").String() != "Paris" || steps[3].Get("signature").Exists() {
		t.Fatalf("function call step: %s", steps[3].Raw)
	}
	if steps[4].Get("type").String() != "function_result" || steps[4].Get("call_id").String() != "call_1" || steps[4].Get("name").String() != "get_weather" || steps[4].Get("result").String() != "18 C, light rain" {
		t.Fatalf("function result step: %s", steps[4].Raw)
	}
	if out.Get("tools.0.name").String() != "get_weather" || out.Get("tools.0.parameters.required.0").String() != "city" || out.Get("tools.1.type").String() != "google_search" {
		t.Fatalf("tools: %s", out.Get("tools").Raw)
	}
	cfg := out.Get("generation_config")
	if cfg.Get("temperature").Float() != 0.3 || cfg.Get("max_output_tokens").Int() != 256 || cfg.Get("thinking_level").String() != "low" {
		t.Fatalf("generation_config: %s", cfg.Raw)
	}
}

func TestRequestToOtherFormats(t *testing.T) {
	req := decodeRequest(t, codecID, createKey, documentedRequest)
	messages := encodeRequest(t, "anthropic_messages", "anthropic.conversation.anthropic_messages.create", codecID, req, false)
	if messages.Get("system.0.text").String() != "Answer briefly." && messages.Get("system").String() != "Answer briefly." {
		t.Fatalf("messages system: %s", messages.Raw)
	}
	var toolUse, toolResult string
	for _, m := range messages.Get("messages").Array() {
		for _, b := range m.Get("content").Array() {
			switch b.Get("type").String() {
			case "tool_use":
				toolUse = b.Get("id").String()
			case "tool_result":
				toolResult = b.Get("tool_use_id").String()
			}
		}
	}
	if toolUse == "" || toolUse != toolResult {
		t.Fatalf("messages tool ids %q / %q: %s", toolUse, toolResult, messages.Raw)
	}
	chat := encodeRequest(t, "openai_chat", "openai.conversation.chat_completions.create", codecID, req, false)
	if chat.Get("messages.0.role").String() != "system" || chat.Get("messages.1.content.1.image_url.url").String() != "https://example.com/paris.png" {
		t.Fatalf("chat messages: %s", chat.Get("messages").Raw)
	}
	if chat.Get("tools.0.function.name").String() != "get_weather" {
		t.Fatalf("chat tools: %s", chat.Get("tools").Raw)
	}
}

func TestRequestFromMessages(t *testing.T) {
	body := `{"model":"claude-sonnet-4-5","max_tokens":512,"system":"Be terse.","stream":true,
		"tools":[{"name":"lookup","description":"look up","input_schema":{"type":"object","properties":{"q":{"type":"string"}}}}],
		"messages":[
			{"role":"user","content":"find cats"},
			{"role":"assistant","content":[{"type":"tool_use","id":"tu_1","name":"lookup","input":{"q":"cats"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_1","content":"3 cats"}]}
		]}`
	req := decodeRequest(t, "anthropic_messages", "anthropic.conversation.anthropic_messages.create", body)
	out := encodeRequest(t, codecID, createKey, "anthropic_messages", req, true)
	if out.Get("system_instruction").String() != "Be terse." || out.Get("generation_config.max_output_tokens").Int() != 512 || !out.Get("stream").Bool() {
		t.Fatalf("top level: %s", out.Raw)
	}
	steps := out.Get("input").Array()
	if len(steps) != 4 || steps[1].Get("type").String() != "thought" || steps[1].Get("signature").String() != "skip_thought_signature_validator" ||
		steps[2].Get("type").String() != "function_call" || steps[2].Get("name").String() != "lookup" {
		t.Fatalf("steps: %s", out.Get("input").Raw)
	}
	if steps[3].Get("type").String() != "function_result" || steps[3].Get("call_id").String() != steps[2].Get("id").String() || steps[3].Get("result").String() != "3 cats" {
		t.Fatalf("function result: %s", out.Get("input").Raw)
	}
	if out.Get("tools.0.type").String() != "function" || out.Get("tools.0.parameters.properties.q.type").String() != "string" {
		t.Fatalf("tools: %s", out.Get("tools").Raw)
	}
}

const documentedResponse = `{
  "id": "v1_abc", "object": "interaction", "model": "gemini-3-flash-preview", "status": "completed",
  "created": "2026-10-20T08:00:00Z", "updated": "2026-10-20T08:00:03Z",
  "steps": [
    {"type": "thought", "summary": [{"type": "text", "text": "Check the forecast."}], "signature": "c2lnLTM="},
    {"type": "model_output", "content": [{"type": "text", "text": "It is 18 C with light rain in Paris.", "annotations": [{"type": "url_citation", "url": "https://weather.example.com/paris", "title": "Paris forecast", "start_index": 0, "end_index": 10}]}]}
  ],
  "usage": {"total_input_tokens": 320, "total_output_tokens": 24, "total_thought_tokens": 40, "total_cached_tokens": 100, "total_tool_use_tokens": 60, "total_tokens": 444}
}`

func decodeResponse(t *testing.T, id, body string) *composite.Response {
	t.Helper()
	resp, _, err := codec(t, id).DecodeResponse(structure.Call{Model: model, ClientCodec: id}, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatalf("decode %s response: %v", id, err)
	}
	return resp
}

func encodeResponse(t *testing.T, id, clientCodec string, resp *composite.Response) gjson.Result {
	t.Helper()
	wire, _, err := codec(t, id).EncodeResponse(structure.Call{Model: model, ClientCodec: clientCodec}, resp)
	if err != nil {
		t.Fatalf("encode %s response: %v", id, err)
	}
	return gjson.ParseBytes(wire.Body)
}

func TestResponseDecode(t *testing.T) {
	resp := decodeResponse(t, codecID, documentedResponse)
	lang := resp.Language
	var reasoning, text string
	var sources int
	for _, c := range lang.Content {
		switch c.Type {
		case v4.LanguageModelContentTypeReasoning:
			reasoning += structure.Deref(c.Text)
		case v4.LanguageModelContentTypeText:
			text += structure.Deref(c.Text)
		case v4.LanguageModelContentTypeSource:
			sources++
		}
	}
	if reasoning != "Check the forecast." || text != "It is 18 C with light rain in Paris." || sources != 1 {
		t.Fatalf("content = %+v", lang.Content)
	}
	if lang.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedStop {
		t.Fatalf("finish = %+v", lang.FinishReason)
	}
	u := lang.Usage
	if structure.Deref(u.InputTokens.Total) != 380 || structure.Deref(u.InputTokens.CacheRead) != 100 || structure.Deref(u.InputTokens.NoCache) != 280 {
		t.Fatalf("input usage = %+v", u.InputTokens)
	}
	if structure.Deref(u.OutputTokens.Total) != 64 || structure.Deref(u.OutputTokens.Reasoning) != 40 || structure.Deref(u.OutputTokens.Text) != 24 {
		t.Fatalf("output usage = %+v", u.OutputTokens)
	}
}

func TestResponseFunctionCall(t *testing.T) {
	body := `{"id":"v1_fc","object":"interaction","model":"gemini-3-flash-preview","status":"requires_action",
		"steps":[{"type":"function_call","id":"call_9","name":"get_weather","arguments":{"city":"Oslo"}}],
		"usage":{"total_input_tokens":20,"total_output_tokens":8,"total_tokens":28}}`
	lang := decodeResponse(t, codecID, body).Language
	if lang.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedToolCalls {
		t.Fatalf("finish = %+v", lang.FinishReason)
	}
	if len(lang.Content) != 1 || lang.Content[0].Type != v4.LanguageModelContentTypeToolCall || structure.Deref(lang.Content[0].ToolCallID) != "call_9" {
		t.Fatalf("content = %+v", lang.Content)
	}
}

func TestResponseToOtherFormats(t *testing.T) {
	resp := decodeResponse(t, codecID, documentedResponse)
	messages := encodeResponse(t, "anthropic_messages", codecID, resp)
	var text string
	for _, b := range messages.Get("content").Array() {
		if b.Get("type").String() == "text" {
			text += b.Get("text").String()
		}
	}
	if text != "It is 18 C with light rain in Paris." || messages.Get("stop_reason").String() != "end_turn" || messages.Get("usage.output_tokens").Int() != 64 {
		t.Fatalf("messages response: %s", messages.Raw)
	}
	chatBody := `{"id":"chatcmpl-1","object":"chat.completion","created":1760947200,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"pong"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`
	out := encodeResponse(t, codecID, codecID, decodeResponse(t, "openai_chat", chatBody))
	if out.Get("object").String() != "interaction" || out.Get("status").String() != "completed" {
		t.Fatalf("interaction: %s", out.Raw)
	}
	var stepText string
	for _, s := range out.Get("steps").Array() {
		if s.Get("type").String() == "model_output" {
			stepText += s.Get("content.0.text").String()
		}
	}
	if stepText != "pong" || out.Get("usage.total_input_tokens").Int() != 5 || out.Get("usage.total_output_tokens").Int() != 1 {
		t.Fatalf("interaction steps/usage: %s", out.Raw)
	}
}

var documentedStream = []string{
	`{"interaction":{"id":"v1_s1","status":"in_progress","object":"interaction","model":"gemini-3-flash-preview"},"event_type":"interaction.created"}`,
	`{"interaction_id":"v1_s1","status":"in_progress","event_type":"interaction.status_update"}`,
	`{"index":0,"step":{"type":"thought"},"event_type":"step.start"}`,
	`{"index":0,"delta":{"type":"thought_summary","content":{"type":"text","text":"Counting."}},"event_type":"step.delta"}`,
	`{"index":0,"delta":{"signature":"c2lnLTU=","type":"thought_signature"},"event_type":"step.delta"}`,
	`{"index":0,"event_type":"step.stop"}`,
	`{"index":1,"step":{"type":"model_output"},"event_type":"step.start"}`,
	`{"index":1,"delta":{"text":"1, 2, 3, ","type":"text"},"event_type":"step.delta"}`,
	`{"index":1,"delta":{"text":"4, 5.","type":"text"},"event_type":"step.delta"}`,
	`{"index":1,"event_type":"step.stop","usage":{"total_tokens":346,"total_input_tokens":11,"total_output_tokens":90,"total_thought_tokens":245,"total_cached_tokens":0}}`,
	`{"interaction":{"id":"v1_s1","status":"completed","usage":{"total_tokens":346,"total_input_tokens":11,"total_cached_tokens":0,"total_output_tokens":90,"total_tool_use_tokens":0,"total_thought_tokens":245},"object":"interaction","model":"gemini-3-flash-preview"},"event_type":"interaction.completed"}`,
}

func decodeStream(t *testing.T, frames []string) []*composite.StreamEvent {
	t.Helper()
	dec, err := codec(t, codecID).NewStreamDecoder(structure.Call{Model: model, Streaming: true, ClientCodec: codecID})
	if err != nil {
		t.Fatal(err)
	}
	var out []*composite.StreamEvent
	for _, f := range frames {
		evs, err := dec.Decode(structure.Frame{Event: gjson.Get(f, "event_type").String(), Data: []byte(f)})
		if err != nil {
			t.Fatalf("decode %s: %v", f, err)
		}
		out = append(out, evs...)
	}
	evs, err := dec.Close()
	if err != nil {
		t.Fatal(err)
	}
	return append(out, evs...)
}

func TestStreamDecode(t *testing.T) {
	var reasoning, text string
	var finish *composite.StreamEvent
	for _, e := range decodeStream(t, documentedStream) {
		switch e.Type {
		case v4.LanguageModelStreamPartTypeReasoningDelta:
			reasoning += structure.Deref(e.Delta)
		case v4.LanguageModelStreamPartTypeTextDelta:
			text += structure.Deref(e.Delta)
		case v4.LanguageModelStreamPartTypeFinish:
			finish = e
		case v4.LanguageModelStreamPartTypeError:
			t.Fatalf("error part: %+v", e)
		}
	}
	if reasoning != "Counting." || text != "1, 2, 3, 4, 5." {
		t.Fatalf("reasoning %q text %q", reasoning, text)
	}
	if finish == nil || finish.FinishReason == nil || finish.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedStop {
		t.Fatalf("finish = %+v", finish)
	}
	usage, ok := finish.Usage()
	if !ok || structure.Deref(usage.Tokens.InputTokens.Total) != 11 || structure.Deref(usage.Tokens.OutputTokens.Total) != 335 || structure.Deref(usage.Tokens.OutputTokens.Reasoning) != 245 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestStreamErrorEvent(t *testing.T) {
	frames := append(documentedStream[:8:8],
		`{"error":{"message":"Deadline expired before operation could complete.","code":"gateway_timeout"},"event_type":"error"}`)
	var sawError bool
	var finish *composite.StreamEvent
	for _, e := range decodeStream(t, frames) {
		switch e.Type {
		case v4.LanguageModelStreamPartTypeError:
			sawError = strings.Contains(string(e.Error), "gateway_timeout")
		case v4.LanguageModelStreamPartTypeFinish:
			finish = e
		}
	}
	if !sawError {
		t.Fatal("no error part for the error event")
	}
	if finish == nil || finish.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedError {
		t.Fatalf("finish = %+v", finish)
	}
}

func TestStreamEncode(t *testing.T) {
	chatDec, err := codec(t, "openai_chat").NewStreamDecoder(structure.Call{Model: "gpt-4o", Streaming: true, ClientCodec: codecID})
	if err != nil {
		t.Fatal(err)
	}
	enc, err := codec(t, codecID).NewStreamEncoder(structure.Call{Model: "gpt-4o", Streaming: true, ClientCodec: codecID})
	if err != nil {
		t.Fatal(err)
	}
	chunks := []string{
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"po"},"finish_reason":null}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[{"index":0,"delta":{"content":"ng"},"finish_reason":"stop"}]}`,
		`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[],"usage":{"prompt_tokens":4,"completion_tokens":2,"total_tokens":6}}`,
		`[DONE]`,
	}
	var frames []structure.Frame
	encode := func(evs []*composite.StreamEvent) {
		for _, e := range evs {
			out, err := enc.Encode(e)
			if err != nil {
				t.Fatalf("encode %+v: %v", e, err)
			}
			frames = append(frames, out...)
		}
	}
	for _, c := range chunks {
		evs, err := chatDec.Decode(structure.Frame{Data: []byte(c)})
		if err != nil {
			t.Fatal(err)
		}
		encode(evs)
	}
	evs, err := chatDec.Close()
	if err != nil {
		t.Fatal(err)
	}
	encode(evs)
	tail, err := enc.Close()
	if err != nil {
		t.Fatal(err)
	}
	frames = append(frames, tail...)
	var events []string
	var text string
	var completed gjson.Result
	for _, f := range frames {
		data := gjson.ParseBytes(f.Data)
		events = append(events, f.Event)
		if f.Event == "step.delta" && data.Get("delta.type").String() == "text" {
			text += data.Get("delta.text").String()
		}
		if f.Event == "interaction.completed" {
			completed = data
		}
	}
	joined := strings.Join(events, " ")
	for _, want := range []string{"interaction.created", "step.start", "step.delta", "step.stop", "interaction.completed"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("events %v lack %s", events, want)
		}
	}
	if text != "pong" || completed.Get("interaction.status").String() != "completed" || completed.Get("interaction.usage.total_output_tokens").Int() != 2 {
		t.Fatalf("text %q completed %s", text, completed.Raw)
	}
}

func TestFunctionResultSteps(t *testing.T) {
	const v1Key = "google.conversation.interactions.create~v1"
	stepBody := `{
		"model": "gemini-3-flash-preview",
		"input": [
			{"type": "user_input", "content": [{"type": "text", "text": "Compare weather in Paris and Oslo."}]},
			{"type": "thought", "signature": "c2lnLTE="},
			{"type": "function_call", "id": "call_1", "name": "get_weather", "arguments": {"city": "Paris"}},
			{"type": "function_call", "id": "call_2", "name": "get_weather", "arguments": {"city": "Oslo"}},
			{"type": "function_result", "call_id": "call_1", "result": "18 C, rain"},
			{"type": "function_result", "call_id": "call_2", "name": "get_weather", "result": {"temp": 9, "sky": "clear"}},
			{"type": "user_input", "content": [{"type": "text", "text": "Which teapot keeps tea warmer there?"}]}
		]
	}`
	nestedBody := `{
		"model": "gemini-3-flash-preview",
		"input": [
			{"type": "user_input", "content": [{"type": "text", "text": "Compare weather in Paris and Oslo."}]},
			{"type": "thought", "signature": "c2lnLTE="},
			{"type": "function_call", "id": "call_1", "name": "get_weather", "arguments": {"city": "Paris"}},
			{"type": "function_call", "id": "call_2", "name": "get_weather", "arguments": {"city": "Oslo"}},
			{"type": "user_input", "content": [
				{"type": "function_result", "call_id": "call_1", "result": "18 C, rain"},
				{"type": "function_result", "call_id": "call_2", "name": "get_weather", "result": {"temp": 9, "sky": "clear"}},
				{"type": "text", "text": "Which teapot keeps tea warmer there?"}
			]}
		]
	}`
	for _, client := range []struct{ name, endpoint, body string }{
		{"steps from a v1 client", v1Key, stepBody},
		{"steps from a v1beta client", createKey, stepBody},
		{"nested blocks from a v1beta client", createKey, nestedBody},
		{"nested blocks from a v1 client", v1Key, nestedBody},
	} {
		req := decodeRequest(t, codecID, client.endpoint, client.body)
		prompt := req.Language.Prompt
		if len(prompt) != 4 || prompt[0].Role != v4.LanguageModelMessageRoleUser ||
			prompt[1].Role != v4.LanguageModelMessageRoleAssistant ||
			prompt[2].Role != v4.LanguageModelMessageRoleTool || len(prompt[2].Tool) != 2 ||
			prompt[3].Role != v4.LanguageModelMessageRoleUser {
			t.Fatalf("%s: decoded prompt = %+v", client.name, prompt)
		}
		if structure.Deref(prompt[2].Tool[0].ToolName) != "get_weather" || structure.Deref(prompt[2].Tool[0].ToolCallID) != "call_1" {
			t.Fatalf("%s: first tool part = %+v", client.name, prompt[2].Tool[0])
		}
		for _, target := range []string{createKey, v1Key} {
			steps := encodeRequest(t, codecID, target, codecID, req, false).Get("input").Array()
			if len(steps) != 7 ||
				steps[4].Get("type").String() != "function_result" || steps[4].Get("call_id").String() != "call_1" || steps[4].Get("result").String() != "18 C, rain" ||
				steps[5].Get("type").String() != "function_result" || steps[5].Get("call_id").String() != "call_2" || steps[5].Get("name").String() != "get_weather" ||
				steps[6].Get("type").String() != "user_input" || steps[6].Get("content.0.type").String() != "text" || len(steps[6].Get("content").Array()) != 1 {
				t.Fatalf("%s -> %s: encoded steps = %s", client.name, target, steps)
			}
		}
	}

	resumed := `{
		"model": "gemini-3-flash-preview",
		"input": [
			{"type": "function_result", "call_id": "call_prev", "name": "lookup_book", "result": "The Teapot Almanac"},
			{"type": "user_input", "content": [{"type": "text", "text": "Summarize chapter one."}]}
		]
	}`
	resumedReq := decodeRequest(t, codecID, v1Key, resumed)
	if len(resumedReq.Language.Prompt) != 2 ||
		resumedReq.Language.Prompt[0].Role != v4.LanguageModelMessageRoleTool ||
		resumedReq.Language.Prompt[1].Role != v4.LanguageModelMessageRoleUser {
		t.Fatalf("resumed prompt = %+v", resumedReq.Language.Prompt)
	}
}

func TestStreamTruncatedCloseDeterministicOrder(t *testing.T) {
	frames := []string{
		`{"event_type":"interaction.created","interaction":{"id":"int_1","status":"in_progress"}}`,
		`{"event_type":"step.start","index":3,"step":{"type":"function_call","id":"call_3","name":"fn_three"}}`,
		`{"event_type":"step.delta","index":3,"delta":{"type":"arguments_delta","arguments":"{\"x\":"}}`,
		`{"event_type":"step.start","index":1,"step":{"type":"model_output"}}`,
		`{"event_type":"step.delta","index":1,"delta":{"type":"text","text":"hello"}}`,
		`{"event_type":"step.start","index":0,"step":{"type":"thought"}}`,
		`{"event_type":"step.delta","index":0,"delta":{"type":"thought_summary","content":{"type":"text","text":"plan"}}}`,
		`{"event_type":"step.start","index":2,"step":{"type":"function_call","id":"call_2","name":"fn_two"}}`,
		`{"event_type":"step.delta","index":2,"delta":{"type":"arguments_delta","arguments":"{\"y\":"}}`,
	}
	wantCloseOrder := []string{
		"reasoning-end:int_1:0",
		"text-end:int_1:1",
		"tool-input-end:call_2",
		"tool-call:call_2",
		"tool-input-end:call_3",
		"tool-call:call_3",
		"finish",
	}
	for run := range 40 {
		dec, err := codec(t, codecID).NewStreamDecoder(structure.Call{Model: model, Streaming: true, ClientCodec: "anthropic_messages"})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			if _, err := dec.Decode(structure.Frame{Data: []byte(f)}); err != nil {
				t.Fatalf("run %d Decode: %v", run, err)
			}
		}
		closed, err := dec.Close()
		if err != nil {
			t.Fatalf("run %d Close: %v", run, err)
		}
		var got []string
		for _, ev := range closed {
			switch ev.Type {
			case v4.LanguageModelStreamPartTypeReasoningEnd,
				v4.LanguageModelStreamPartTypeTextEnd,
				v4.LanguageModelStreamPartTypeToolInputEnd:
				got = append(got, string(ev.Type)+":"+structure.Deref(ev.ID))
			case v4.LanguageModelStreamPartTypeToolCall:
				got = append(got, string(ev.Type)+":"+structure.Deref(ev.ToolCallID))
			default:
				got = append(got, string(ev.Type))
			}
		}
		if !equalStrings(got, wantCloseOrder) {
			t.Fatalf("run %d: Close order = %v, want %v", run, got, wantCloseOrder)
		}
	}
}
