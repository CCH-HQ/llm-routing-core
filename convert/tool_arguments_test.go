// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var replayedArguments = []struct {
	name, arguments string
	object          bool
}{
	{"truncated_json", `{"cmd":["bash","-lc","ls`, false},
	{"plain_text", "*** Begin Patch\n*** End Patch", false},
	{"json_string", `"ls -la"`, false},
	{"json_array", `["ls","-la"]`, false},
	{"json_object", `{"cmd":["ls"]}`, true},
}

func responsesRequestWithArguments(t *testing.T) []byte {
	t.Helper()
	input := []any{map[string]any{"role": "user", "content": "run it"}}
	for _, a := range replayedArguments {
		callID := "call_" + a.name
		input = append(input,
			map[string]any{"type": "function_call", "id": "fc_" + a.name, "call_id": callID, "name": "shell", "arguments": a.arguments},
			map[string]any{"type": "function_call_output", "call_id": callID, "output": "ok"},
		)
	}
	input = append(input, map[string]any{"role": "user", "content": "next"})
	body, err := json.Marshal(map[string]any{
		"model": "gpt-5", "store": false, "stream": true, "input": input,
		"tools": []any{map[string]any{"type": "function", "name": "shell", "parameters": map[string]any{"type": "object", "properties": map[string]any{}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func chatRequestWithArguments(t *testing.T) []byte {
	t.Helper()
	messages := []any{map[string]any{"role": "user", "content": "run it"}}
	for _, a := range replayedArguments {
		callID := "call_" + a.name
		messages = append(messages,
			map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{map[string]any{"id": callID, "type": "function", "function": map[string]any{"name": "shell", "arguments": a.arguments}}}},
			map[string]any{"role": "tool", "tool_call_id": callID, "content": "ok"},
		)
	}
	messages = append(messages, map[string]any{"role": "user", "content": "next"})
	body, err := json.Marshal(map[string]any{"model": "gpt-5", "messages": messages})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func warningsOf(warnings []structure.Warning, feature string) []string {
	var details []string
	for _, w := range warnings {
		if w.Feature == feature {
			details = append(details, w.Details)
		}
	}
	return details
}

func assertEncodedArguments(t *testing.T, engine *convert.Engine, source string, req *composite.Request) {
	t.Helper()
	targets := []struct {
		codec, model string
		calls        func(gjson.Result) []gjson.Result
		args         func(gjson.Result) gjson.Result
		stringWire   bool
	}{
		{"openai_responses", "gpt-5", func(r gjson.Result) []gjson.Result {
			return r.Get(`input.#(type=="function_call")#`).Array()
		}, func(c gjson.Result) gjson.Result { return c.Get("arguments") }, true},
		{"openai_chat", "gpt-5", func(r gjson.Result) []gjson.Result {
			return r.Get(`messages.#.tool_calls|@flatten`).Array()
		}, func(c gjson.Result) gjson.Result { return c.Get("function.arguments") }, true},
		{"anthropic_messages", "claude-sonnet-4-5", func(r gjson.Result) []gjson.Result {
			return r.Get(`messages.#.content|@flatten|#(type=="tool_use")#`).Array()
		}, func(c gjson.Result) gjson.Result { return c.Get("input") }, false},
		{"google_generate_content", "gemini-2.5-pro", func(r gjson.Result) []gjson.Result {
			return r.Get(`contents.#.parts|@flatten|#.functionCall`).Array()
		}, func(c gjson.Result) gjson.Result { return c.Get("args") }, false},
	}
	for _, target := range targets {
		t.Run(source+"_to_"+target.codec, func(t *testing.T) {
			codec, err := engine.Codec(target.codec)
			if err != nil {
				t.Fatal(err)
			}
			if err := req.Validate(); err != nil {
				t.Fatalf("canonical request invalid: %v", err)
			}
			wire, warnings, err := codec.EncodeRequest(structure.Call{Model: target.model, ClientCodec: source}, req)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			calls := target.calls(gjson.ParseBytes(wire.Body))
			if len(calls) != len(replayedArguments) {
				t.Fatalf("tool calls = %d, want %d: %s", len(calls), len(replayedArguments), wire.Body)
			}
			wrapped := 0
			for i, a := range replayedArguments {
				got := target.args(calls[i])
				switch {
				case target.stringWire:
					if got.Type != gjson.String || got.Str != a.arguments {
						t.Fatalf("%s arguments = %s, want the original text %q", a.name, got.Raw, a.arguments)
					}
				case a.object:
					if !jsonEqual(got.Raw, a.arguments) {
						t.Fatalf("%s args = %s, want %s", a.name, got.Raw, a.arguments)
					}
				default:
					wrapped++
					if !got.IsObject() || len(got.Map()) != 1 || got.Get(structure.ToolArgumentsWrapperKey).Str != a.arguments {
						t.Fatalf("%s args = %s, want {\"input\": original text}", a.name, got.Raw)
					}
				}
			}
			if n := len(warningsOf(warnings, structure.FeatureToolArgumentsWrapped)); n != wrapped {
				t.Fatalf("wrapped warnings = %d, want %d (%+v)", n, wrapped, warnings)
			}
		})
	}
}

func jsonEqual(a, b string) bool {
	var x, y any
	if json.Unmarshal([]byte(a), &x) != nil || json.Unmarshal([]byte(b), &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return string(ja) == string(jb)
}

func TestReplayedToolArgumentsDecodeVerbatim(t *testing.T) {
	engine := convert.NewDefault()
	for _, source := range []struct {
		codec     string
		body      func(*testing.T) []byte
		wantPaths []string
	}{
		{"openai_responses", responsesRequestWithArguments, []string{"input[1].arguments", "input[3].arguments", "input[5].arguments", "input[7].arguments"}},
		{"openai_chat", chatRequestWithArguments, []string{
			"messages[1].tool_calls[0].function.arguments", "messages[3].tool_calls[0].function.arguments",
			"messages[5].tool_calls[0].function.arguments", "messages[7].tool_calls[0].function.arguments",
		}},
	} {
		codec, err := engine.Codec(source.codec)
		if err != nil {
			t.Fatal(err)
		}
		req, warnings, err := codec.DecodeRequest(structure.Call{Model: "gpt-5", Streaming: true, ClientCodec: source.codec}, &structure.Wire{Body: source.body(t)})
		if err != nil {
			t.Fatalf("%s decode: %v", source.codec, err)
		}
		got := warningsOf(warnings, structure.FeatureToolArgumentsVerbatim)
		if len(got) != len(source.wantPaths) {
			t.Fatalf("%s verbatim warnings = %v, want %v", source.codec, got, source.wantPaths)
		}
		for i := range got {
			if got[i] != source.wantPaths[i] {
				t.Fatalf("%s verbatim warnings = %v, want %v", source.codec, got, source.wantPaths)
			}
		}
		assertEncodedArguments(t, engine, source.codec, req)
	}
}
