// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type convPBTSpec struct{ codec, endpoint, model string }

var convPBTSpecs = []convPBTSpec{
	{"anthropic_messages", "anthropic.conversation.anthropic_messages.create", "claude-sonnet-4-5"},
	{"openai_chat", "openai.conversation.chat_completions.create", "gpt-4o"},
	{"openai_chat", "xai.conversation.chat_completions.create", "grok-3"},
	{"openai_responses", "openai.conversation.responses.create", "gpt-4o"},
	{"xai_responses", "xai.conversation.responses.create", "grok-4"},
	{"google_generate_content", "google.conversation.gemini_generate_content.create", "gemini-2.5-pro"},
	{"google_interactions", "google.conversation.interactions.create", "gemini-2.5-flash"},
	{"google_interactions", "google.conversation.interactions.create~v1", "gemini-2.5-flash"},
}

var convPBTPhrases = []string{
	"warm porcelain teapot", "brass desk lamp", "sunny meadow forecast", "bound Euclid notebook", "cosine tangent table",
}

func convPBTStr(rt *rapid.T, label string) string {
	return fmt.Sprintf("%s %d", rapid.SampledFrom(convPBTPhrases).Draw(rt, label+"_p"), rapid.IntRange(1, 500).Draw(rt, label+"_n"))
}

func convPBTNewWire(body []byte) *structure.Wire {
	return &structure.Wire{Body: body, Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}}
}

func convPBTReasoningMeta() map[string]json.RawMessage {
	return map[string]json.RawMessage{
		"anthropic": json.RawMessage(`{"signature":"c2lnLXRlYXBvdA=="}`),
		"openai":    json.RawMessage(`{"itemId":"rs_lamp_1","reasoningEncryptedContent":"ZW5jLWxhbXA="}`),
		"xai":       json.RawMessage(`{"itemId":"rs_lamp_1","reasoningEncryptedContent":"ZW5jLWxhbXA="}`),
		"google":    json.RawMessage(`{"thoughtSignature":"c2lnLXRlYXBvdA==","signature":"c2lnLXRlYXBvdA=="}`),
	}
}

func TestPropertyConversationRequestMatrixWireConstraints(t *testing.T) {
	eng := convert.NewDefault()
	names := []string{"lookup_weather", "catalog_books", "measure_angle"}
	rapid.Check(t, func(rt *rapid.T) {
		src, dst := rapid.SampledFrom(convPBTSpecs).Draw(rt, "src"), rapid.SampledFrom(convPBTSpecs).Draw(rt, "dst")
		nCalls := rapid.IntRange(2, 3).Draw(rt, "calls")
		withImg, withText := rapid.Bool().Draw(rt, "img"), rapid.Bool().Draw(rt, "asst_text")
		withSchema, ptc := rapid.Bool().Draw(rt, "schema"), rapid.Bool().Draw(rt, "ptc")
		uParts := []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(convPBTStr(rt, "u1"))}}}
		if withImg {
			uParts = append(uParts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr("image/png"), Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: "iVBORw0KGgo="}}})
		}
		aParts := []composite.AssistantPart{{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: structure.Ptr(convPBTStr(rt, "think")), ProviderOptions: convPBTReasoningMeta()}}}
		if withText {
			aParts = append(aParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr(convPBTStr(rt, "a1"))}})
		}
		var tParts []composite.ToolPart
		var tools []v4.LanguageModelCallOptionsTools
		for i := range nCalls {
			id, name := fmt.Sprintf("call_lamp_%d", i+1), names[i]
			argsRaw, _ := json.Marshal(map[string]any{"topic": convPBTStr(rt, "arg"), "count": i + 1})
			aParts = append(aParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeToolCall, ToolCallID: structure.Ptr(id), ToolName: structure.Ptr(name), Input: argsRaw}})
			kinds := []v4.LanguageModelToolResultOutputType{v4.LanguageModelToolResultOutputTypeText, v4.LanguageModelToolResultOutputTypeJSON, v4.LanguageModelToolResultOutputTypeErrorText}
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
		seedReq := &composite.Request{Kind: composite.KindLanguage, Model: src.model, Language: &composite.LanguageRequest{
			LanguageModelCallOptions: v4.LanguageModelCallOptions{Temperature: &temp, TopP: &topP, TopK: &topK, Seed: &seed, MaxOutputTokens: &maxOut, Tools: tools, ToolChoice: tc},
			Prompt: []composite.Message{
				{Role: v4.LanguageModelMessageRoleSystem, System: convPBTStr(rt, "sys")},
				{Role: v4.LanguageModelMessageRoleUser, User: uParts},
				{Role: v4.LanguageModelMessageRoleAssistant, Assistant: aParts},
				{Role: v4.LanguageModelMessageRoleTool, Tool: tParts},
				{Role: v4.LanguageModelMessageRoleUser, User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(convPBTStr(rt, "u2"))}}}},
			},
		}}
		if withSchema {
			seedReq.Language.ResponseFormat = &v4.LanguageModelCallOptionsResponseFormat{Type: v4.LanguageModelCallOptionsResponseFormatTypeJSON, Name: structure.Ptr("reading_card"), Schema: &v4.JSONSchema7{Type: json.RawMessage(`"object"`), Properties: json.RawMessage(`{"summary":{"type":"string"}}`), Required: []string{"summary"}}}
		}
		if err := seedReq.Validate(); err != nil {
			rt.Fatalf("seed validate: %v", err)
		}
		srcCodec, _ := eng.Codec(src.codec)
		dstCodec, _ := eng.Codec(dst.codec)
		srcCall := structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec, WriteModel: true}
		srcWire, _, err := srcCodec.EncodeRequest(srcCall, seedReq)
		if err != nil {
			rt.Fatalf("seed encode %s: %v", src.endpoint, err)
		}
		if src.codec == "openai_chat" || src.codec == "openai_responses" || src.codec == "xai_responses" {
			srcWire.Body, _ = sjson.SetBytes(srcWire.Body, "parallel_tool_calls", ptc)
		} else if src.codec == "anthropic_messages" && gjson.GetBytes(srcWire.Body, "tool_choice").IsObject() {
			srcWire.Body, _ = sjson.SetBytes(srcWire.Body, "tool_choice.disable_parallel_tool_use", !ptc)
		}
		req, _, err := srcCodec.DecodeRequest(srcCall, convPBTNewWire(srcWire.Body))
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode %s: %v", src.endpoint, err)
		}
		dstWire, _, err := dstCodec.EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec, WriteModel: true}, req)
		if err != nil {
			rt.Fatalf("encode %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		convPBTCheckReqWire(rt, dst, dstWire.Body, nCalls)
	})
}

func convPBTCheckReqWire(rt *rapid.T, dst convPBTSpec, body []byte, wantCalls int) {
	if !json.Valid(body) || !gjson.ParseBytes(body).IsObject() {
		rt.Fatalf("%s invalid JSON object: %s", dst.endpoint, body)
	}
	doc := gjson.ParseBytes(body)
	var calls, results int
	switch dst.codec {
	case "anthropic_messages":
		if doc.Get("max_tokens").Int() <= 0 {
			rt.Fatalf("anthropic max_tokens = %s", doc.Get("max_tokens").Raw)
		}
		for _, m := range doc.Get("messages").Array() {
			for _, b := range m.Get("content").Array() {
				if b.Get("type").String() == "tool_use" && b.Get("input").IsObject() && b.Get("id").String() != "" {
					calls++
				} else if b.Get("type").String() == "tool_result" && b.Get("tool_use_id").String() != "" {
					results++
				}
			}
		}
	case "openai_chat":
		for _, m := range doc.Get("messages").Array() {
			if dst.endpoint == "xai.conversation.chat_completions.create" && m.Get("reasoning_content").Exists() && m.Get("reasoning_content").Type != gjson.Null && m.Get("content").Type == gjson.Null {
				rt.Fatalf("xai chat null content with reasoning_content: %s", m.Raw)
			}
			for _, tc := range m.Get("tool_calls").Array() {
				if a := tc.Get("function.arguments"); a.Type == gjson.String && json.Valid([]byte(a.Str)) {
					calls++
				}
			}
			if m.Get("role").String() == "tool" && m.Get("tool_call_id").String() != "" {
				results++
			}
		}
	case "openai_responses", "xai_responses":
		for _, it := range doc.Get("input").Array() {
			if a := it.Get("arguments"); it.Get("type").String() == "function_call" && a.Type == gjson.String && json.Valid([]byte(a.Str)) {
				calls++
			} else if it.Get("type").String() == "function_call_output" && it.Get("call_id").String() != "" {
				results++
			}
		}
	case "google_generate_content":
		for _, c := range doc.Get("contents").Array() {
			for _, p := range c.Get("parts").Array() {
				if p.Get("functionCall.args").IsObject() {
					calls++
				} else if p.Get("functionResponse.response").IsObject() {
					results++
				}
			}
		}
	case "google_interactions":
		for _, it := range doc.Get("input").Array() {
			switch it.Get("type").String() {
			case "function_call":
				if it.Get("arguments").IsObject() {
					calls++
				}
			case "function_result":
				if it.Get("call_id").String() != "" && it.Get("result").Exists() {
					results++
				}
			case "user_input":

				for _, b := range it.Get("content").Array() {
					if b.Get("type").String() == "function_result" {
						rt.Fatalf("interactions nested function_result: %s", it.Raw)
					}
				}
			}
		}
	}
	if calls != wantCalls || results != wantCalls {
		rt.Fatalf("%s unpaired tools: calls=%d results=%d want=%d\n%s", dst.endpoint, calls, results, wantCalls, body)
	}
}

func TestPropertyConversationResponseMatrixWireConstraints(t *testing.T) {
	eng := convert.NewDefault()
	rapid.Check(t, func(rt *rapid.T) {
		src, dst := rapid.SampledFrom(convPBTSpecs).Draw(rt, "src"), rapid.SampledFrom(convPBTSpecs).Draw(rt, "dst")
		nCalls := rapid.IntRange(1, 2).Draw(rt, "calls")
		inTok, outTok := int64(rapid.IntRange(20, 120).Draw(rt, "in")), int64(rapid.IntRange(10, 80).Draw(rt, "out"))
		content := []composite.Content{
			{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(convPBTStr(rt, "r")), ProviderMetadata: convPBTReasoningMeta()}},
			{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr(convPBTStr(rt, "t"))}},
		}
		for i := range nCalls {
			args := fmt.Sprintf(`{"book":%q,"page":%d}`, convPBTStr(rt, "b"), i+1)
			content = append(content, composite.Content{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeToolCall, ToolCallID: structure.Ptr(fmt.Sprintf("call_book_%d", i+1)), ToolName: structure.Ptr("catalog_books"), Input: &args}})
		}
		seed := &composite.Response{Kind: composite.KindLanguage, Language: &composite.LanguageResponse{
			LanguageModelGenerateResult: v4.LanguageModelGenerateResult{FinishReason: v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedToolCalls}, Usage: v4.LanguageModelUsage{InputTokens: v4.LanguageModelUsageInputTokens{Total: &inTok, NoCache: &inTok}, OutputTokens: v4.LanguageModelUsageOutputTokens{Total: &outTok, Text: &outTok}}, Warnings: []v4.SharedWarning{}},
			Content:                     content,
		}}
		srcCodec, _ := eng.Codec(src.codec)
		dstCodec, _ := eng.Codec(dst.codec)
		srcWire, _, err := srcCodec.EncodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, seed)
		if err != nil {
			rt.Fatalf("encode seed resp %s: %v", src.endpoint, err)
		}
		resp, _, err := srcCodec.DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: dst.codec}, convPBTNewWire(srcWire.Body))
		if err != nil {
			rt.Fatalf("decode resp %s: %v", src.endpoint, err)
		}
		if resp.Language.Warnings == nil {
			resp.Language.Warnings = []v4.SharedWarning{}
		}
		if vErr := resp.Validate(); vErr != nil {
			rt.Fatalf("validate decoded resp %s: %v (wire=%s)", src.endpoint, vErr, srcWire.Body)
		}
		dstWire, _, err := dstCodec.EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, resp)
		if err != nil || !json.Valid(dstWire.Body) || !gjson.ParseBytes(dstWire.Body).IsObject() {
			rt.Fatalf("encode resp %s -> %s: %v (%s)", src.endpoint, dst.endpoint, err, dstWire.Body)
		}
		reResp, _, err := dstCodec.DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, convPBTNewWire(dstWire.Body))
		if err != nil {
			rt.Fatalf("redecode resp %s: %v", dst.endpoint, err)
		}
		if reResp.Language.Warnings == nil {
			reResp.Language.Warnings = []v4.SharedWarning{}
		}
		if vErr := reResp.Validate(); vErr != nil {
			rt.Fatalf("validate redecoded resp %s: %v (wire=%s)", dst.endpoint, vErr, dstWire.Body)
		}
		var gotCalls int
		for _, c := range reResp.Language.Content {
			if c.Type == v4.LanguageModelContentTypeToolCall {
				gotCalls++
			}
		}
		if gotCalls != nCalls {
			rt.Fatalf("%s -> %s tool calls = %d, want %d", src.endpoint, dst.endpoint, gotCalls, nCalls)
		}
	})
}
