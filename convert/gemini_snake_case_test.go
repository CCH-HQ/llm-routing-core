// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var geminiSnakeNames = map[string]string{
	"systemInstruction": "system_instruction", "generationConfig": "generation_config", "maxOutputTokens": "max_output_tokens",
	"topP": "top_p", "topK": "top_k", "stopSequences": "stop_sequences", "thinkingConfig": "thinking_config",
	"thinkingBudget": "thinking_budget", "includeThoughts": "include_thoughts", "toolConfig": "tool_config",
	"functionCallingConfig": "function_calling_config", "allowedFunctionNames": "allowed_function_names",
	"safetySettings": "safety_settings", "cachedContent": "cached_content", "inlineData": "inline_data", "mimeType": "mime_type",
	"functionCall": "function_call", "functionResponse": "function_response", "thoughtSignature": "thought_signature",
	"functionDeclarations": "function_declarations",
}

var geminiKeyMarker = regexp.MustCompile(`"@([A-Za-z]+)"`)

type geminiFataler interface {
	Fatalf(format string, args ...any)
}

func geminiSpell(t geminiFataler, template string, pick func(camel, snake string) string) string {
	return geminiKeyMarker.ReplaceAllStringFunc(template, func(m string) string {
		camel := m[2 : len(m)-1]
		snake, ok := geminiSnakeNames[camel]
		if !ok {
			t.Fatalf("template key %s has no proto name listed", camel)
		}
		return `"` + pick(camel, snake) + `"`
	})
}

func geminiCamel(camel, _ string) string { return camel }
func geminiSnake(_, snake string) string { return snake }

const geminiConversationTemplate = `{"@systemInstruction":{"parts":[{"text":"You catalog teapots for a small museum."}]},` +
	`"contents":[{"role":"user","parts":[{"text":"Which teapot is in the photo?"},{"@inlineData":{"@mimeType":"image/png","data":"iVBORw0KGgo="}}]},` +
	`{"role":"model","parts":[{"@functionCall":{"name":"lookup_teapot","args":{"shelf_id":"A_1","max_results":2}},"@thoughtSignature":"c2lnLXRlYXBvdA=="}]},` +
	`{"role":"user","parts":[{"@functionResponse":{"name":"lookup_teapot","response":{"teapot_name":"brass lamp teapot","in_stock":true}}}]}],` +
	`"tools":[{"@functionDeclarations":[{"name":"lookup_teapot","description":"Find a teapot on a shelf.","parameters":{"type":"object","properties":{"shelf_id":{"type":"string"},"max_results":{"type":"integer"}},"required":["shelf_id"]}}]}],` +
	`"@toolConfig":{"@functionCallingConfig":{"mode":"ANY","@allowedFunctionNames":["lookup_teapot"]}},` +
	`"@generationConfig":{"@maxOutputTokens":256,"temperature":0.4,"@topP":0.9,"@topK":20,"@stopSequences":["END_OF_SHELF"]}}`

const geminiFullTemplate = `{"@systemInstruction":{"parts":[{"text":"You catalog teapots for a small museum."}]},` +
	`"contents":[{"role":"user","parts":[{"text":"Which teapot is in the photo?"},{"@inlineData":{"@mimeType":"image/png","data":"iVBORw0KGgo="}}]},` +
	`{"role":"model","parts":[{"@functionCall":{"name":"lookup_teapot","args":{"shelf_id":"A_1","max_results":2}},"@thoughtSignature":"c2lnLXRlYXBvdA=="}]},` +
	`{"role":"user","parts":[{"@functionResponse":{"name":"lookup_teapot","response":{"teapot_name":"brass lamp teapot","in_stock":true}}}]}],` +
	`"tools":[{"@functionDeclarations":[{"name":"lookup_teapot","description":"Find a teapot on a shelf.","parameters":{"type":"object","properties":{"shelf_id":{"type":"string"},"max_results":{"type":"integer"}},"required":["shelf_id"]}}]}],` +
	`"@toolConfig":{"@functionCallingConfig":{"mode":"ANY","@allowedFunctionNames":["lookup_teapot"]}},` +
	`"@generationConfig":{"@maxOutputTokens":256,"temperature":0.4,"@topP":0.9,"@topK":20,"@stopSequences":["END_OF_SHELF"],"@thinkingConfig":{"@thinkingBudget":512,"@includeThoughts":true}},` +
	`"@safetySettings":[{"category":"HARM_CATEGORY_HARASSMENT","threshold":"BLOCK_ONLY_HIGH"}],"@cachedContent":"cachedContents/teapot-shelf","labels":{"cost_center":"lamp_team"}}`

var geminiSnakeCall = structure.Call{Model: "gemini-2.5-pro", Endpoint: "google.conversation.gemini_generate_content.create", ClientCodec: "google_generate_content"}

func decodeGeminiRequest(t geminiFataler, eng *convert.Engine, body string) (*composite.Request, []structure.Warning) {
	codec, err := eng.Codec("google_generate_content")
	if err != nil {
		t.Fatalf("codec: %v", err)
	}
	req, warnings, err := codec.DecodeRequest(geminiSnakeCall, convPBTNewWire([]byte(body)))
	if err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return req, warnings
}

func TestGeminiSnakeCaseRequestDecodesLikeCamelTwin(t *testing.T) {
	eng := convert.NewDefault()
	camelBody := geminiSpell(t, geminiFullTemplate, geminiCamel)
	want, wantWarnings := decodeGeminiRequest(t, eng, camelBody)
	if want.Language == nil || len(want.Language.Prompt) < 4 || len(want.Language.Tools) != 1 {
		t.Fatalf("the camelCase request must decode into a full conversation, got %+v", want.Language)
	}
	n := 0
	bodies := map[string]string{
		"snake_case": geminiSpell(t, geminiFullTemplate, geminiSnake),
		"alternating": geminiSpell(t, geminiFullTemplate, func(camel, snake string) string {
			if n++; n%2 == 0 {
				return camel
			}
			return snake
		}),

		"python sdk": geminiSpell(t, geminiFullTemplate, func(camel, snake string) string {
			switch camel {
			case "systemInstruction", "generationConfig", "toolConfig", "safetySettings", "cachedContent", "functionDeclarations",
				"inlineData", "functionCall", "functionResponse", "thoughtSignature":
				return camel
			}
			return snake
		}),
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			if body == camelBody || strings.Contains(body, "@") {
				t.Fatalf("the %s body must differ from the camelCase twin: %s", name, body)
			}
			got, warnings := decodeGeminiRequest(t, eng, body)
			if !reflect.DeepEqual(got, want) {
				gotJSON, _ := got.MarshalPayload()
				wantJSON, _ := want.MarshalPayload()
				t.Fatalf("decoded request differs from the camelCase twin\n got %s\nwant %s", gotJSON, wantJSON)
			}
			if !reflect.DeepEqual(warnings, wantWarnings) {
				t.Fatalf("warnings = %+v, want %+v", warnings, wantWarnings)
			}
		})
	}
}

func TestPropertyGeminiMixedSpellingDecodesLikeCamelTwin(t *testing.T) {
	eng := convert.NewDefault()
	want, wantWarnings := decodeGeminiRequest(t, eng, geminiSpell(t, geminiFullTemplate, geminiCamel))
	rapid.Check(t, func(rt *rapid.T) {
		body := geminiSpell(rt, geminiFullTemplate, func(camel, snake string) string {
			if rapid.Bool().Draw(rt, camel) {
				return snake
			}
			return camel
		})
		got, warnings := decodeGeminiRequest(rt, eng, body)
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(warnings, wantWarnings) {
			gotJSON, _ := got.MarshalPayload()
			wantJSON, _ := want.MarshalPayload()
			rt.Fatalf("decoded request differs from the camelCase twin for %s\n got %s\nwant %s", body, gotJSON, wantJSON)
		}
	})
}

func TestGeminiSnakeCaseRequestKeepsCallerOwnedMaps(t *testing.T) {
	req, _ := decodeGeminiRequest(t, convert.NewDefault(), geminiSpell(t, geminiFullTemplate, geminiSnake))
	var input, output string
	for _, m := range req.Language.Prompt {
		for _, p := range m.Assistant {
			if p.Type == v4.LanguageModelMessageAssistantContentTypeToolCall {
				input = string(p.Input)
			}
		}
		for _, p := range m.Tool {
			if p.Output != nil {
				output = string(p.Output.Value)
			}
		}
	}
	if args := gjson.Parse(input); len(args.Map()) != 2 || args.Get("shelf_id").String() != "A_1" || args.Get("max_results").Int() != 2 {
		t.Fatalf("function call args = %s, want the caller's keys shelf_id and max_results untouched", input)
	}
	if result := gjson.Parse(output); len(result.Map()) != 2 || result.Get("teapot_name").String() != "brass lamp teapot" || !result.Get("in_stock").Bool() {
		t.Fatalf("function response = %s, want the caller's keys teapot_name and in_stock untouched", output)
	}
	schema := req.Language.Tools[0].InputSchema
	if schema == nil || !gjson.GetBytes(schema.Properties, "shelf_id").Exists() || !gjson.GetBytes(schema.Properties, "max_results").Exists() {
		t.Fatalf("tool schema = %+v, want the properties shelf_id and max_results", schema)
	}
}

func TestGeminiSnakeCaseRequestConvertsLikeCamelTwin(t *testing.T) {
	eng := convert.NewDefault()
	snakeReq, _ := decodeGeminiRequest(t, eng, geminiSpell(t, geminiConversationTemplate, geminiSnake))
	camelReq, _ := decodeGeminiRequest(t, eng, geminiSpell(t, geminiConversationTemplate, geminiCamel))
	encode := func(t *testing.T, codecID, endpoint, model string, req *composite.Request) gjson.Result {
		codec, err := eng.Codec(codecID)
		if err != nil {
			t.Fatal(err)
		}
		wire, _, err := codec.EncodeRequest(structure.Call{Model: model, Endpoint: endpoint, ClientCodec: "google_generate_content", WriteModel: true}, req)
		if err != nil {
			t.Fatalf("encode %s: %v", endpoint, err)
		}
		return gjson.ParseBytes(wire.Body)
	}

	t.Run("anthropic messages", func(t *testing.T) {
		out := encode(t, "anthropic_messages", "anthropic.conversation.anthropic_messages.create", "claude-sonnet-4-5", snakeReq)
		if twin := encode(t, "anthropic_messages", "anthropic.conversation.anthropic_messages.create", "claude-sonnet-4-5", camelReq); out.Raw != twin.Raw {
			t.Fatalf("conversion differs from the camelCase twin\n got %s\nwant %s", out.Raw, twin.Raw)
		}
		if !strings.Contains(out.Get("system").Raw, "You catalog teapots for a small museum.") {
			t.Fatalf("system = %s", out.Get("system").Raw)
		}
		image := out.Get(`messages.#(role=="user").content.#(type=="image").source`)
		if image.Get("data").String() != "iVBORw0KGgo=" || image.Get("media_type").String() != "image/png" {
			t.Fatalf("image = %s in %s", image.Raw, out.Get("messages").Raw)
		}
		call := out.Get(`messages.#(role=="assistant").content.#(type=="tool_use")`)
		if call.Get("name").String() != "lookup_teapot" || call.Get("input.shelf_id").String() != "A_1" || call.Get("input.max_results").Int() != 2 {
			t.Fatalf("tool_use = %s in %s", call.Raw, out.Get("messages").Raw)
		}
		var result gjson.Result
		out.Get("messages").ForEach(func(_, message gjson.Result) bool {
			message.Get("content").ForEach(func(_, block gjson.Result) bool {
				if block.Get("type").String() == "tool_result" {
					result = block
				}
				return true
			})
			return true
		})
		if result.Get("tool_use_id").String() != call.Get("id").String() || !strings.Contains(result.Raw, "brass lamp teapot") {
			t.Fatalf("tool_result = %s in %s", result.Raw, out.Get("messages").Raw)
		}
		if tool := out.Get("tools.0"); tool.Get("name").String() != "lookup_teapot" || !tool.Get("input_schema.properties.shelf_id").Exists() {
			t.Fatalf("tools = %s", out.Get("tools").Raw)
		}
		if out.Get("max_tokens").Int() != 256 || out.Get("temperature").Float() != 0.4 {
			t.Fatalf("sampling: max_tokens = %s, temperature = %s", out.Get("max_tokens").Raw, out.Get("temperature").Raw)
		}
	})

	t.Run("chat completions", func(t *testing.T) {
		out := encode(t, "openai_chat", "openai.conversation.chat_completions.create", "gpt-4o", snakeReq)
		if twin := encode(t, "openai_chat", "openai.conversation.chat_completions.create", "gpt-4o", camelReq); out.Raw != twin.Raw {
			t.Fatalf("conversion differs from the camelCase twin\n got %s\nwant %s", out.Raw, twin.Raw)
		}
		if !strings.Contains(out.Get("messages.0").Raw, "You catalog teapots for a small museum.") {
			t.Fatalf("first message = %s", out.Get("messages.0").Raw)
		}
		if url := out.Get(`messages.#(role=="user").content.#(type=="image_url").image_url.url`).String(); url != "data:image/png;base64,iVBORw0KGgo=" {
			t.Fatalf("image url = %q in %s", url, out.Get("messages").Raw)
		}
		call := out.Get(`messages.#(role=="assistant").tool_calls.0`)
		args := gjson.Parse(call.Get("function.arguments").String())
		if call.Get("function.name").String() != "lookup_teapot" || args.Get("shelf_id").String() != "A_1" || args.Get("max_results").Int() != 2 {
			t.Fatalf("tool call = %s in %s", call.Raw, out.Get("messages").Raw)
		}
		result := out.Get(`messages.#(role=="tool")`)
		if result.Get("tool_call_id").String() != call.Get("id").String() || !strings.Contains(result.Get("content").Raw, "brass lamp teapot") {
			t.Fatalf("tool message = %s in %s", result.Raw, out.Get("messages").Raw)
		}
		if tool := out.Get("tools.0.function"); tool.Get("name").String() != "lookup_teapot" || !tool.Get("parameters.properties.shelf_id").Exists() {
			t.Fatalf("tools = %s", out.Get("tools").Raw)
		}
		if out.Get("temperature").Float() != 0.4 {
			t.Fatalf("temperature = %s", out.Get("temperature").Raw)
		}
	})
}

func TestGeminiCountTokensSnakeCaseRequestDecodesLikeCamelTwin(t *testing.T) {
	codec, err := convert.NewDefault().Codec("google_count_tokens")
	if err != nil {
		t.Fatal(err)
	}
	decode := func(body string) *composite.Request {
		req, _, err := codec.DecodeRequest(structure.Call{Model: "gemini-2.5-pro", Endpoint: "google.token_count.create", ClientCodec: "google_count_tokens"}, convPBTNewWire([]byte(body)))
		if err != nil {
			t.Fatalf("decode %s: %v", body, err)
		}
		return req
	}
	camel := decode(`{"generateContentRequest":{"model":"models/gemini-2.5-pro","systemInstruction":{"parts":[{"text":"You catalog teapots."}]},"contents":[{"role":"user","parts":[{"text":"Count this lamp."},{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}],"tools":[{"functionDeclarations":[{"name":"lookup_teapot","parameters":{"type":"object","properties":{"shelf_id":{"type":"string"}}}}]}]}}`)
	snake := decode(`{"generate_content_request":{"model":"models/gemini-2.5-pro","system_instruction":{"parts":[{"text":"You catalog teapots."}]},"contents":[{"role":"user","parts":[{"text":"Count this lamp."},{"inline_data":{"mime_type":"image/png","data":"iVBORw0KGgo="}}]}],"tools":[{"function_declarations":[{"name":"lookup_teapot","parameters":{"type":"object","properties":{"shelf_id":{"type":"string"}}}}]}]}}`)
	if !reflect.DeepEqual(snake, camel) {
		gotJSON, _ := snake.MarshalPayload()
		wantJSON, _ := camel.MarshalPayload()
		t.Fatalf("decoded request differs from the camelCase twin\n got %s\nwant %s", gotJSON, wantJSON)
	}
	if camel.Language == nil || len(camel.Language.Prompt) < 2 || len(camel.Language.Tools) != 1 {
		t.Fatalf("the countTokens request must decode into the system instruction, the user content and the tool, got %+v", camel.Language)
	}
}
