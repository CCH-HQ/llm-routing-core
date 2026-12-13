// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package dashscopegeneration_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestDashScopeNonStreamStrictSchemaErrorEnvelopeAndToolArgs(t *testing.T) {
	eng := convert.NewDefault()
	codec, err := eng.Codec("dashscope_generation")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{
		Model:       "qwen-plus",
		Endpoint:    "dashscope.conversation.chat_completions.create~native",
		ClientCodec: "dashscope_generation",
	}

	// 1. strictJsonSchema propagates from providerOptions.alibaba or providerOptions.openai.
	var schema v4.JSONSchema7
	if err := json.Unmarshal([]byte(`{"type":"object","properties":{"ok":{"type":"boolean"}}}`), &schema); err != nil {
		t.Fatal(err)
	}
	req := &composite.Request{
		Kind:  composite.KindLanguage,
		Model: "qwen-plus",
		Language: &composite.LanguageRequest{
			LanguageModelCallOptions: v4.LanguageModelCallOptions{
				ResponseFormat: &v4.LanguageModelCallOptionsResponseFormat{
					Type:   v4.LanguageModelCallOptionsResponseFormatTypeJSON,
					Name:   structure.Ptr("check_resp"),
					Schema: &schema,
				},
				ProviderOptions: map[string]json.RawMessage{
					"openai": json.RawMessage(`{"strictJsonSchema":true}`),
				},
			},
			Prompt: []composite.Message{{
				Role: v4.LanguageModelMessageRoleUser,
				User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
					Type: v4.LanguageModelMessageUserContentTypeText,
					Text: structure.Ptr("hi"),
				}}},
			}},
		},
	}
	wireReq, _, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if !gjson.GetBytes(wireReq.Body, "parameters.response_format.json_schema.strict").Bool() {
		t.Fatalf("expected parameters.response_format.json_schema.strict=true, got: %s", wireReq.Body)
	}

	// 2. Non-streaming DecodeResponse surfaces DashScope JSON error envelopes instead of empty 200 content.
	_, _, err = codec.DecodeResponse(call, &structure.Wire{
		Body: []byte(`{"code":"InvalidApiKey","message":"Invalid API-key provided.","request_id":"req-err"}`),
	})
	if err == nil || !strings.Contains(err.Error(), "InvalidApiKey") {
		t.Fatalf("DecodeResponse expected InvalidApiKey error, got %v", err)
	}

	// 3. Duplicate tool_calls[].id deduplicated and "null"/raw string arguments normalized to valid JSON.
	decoded, _, err := codec.DecodeResponse(call, &structure.Wire{
		Body: []byte(`{
			"request_id":"req-tools",
			"output":{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[
				{"id":"dup_1","type":"function","function":{"name":"fn_a","arguments":"null"}},
				{"id":"dup_1","type":"function","function":{"name":"fn_b","arguments":"raw text"}}
			]}}]},
			"usage":{"input_tokens":10,"output_tokens":5}
		}`),
	})
	if err != nil {
		t.Fatalf("DecodeResponse tools: %v", err)
	}
	content := decoded.Language.Content
	if len(content) != 2 {
		t.Fatalf("len(content)=%d, want 2", len(content))
	}
	if structure.Deref(content[0].ToolCallID) == structure.Deref(content[1].ToolCallID) {
		t.Fatalf("duplicate toolCallId not deduplicated: %q", structure.Deref(content[0].ToolCallID))
	}
	if structure.Deref(content[0].Input) != "{}" || structure.Deref(content[1].Input) != `"raw text"` {
		t.Fatalf("unexpected normalized tool inputs: %q, %q", structure.Deref(content[0].Input), structure.Deref(content[1].Input))
	}

	// 4. EncodeResponse normalizes "null"/empty tool input to "{}".
	decoded.Language.Content[0].Input = structure.Ptr("null")
	wireResp, _, err := codec.EncodeResponse(call, decoded)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if got := gjson.GetBytes(wireResp.Body, "output.choices.0.message.tool_calls.0.function.arguments").String(); got != "{}" {
		t.Fatalf("EncodeResponse tool arguments = %q, want {}", got)
	}
}
