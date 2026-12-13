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

type anthropicDocRulesTarget struct{ codec, endpoint, model string }

var anthropicDocRulesTargets = []anthropicDocRulesTarget{
	{"anthropic_messages", docrules.XAIMessages, "grok-4"},
	{"anthropic_count_tokens", docrules.AnthropicCountTokens, "claude-sonnet-4-5"},
}

func anthropicDocRulesUserText(text string) composite.UserPart {
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(text)}}
}

func anthropicDocRulesSeed(rt *rapid.T, src convPBTSpec) *composite.Request {
	names := []string{"lookup_weather", "catalog_books", "measure_angle"}
	nCalls := rapid.IntRange(2, 3).Draw(rt, "calls")
	userParts := []composite.UserPart{anthropicDocRulesUserText(convPBTStr(rt, "u1"))}
	if rapid.Bool().Draw(rt, "img") {
		image := v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr("image/png"), Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: "iVBORw0KGgo="}}
		userParts = append(userParts, composite.UserPart{LanguageModelMessageUserContent: image})
	}
	assistantParts := []composite.AssistantPart{{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: structure.Ptr(convPBTStr(rt, "think")), ProviderOptions: convPBTReasoningMeta()}}}
	if rapid.Bool().Draw(rt, "asst_text") {
		assistantParts = append(assistantParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr(convPBTStr(rt, "a1"))}})
	}
	var toolParts []composite.ToolPart
	var tools []v4.LanguageModelCallOptionsTools
	outputTypes := []v4.LanguageModelToolResultOutputType{v4.LanguageModelToolResultOutputTypeText, v4.LanguageModelToolResultOutputTypeJSON, v4.LanguageModelToolResultOutputTypeErrorText}
	for i := range nCalls {
		id, name := fmt.Sprintf("call_lamp_%d", i+1), names[i]
		args, _ := json.Marshal(map[string]any{"topic": convPBTStr(rt, "arg"), "count": i + 1})
		assistantParts = append(assistantParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Input: args}})
		values := []any{convPBTStr(rt, "rt"), map[string]any{"celsius": 18 + i, "sky": "clear"}, "teapot sensor offline"}
		value, _ := json.Marshal(values[i%3])
		output := v4.LanguageModelToolResultOutput{Type: outputTypes[i%3], Value: value}
		toolParts = append(toolParts, composite.ToolPart{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{Type: v4.LanguageModelMessageToolContentTypeToolResult, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Output: &output}})
		tools = append(tools, v4.LanguageModelCallOptionsTools{Type: v4.LanguageModelCallOptionsToolsTypeFunction, Name: name, Description: structure.Ptr("helper"), InputSchema: &v4.JSONSchema7{Type: json.RawMessage(`"object"`), Properties: json.RawMessage(`{"topic":{"type":"string"},"count":{"type":"integer"}}`), Required: []string{"topic"}}})
	}
	choice := &v4.LanguageModelToolChoice{Type: rapid.SampledFrom([]v4.LanguageModelToolChoiceType{v4.LanguageModelToolChoiceTypeAuto, v4.LanguageModelToolChoiceTypeRequired, v4.LanguageModelToolChoiceTypeNone, v4.LanguageModelToolChoiceTypeTool}).Draw(rt, "tc")}
	if choice.Type == v4.LanguageModelToolChoiceTypeTool {
		choice.ToolName = structure.Ptr(names[0])
	}
	maxTemperature := 18
	if src.codec == "anthropic_messages" {
		maxTemperature = 10
	}
	temperature, topP := float64(rapid.IntRange(2, maxTemperature).Draw(rt, "temp"))/10.0, float64(rapid.IntRange(7, 9).Draw(rt, "top_p"))/10.0
	topK, seed, maxOut := int64(rapid.IntRange(10, 40).Draw(rt, "top_k")), int64(rapid.IntRange(1, 999).Draw(rt, "seed")), int64(rapid.IntRange(128, 512).Draw(rt, "max_out"))
	var opts v4.LanguageModelCallOptions
	opts.Temperature, opts.TopP, opts.TopK, opts.Seed, opts.MaxOutputTokens = &temperature, &topP, &topK, &seed, &maxOut
	opts.Tools, opts.ToolChoice = tools, choice
	if level := rapid.SampledFrom([]string{"", "none", "low", "high"}).Draw(rt, "reasoning"); level != "" {
		opts.Reasoning = structure.Ptr(v4.LanguageModelCallOptionsReasoning(level))
	}
	if rapid.Bool().Draw(rt, "schema") {
		opts.ResponseFormat = &v4.LanguageModelCallOptionsResponseFormat{Type: v4.LanguageModelCallOptionsResponseFormatTypeJSON, Name: structure.Ptr("reading_card"), Schema: &v4.JSONSchema7{Type: json.RawMessage(`"object"`), Properties: json.RawMessage(`{"summary":{"type":"string"}}`), Required: []string{"summary"}}}
	}
	prompt := []composite.Message{
		{Role: v4.LanguageModelMessageRoleSystem, System: convPBTStr(rt, "sys")},
		{Role: v4.LanguageModelMessageRoleUser, User: userParts},
		{Role: v4.LanguageModelMessageRoleAssistant, Assistant: assistantParts},
		{Role: v4.LanguageModelMessageRoleTool, Tool: toolParts},
		{Role: v4.LanguageModelMessageRoleUser, User: []composite.UserPart{anthropicDocRulesUserText(convPBTStr(rt, "u2"))}},
	}
	return &composite.Request{Kind: composite.KindLanguage, Model: src.model, Language: &composite.LanguageRequest{LanguageModelCallOptions: opts, Prompt: prompt}}
}

func anthropicDocRulesDecoded(rt *rapid.T, eng *convert.Engine, src convPBTSpec) *composite.Request {
	seed := anthropicDocRulesSeed(rt, src)
	if err := seed.Validate(); err != nil {
		rt.Fatalf("seed validate: %v", err)
	}
	codec, err := eng.Codec(src.codec)
	if err != nil {
		rt.Fatalf("codec %s: %v", src.codec, err)
	}
	call := structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec, WriteModel: true}
	wire, _, err := codec.EncodeRequest(call, seed)
	if err != nil {
		rt.Fatalf("seed encode %s: %v", src.endpoint, err)
	}
	body := wire.Body
	parallel := rapid.Bool().Draw(rt, "parallel_tool_calls")
	switch {
	case src.codec == "openai_chat" || src.codec == "openai_responses" || src.codec == "xai_responses":
		body, err = sjson.SetBytes(body, "parallel_tool_calls", parallel)
	case src.codec == "anthropic_messages" && gjson.GetBytes(body, "tool_choice").IsObject():
		body, err = sjson.SetBytes(body, "tool_choice.disable_parallel_tool_use", !parallel)
	}
	if err != nil {
		rt.Fatalf("set parallel tool calls on %s: %v", src.endpoint, err)
	}
	req, _, err := codec.DecodeRequest(call, convPBTNewWire(body))
	if err != nil {
		rt.Fatalf("decode %s: %v", src.endpoint, err)
	}
	if err := req.Validate(); err != nil {
		rt.Fatalf("decoded %s request: %v", src.endpoint, err)
	}
	return req
}

func TestPropertyAnthropicRequestsFollowOfficialRules(t *testing.T) {
	eng := convert.NewDefault()
	sources := append(slices.Clone(convPBTSpecs), convPBTSpec{"anthropic_messages", docrules.XAIMessages, "grok-4"})
	for _, dst := range anthropicDocRulesTargets {
		t.Run(dst.endpoint+"/"+dst.model, func(t *testing.T) {
			dstCodec, err := eng.Codec(dst.codec)
			if err != nil {
				t.Fatalf("codec %s: %v", dst.codec, err)
			}
			violated := map[string]string{}
			rapid.Check(t, func(rt *rapid.T) {
				src := rapid.SampledFrom(sources).Draw(rt, "src")
				req := anthropicDocRulesDecoded(rt, eng, src)
				if dst.endpoint == docrules.AnthropicCountTokens {
					projected, err := convert.Project(req, convert.EndpointConversation, convert.EndpointTokenCount)
					if err != nil {
						rt.Fatalf("project %s to token_count: %v", src.endpoint, err)
					}
					req = projected
				}
				wire, _, err := dstCodec.EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec, WriteModel: true}, req)
				if err != nil {
					rt.Fatalf("encode %s -> %s: %v", src.endpoint, dst.endpoint, err)
				}
				header := wire.Header
				if dst.codec == "anthropic_count_tokens" {
					header = nil
				}
				for _, v := range docrules.CheckBody(dst.endpoint, "", header, wire.Body) {
					if _, seen := violated[v.RuleID]; !seen {
						violated[v.RuleID] = fmt.Sprintf("%s -> %s (%s) violates %v\nanthropic-beta: %q\nrequest: %s", src.endpoint, dst.endpoint, dst.model, v, wire.Header.Get("anthropic-beta"), wire.Body)
					}
				}
			})
			for _, id := range slices.Sorted(maps.Keys(violated)) {
				t.Error(violated[id])
			}
		})
	}
}
