// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type fullConvSpec struct {
	name       string
	codec      string
	endpoint   string
	model      string
	acceptsImg bool
	acceptsPDF bool
}

var allTwelveConvSpecs = []fullConvSpec{
	{name: "anthropic_messages", codec: "anthropic_messages", endpoint: "anthropic.conversation.anthropic_messages.create", model: "claude-sonnet-4-5", acceptsImg: true, acceptsPDF: true},
	{name: "openai_chat", codec: "openai_chat", endpoint: "openai.conversation.chat_completions.create", model: "gpt-4o", acceptsImg: true, acceptsPDF: true},
	{name: "openai_responses", codec: "openai_responses", endpoint: "openai.conversation.responses.create", model: "gpt-4o", acceptsImg: true, acceptsPDF: true},
	{name: "xai_responses", codec: "xai_responses", endpoint: "xai.conversation.responses.create", model: "grok-4", acceptsImg: true, acceptsPDF: false},
	{name: "google_generate_content", codec: "google_generate_content", endpoint: "google.conversation.gemini_generate_content.create", model: "gemini-2.5-pro", acceptsImg: true, acceptsPDF: true},
	{name: "google_interactions", codec: "google_interactions", endpoint: "google.conversation.interactions.create", model: "gemini-2.5-flash", acceptsImg: true, acceptsPDF: true},
	{name: "bedrock_converse", codec: "bedrock_converse", endpoint: "amazon_bedrock.conversation.converse.create", model: "us.anthropic.claude-sonnet-4-5-20250929-v1:0", acceptsImg: true, acceptsPDF: true},
	{name: "mistral_chat", codec: "mistral_chat", endpoint: "mistral.conversation.chat_completions.create", model: "mistral-large-latest", acceptsImg: true, acceptsPDF: false},
	{name: "cohere_chat", codec: "cohere_chat", endpoint: "cohere.conversation.cohere_chat.create", model: "command-a-03-2025", acceptsImg: true, acceptsPDF: false},
	{name: "ollama_chat", codec: "ollama_chat", endpoint: "ollama.conversation.ollama_chat.create", model: "qwen3:8b", acceptsImg: true, acceptsPDF: false},
	{name: "dashscope_native", codec: "dashscope_generation", endpoint: "dashscope.conversation.chat_completions.create~native", model: "qwen-plus", acceptsImg: false, acceptsPDF: false},
	{name: "dashscope_multimodal", codec: "dashscope_generation", endpoint: "dashscope.conversation.chat_completions.create~native_multimodal", model: "qwen-vl-max", acceptsImg: true, acceptsPDF: false},
	{name: "hunyuan_chat", codec: "hunyuan_chat", endpoint: "hunyuan.conversation.chat_completions.create~tc3", model: "hunyuan-turbos-latest", acceptsImg: true, acceptsPDF: false},
}

func usesBodyModel(codec string) bool {
	return codec != "bedrock_converse" && codec != "google_generate_content"
}

var mistralNineAlnumRE = regexp.MustCompile(`^[A-Za-z0-9]{9}$`)

func newEmptyWire(body []byte) *structure.Wire {
	return &structure.Wire{
		Body:       body,
		Header:     http.Header{},
		Query:      url.Values{},
		PathParams: map[string]string{},
	}
}

func drawTinyImageBytes(rt *rapid.T, mediaType string) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	r := uint8(rapid.IntRange(16, 240).Draw(rt, "img_r"))
	g := uint8(rapid.IntRange(16, 240).Draw(rt, "img_g"))
	b := uint8(rapid.IntRange(16, 240).Draw(rt, "img_b"))
	img.Set(0, 0, color.NRGBA{R: r, G: g, B: b, A: 255})
	img.Set(1, 1, color.NRGBA{R: b, G: r, B: g, A: 255})
	var buf bytes.Buffer
	switch mediaType {
	case "image/jpeg":
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
			rt.Fatal(err)
		}
	case "image/gif":
		if err := gif.Encode(&buf, img, nil); err != nil {
			rt.Fatal(err)
		}
	default:
		if err := png.Encode(&buf, img); err != nil {
			rt.Fatal(err)
		}
	}
	return buf.Bytes()
}

func TestPropertyAllTwelveConversationRequestRoundTripAndPairs(t *testing.T) {
	eng := convert.NewDefault()
	toolNames := []string{"lookup_weather", "catalog_books", "measure_angle"}

	for _, src := range allTwelveConvSpecs {
		t.Run(src.name, func(t *testing.T) {
			rapid.Check(t, func(rt *rapid.T) {
				dst := rapid.SampledFrom(allTwelveConvSpecs).Draw(rt, "dst")
				nCalls := rapid.IntRange(1, 3).Draw(rt, "nCalls")
				withReasoning := rapid.Bool().Draw(rt, "withReasoning")
				withAsstText := rapid.Bool().Draw(rt, "withAsstText")
				withSchema := rapid.Bool().Draw(rt, "withSchema")
				streaming := rapid.Bool().Draw(rt, "streaming")

				sysText := convPBTStr(rt, "sys")
				u1Text := convPBTStr(rt, "u1")
				u2Text := convPBTStr(rt, "u2")

				var aParts []composite.AssistantPart
				if withReasoning {
					aParts = append(aParts, composite.AssistantPart{
						LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
							Type:            v4.LanguageModelMessageAssistantContentTypeReasoning,
							Text:            structure.Ptr(convPBTStr(rt, "think")),
							ProviderOptions: convPBTReasoningMeta(),
						},
					})
				}
				if withAsstText {
					aParts = append(aParts, composite.AssistantPart{
						LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
							Type: v4.LanguageModelMessageAssistantContentTypeText,
							Text: structure.Ptr(convPBTStr(rt, "asst")),
						},
					})
				}

				var tParts []composite.ToolPart
				var tools []v4.LanguageModelCallOptionsTools
				for i := range nCalls {
					id := fmt.Sprintf("call_matrix_%d", i+1)
					name := toolNames[i]
					argsRaw, _ := json.Marshal(map[string]any{
						"topic": convPBTStr(rt, fmt.Sprintf("arg_%d", i)),
						"count": i + 1,
					})
					aParts = append(aParts, composite.AssistantPart{
						LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
							Type:       v4.LanguageModelMessageAssistantContentTypeToolCall,
							ToolCallID: structure.Ptr(id),
							ToolName:   structure.Ptr(name),
							Input:      argsRaw,
						},
					})
					resVal, _ := json.Marshal(fmt.Sprintf("result_ok_%d", i+1))
					out := v4.LanguageModelToolResultOutput{
						Type:  v4.LanguageModelToolResultOutputTypeText,
						Value: resVal,
					}
					tParts = append(tParts, composite.ToolPart{
						LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
							Type:       v4.LanguageModelMessageToolContentTypeToolResult,
							ToolCallID: structure.Ptr(id),
							ToolName:   structure.Ptr(name),
							Output:     &out,
						},
					})
					tools = append(tools, v4.LanguageModelCallOptionsTools{
						Type:        v4.LanguageModelCallOptionsToolsTypeFunction,
						Name:        name,
						Description: structure.Ptr("matrix tool"),
						InputSchema: &v4.JSONSchema7{
							Type:       json.RawMessage(`"object"`),
							Properties: json.RawMessage(`{"topic":{"type":"string"},"count":{"type":"integer"}}`),
							Required:   []string{"topic"},
						},
					})
				}

				temp := float64(rapid.IntRange(2, 9).Draw(rt, "temp")) / 10.0
				topP := float64(rapid.IntRange(10, 95).Draw(rt, "topP")) / 100.0
				seed := int64(rapid.IntRange(1, 50000).Draw(rt, "seed"))
				maxOut := int64(rapid.IntRange(128, 1024).Draw(rt, "maxOut"))
				tc := &v4.LanguageModelToolChoice{Type: v4.LanguageModelToolChoiceTypeAuto}

				seedReq := &composite.Request{
					Kind:  composite.KindLanguage,
					Model: src.model,
					Language: &composite.LanguageRequest{
						LanguageModelCallOptions: v4.LanguageModelCallOptions{
							Temperature:     &temp,
							TopP:            &topP,
							Seed:            &seed,
							MaxOutputTokens: &maxOut,
							Tools:           tools,
							ToolChoice:      tc,
						},
						Prompt: []composite.Message{
							{Role: v4.LanguageModelMessageRoleSystem, System: sysText},
							{Role: v4.LanguageModelMessageRoleUser, User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: &u1Text}}}},
							{Role: v4.LanguageModelMessageRoleAssistant, Assistant: aParts},
							{Role: v4.LanguageModelMessageRoleTool, Tool: tParts},
							{Role: v4.LanguageModelMessageRoleUser, User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: &u2Text}}}},
						},
					},
				}
				if withSchema {
					seedReq.Language.ResponseFormat = &v4.LanguageModelCallOptionsResponseFormat{
						Type: v4.LanguageModelCallOptionsResponseFormatTypeJSON,
						Name: structure.Ptr("answer_card"),
						Schema: &v4.JSONSchema7{
							Type:                 json.RawMessage(`"object"`),
							Properties:           json.RawMessage(`{"summary":{"type":"string"}}`),
							Required:             []string{"summary"},
							AdditionalProperties: json.RawMessage(`false`),
						},
					}
				}
				if err := seedReq.Validate(); err != nil {
					rt.Fatalf("seed validate: %v", err)
				}

				srcCodec, err := eng.Codec(src.codec)
				if err != nil {
					rt.Fatalf("src codec %s: %v", src.codec, err)
				}
				dstCodec, err := eng.Codec(dst.codec)
				if err != nil {
					rt.Fatalf("dst codec %s: %v", dst.codec, err)
				}

				srcCall := structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec, Streaming: streaming, WriteModel: usesBodyModel(src.codec)}
				srcWire, _, err := srcCodec.EncodeRequest(srcCall, seedReq)
				if err != nil {
					rt.Fatalf("seed encode %s: %v", src.name, err)
				}
				decodedSrc, _, err := srcCodec.DecodeRequest(srcCall, srcWire)
				if err != nil {
					rt.Fatalf("decode src %s (%s): %v", src.name, srcWire.Body, err)
				}
				if err := decodedSrc.Validate(); err != nil {
					rt.Fatalf("validate decoded src %s: %v", src.name, err)
				}

				srcPreservedNames := true
				srcHasEmptyToolName := false
				for _, m := range decodedSrc.Language.Prompt {
					for _, tr := range m.Tool {
						if tr.Type == v4.LanguageModelMessageToolContentTypeToolResult {
							switch structure.Deref(tr.ToolName) {
							case "":
								srcHasEmptyToolName = true
								srcPreservedNames = false
							case "tool":
								rt.Fatalf("src %s still hardcoded placeholder ToolResult.ToolName=\"tool\" (#33 regression)", src.name)
							}
						}
					}
				}
				if srcHasEmptyToolName && (dst.codec == "google_generate_content" || dst.codec == "google_interactions") {
					return
				}

				dstCall := structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec, Streaming: streaming, WriteModel: usesBodyModel(dst.codec)}
				dstWire, _, err := dstCodec.EncodeRequest(dstCall, decodedSrc)
				if err != nil {
					var unsup *structure.UnsupportedError
					if errors.As(err, &unsup) {
						return
					}
					rt.Fatalf("encode %s -> %s: %v", src.name, dst.name, err)
				}

				body := dstWire.Bytes()
				if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
					rt.Fatalf("%s -> %s produced invalid JSON object: %s", src.name, dst.name, body)
				}
				doc := gjson.ParseBytes(body)
				if violations := docrules.CheckBody(dst.endpoint, "", dstWire.Header, body); len(violations) > 0 {
					rt.Fatalf("%s -> %s violated docrules:\n%s\nbody=%s", src.name, dst.name, docrules.Join(violations), body)
				}

				assertNativeCodecRequestInvariants(rt, dst, doc, dstWire.Header, streaming, nCalls)

				reDecoded, _, err := dstCodec.DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec, Streaming: streaming}, dstWire)
				if err != nil {
					rt.Fatalf("redecode dst %s (%s -> %s): %v\nbody=%s", dst.name, src.name, dst.name, err, body)
				}
				if err := reDecoded.Validate(); err != nil {
					rt.Fatalf("validate redecoded dst %s: %v", dst.name, err)
				}

				var gotCalls, gotResults int
				var gotResultNames []string
				var allText strings.Builder
				for _, m := range reDecoded.Language.Prompt {
					if m.Role == v4.LanguageModelMessageRoleSystem {
						allText.WriteString(m.System)
					}
					for _, u := range m.User {
						if u.Text != nil {
							allText.WriteString(*u.Text)
						}
					}
					for _, a := range m.Assistant {
						if a.Type == v4.LanguageModelMessageAssistantContentTypeToolCall {
							gotCalls++
						}
					}
					for _, tr := range m.Tool {
						if tr.Type == v4.LanguageModelMessageToolContentTypeToolResult {
							gotResults++
							gotResultNames = append(gotResultNames, structure.Deref(tr.ToolName))
						}
					}
				}
				if gotCalls != nCalls || gotResults != nCalls {
					rt.Fatalf("%s -> %s tool pairing count mismatch: calls=%d results=%d want=%d\nbody=%s", src.name, dst.name, gotCalls, gotResults, nCalls, body)
				}
				if srcPreservedNames {
					for i, gotName := range gotResultNames {
						if gotName != "" && gotName != toolNames[i] {
							rt.Fatalf("%s -> %s toolResult[%d].ToolName = %q, want %q\nbody=%s", src.name, dst.name, i, gotName, toolNames[i], body)
						}
						if (dst.codec == "cohere_chat" || dst.codec == "dashscope_generation" || dst.codec == "hunyuan_chat" || dst.codec == "mistral_chat" || dst.codec == "ollama_chat") && gotName != toolNames[i] {
							rt.Fatalf("%s -> %s lost toolResult[%d].ToolName: got %q, want %q\nbody=%s", src.name, dst.name, i, gotName, toolNames[i], body)
						}
					}
				}
				joined := allText.String()
				if !strings.Contains(joined, u1Text) || !strings.Contains(joined, u2Text) {
					rt.Fatalf("%s -> %s lost user prompt text: got=%q want %q and %q", src.name, dst.name, joined, u1Text, u2Text)
				}
			})
		})
	}
}

func assertNativeCodecRequestInvariants(rt *rapid.T, dst fullConvSpec, doc gjson.Result, hdr http.Header, streaming bool, wantCalls int) {
	switch dst.codec {
	case "mistral_chat":
		if doc.Get("seed").Exists() {
			rt.Fatalf("mistral_chat must write random_seed, never seed: %s", doc.Raw)
		}
		if t := doc.Get("temperature"); t.Exists() && (t.Float() < 0 || t.Float() > 1.5) {
			rt.Fatalf("mistral_chat temperature out of [0, 1.5]: %v", t.Float())
		}
		for _, m := range doc.Get("messages").Array() {
			for _, tc := range m.Get("tool_calls").Array() {
				if !mistralNineAlnumRE.MatchString(tc.Get("id").String()) {
					rt.Fatalf("mistral_chat tool_calls.id %q does not match ^[A-Za-z0-9]{9}$", tc.Get("id").String())
				}
			}
			if m.Get("role").String() == "tool" && !mistralNineAlnumRE.MatchString(m.Get("tool_call_id").String()) {
				rt.Fatalf("mistral_chat tool_call_id %q does not match ^[A-Za-z0-9]{9}$", m.Get("tool_call_id").String())
			}
		}
	case "cohere_chat":
		if doc.Get("tools").Exists() && doc.Get("response_format").Exists() {
			rt.Fatalf("cohere_chat must omit response_format when tools are present: %s", doc.Raw)
		}
		if p := doc.Get("p"); p.Exists() && (p.Float() < 0.01 || p.Float() > 0.99) {
			rt.Fatalf("cohere_chat p out of [0.01, 0.99]: %v", p.Float())
		}
		for _, m := range doc.Get("messages").Array() {
			if m.Get("role").String() == "assistant" && len(m.Get("tool_calls").Array()) > 0 {
				c := m.Get("content")
				if c.Type == gjson.String && c.Str != "" {
					rt.Fatalf("cohere_chat assistant message with tool_calls must move text to tool_plan: %s", m.Raw)
				}
				for _, blk := range c.Array() {
					if blk.Get("type").String() == "text" {
						rt.Fatalf("cohere_chat assistant message with tool_calls must not contain text content block: %s", m.Raw)
					}
				}
			}
		}
	case "ollama_chat":
		if !doc.Get("stream").Exists() || doc.Get("stream").Bool() != streaming {
			rt.Fatalf("ollama_chat must explicitly set stream=%v: %s", streaming, doc.Raw)
		}
		for _, m := range doc.Get("messages").Array() {
			for _, tc := range m.Get("tool_calls").Array() {
				if !tc.Get("function.arguments").IsObject() {
					rt.Fatalf("ollama_chat tool_calls.function.arguments must be JSON object: %s", tc.Raw)
				}
			}
		}
	case "dashscope_generation":
		if doc.Get("parameters.result_format").String() != "message" {
			rt.Fatalf("dashscope_generation parameters.result_format = %q, want message", doc.Get("parameters.result_format").String())
		}
		if streaming && hdr.Get("X-DashScope-SSE") != "enable" {
			rt.Fatalf("dashscope_generation streaming must set X-DashScope-SSE: enable")
		}
		if t := doc.Get("parameters.temperature"); t.Exists() && (t.Float() < 0 || t.Float() >= 2.0) {
			rt.Fatalf("dashscope_generation temperature %v out of [0, 2)", t.Float())
		}
		if p := doc.Get("parameters.top_p"); p.Exists() && (p.Float() <= 0 || p.Float() > 1.0) {
			rt.Fatalf("dashscope_generation top_p %v out of (0, 1]", p.Float())
		}
	case "hunyuan_chat":
		if s := doc.Get("Seed"); s.Exists() && (s.Int() < 1 || s.Int() > 10000) {
			rt.Fatalf("hunyuan_chat Seed %d out of [1, 10000]", s.Int())
		}
		if doc.Get("MaxTokens").Exists() || doc.Get("ResponseFormat").Exists() {
			rt.Fatalf("hunyuan_chat wrote unsupported parameter: %s", doc.Raw)
		}
		msgs := doc.Get("Messages").Array()
		if len(msgs) == 0 || len(msgs) > 40 {
			rt.Fatalf("hunyuan_chat Messages count = %d", len(msgs))
		}
		for _, m := range msgs {
			if m.Get("ReasoningContent").Exists() {
				rt.Fatalf("hunyuan_chat outbound Messages must never carry ReasoningContent: %s", m.Raw)
			}
		}
		for _, tl := range doc.Get("Tools").Array() {
			if tl.Get("Function.Parameters").Type != gjson.String {
				rt.Fatalf("hunyuan_chat Tools[].Function.Parameters must be JSON string: %s", tl.Raw)
			}
		}
	case "bedrock_converse":
		if doc.Get("model").Exists() || doc.Get("stream").Exists() {
			rt.Fatalf("bedrock_converse body must not contain model or stream: %s", doc.Raw)
		}
		if len(doc.Get("toolConfig.tools").Array()) != wantCalls {
			rt.Fatalf("bedrock_converse toolConfig.tools count = %d, want %d", len(doc.Get("toolConfig.tools").Array()), wantCalls)
		}
	}
}

func TestPropertyAllTwelveConversationMultimodalBinaryMatrix(t *testing.T) {
	eng := convert.NewDefault()
	mediaTypes := []string{"image/png", "image/jpeg", "image/gif"}

	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(allTwelveConvSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(allTwelveConvSpecs).Draw(rt, "dst")
		if !src.acceptsImg {
			src = allTwelveConvSpecs[11] // dashscope_multimodal
		}
		mt := rapid.SampledFrom(mediaTypes).Draw(rt, "mediaType")
		imgBytes := drawTinyImageBytes(rt, mt)
		b64 := base64.StdEncoding.EncodeToString(imgBytes)
		caption := convPBTStr(rt, "caption")

		seedReq := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: src.model,
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{
						{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: &caption}},
						{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
							Type:      v4.LanguageModelMessageUserContentTypeFile,
							MediaType: &mt,
							Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: b64},
						}},
					},
				}},
			},
		}

		srcCodec, _ := eng.Codec(src.codec)
		dstCodec, _ := eng.Codec(dst.codec)

		srcWire, _, err := srcCodec.EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec, WriteModel: true}, seedReq)
		if err != nil {
			rt.Fatalf("encode multimodal src %s: %v", src.name, err)
		}
		req, _, err := srcCodec.DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil {
			rt.Fatalf("decode multimodal src %s: %v", src.name, err)
		}

		dstWire, _, encErr := dstCodec.EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec, WriteModel: true}, req)
		if !dst.acceptsImg {
			var unsup *structure.UnsupportedError
			if !errors.As(encErr, &unsup) {
				rt.Fatalf("text-only %s accepted inline image without UnsupportedError (err=%v, body=%s)", dst.name, encErr, dstWire.Bytes())
			}
			return
		}
		if encErr != nil {
			rt.Fatalf("encode multimodal %s -> %s: %v", src.name, dst.name, encErr)
		}

		if dst.codec == "ollama_chat" {
			rawImg := gjson.GetBytes(dstWire.Bytes(), "messages.0.images.0").String()
			if strings.HasPrefix(rawImg, "data:") || rawImg != b64 {
				rt.Fatalf("ollama_chat must emit bare base64 in messages[].images[]: got %q", rawImg)
			}
		}

		reReq, _, err := dstCodec.DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
		if err != nil {
			rt.Fatalf("redecode multimodal dst %s (%s -> %s): %v\nbody=%s", dst.name, src.name, dst.name, err, dstWire.Bytes())
		}
		foundBytes := false
		for _, m := range reReq.Language.Prompt {
			for _, u := range m.User {
				if u.Type == v4.LanguageModelMessageUserContentTypeFile && u.Data != nil {
					if u.Data.Data == b64 {
						foundBytes = true
					} else if u.Data.URL != nil && strings.Contains(*u.Data.URL, b64) {
						foundBytes = true
					}
				}
			}
		}
		if !foundBytes {
			rt.Fatalf("multimodal %s -> %s lost binary image payload (%d bytes)\nbody=%s", src.name, dst.name, len(imgBytes), dstWire.Bytes())
		}
	})
}

func TestPropertyAllTwelveConversationNonStreamResponseMatrix(t *testing.T) {
	eng := convert.NewDefault()
	toolNames := []string{"lookup_weather", "catalog_books", "brew_teapot"}

	for _, src := range allTwelveConvSpecs {
		t.Run(src.name, func(t *testing.T) {
			rapid.Check(t, func(rt *rapid.T) {
				dst := rapid.SampledFrom(allTwelveConvSpecs).Draw(rt, "dst")
				withTools := rapid.Bool().Draw(rt, "withTools")
				withReasoning := rapid.Bool().Draw(rt, "withReasoning")

				text := fmt.Sprintf("茶壶与台灯🚀 %s", convPBTStr(rt, "resp_txt"))
				inTok := int64(rapid.IntRange(15, 300).Draw(rt, "inTok"))
				outTok := int64(rapid.IntRange(10, 200).Draw(rt, "outTok"))

				var contents []composite.Content
				if withReasoning {
					contents = append(contents, composite.Content{
						LanguageModelContent: v4.LanguageModelContent{
							Type:             v4.LanguageModelContentTypeReasoning,
							Text:             structure.Ptr(convPBTStr(rt, "resp_think")),
							ProviderMetadata: convPBTReasoningMeta(),
						},
					})
				}
				contents = append(contents, composite.Content{
					LanguageModelContent: v4.LanguageModelContent{
						Type: v4.LanguageModelContentTypeText,
						Text: &text,
					},
				})

				finish := v4.LanguageModelFinishReasonUnifiedStop
				nCalls := 0
				var wantArgs []string
				if withTools {
					finish = v4.LanguageModelFinishReasonUnifiedToolCalls
					nCalls = rapid.IntRange(1, 2).Draw(rt, "nRespCalls")
					for i := range nCalls {
						var argStr string
						if i == 1 && rapid.Bool().Draw(rt, "emptyArgs") {
							argStr = "{}"
						} else {
							b, _ := json.Marshal(map[string]any{"city": "Hangzhou", "index": i + 1})
							argStr = string(b)
						}
						wantArgs = append(wantArgs, argStr)
						id := fmt.Sprintf("call_r_%d", i+1)
						name := toolNames[i]
						contents = append(contents, composite.Content{
							LanguageModelContent: v4.LanguageModelContent{
								Type:       v4.LanguageModelContentTypeToolCall,
								ToolCallID: &id,
								ToolName:   &name,
								Input:      &argStr,
							},
						})
					}
				}

				seedResp := &composite.Response{
					Kind: composite.KindLanguage,
					Language: &composite.LanguageResponse{
						LanguageModelGenerateResult: v4.LanguageModelGenerateResult{
							FinishReason: v4.LanguageModelFinishReason{Unified: finish},
							Usage: v4.LanguageModelUsage{
								InputTokens:  v4.LanguageModelUsageInputTokens{Total: &inTok, NoCache: &inTok},
								OutputTokens: v4.LanguageModelUsageOutputTokens{Total: &outTok, Text: &outTok},
							},
							Warnings: []v4.SharedWarning{},
						},
						Content: contents,
					},
				}

				srcCodec, _ := eng.Codec(src.codec)
				dstCodec, _ := eng.Codec(dst.codec)

				srcWire, _, err := srcCodec.EncodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, seedResp)
				if err != nil {
					rt.Fatalf("encode src resp %s: %v", src.name, err)
				}
				midResp, _, err := srcCodec.DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
				if err != nil || midResp == nil || midResp.Language == nil {
					rt.Fatalf("decode src resp %s: %v\nbody=%s", src.name, err, srcWire.Body)
				}
				if midResp.Language.Warnings == nil {
					midResp.Language.Warnings = []v4.SharedWarning{}
				}
				if verr := midResp.Validate(); verr != nil {
					rt.Fatalf("validate src resp %s: %v\nbody=%s", src.name, verr, srcWire.Body)
				}
				dstWire, _, err := dstCodec.EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, midResp)
				if err != nil {
					rt.Fatalf("encode resp %s -> %s: %v", src.name, dst.name, err)
				}
				finalResp, _, err := dstCodec.DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
				if err != nil || finalResp == nil || finalResp.Language == nil {
					rt.Fatalf("redecode dst resp %s (%s -> %s): %v\nbody=%s", dst.name, src.name, dst.name, err, dstWire.Body)
				}
				if finalResp.Language.Warnings == nil {
					finalResp.Language.Warnings = []v4.SharedWarning{}
				}
				if verr := finalResp.Validate(); verr != nil {
					rt.Fatalf("validate dst resp %s (%s -> %s): %v\nbody=%s", dst.name, src.name, dst.name, verr, dstWire.Body)
				}

				var gotText strings.Builder
				var gotCallArgs []string
				for _, c := range finalResp.Language.Content {
					switch c.Type {
					case v4.LanguageModelContentTypeText:
						if c.Text != nil {
							gotText.WriteString(*c.Text)
						}
					case v4.LanguageModelContentTypeToolCall:
						if c.Input != nil {
							gotCallArgs = append(gotCallArgs, *c.Input)
						}
					}
				}
				if withTools && (src.codec == "cohere_chat" || dst.codec == "cohere_chat") {

					if dst.codec == "cohere_chat" && gjson.GetBytes(dstWire.Bytes(), "message.tool_plan").String() != text {
						rt.Fatalf("resp %s -> cohere_chat tool_plan = %q, want %q\nbody=%s", src.name, gjson.GetBytes(dstWire.Bytes(), "message.tool_plan").String(), text, dstWire.Body)
					}
				} else if gotText.String() != text {
					rt.Fatalf("resp %s -> %s text = %q, want %q\nbody=%s", src.name, dst.name, gotText.String(), text, dstWire.Body)
				}
				if len(gotCallArgs) != nCalls {
					rt.Fatalf("resp %s -> %s toolCalls = %d, want %d\nbody=%s", src.name, dst.name, len(gotCallArgs), nCalls, dstWire.Body)
				}
				for i := range nCalls {
					if normalizeJSON(gotCallArgs[i]) != normalizeJSON(wantArgs[i]) {
						rt.Fatalf("resp %s -> %s toolCall[%d] args = %s, want %s", src.name, dst.name, i, gotCallArgs[i], wantArgs[i])
					}
				}
				if finalResp.Language.FinishReason.Unified != finish {
					rt.Fatalf("resp %s -> %s finishReason = %s, want %s", src.name, dst.name, finalResp.Language.FinishReason.Unified, finish)
				}
				if finalResp.Language.Usage.InputTokens.Total == nil || *finalResp.Language.Usage.InputTokens.Total != inTok {
					rt.Fatalf("resp %s -> %s inputTokens = %v, want %d", src.name, dst.name, finalResp.Language.Usage.InputTokens.Total, inTok)
				}
				if finalResp.Language.Usage.OutputTokens.Total == nil || *finalResp.Language.Usage.OutputTokens.Total != outTok {
					rt.Fatalf("resp %s -> %s outputTokens = %v, want %d", src.name, dst.name, finalResp.Language.Usage.OutputTokens.Total, outTok)
				}
			})
		})
	}
}

func TestPropertyNativeConversationCitationsAndSourcesMatrix(t *testing.T) {
	eng := convert.NewDefault()
	citationSpecs := []fullConvSpec{
		allTwelveConvSpecs[0],  // anthropic_messages
		allTwelveConvSpecs[1],  // openai_chat
		allTwelveConvSpecs[2],  // openai_responses
		allTwelveConvSpecs[3],  // xai_responses
		allTwelveConvSpecs[4],  // google_generate_content
		allTwelveConvSpecs[5],  // google_interactions
		allTwelveConvSpecs[6],  // bedrock_converse
		allTwelveConvSpecs[8],  // cohere_chat
		allTwelveConvSpecs[12], // hunyuan_chat
	}

	rapid.Check(t, func(rt *rapid.T) {
		dst := rapid.SampledFrom(citationSpecs).Draw(rt, "dst")
		n := rapid.IntRange(1, 999).Draw(rt, "cite_n")
		citedURL := fmt.Sprintf("https://docs.example.test/ref/%d", n)
		citedTitle := fmt.Sprintf("Reference Doc %d", n)
		prefix := "结论🌍："
		citedText := "杭州晴🚀22°C"
		fullText := prefix + citedText + "。"

		startChar := int64(len([]rune(prefix)))
		endChar := startChar + int64(len([]rune(citedText)))
		inTok, outTok := int64(25), int64(18)

		cit := ext.Citation{
			URL:       &citedURL,
			Title:     &citedTitle,
			CitedText: &citedText,
			Location: &ext.CitationLocation{
				Type:       ext.CitationLocationTypeURLCitation,
				StartIndex: &startChar,
				EndIndex:   &endChar,
			},
		}
		srcID := "src_web_0"
		srcType := v4.LanguageModelContentSourceTypeURL

		seedResp := &composite.Response{
			Kind: composite.KindLanguage,
			Language: &composite.LanguageResponse{
				LanguageModelGenerateResult: v4.LanguageModelGenerateResult{
					FinishReason: v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop},
					Usage: v4.LanguageModelUsage{
						InputTokens:  v4.LanguageModelUsageInputTokens{Total: &inTok, NoCache: &inTok},
						OutputTokens: v4.LanguageModelUsageOutputTokens{Total: &outTok, Text: &outTok},
					},
					Warnings: []v4.SharedWarning{},
				},
				Content: []composite.Content{
					{
						LanguageModelContent: v4.LanguageModelContent{
							Type: v4.LanguageModelContentTypeText,
							Text: &fullText,
						},
						Ext: &composite.PartExt{Citation: []ext.Citation{cit}},
					},
					{
						LanguageModelContent: v4.LanguageModelContent{
							Type:       v4.LanguageModelContentTypeSource,
							SourceType: &srcType,
							ID:         &srcID,
							URL:        &citedURL,
							Title:      &citedTitle,
						},
					},
				},
			},
		}

		dstCodec, err := eng.Codec(dst.codec)
		if err != nil {
			rt.Fatal(err)
		}
		wire, _, err := dstCodec.EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, seedResp)
		if err != nil {
			rt.Fatalf("encode citation resp %s: %v", dst.name, err)
		}
		if dst.codec == "anthropic_messages" {
			if strings.Contains(string(wire.Body), "encrypted_index") {
				rt.Fatalf("anthropic_messages must not forge foreign encrypted_index: %s", wire.Body)
			}
			return
		}
		reResp, _, err := dstCodec.DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, newEmptyWire(wire.Body))
		if err != nil {
			rt.Fatalf("decode citation resp %s: %v\nbody=%s", dst.name, err, wire.Body)
		}
		hasText := false
		for _, c := range reResp.Language.Content {
			if c.Type == v4.LanguageModelContentTypeText && c.Text != nil && strings.Contains(*c.Text, citedText) {
				hasText = true
			}
		}
		if !hasText {
			rt.Fatalf("%s lost cited text %q in %s", dst.name, citedText, wire.Body)
		}
	})
}

func TestPropertyAllTwelveConversationPDFAndOpaqueReasoningMatrix(t *testing.T) {
	eng := convert.NewDefault()
	var pdfSpecs []fullConvSpec
	for _, s := range allTwelveConvSpecs {
		if s.acceptsPDF {
			pdfSpecs = append(pdfSpecs, s)
		}
	}

	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pdfSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(allTwelveConvSpecs).Draw(rt, "dst")
		docID := rapid.IntRange(100, 999).Draw(rt, "doc_id")
		pdfBytes := []byte(fmt.Sprintf("%%PDF-1.4\n1 0 obj<< /Type /Catalog /Pages 2 0 R /Title (Matrix %d) >>endobj\n%%%%EOF\n", docID))
		b64PDF := base64.StdEncoding.EncodeToString(pdfBytes)
		mt := "application/pdf"
		fname := fmt.Sprintf("spec_%d.pdf", docID)
		qText := convPBTStr(rt, "pdf_q")
		asstReply := convPBTStr(rt, "pdf_ans")
		secretBlob := fmt.Sprintf("opaque_redacted_payload_%d", docID)
		anthMeta, _ := json.Marshal(map[string]any{"redactedData": secretBlob})

		seedReq := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: src.model,
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{
					{
						Role: v4.LanguageModelMessageRoleUser,
						User: []composite.UserPart{
							{
								LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
									Type:      v4.LanguageModelMessageUserContentTypeFile,
									MediaType: &mt,
									Filename:  &fname,
									Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: b64PDF},
								},
							},
							{
								LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
									Type: v4.LanguageModelMessageUserContentTypeText,
									Text: &qText,
								},
							},
						},
					},
					{
						Role: v4.LanguageModelMessageRoleAssistant,
						Assistant: []composite.AssistantPart{
							{
								LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
									Type:            v4.LanguageModelMessageAssistantContentTypeReasoning,
									Text:            structure.Ptr(""),
									ProviderOptions: map[string]json.RawMessage{"anthropic": anthMeta},
								},
							},
							{
								LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
									Type: v4.LanguageModelMessageAssistantContentTypeText,
									Text: &asstReply,
								},
							},
						},
					},
					{
						Role: v4.LanguageModelMessageRoleUser,
						User: []composite.UserPart{
							{
								LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
									Type: v4.LanguageModelMessageUserContentTypeText,
									Text: &qText,
								},
							},
						},
					},
				},
			},
		}

		srcCodec, _ := eng.Codec(src.codec)
		dstCodec, _ := eng.Codec(dst.codec)

		srcWire, _, err := srcCodec.EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec, WriteModel: usesBodyModel(src.codec)}, seedReq)
		if err != nil {
			rt.Fatalf("encode pdf src %s: %v", src.name, err)
		}
		if src.codec == "anthropic_messages" && !bytes.Contains(srcWire.Bytes(), []byte(secretBlob)) {
			rt.Fatalf("anthropic_messages must preserve redacted_thinking data %q: %s", secretBlob, srcWire.Bytes())
		}
		if src.codec != "anthropic_messages" && src.codec != "bedrock_converse" && bytes.Contains(srcWire.Bytes(), []byte(secretBlob)) {
			rt.Fatalf("%s leaked foreign anthropic redactedData %q onto wire: %s", src.name, secretBlob, srcWire.Bytes())
		}

		midReq, _, err := srcCodec.DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil {
			rt.Fatalf("decode pdf src %s: %v", src.name, err)
		}
		dstWire, _, err := dstCodec.EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec, WriteModel: usesBodyModel(dst.codec)}, midReq)
		if !dst.acceptsPDF {
			var unsup *structure.UnsupportedError
			if err != nil && !errors.As(err, &unsup) {
				rt.Fatalf("pdf %s -> %s expected UnsupportedError, got %v", src.name, dst.name, err)
			}
			return
		}
		if err != nil {
			rt.Fatalf("encode pdf %s -> %s: %v", src.name, dst.name, err)
		}
		reDecoded, _, err := dstCodec.DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
		if err != nil {
			rt.Fatalf("redecode pdf %s (%s -> %s): %v", dst.name, src.name, dst.name, err)
		}
		foundPDF := false
		for _, m := range reDecoded.Language.Prompt {
			for _, u := range m.User {
				if u.Type == v4.LanguageModelMessageUserContentTypeFile && u.Data != nil && u.Data.Data != "" {
					if raw, decErr := base64.StdEncoding.DecodeString(u.Data.Data); decErr == nil && bytes.Equal(raw, pdfBytes) {
						foundPDF = true
					}
				}
			}
		}
		if !foundPDF {
			rt.Fatalf("pdf %s -> %s lost exact binary PDF payload (%d bytes)\nbody=%s", src.name, dst.name, len(pdfBytes), dstWire.Bytes())
		}
	})
}

func TestPropertyAllErrorEnvelopesMatrix(t *testing.T) {
	formats := convert.ErrorEnvelopeFormats()
	if len(formats) < 40 {
		t.Fatalf("expected >=40 registered error envelope formats, got %d", len(formats))
	}
	statuses := []int{400, 401, 403, 404, 409, 413, 422, 429, 500, 502, 503, 504}

	rapid.Check(t, func(rt *rapid.T) {
		format := rapid.SampledFrom(formats).Draw(rt, "format")
		status := rapid.SampledFrom(statuses).Draw(rt, "status")
		msg := fmt.Sprintf("上游拒绝🔥 \"%s\"\n重试 #%d", convPBTStr(rt, "err_msg"), rapid.IntRange(1, 999).Draw(rt, "err_n"))
		code := rapid.SampledFrom([]string{"", "rate_limit_exceeded", "invalid_argument", "20014"}).Draw(rt, "err_code")
		typ := rapid.SampledFrom([]string{"", "invalid_request_error", "rate_limit_error"}).Draw(rt, "err_type")

		raw, err := convert.EncodeClientError(format, status, convert.ClientError{
			Message: msg,
			Type:    typ,
			Code:    code,
		})
		if err != nil {
			rt.Fatalf("EncodeClientError(%s, %d): %v", format, status, err)
		}
		if !utf8.Valid(raw) || !gjson.ValidBytes(raw) || !gjson.ParseBytes(raw).IsObject() {
			rt.Fatalf("EncodeClientError(%s, %d) invalid UTF-8 JSON object: %s", format, status, raw)
		}
		var parsed any
		if uerr := json.Unmarshal(raw, &parsed); uerr != nil {
			rt.Fatalf("json.Unmarshal(%s): %v", format, uerr)
		}
		if !jsonContainsString(parsed, msg) {
			rt.Fatalf("EncodeClientError(%s, %d) lost message %q in %s", format, status, msg, raw)
		}

		doc := gjson.ParseBytes(raw)
		switch format {
		case "openai_compatible", "openai_responses", "xai":
			if c := doc.Get("error.code"); c.Exists() && c.Type != gjson.Null && c.Type != gjson.String {
				rt.Fatalf("%s error.code must be string or null for codex-rs safety, got %s", format, raw)
			}
		case "tei":
			if typ == "" {
				et := doc.Get("error_type").String()
				switch et {
				case "Validation", "Empty", "Tokenizer", "Overloaded", "Unhealthy", "Backend":
				default:
					rt.Fatalf("tei default error_type must be official Rust PascalCase ErrorType, got %q in %s", et, raw)
				}
			}
		case "hunyuan_chat", "hunyuan3d":
			if !doc.Get("Response.Error.Message").Exists() || !doc.Get("Response.Error.Code").Exists() {
				rt.Fatalf("%s must wrap error in Response.Error.{Code,Message}: %s", format, raw)
			}
		case "google_gemini", "google_cloud_stt", "google_cloud_tts", "google_discovery_engine", "google_model_armor":
			if doc.Get("error.code").Int() != int64(status) || doc.Get("error.status").String() == "" {
				rt.Fatalf("%s must emit google.rpc.Status {code, message, status}: %s", format, raw)
			}
		}

		badStatus := rapid.SampledFrom([]int{0, 200, 204, 302, 600, 999}).Draw(rt, "bad_status")
		if _, berr := convert.EncodeClientError(format, badStatus, convert.ClientError{Message: msg}); berr == nil {
			rt.Fatalf("EncodeClientError(%s, %d) expected out-of-range error", format, badStatus)
		}
	})
}

func jsonContainsString(v any, target string) bool {
	switch x := v.(type) {
	case string:
		return strings.Contains(x, target)
	case map[string]any:
		for _, val := range x {
			if jsonContainsString(val, target) {
				return true
			}
		}
	case []any:
		for _, val := range x {
			if jsonContainsString(val, target) {
				return true
			}
		}
	}
	return false
}

func TestPropertyAllTwelveConversationStreamLifecycleMatrix(t *testing.T) {
	for _, src := range allTwelveConvSpecs {
		t.Run("from_"+src.name, func(t *testing.T) {
			rapid.Check(t, func(rt *rapid.T) {
				dst := rapid.SampledFrom(allTwelveConvSpecs).Draw(rt, "dst")
				srcCodec := pbtCodec(rt, src.codec)
				dstCodec := pbtCodec(rt, dst.codec)

				srcCall := structure.Call{Model: src.model, Endpoint: src.endpoint, Streaming: true}
				if src.codec == "openai_chat" {
					srcCall.Request = newEmptyWire([]byte(lifecycleChatRequest))
				}
				dstCall := structure.Call{Model: dst.model, Endpoint: dst.endpoint, Streaming: true}
				if dst.codec == "openai_chat" {
					dstCall.Request = newEmptyWire([]byte(lifecycleChatRequest))
				}

				if rapid.Bool().Draw(rt, "cut_stream_mode") {
					cutID := "call_cut_1"
					cutName := rapid.SampledFrom([]string{"lookup_weather", "query_metrics", "fetch_order"}).Draw(rt, "cut_tool_name")
					interruptedSeq := []*composite.StreamEvent{
						{LanguageModelStreamPart: v4.LanguageModelStreamPart{
							Type: v4.LanguageModelStreamPartTypeResponseMetadata, ID: structure.Ptr("resp_cut"), ModelID: structure.Ptr(src.model),
						}},
						{LanguageModelStreamPart: v4.LanguageModelStreamPart{
							Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr(cutID), ToolName: structure.Ptr(cutName),
						}},
						{LanguageModelStreamPart: v4.LanguageModelStreamPart{
							Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr(cutID), Delta: structure.Ptr(`{"city":"Tok`),
						}},
						{LanguageModelStreamPart: v4.LanguageModelStreamPart{
							Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr(cutID),
						}},
						{
							LanguageModelStreamPart: v4.LanguageModelStreamPart{
								Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr(cutID), ToolName: structure.Ptr(cutName), Input: structure.Ptr(`{"city":"Tok`),
							},
							Interrupted: true,
						},
						{
							LanguageModelStreamPart: v4.LanguageModelStreamPart{
								Type:         v4.LanguageModelStreamPartTypeFinish,
								FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther},
								Usage:        &v4.LanguageModelUsage{},
							},
							Interrupted: true,
						},
					}

					dstEnc, err := dstCodec.NewStreamEncoder(dstCall)
					if err != nil {
						rt.Fatalf("NewStreamEncoder(%s): %v", dst.name, err)
					}
					var outFrames []structure.Frame
					for _, ev := range interruptedSeq {
						fs, eerr := dstEnc.Encode(ev)
						if eerr != nil {
							rt.Fatalf("Encode interrupted(%s): %v", dst.name, eerr)
						}
						outFrames = append(outFrames, fs...)
					}

					dstDec, err := dstCodec.NewStreamDecoder(dstCall)
					if err != nil {
						rt.Fatalf("NewStreamDecoder(%s): %v", dst.name, err)
					}
					var clientEvs []*composite.StreamEvent
					for _, f := range outFrames {
						evs, derr := dstDec.Decode(f)
						if derr != nil {
							rt.Fatalf("Decode interrupted(%s): %v", dst.name, derr)
						}
						clientEvs = append(clientEvs, evs...)
					}
					closedEvs, err := dstDec.Close()
					if err != nil {
						rt.Fatalf("Close decoder interrupted(%s): %v", dst.name, err)
					}
					clientEvs = append(clientEvs, closedEvs...)

					var sawErr bool
					for _, ev := range clientEvs {
						if ev.Type == v4.LanguageModelStreamPartTypeError {
							sawErr = true
						}
						if ev.Type == v4.LanguageModelStreamPartTypeToolCall && !ev.Interrupted {
							switch dst.codec {
							case "openai_chat":

								for _, f := range outFrames {
									if gjson.GetBytes(f.Data, "choices.0.finish_reason").String() == "tool_calls" {
										rt.Fatalf("openai_chat emitted finish_reason=tool_calls on interrupted stream: %s", f.Data)
									}
								}
								continue
							case "openai_responses", "xai_responses":

								for _, f := range outFrames {
									typ := gjson.GetBytes(f.Data, "type").String()
									if typ == "response.completed" {
										rt.Fatalf("%s emitted response.completed on interrupted stream: %s", dst.name, f.Data)
									}
									if typ == "response.output_item.done" && gjson.GetBytes(f.Data, "item.type").String() == "function_call" &&
										gjson.GetBytes(f.Data, "item.status").String() != "incomplete" {
										rt.Fatalf("%s output_item.done item.status = %q, want incomplete: %s", dst.name, gjson.GetBytes(f.Data, "item.status").String(), f.Data)
									}
								}
								continue
							case "google_interactions":

								for _, f := range outFrames {
									typ := gjson.GetBytes(f.Data, "event_type").String()
									if typ == "step.stop" || typ == "interaction.completed" {
										rt.Fatalf("google_interactions emitted %s on interrupted stream: %s", typ, f.Data)
									}
								}
								continue
							}
							rt.Fatalf("%s delivered interrupted tool call as completed!", dst.name)
						}
					}
					if !sawErr {
						rt.Fatalf("%s failed to emit stream Error frame on Interrupted=true finish; frames=%v", dst.name, outFrames)
					}
					return
				}

				model := drawLifecycleModel(rt, 1, rapid.Bool().Draw(rt, "with_reasoning"))
				seedEvs := model.events(convPBTSpec{codec: src.codec, endpoint: src.endpoint, model: src.model})

				srcEnc, err := srcCodec.NewStreamEncoder(srcCall)
				if err != nil {
					rt.Fatalf("src NewStreamEncoder(%s): %v", src.name, err)
				}
				var srcFrames []structure.Frame
				for _, ev := range seedEvs {
					fs, eerr := srcEnc.Encode(ev)
					if eerr != nil {
						rt.Fatalf("src Encode(%s): %v", src.name, eerr)
					}
					srcFrames = append(srcFrames, fs...)
				}
				srcClose, err := srcEnc.Close()
				if err != nil {
					rt.Fatalf("src Close(%s): %v", src.name, err)
				}
				srcFrames = append(srcFrames, srcClose...)

				srcDec, err := srcCodec.NewStreamDecoder(srcCall)
				if err != nil {
					rt.Fatalf("src NewStreamDecoder(%s): %v", src.name, err)
				}
				var midEvs []*composite.StreamEvent
				for _, f := range srcFrames {
					evs, derr := srcDec.Decode(f)
					if derr != nil {
						rt.Fatalf("src Decode(%s): %v", src.name, derr)
					}
					midEvs = append(midEvs, evs...)
				}
				midTail, err := srcDec.Close()
				if err != nil {
					rt.Fatalf("src Dec.Close(%s): %v", src.name, err)
				}
				midEvs = append(midEvs, midTail...)

				dstEnc, err := dstCodec.NewStreamEncoder(dstCall)
				if err != nil {
					rt.Fatalf("dst NewStreamEncoder(%s): %v", dst.name, err)
				}
				var dstFrames []structure.Frame
				for _, ev := range midEvs {
					fs, eerr := dstEnc.Encode(ev)
					if eerr != nil {
						rt.Fatalf("dst Encode(%s -> %s): %v", src.name, dst.name, eerr)
					}
					dstFrames = append(dstFrames, fs...)
				}
				dstClose, err := dstEnc.Close()
				if err != nil {
					rt.Fatalf("dst Close(%s -> %s): %v", src.name, dst.name, err)
				}
				dstFrames = append(dstFrames, dstClose...)

				dstDec, err := dstCodec.NewStreamDecoder(dstCall)
				if err != nil {
					rt.Fatalf("dst NewStreamDecoder(%s): %v", dst.name, err)
				}
				var finalEvs []*composite.StreamEvent
				for _, f := range dstFrames {
					evs, derr := dstDec.Decode(f)
					if derr != nil {
						rt.Fatalf("dst Decode(%s -> %s): %v", src.name, dst.name, derr)
					}
					finalEvs = append(finalEvs, evs...)
				}
				finalTail, err := dstDec.Close()
				if err != nil {
					rt.Fatalf("dst Dec.Close(%s -> %s): %v", src.name, dst.name, err)
				}
				finalEvs = append(finalEvs, finalTail...)

				var gotText strings.Builder
				type gotTool struct{ name, args string }
				var gotTools []gotTool
				var gotFinish *composite.StreamEvent
				for _, ev := range finalEvs {
					switch ev.Type {
					case v4.LanguageModelStreamPartTypeTextDelta:
						gotText.WriteString(structure.Deref(ev.Delta))
					case v4.LanguageModelStreamPartTypeToolCall:
						if ev.Interrupted {
							rt.Fatalf("%s -> %s completed stream produced Interrupted tool call", src.name, dst.name)
						}
						gotTools = append(gotTools, gotTool{name: structure.Deref(ev.ToolName), args: structure.Deref(ev.Input)})
					case v4.LanguageModelStreamPartTypeFinish:
						gotFinish = ev
					}
				}
				if gotText.String() != model.text() {
					rt.Fatalf("%s -> %s text mismatch: got %q, want %q", src.name, dst.name, gotText.String(), model.text())
				}
				if len(gotTools) != len(model.calls) {
					rt.Fatalf("%s -> %s tool count = %d, want %d (got=%v)", src.name, dst.name, len(gotTools), len(model.calls), gotTools)
				}
				for i, wantCall := range model.calls {
					if gotTools[i].name != wantCall.name {
						rt.Fatalf("%s -> %s tool[%d].name = %q, want %q", src.name, dst.name, i, gotTools[i].name, wantCall.name)
					}
					var wantObj, gotObj any
					if err := json.Unmarshal([]byte(wantCall.args), &wantObj); err != nil {
						rt.Fatalf("unmarshal want args: %v", err)
					}
					if err := json.Unmarshal([]byte(gotTools[i].args), &gotObj); err != nil {
						rt.Fatalf("%s -> %s tool[%d] invalid JSON args %q: %v", src.name, dst.name, i, gotTools[i].args, err)
					}
					if fmt.Sprint(gotObj) != fmt.Sprint(wantObj) {
						rt.Fatalf("%s -> %s tool[%d] args = %s, want %s", src.name, dst.name, i, gotTools[i].args, wantCall.args)
					}
				}
				if gotFinish == nil || gotFinish.Interrupted {
					rt.Fatalf("%s -> %s missing or interrupted Finish event: %+v", src.name, dst.name, gotFinish)
				}
				if gotFinish.FinishReason == nil || gotFinish.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedToolCalls {
					rt.Fatalf("%s -> %s finish reason = %+v, want tool-calls", src.name, dst.name, gotFinish.FinishReason)
				}
			})
		})
	}
}
