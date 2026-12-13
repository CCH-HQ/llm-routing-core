// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"net/http"
	"strings"
	"time"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var cncloudStep1Targets = []openaiDocRulesTarget{
	{"dashscope_chat", "openai_chat", docrules.DashScopeChat, "qwen-plus"},
	{"dashscope_chat_thinking", "openai_chat", docrules.DashScopeChat, "qwen4-max-preview"},
	{"dashscope_responses", "openai_responses", docrules.DashScopeResponses, "qwen-plus"},
	{"dashscope_native_multimodal", "dashscope_generation", docrules.DashScopeNativeMultimodal, "qwen3-vl-plus"},
	{"ark_chat_seed", "openai_chat", docrules.ArkChat, "doubao-seed-2-0-pro-260215"},
	{"ark_chat_kimi", "openai_chat", docrules.ArkChat, "kimi-k3-1-pro-261024"},
	{"ark_responses", "openai_responses", docrules.ArkResponses, "doubao-seed-2-0-pro-260215"},
	{"ark_messages", "anthropic_messages", docrules.ArkMessages, "doubao-seed-2-0-pro-260215"},
	{"hunyuan_chat", "openai_chat", docrules.HunyuanChat, "hunyuan-turbos-latest"},
	{"hunyuan_messages", "anthropic_messages", docrules.HunyuanMessages, "hunyuan-2.0-instruct-20251111"},
	{"hunyuan_tc3", "hunyuan_chat", docrules.HunyuanTC3Chat, "hunyuan-turbos-latest"},
	{"tokenhub_chat", "openai_chat", docrules.TokenHubChat, "hy3"},
	{"tokenhub_responses", "openai_responses", docrules.TokenHubResponses, "hy3"},
	{"siliconflow_chat", "openai_chat", docrules.SiliconFlowChat, "Qwen/Qwen3-8B"},
	{"siliconflow_messages", "anthropic_messages", docrules.SiliconFlowMessages, "Qwen/Qwen3-8B"},
	{"infiniai_chat", "openai_chat", docrules.InfiniAIChat, "qwen3-8b"},
	{"infiniai_chat_kimi", "openai_chat", docrules.InfiniAIChat, "kimi-k3"},
	{"ppio_chat", "openai_chat", docrules.PPIOChat, "deepseek/deepseek-v4"},
	{"ppio_responses", "openai_responses", docrules.PPIOResponses, "deepseek/deepseek-v4"},
	{"ppio_messages", "anthropic_messages", docrules.PPIOMessages, "deepseek/deepseek-v4"},
}

func TestPropertyStep1CNCloudRequestsFollowOfficialRules(t *testing.T) {
	eng := convert.NewDefault()
	for _, dst := range cncloudStep1Targets {
		t.Run(dst.name, func(t *testing.T) {
			require.NotEmpty(t, docrules.For(dst.endpoint), "missing docrules for %s", dst.endpoint)
			violated := map[string]string{}
			rapid.Check(t, func(rt *rapid.T) {
				src := rapid.SampledFrom(convPBTSpecs).Draw(rt, "src")
				seed := openaiDocRulesSeed(rt, src.model)
				if rapid.Bool().Draw(rt, "with_reasoning") {
					eff := rapid.SampledFrom([]v4.LanguageModelCallOptionsReasoning{
						v4.LanguageModelCallOptionsReasoningNone,
						v4.LanguageModelCallOptionsReasoningLow,
						v4.LanguageModelCallOptionsReasoningMedium,
						v4.LanguageModelCallOptionsReasoningHigh,
					}).Draw(rt, "effort")
					seed.Language.Reasoning = &eff
				}
				wire, err := openaiDocRulesConvert(rt, eng, src, dst, seed)
				if err != nil {
					var ue *structure.UnsupportedError
					if errors.As(err, &ue) {
						return
					}
					rt.Fatalf("encode %s -> %s (%s): %v", src.endpoint, dst.endpoint, dst.model, err)
				}
				openaiDocRulesCollect(violated, src, dst, wire)
			})
			openaiDocRulesReport(t, violated)
		})
	}
}

func TestDashScopeWireLimitsAndNativeCodec(t *testing.T) {
	eng := convert.NewDefault()

	t.Run("compatible chat thinking budget excludes reasoning_effort and clamps max_tokens and tool_choice", func(t *testing.T) {
		chatCodec, err := eng.Codec("openai_chat")
		require.NoError(t, err)

		maxOut := int64(64000)
		budget := int64(8192)
		eff := ext.ReasoningConfigEffort("high")
		mode := "enabled"
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "qwen-plus",
			Language: &composite.LanguageRequest{
				LanguageModelCallOptions: v4.LanguageModelCallOptions{
					MaxOutputTokens: &maxOut,
					Tools: []v4.LanguageModelCallOptionsTools{{
						Type:        v4.LanguageModelCallOptionsToolsTypeFunction,
						Name:        "lookup_weather",
						Description: structure.Ptr("weather"),
						InputSchema: &v4.JSONSchema7{Type: json.RawMessage(`"object"`), Properties: json.RawMessage(`{}`)},
					}},
					ToolChoice: &v4.LanguageModelToolChoice{
						Type:     v4.LanguageModelToolChoiceTypeTool,
						ToolName: structure.Ptr("lookup_weather"),
					},
				},
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr("weather in Hangzhou")}}},
				}},
				Ext: &composite.RequestExt{
					ReasoningConfig: &ext.ReasoningConfig{
						Mode:         &mode,
						BudgetTokens: &budget,
						Effort:       &eff,
					},
				},
			},
		}
		wire, _, err := chatCodec.EncodeRequest(structure.Call{
			Endpoint:   docrules.DashScopeChat,
			Model:      "qwen-plus",
			WriteModel: true,
		}, req)
		require.NoError(t, err)
		require.Empty(t, docrules.CheckBody(docrules.DashScopeChat, "", wire.Header, wire.Body))
		require.True(t, gjson.GetBytes(wire.Body, "enable_thinking").Bool())
		require.EqualValues(t, 8192, gjson.GetBytes(wire.Body, "thinking_budget").Int())
		require.False(t, gjson.GetBytes(wire.Body, "reasoning_effort").Exists())
		require.EqualValues(t, 32768, gjson.GetBytes(wire.Body, "max_tokens").Int())
		require.Equal(t, "auto", gjson.GetBytes(wire.Body, "tool_choice").String())
	})

	t.Run("native generation request response and stream documented shapes", func(t *testing.T) {
		nativeCodec, err := eng.Codec("dashscope_generation")
		require.NoError(t, err)

		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "qwen-plus",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr("Who are you?")}}},
				}},
			},
		}
		wire, _, err := nativeCodec.EncodeRequest(structure.Call{
			Endpoint:  docrules.DashScopeNativeChat,
			Model:     "qwen-plus",
			Streaming: true,
		}, req)
		require.NoError(t, err)
		require.Empty(t, docrules.CheckBody(docrules.DashScopeNativeChat, "", wire.Header, wire.Body))
		require.Equal(t, "enable", wire.Header.Get("X-DashScope-SSE"))
		require.True(t, gjson.GetBytes(wire.Body, "parameters.incremental_output").Bool())

		imgReq := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "qwen3-vl-plus",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
						Type:      v4.LanguageModelMessageUserContentTypeFile,
						MediaType: structure.Ptr("image/png"),
						Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr("https://example.com/teapot.png")},
					}}},
				}},
			},
		}
		_, _, err = nativeCodec.EncodeRequest(structure.Call{Endpoint: docrules.DashScopeNativeChat, Model: "qwen-plus"}, imgReq)
		var ue *structure.UnsupportedError
		require.ErrorAs(t, err, &ue)
		mmWire, _, err := nativeCodec.EncodeRequest(structure.Call{Endpoint: docrules.DashScopeNativeMultimodal, Model: "qwen3-vl-plus"}, imgReq)
		require.NoError(t, err)
		require.Equal(t, "https://example.com/teapot.png", gjson.GetBytes(mmWire.Body, "input.messages.0.content.0.image").String())

		docResp := []byte(`{
			"status_code": 200,
			"request_id": "902fee3b-f7f0-9a8c-96a1-6b4ea25af114",
			"code": "",
			"message": "",
			"output": {
				"text": null,
				"finish_reason": null,
				"choices": [{
					"finish_reason": "stop",
					"message": {
						"role": "assistant",
						"content": "I am Qwen.",
						"reasoning_content": "Thinking step.",
						"tool_calls": null
					}
				}]
			},
			"usage": {
				"input_tokens": 100,
				"output_tokens": 25,
				"total_tokens": 125,
				"output_tokens_details": {"reasoning_tokens": 10},
				"prompt_tokens_details": {"cached_tokens": 40, "cache_creation_input_tokens": 20}
			}
		}`)
		res, _, err := nativeCodec.DecodeResponse(structure.Call{Endpoint: docrules.DashScopeNativeChat}, &structure.Wire{Body: docResp})
		require.NoError(t, err)
		require.Len(t, res.Language.Content, 2)
		require.Equal(t, "Thinking step.", *res.Language.Content[0].Text)
		require.Equal(t, "I am Qwen.", *res.Language.Content[1].Text)
		require.EqualValues(t, 40, *res.Language.Usage.InputTokens.CacheRead)
		require.EqualValues(t, 20, *res.Language.Usage.InputTokens.CacheWrite)
		require.EqualValues(t, 40, *res.Language.Usage.InputTokens.NoCache)
		require.EqualValues(t, 10, *res.Language.Usage.OutputTokens.Reasoning)

		dec, err := nativeCodec.NewStreamDecoder(structure.Call{Endpoint: docrules.DashScopeNativeChat, Streaming: true})
		require.NoError(t, err)
		evs1, err := dec.Decode(structure.Frame{Data: []byte(`{"request_id":"r1","output":{"choices":[{"finish_reason":null,"message":{"role":"assistant","reasoning_content":"let me check"}}]},"usage":{"input_tokens":10,"output_tokens":3}}`)})
		require.NoError(t, err)
		require.NotEmpty(t, evs1)
		evs2, err := dec.Decode(structure.Frame{Data: []byte(`{"request_id":"r1","output":{"choices":[{"finish_reason":null,"message":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":"{\"city\":"}}]}}]},"usage":{"input_tokens":10,"output_tokens":8}}`)})
		require.NoError(t, err)
		require.NotEmpty(t, evs2)
		evs3, err := dec.Decode(structure.Frame{Data: []byte(`{"request_id":"r1","output":{"choices":[{"finish_reason":"tool_calls","message":{"role":"assistant","tool_calls":[{"index":0,"id":"","type":"function","function":{"name":"","arguments":"\"Hangzhou\"}"}}]}}]},"usage":{"input_tokens":10,"output_tokens":12}}`)})
		require.NoError(t, err)
		var sawToolCall, sawFinish bool
		for _, ev := range evs3 {
			if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
				sawToolCall = true
				require.Equal(t, "call_1", *ev.ToolCallID)
				require.Equal(t, "get_weather", *ev.ToolName)
				require.Equal(t, `{"city":"Hangzhou"}`, *ev.Input)
			}
			if ev.Type == v4.LanguageModelStreamPartTypeFinish {
				sawFinish = true
				require.Equal(t, v4.LanguageModelFinishReasonUnifiedToolCalls, ev.FinishReason.Unified)
			}
		}
		require.True(t, sawToolCall)
		require.True(t, sawFinish)
	})

	t.Run("compatible embedding enforces 10-item limit omits user and omits base64 on upstream wire", func(t *testing.T) {
		ep, err := retrieval.ForEndpoint("dashscope.embedding.create~compatible")
		require.NoError(t, err)
		require.Equal(t, 10, ep.MaxInputsPerCall("text-embedding-v4"))
		body, err := ep.EncodeEmbedding(&retrieval.EmbeddingRequest{
			Model:        "text-embedding-v4",
			Inputs:       retrieval.TextEmbeddingInputs("porcelain teapot"),
			WireEncoding: retrieval.WireBase64,
			User:         "user-123",
		}, &structure.Exchange{})
		require.NoError(t, err)
		require.False(t, gjson.GetBytes(body, "encoding_format").Exists())
		require.False(t, gjson.GetBytes(body, "user").Exists())
	})
}

func TestArkWireLimitsAndStreams(t *testing.T) {
	eng := convert.NewDefault()

	t.Run("ark responses thinking disabled caching exclusivity and flex store=false", func(t *testing.T) {
		respCodec, err := eng.Codec("openai_responses")
		require.NoError(t, err)

		eff := v4.LanguageModelCallOptionsReasoningNone
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "doubao-seed-2-0-pro-260215",
			Language: &composite.LanguageRequest{
				LanguageModelCallOptions: v4.LanguageModelCallOptions{
					Reasoning: &eff,
					ProviderOptions: map[string]json.RawMessage{
						"openai":    json.RawMessage(`{"instructions":"Be concise.","serviceTier":"flex","store":true}`),
						"bytedance": json.RawMessage(`{"caching":{"type":"enabled","prefix":true}}`),
					},
				},
				Prompt: []composite.Message{
					{Role: v4.LanguageModelMessageRoleSystem, System: "Be concise."},
					{Role: v4.LanguageModelMessageRoleUser, User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr("Hello")}}}},
				},
			},
		}
		wire, _, err := respCodec.EncodeRequest(structure.Call{
			Endpoint:   docrules.ArkResponses,
			Model:      "doubao-seed-2-0-pro-260215",
			Streaming:  true,
			WriteModel: true,
		}, req)
		require.NoError(t, err)
		require.Empty(t, docrules.CheckBody(docrules.ArkResponses, "", wire.Header, wire.Body))
		require.Equal(t, "disabled", gjson.GetBytes(wire.Body, "thinking.type").String())
		require.False(t, gjson.GetBytes(wire.Body, "reasoning").Exists())
		require.False(t, gjson.GetBytes(wire.Body, "caching").Exists(), "caching must be omitted when instructions are present")
		require.False(t, gjson.GetBytes(wire.Body, "store").Bool(), "service_tier=flex requires store=false")

		req.Language.ProviderOptions["openai"] = json.RawMessage(`{"serviceTier":"flex","store":true}`)
		wire2, _, err := respCodec.EncodeRequest(structure.Call{
			Endpoint:   docrules.ArkResponses,
			Model:      "doubao-seed-2-0-pro-260215",
			Streaming:  true,
			WriteModel: true,
		}, req)
		require.NoError(t, err)
		require.Empty(t, docrules.CheckBody(docrules.ArkResponses, "", wire2.Header, wire2.Body))
		require.Equal(t, "enabled", gjson.GetBytes(wire2.Body, "caching.type").String())
		require.False(t, gjson.GetBytes(wire2.Body, "caching.prefix").Bool())
	})

	t.Run("ark responses stream decodes reasoning_raw_text.delta and consumes trailing DONE", func(t *testing.T) {
		respCodec, err := eng.Codec("openai_responses")
		require.NoError(t, err)
		dec, err := respCodec.NewStreamDecoder(structure.Call{Endpoint: docrules.ArkResponses, Streaming: true})
		require.NoError(t, err)

		frames := []structure.Frame{
			{Event: "response.created", Data: []byte(`{"type":"response.created","sequence_number":0,"response":{"id":"resp_ark_1","model":"doubao-seed-2-0-pro-260215","created_at":1760000000,"status":"in_progress","output":[]}}`)},
			{Event: "response.reasoning_raw_text.delta", Data: []byte(`{"type":"response.reasoning_raw_text.delta","sequence_number":1,"item_id":"rs_1","output_index":0,"summary_index":0,"delta":"raw step 1"}`)},
			{Event: "response.output_text.delta", Data: []byte(`{"type":"response.output_text.delta","sequence_number":2,"item_id":"msg_1","output_index":1,"content_index":0,"delta":"answer"}`)},
			{Event: "response.completed", Data: []byte(`{"type":"response.completed","sequence_number":3,"response":{"id":"resp_ark_1","status":"completed","output":[{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"raw step 1"}]},{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"answer"}]}],"usage":{"input_tokens":12,"output_tokens":8,"total_tokens":20,"output_tokens_details":{"reasoning_tokens":4}}}}`)},
			{Data: []byte("[DONE]")},
		}
		var gotReasoning, gotText, gotFinish bool
		for _, f := range frames {
			evs, err := dec.Decode(f)
			require.NoError(t, err)
			for _, ev := range evs {
				switch ev.Type {
				case v4.LanguageModelStreamPartTypeReasoningDelta:
					gotReasoning = true
					require.Equal(t, "raw step 1", *ev.Delta)
				case v4.LanguageModelStreamPartTypeTextDelta:
					gotText = true
					require.Equal(t, "answer", *ev.Delta)
				case v4.LanguageModelStreamPartTypeFinish:
					gotFinish = true
				}
			}
		}
		tail, err := dec.Close()
		require.NoError(t, err)
		for _, ev := range tail {
			if ev.Type == v4.LanguageModelStreamPartTypeFinish {
				gotFinish = true
			}
		}
		require.True(t, gotReasoning)
		require.True(t, gotText)
		require.True(t, gotFinish)
	})

	t.Run("ark and dashscope anthropic messages omitark budget and accept empty thinking signature", func(t *testing.T) {
		msgCodec, err := eng.Codec("anthropic_messages")
		require.NoError(t, err)

		budget := int64(2048)
		mode := "enabled"
		maxOut := int64(4096)
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "doubao-seed-2-0-pro-260215",
			Language: &composite.LanguageRequest{
				LanguageModelCallOptions: v4.LanguageModelCallOptions{MaxOutputTokens: &maxOut},
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr("hi")}}},
				}},
				Ext: &composite.RequestExt{ReasoningConfig: &ext.ReasoningConfig{Mode: &mode, BudgetTokens: &budget}},
			},
		}
		wire, _, err := msgCodec.EncodeRequest(structure.Call{Endpoint: docrules.ArkMessages, Model: "doubao-seed-2-0-pro-260215", WriteModel: true}, req)
		require.NoError(t, err)
		require.Empty(t, docrules.CheckBody(docrules.ArkMessages, "", wire.Header, wire.Body))
		require.Equal(t, "enabled", gjson.GetBytes(wire.Body, "thinking.type").String())
		require.False(t, gjson.GetBytes(wire.Body, "thinking.budget_tokens").Exists())

		dsResp := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"qwen3.7-plus","content":[{"type":"thinking","thinking":"analyzing...","signature":""},{"type":"text","text":"Hello!"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":22,"output_tokens":50,"cache_creation_input_tokens":0,"cache_read_input_tokens":10}}`)
		decoded, _, err := msgCodec.DecodeResponse(structure.Call{Endpoint: docrules.DashScopeMessages}, &structure.Wire{Body: dsResp})
		require.NoError(t, err)
		require.Len(t, decoded.Language.Content, 2)
		require.Equal(t, "analyzing...", *decoded.Language.Content[0].Text)
		require.Equal(t, "Hello!", *decoded.Language.Content[1].Text)
	})
}

func TestTencentHunyuanTC3AndTokenHub(t *testing.T) {
	eng := convert.NewDefault()

	t.Run("tc3 signer sets X-TC-Action ChatCompletions X-TC-Version 2023-09-01 and signs hunyuan scope", func(t *testing.T) {
		ep := catalog.MustEndpoint(docrules.HunyuanTC3Chat)
		require.True(t, catalog.SignsRequest(ep.Credential))
		hdr := http.Header{"Content-Type": []string{"application/json"}}
		body := strings.NewReader(`{"Model":"hunyuan-turbos-latest","Messages":[{"Role":"user","Content":"你好"}]}`)
		err := catalog.SignTC3(ep, "AKIDexample:SKexample", http.MethodPost, "https://hunyuan.tencentcloudapi.com/", hdr, body, time.Unix(1760000000, 0).UTC())
		require.NoError(t, err)
		require.Equal(t, "ChatCompletions", hdr.Get("X-TC-Action"))
		require.Equal(t, "2023-09-01", hdr.Get("X-TC-Version"))
		require.Contains(t, hdr.Get("Authorization"), "TC3-HMAC-SHA256 Credential=AKIDexample/2025-10-09/hunyuan/tc3_request")
	})

	t.Run("hunyuan tc3 codec encodes stringified tool parameters CustomTool and decodes Response envelope and bare SSE", func(t *testing.T) {
		tc3Codec, err := eng.Codec("hunyuan_chat")
		require.NoError(t, err)

		seed := int64(99999)
		maxOut := int64(1024)
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "hunyuan-turbos-latest",
			Language: &composite.LanguageRequest{
				LanguageModelCallOptions: v4.LanguageModelCallOptions{
					Seed:            &seed,
					MaxOutputTokens: &maxOut,
					Tools: []v4.LanguageModelCallOptionsTools{{
						Type:        v4.LanguageModelCallOptionsToolsTypeFunction,
						Name:        "get_weather",
						Description: structure.Ptr("weather"),
						InputSchema: &v4.JSONSchema7{Type: json.RawMessage(`"object"`), Properties: json.RawMessage(`{"city":{"type":"string"}}`)},
					}},
					ToolChoice: &v4.LanguageModelToolChoice{
						Type:     v4.LanguageModelToolChoiceTypeTool,
						ToolName: structure.Ptr("get_weather"),
					},
				},
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr("深圳天气")}}},
				}},
			},
		}
		wire, _, err := tc3Codec.EncodeRequest(structure.Call{
			Endpoint:  docrules.HunyuanTC3Chat,
			Model:     "hunyuan-turbos-latest",
			Streaming: true,
		}, req)
		require.NoError(t, err)
		require.Empty(t, docrules.CheckBody(docrules.HunyuanTC3Chat, "", wire.Header, wire.Body))
		require.True(t, gjson.GetBytes(wire.Body, "Stream").Bool())
		require.Equal(t, gjson.String, gjson.GetBytes(wire.Body, "Tools.0.Function.Parameters").Type)
		require.Equal(t, "custom", gjson.GetBytes(wire.Body, "ToolChoice").String())
		require.Equal(t, "get_weather", gjson.GetBytes(wire.Body, "CustomTool.Function.Name").String())
		require.False(t, gjson.GetBytes(wire.Body, "MaxTokens").Exists())

		respRaw := []byte(`{"Response":{"Id":"hy-1","RequestId":"req-1","Choices":[{"Index":0,"FinishReason":"sensitive","Message":{"Role":"assistant","Content":"filtered","ReasoningContent":"chain"}}],"Usage":{"PromptTokens":20,"CompletionTokens":5,"TotalTokens":25,"PromptTokensDetails":{"CachedTokens":"8"}}}}`)
		decoded, _, err := tc3Codec.DecodeResponse(structure.Call{Endpoint: docrules.HunyuanTC3Chat}, &structure.Wire{Body: respRaw})
		require.NoError(t, err)
		require.Equal(t, v4.LanguageModelFinishReasonUnifiedContentFilter, decoded.Language.FinishReason.Unified)
		require.EqualValues(t, 8, *decoded.Language.Usage.InputTokens.CacheRead)
		require.EqualValues(t, 12, *decoded.Language.Usage.InputTokens.NoCache)

		_, _, err = tc3Codec.DecodeResponse(structure.Call{Endpoint: docrules.HunyuanTC3Chat}, &structure.Wire{Body: []byte(`{"Response":{"Error":{"Code":"InvalidParameterValue","Message":"Temperature must be 2 or less"},"RequestId":"req-err"}}`)})
		require.Error(t, err)

		dec, err := tc3Codec.NewStreamDecoder(structure.Call{Endpoint: docrules.HunyuanTC3Chat, Streaming: true})
		require.NoError(t, err)
		_, err = dec.Decode(structure.Frame{Data: []byte(`{"Id":"s1","Choices":[{"FinishReason":"","Delta":{"Role":"assistant","Content":"","ToolCalls":[{"Id":"call_tc3_1","Type":"function","Function":{"Name":"get_weather","Arguments":"{\"city\":"}}]}}],"Usage":{"PromptTokens":10,"CompletionTokens":2,"TotalTokens":12}}`)})
		require.NoError(t, err)
		evs, err := dec.Decode(structure.Frame{Data: []byte(`{"Id":"s1","Choices":[{"FinishReason":"tool_calls","Delta":{"Role":"assistant","Content":"","ToolCalls":[{"Id":"call_tc3_1","Type":"function","Function":{"Name":"","Arguments":"\"Shenzhen\"}"}}]}}],"Usage":{"PromptTokens":10,"CompletionTokens":5,"TotalTokens":15}}`)})
		require.NoError(t, err)
		var gotCall bool
		for _, ev := range evs {
			if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
				gotCall = true
				require.Equal(t, "call_tc3_1", *ev.ToolCallID)
				require.Equal(t, "get_weather", *ev.ToolName)
				require.Equal(t, `{"city":"Shenzhen"}`, *ev.Input)
			}
		}
		require.True(t, gotCall)
	})

	t.Run("tokenhub embedding omits custom dimensions and base64 wire format", func(t *testing.T) {
		ep, err := retrieval.ForEndpoint("tokenhub.embedding.create")
		require.NoError(t, err)
		require.Equal(t, 128, ep.MaxInputsPerCall("kinfra-text-embedding-0.6b"))
		dims := 512
		body, err := ep.EncodeEmbedding(&retrieval.EmbeddingRequest{
			Model:        "kinfra-text-embedding-0.6b",
			Inputs:       retrieval.TextEmbeddingInputs("hello tokenhub"),
			Dimensions:   &dims,
			WireEncoding: retrieval.WireBase64,
		}, &structure.Exchange{})
		require.NoError(t, err)
		require.False(t, gjson.GetBytes(body, "dimensions").Exists())
		require.False(t, gjson.GetBytes(body, "encoding_format").Exists())
	})
}

func TestDomesticAggregatorsCodecsAndProperties(t *testing.T) {
	eng := convert.NewDefault()

	t.Run("siliconflow and infiniai finish_reason eos and sensitive plus thinking_budget clamp", func(t *testing.T) {
		chatCodec, err := eng.Codec("openai_chat")
		require.NoError(t, err)

		budget := int64(32)
		mode := "enabled"
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "Qwen/Qwen3-8B",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr("hi")}}},
				}},
				Ext: &composite.RequestExt{ReasoningConfig: &ext.ReasoningConfig{Mode: &mode, BudgetTokens: &budget}},
			},
		}
		wire, _, err := chatCodec.EncodeRequest(structure.Call{Endpoint: docrules.SiliconFlowChat, Model: "Qwen/Qwen3-8B", WriteModel: true}, req)
		require.NoError(t, err)
		require.Empty(t, docrules.CheckBody(docrules.SiliconFlowChat, "", wire.Header, wire.Body))
		require.EqualValues(t, 128, gjson.GetBytes(wire.Body, "thinking_budget").Int())

		eosResp, _, err := chatCodec.DecodeResponse(structure.Call{Endpoint: docrules.SiliconFlowChat}, &structure.Wire{
			Body: []byte(`{"id":"sf-1","object":"chat.completion","created":1760000000,"model":"Qwen/Qwen3-8B","choices":[{"index":0,"message":{"role":"assistant","content":"done"},"finish_reason":"eos"}],"usage":{"prompt_tokens":15,"completion_tokens":25,"total_tokens":40}}`),
		})
		require.NoError(t, err)
		require.Equal(t, v4.LanguageModelFinishReasonUnifiedStop, eosResp.Language.FinishReason.Unified)

		sensResp, _, err := chatCodec.DecodeResponse(structure.Call{Endpoint: docrules.InfiniAIChat}, &structure.Wire{
			Body: []byte(`{"id":"inf-1","object":"chat.completion","created":1760000000,"model":"qwen3-8b","blocked":true,"choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"sensitive"}],"usage":{"prompt_tokens":10,"completion_tokens":1,"total_tokens":11}}`),
		})
		require.NoError(t, err)
		require.Equal(t, v4.LanguageModelFinishReasonUnifiedContentFilter, sensResp.Language.FinishReason.Unified)

		_, _, err = chatCodec.DecodeResponse(structure.Call{Endpoint: docrules.ModelScopeChat}, &structure.Wire{
			Body: []byte(`{"object":"","created":0,"choices":null}`),
		})
		require.Error(t, err)
	})

	t.Run("siliconflow messages strips placeholder thinking signature before forwarding to anthropic", func(t *testing.T) {
		msgCodec, err := eng.Codec("anthropic_messages")
		require.NoError(t, err)

		sfResp := []byte(`{"id":"msg_sf","type":"message","role":"assistant","model":"Qwen/Qwen3-8B","content":[{"type":"thinking","thinking":"step 1","signature":"signature_placeholder"},{"type":"text","text":"answer"}],"stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":20}}`)
		decoded, _, err := msgCodec.DecodeResponse(structure.Call{Endpoint: docrules.SiliconFlowMessages}, &structure.Wire{Body: sfResp})
		require.NoError(t, err)
		require.Empty(t, decoded.Language.Content[0].ProviderMetadata, "placeholder signature from SiliconFlow must not be stored as Anthropic signature")
	})

	t.Run("siliconflow and infiniai rerank index ordering usage variants and relavance_score typo", func(t *testing.T) {
		sfEp, err := retrieval.ForEndpoint("siliconflow.rerank.create")
		require.NoError(t, err)
		r1, err := sfEp.DecodeResponse([]byte(`{"id":"r1","results":[{"index":2,"relevance_score":0.95,"document":{"text":"c"}},{"index":0,"relevance_score":0.40,"document":{"text":"a"}}],"meta":{"tokens":{"input_tokens":150,"output_tokens":10}}}`))
		require.NoError(t, err)
		require.Equal(t, 2, r1.Rerank.Results[0].Index)
		require.EqualValues(t, 150, r1.Usage.InputTokens)
		r2, err := sfEp.DecodeResponse([]byte(`{"id":"r2","results":[{"index":1,"relevance_score":0.80}],"tokens":{"input_tokens":88,"output_tokens":0}}`))
		require.NoError(t, err)
		require.EqualValues(t, 88, r2.Usage.InputTokens)

		infEp, err := retrieval.ForEndpoint("infiniai.rerank.create")
		require.NoError(t, err)
		r3, err := infEp.DecodeResponse([]byte(`{"model":"bge-reranker-v2-m3","results":[{"index":1,"relavance_score":0.99}],"usage":{"prompt_tokens":33,"total_tokens":33}}`))
		require.NoError(t, err)
		require.InDelta(t, 0.99, r3.Rerank.Results[0].Score, 1e-9)
		require.EqualValues(t, 33, r3.Usage.InputTokens)

		infEmb, err := retrieval.ForEndpoint("infiniai.embedding.create")
		require.NoError(t, err)
		dim := 1024
		embBody, err := infEmb.EncodeEmbedding(&retrieval.EmbeddingRequest{
			Model:        "bge-m3",
			Inputs:       retrieval.TextEmbeddingInputs("hello"),
			Dimensions:   &dim,
			WireEncoding: retrieval.WireBase64,
		}, &structure.Exchange{})
		require.NoError(t, err)
		require.False(t, gjson.GetBytes(embBody, "dimensions").Exists())
		require.False(t, gjson.GetBytes(embBody, "encoding_format").Exists())
	})

	t.Run("siliconflow image rejects n>1 never writes batch_size and sets watermark header", func(t *testing.T) {
		imgEp, err := imaging.ForEndpoint("siliconflow.image.generate")
		require.NoError(t, err)
		n2 := 2
		_, err = imgEp.EncodeRequest(&imaging.Request{
			Model: "Kwai-Kolors/Kolors",
			Image: &imaging.Params{Prompt: "teapot", N: &n2},
		}, &structure.Exchange{})
		require.Error(t, err)

		wm := false
		wire, err := imgEp.EncodeRequest(&imaging.Request{
			Model: "Kwai-Kolors/Kolors",
			Image: &imaging.Params{Prompt: "teapot", Size: "1024x1024", Watermark: &wm},
		}, &structure.Exchange{})
		require.NoError(t, err)
		require.False(t, gjson.GetBytes(wire.Body, "batch_size").Exists())
		require.Equal(t, "1024x1024", gjson.GetBytes(wire.Body, "image_size").String())
		require.Equal(t, "0", wire.Header.Get("X-Enable-Watermark"))
	})

	t.Run("siliconflow speech maps voice prefix and transcription decodes text", func(t *testing.T) {
		spCodec, err := eng.Codec("siliconflow_speech")
		require.NoError(t, err)
		spReq := &composite.Request{
			Kind:   composite.KindSpeech,
			Model:  "FunAudioLLM/CosyVoice2-0.5B",
			Speech: &composite.SpeechRequest{SpeechModelCallOptions: v4.SpeechModelCallOptions{Text: "hello world", Voice: structure.Ptr("alex"), OutputFormat: structure.Ptr("aac")}},
		}
		spWire, _, err := spCodec.EncodeRequest(structure.Call{Endpoint: "siliconflow.audio.speech", Model: "FunAudioLLM/CosyVoice2-0.5B", WriteModel: true}, spReq)
		require.NoError(t, err)
		require.Equal(t, "FunAudioLLM/CosyVoice2-0.5B:alex", gjson.GetBytes(spWire.Body, "voice").String())
		require.Equal(t, "pcm", gjson.GetBytes(spWire.Body, "response_format").String(), "unsupported aac requests pcm for gateway transcoding")

		trCodec, err := eng.Codec("siliconflow_transcription")
		require.NoError(t, err)
		trRes, _, err := trCodec.DecodeResponse(structure.Call{Endpoint: "siliconflow.audio.transcribe"}, &structure.Wire{Body: []byte(`{"text":"你好世界"}`)})
		require.NoError(t, err)
		require.Equal(t, "你好世界", trRes.Transcription.Text)
	})
}
