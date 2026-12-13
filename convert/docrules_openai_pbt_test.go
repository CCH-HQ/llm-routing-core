// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type openaiDocRulesTarget struct{ name, codec, endpoint, model string }

var openaiDocRulesTargets = []openaiDocRulesTarget{
	{"openai_chat", "openai_chat", docrules.OpenAIChat, "gpt-4o"},
	{"openai_chat_o3", "openai_chat", docrules.OpenAIChat, "o3"},
	{"openai_responses", "openai_responses", docrules.OpenAIResponses, "gpt-4o"},
	{"openai_responses_o3", "openai_responses", docrules.OpenAIResponses, "o3"},
	{"xai_chat", "openai_chat", docrules.XAIChat, "grok-3"},
	{"xai_chat_grok_4_7", "openai_chat", docrules.XAIChat, "grok-4.7"},
	{"xai_responses", "xai_responses", docrules.XAIResponses, "grok-4"},
	{"xai_responses_grok_4_7", "xai_responses", docrules.XAIResponses, "grok-4.7"},
}

func openaiDocRulesSeed(rt *rapid.T, model string) *composite.Request {
	names := []string{"lookup_weather", "catalog_books", "measure_angle"}
	nCalls := rapid.IntRange(2, 3).Draw(rt, "calls")
	text := func(label string) *string { return structure.Ptr(convPBTStr(rt, label)) }
	uParts := []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: text("u1")}}}
	if rapid.Bool().Draw(rt, "img") {
		uParts = append(uParts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr("image/png"), Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: "iVBORw0KGgo="}}})
	}
	aParts := []composite.AssistantPart{{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: text("think"), ProviderOptions: convPBTReasoningMeta()}}}
	if rapid.Bool().Draw(rt, "asst_text") {
		aParts = append(aParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText, Text: text("a1")}})
	}
	var tParts []composite.ToolPart
	var tools []v4.LanguageModelCallOptionsTools
	kinds := []v4.LanguageModelToolResultOutputType{v4.LanguageModelToolResultOutputTypeText, v4.LanguageModelToolResultOutputTypeJSON, v4.LanguageModelToolResultOutputTypeErrorText}
	for i := range nCalls {
		id, name := fmt.Sprintf("call_lamp_%d", i+1), names[i]
		argsRaw, _ := json.Marshal(map[string]any{"topic": convPBTStr(rt, "arg"), "count": i + 1})
		aParts = append(aParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Input: argsRaw}})
		vals := []any{convPBTStr(rt, "rt"), map[string]any{"celsius": 18 + i, "sky": "clear"}, "teapot sensor offline"}
		valRaw, _ := json.Marshal(vals[i%3])
		out := v4.LanguageModelToolResultOutput{Type: kinds[i%3], Value: valRaw}
		tParts = append(tParts, composite.ToolPart{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{Type: v4.LanguageModelMessageToolContentTypeToolResult, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Output: &out}})
		tools = append(tools, v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: name, Description: structure.Ptr("helper"), InputSchema: &v4.JSONSchema7{Type: json.RawMessage(`"object"`), Properties: json.RawMessage(`{"topic":{"type":"string"},"count":{"type":"integer"}}`), Required: []string{"topic"}}})
	}
	ck := rapid.SampledFrom([]v4.LanguageModelToolChoiceType{v4.LanguageModelToolChoiceTypeAuto, v4.LanguageModelToolChoiceTypeRequired, v4.LanguageModelToolChoiceTypeNone, v4.LanguageModelToolChoiceTypeTool}).Draw(rt, "tc")
	tc := &v4.LanguageModelToolChoice{Type: ck}
	if ck == v4.LanguageModelToolChoiceTypeTool {
		tc.ToolName = structure.Ptr(names[0])
	}
	temp, topP := float64(rapid.IntRange(2, 8).Draw(rt, "temp"))/10.0, float64(rapid.IntRange(7, 9).Draw(rt, "top_p"))/10.0
	topK, seed, maxOut := int64(rapid.IntRange(10, 40).Draw(rt, "top_k")), int64(rapid.IntRange(1, 999).Draw(rt, "seed")), int64(rapid.IntRange(128, 512).Draw(rt, "max_out"))
	req := &composite.Request{Kind: composite.KindLanguage, Model: model, Language: &composite.LanguageRequest{
		LanguageModelCallOptions: v4.LanguageModelCallOptions{Temperature: &temp, TopP: &topP, TopK: &topK, Seed: &seed, MaxOutputTokens: &maxOut, Tools: tools, ToolChoice: tc},
		Prompt: []composite.Message{
			{Role: v4.LanguageModelMessageRoleSystem, System: convPBTStr(rt, "sys")},
			{Role: v4.LanguageModelMessageRoleUser, User: uParts},
			{Role: v4.LanguageModelMessageRoleAssistant, Assistant: aParts},
			{Role: v4.LanguageModelMessageRoleTool, Tool: tParts},
			{Role: v4.LanguageModelMessageRoleUser, User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: text("u2")}}}},
		},
	}}
	if rapid.Bool().Draw(rt, "schema") {
		schema := &v4.JSONSchema7{Type: json.RawMessage(`"object"`), Properties: json.RawMessage(`{"summary":{"type":"string"}}`), Required: []string{"summary"}, AdditionalProperties: json.RawMessage(`false`)}
		req.Language.ResponseFormat = &v4.LanguageModelCallOptionsResponseFormat{Type: v4.LanguageModelCallOptionsResponseFormatTypeJSON, Name: structure.Ptr("reading_card"), Schema: schema}
	}
	return req
}

func openaiDocRulesConvert(rt *rapid.T, eng *convert.Engine, src convPBTSpec, dst openaiDocRulesTarget, seed *composite.Request) (*structure.Wire, error) {
	if err := seed.Validate(); err != nil {
		rt.Fatalf("seed validate: %v", err)
	}
	srcCodec, err := eng.Codec(src.codec)
	if err != nil {
		rt.Fatalf("codec %s: %v", src.codec, err)
	}
	dstCodec, err := eng.Codec(dst.codec)
	if err != nil {
		rt.Fatalf("codec %s: %v", dst.codec, err)
	}
	srcCall := structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec, WriteModel: true}
	srcWire, _, err := srcCodec.EncodeRequest(srcCall, seed)
	if err != nil {
		rt.Fatalf("seed encode %s: %v", src.endpoint, err)
	}
	body := srcWire.Body
	ptc := rapid.Bool().Draw(rt, "ptc")
	switch {
	case src.codec == "openai_chat" || src.codec == "openai_responses" || src.codec == "xai_responses":
		body, err = sjson.SetBytes(body, "parallel_tool_calls", ptc)
	case src.codec == "anthropic_messages" && gjson.GetBytes(body, "tool_choice").IsObject():
		body, err = sjson.SetBytes(body, "tool_choice.disable_parallel_tool_use", !ptc)
	}
	if err != nil {
		rt.Fatalf("set parallel tool calls on %s: %v", src.endpoint, err)
	}
	req, _, err := srcCodec.DecodeRequest(srcCall, convPBTNewWire(body))
	if err != nil {
		rt.Fatalf("decode %s: %v (wire=%s)", src.endpoint, err, body)
	}
	if err := req.Validate(); err != nil {
		rt.Fatalf("decoded %s request is invalid: %v", src.endpoint, err)
	}
	dstCall := structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec, WriteModel: true, Streaming: rapid.Bool().Draw(rt, "streaming")}
	dstWire, _, err := dstCodec.EncodeRequest(dstCall, req)
	return dstWire, err
}

func openaiDocRulesCollect(violated map[string]string, src convPBTSpec, dst openaiDocRulesTarget, wire *structure.Wire) {
	for _, v := range docrules.CheckBody(dst.endpoint, "", wire.Header, wire.Body) {
		if _, seen := violated[v.RuleID]; !seen {
			violated[v.RuleID] = fmt.Sprintf("%s -> %s (%s) violates %v\nupstream request: %s", src.endpoint, dst.endpoint, dst.model, v, wire.Body)
		}
	}
}

func openaiDocRulesReport(t *testing.T, violated map[string]string) {
	t.Helper()
	for _, id := range slices.Sorted(maps.Keys(violated)) {
		t.Error(violated[id])
	}
}

func TestPropertyOpenAIRequestsFollowOfficialRules(t *testing.T) {
	eng := convert.NewDefault()
	for _, dst := range openaiDocRulesTargets {
		t.Run(dst.name, func(t *testing.T) {
			if len(docrules.For(dst.endpoint)) == 0 {
				t.Fatalf("no official rule is registered for %s", dst.endpoint)
			}
			violated := map[string]string{}
			rapid.Check(t, func(rt *rapid.T) {
				src := rapid.SampledFrom(convPBTSpecs).Draw(rt, "src")
				seed := openaiDocRulesSeed(rt, src.model)
				wire, err := openaiDocRulesConvert(rt, eng, src, dst, seed)
				if err != nil {
					rt.Fatalf("encode %s -> %s (%s): %v", src.endpoint, dst.endpoint, dst.model, err)
				}
				openaiDocRulesCollect(violated, src, dst, wire)
			})
			openaiDocRulesReport(t, violated)
		})
	}
}
