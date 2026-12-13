// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/clientrules"
	openaichat "github.com/CCH-HQ/llm-routing-core/convert/openai_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
)

func TestAzureContentSafetyRuneLimit(t *testing.T) {
	t.Parallel()
	eng := convert.NewDefault()
	oaiMod, err := eng.Codec("openai_moderation")
	require.NoError(t, err)
	azMod, err := eng.Codec("azure_content_safety")
	require.NoError(t, err)

	// 9,000 non-BMP emoji = 9,000 Unicode code points (18,000 UTF-16 units) -> accepted (MOD-079).
	astral9k := strings.Repeat("🚀", 9000)
	raw9k, err := json.Marshal(map[string]string{"input": astral9k})
	require.NoError(t, err)
	req9k, _, err := oaiMod.DecodeRequest(structure.Call{Model: "omni-moderation-latest", Endpoint: "openai.moderation.create"}, &structure.Wire{Body: raw9k})
	require.NoError(t, err)
	wire9k, _, err := azMod.EncodeRequest(structure.Call{Model: "azure-cs", Endpoint: "azure_content_safety.moderation.create", ClientCodec: "openai_moderation"}, req9k)
	require.NoError(t, err)
	require.Equal(t, astral9k, gjson.GetBytes(wire9k.Body, "text").String())

	// 10,001 runes -> rejected with *structure.UnsupportedError.
	astralOver := strings.Repeat("🚀", 10001)
	rawOver, err := json.Marshal(map[string]string{"input": astralOver})
	require.NoError(t, err)
	reqOver, _, err := oaiMod.DecodeRequest(structure.Call{Model: "omni-moderation-latest", Endpoint: "openai.moderation.create"}, &structure.Wire{Body: rawOver})
	require.NoError(t, err)
	_, _, err = azMod.EncodeRequest(structure.Call{Model: "azure-cs", Endpoint: "azure_content_safety.moderation.create", ClientCodec: "openai_moderation"}, reqOver)
	var u *structure.UnsupportedError
	require.ErrorAs(t, err, &u)
	require.Equal(t, "text", u.Field)
}

func TestDiscoveryEngineRerankPreservesRecordIDs(t *testing.T) {
	t.Parallel()
	eng := convert.NewDefault()
	rankCodec, err := eng.Codec("google_rank")
	require.NoError(t, err)

	inBody := []byte(`{
		"model":"semantic-ranker-default@latest",
		"query":"quantum error correction",
		"records":[
			{"id":"doc-alpha","content":"classical reed-solomon"},
			{"id":"doc-beta","content":"surface code logical qubits"}
		],
		"topN":2
	}`)
	compReq, _, err := rankCodec.DecodeRequest(structure.Call{Model: "semantic-ranker-default@latest", Endpoint: "google.rerank.create~discovery_engine"}, &structure.Wire{Body: inBody})
	require.NoError(t, err)
	reqPayload, err := compReq.MarshalPayload()
	require.NoError(t, err)

	outWire, _, err := rankCodec.EncodeRequest(structure.Call{Model: "semantic-ranker-default@latest", Endpoint: "google.rerank.create~discovery_engine"}, compReq)
	require.NoError(t, err)
	require.Equal(t, "doc-alpha", gjson.GetBytes(outWire.Body, "records.0.id").String())
	require.Equal(t, "doc-beta", gjson.GetBytes(outWire.Body, "records.1.id").String())

	upstreamBody := []byte(`{"records":[{"id":"doc-beta","score":0.95,"content":"surface code logical qubits"},{"id":"doc-alpha","score":0.12,"content":"classical reed-solomon"}]}`)
	compResp, _, err := rankCodec.DecodeResponse(structure.Call{
		Model:            "semantic-ranker-default@latest",
		Endpoint:         "google.rerank.create~discovery_engine",
		CanonicalRequest: reqPayload,
	}, &structure.Wire{Body: upstreamBody})
	require.NoError(t, err)
	require.Len(t, compResp.Reranking.Ranking, 2)
	require.Equal(t, int64(1), compResp.Reranking.Ranking[0].Index)
	require.Equal(t, int64(0), compResp.Reranking.Ranking[1].Index)

	clientWire, _, err := rankCodec.EncodeResponse(structure.Call{
		Model:            "semantic-ranker-default@latest",
		Endpoint:         "google.rerank.create~discovery_engine",
		CanonicalRequest: reqPayload,
	}, compResp)
	require.NoError(t, err)
	require.Equal(t, "doc-beta", gjson.GetBytes(clientWire.Body, "records.0.id").String())
	require.Equal(t, "doc-alpha", gjson.GetBytes(clientWire.Body, "records.1.id").String())

	// Verify runtime embedrerank parity.
	rtEp, err := embedrerank.ForEndpoint("google.rerank.create~discovery_engine")
	require.NoError(t, err)
	rtReq := &canonical.Request{}
	require.NoError(t, rtEp.DecodeRequest(inBody, rtReq))
	require.Equal(t, []string{"doc-alpha", "doc-beta"}, rtReq.Rerank.RecordIDs)
	rtResp, err := rtEp.DecodeResponse(upstreamBody)
	require.NoError(t, err)
	embedrerank.ResolveRerankRecordIDs(rtReq.Rerank.RecordIDs, rtResp.Rerank)
	require.Equal(t, 1, rtResp.Rerank.Results[0].Index)
	rtClientBytes, err := rtEp.EncodeResponse(rtResp)
	require.NoError(t, err)
	require.Equal(t, "doc-beta", gjson.GetBytes(rtClientBytes, "records.0.id").String())
}

func TestConverseToolStatusGatingAndSanitizedToolNameRestoration(t *testing.T) {
	t.Parallel()
	eng := convert.NewDefault()
	oaiChat, err := eng.Codec("openai_chat")
	require.NoError(t, err)
	converse, err := eng.Codec("bedrock_converse")
	require.NoError(t, err)
	mistral, err := eng.Codec("mistral_chat")
	require.NoError(t, err)

	// 1. CONV-982: Converse toolResult.status emitted for Claude/Nova, omitted for Llama.
	anth, err := eng.Codec("anthropic_messages")
	require.NoError(t, err)
	errToolReq, _, err := anth.DecodeRequest(structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.conversation.anthropic_messages.create"}, &structure.Wire{Body: []byte(`{
		"model":"claude-sonnet-4-5","max_tokens":128,
		"messages":[
			{"role":"user","content":"run"},
			{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"lookup","input":{"q":"x"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","is_error":true,"content":"boom"}]}
		]
	}`)})
	require.NoError(t, err)

	claudeWire, _, err := converse.EncodeRequest(structure.Call{Model: "us.anthropic.claude-sonnet-4-5-20250929-v1:0", Endpoint: "amazon_bedrock.conversation.converse.create"}, errToolReq)
	require.NoError(t, err)
	require.Equal(t, "error", gjson.GetBytes(claudeWire.Body, "messages.2.content.0.toolResult.status").String())

	llamaWire, _, err := converse.EncodeRequest(structure.Call{Model: "meta.llama3-3-70b-instruct-v1:0", Endpoint: "amazon_bedrock.conversation.converse.create"}, errToolReq)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(llamaWire.Body, "messages.2.content.0.toolResult.status").Exists())

	// 2. CLI-071,106,297,315,441: MCP & >64-char tool names restored on Converse & Mistral responses/streams.
	longTool := "codex_namespace_very_long_tool_identifier_exceeding_sixty_four_characters_limit_v2"
	mcpTool := "mcp.github:search_issues"
	reqWithTools, _, err := oaiChat.DecodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.chat_completions.create"}, &structure.Wire{Body: []byte(`{
		"model":"gpt-4o",
		"messages":[{"role":"user","content":"search"}],
		"tools":[
			{"type":"function","function":{"name":"` + mcpTool + `","parameters":{"type":"object","properties":{}}}},
			{"type":"function","function":{"name":"` + longTool + `","parameters":{"type":"object","properties":{}}}}
		]
	}`)})
	require.NoError(t, err)
	canonPayload, err := reqWithTools.MarshalPayload()
	require.NoError(t, err)

	convEncoded, _, err := converse.EncodeRequest(structure.Call{Model: "us.anthropic.claude-sonnet-4-5-20250929-v1:0", Endpoint: "amazon_bedrock.conversation.converse.create"}, reqWithTools)
	require.NoError(t, err)
	sanMCP := gjson.GetBytes(convEncoded.Body, "toolConfig.tools.0.toolSpec.name").String()
	sanLong := gjson.GetBytes(convEncoded.Body, "toolConfig.tools.1.toolSpec.name").String()
	require.NotEqual(t, mcpTool, sanMCP)
	require.LessOrEqual(t, len(sanLong), 64)

	convResp, _, err := converse.DecodeResponse(structure.Call{
		Model:            "us.anthropic.claude-sonnet-4-5-20250929-v1:0",
		Endpoint:         "amazon_bedrock.conversation.converse.create",
		CanonicalRequest: canonPayload,
	}, &structure.Wire{Body: []byte(`{
		"output":{"message":{"role":"assistant","content":[
			{"toolUse":{"toolUseId":"t1","name":"` + sanMCP + `","input":{"q":"bug"}}},
			{"toolUse":{"toolUseId":"t2","name":"` + sanLong + `","input":{}}}
		]}},
		"stopReason":"tool_use",
		"usage":{"inputTokens":10,"outputTokens":5,"totalTokens":15}
	}`)})
	require.NoError(t, err)
	require.Equal(t, mcpTool, *convResp.Language.Content[0].ToolName)
	require.Equal(t, longTool, *convResp.Language.Content[1].ToolName)

	// Mistral stream decode restoration + downstream preservation.
	misEncoded, _, err := mistral.EncodeRequest(structure.Call{Model: "mistral-large-latest", Endpoint: "mistral.conversation.chat_completions.create"}, reqWithTools)
	require.NoError(t, err)
	misSanMCP := gjson.GetBytes(misEncoded.Body, "tools.0.function.name").String()
	misDec, err := mistral.NewStreamDecoder(structure.Call{
		Model:            "mistral-large-latest",
		Endpoint:         "mistral.conversation.chat_completions.create",
		Streaming:        true,
		CanonicalRequest: canonPayload,
	})
	require.NoError(t, err)
	evs, err := misDec.Decode(structure.Frame{Data: []byte(`{"id":"cmpl-1","model":"mistral-large-latest","choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"AbCdEf123","type":"function","function":{"name":"` + misSanMCP + `","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`)})
	require.NoError(t, err)
	tail, err := misDec.Close()
	require.NoError(t, err)
	evs = append(evs, tail...)
	var restoredStreamNames []string
	for _, ev := range evs {
		if ev.Type == v4.LanguageModelStreamPartTypeToolCall && ev.ToolName != nil {
			restoredStreamNames = append(restoredStreamNames, *ev.ToolName)
		}
	}
	require.Equal(t, []string{mcpTool}, restoredStreamNames)
}

func TestCloudChatResponsesVertexAndQianfan(t *testing.T) {
	t.Parallel()
	eng := convert.NewDefault()
	oaiChat, err := eng.Codec("openai_chat")
	require.NoError(t, err)
	oaiResp, err := eng.Codec("openai_responses")
	require.NoError(t, err)
	gcCodec, err := eng.Codec("google_generate_content")
	require.NoError(t, err)

	// 1. Azure Chat streaming preserves prompt_filter_results & content_filter_results (CONV-1122).
	azDec, err := oaiChat.NewStreamDecoder(structure.Call{Model: "gpt-4o", Streaming: true, Endpoint: "azure.conversation.chat_completions.create"})
	require.NoError(t, err)
	azEnc, err := oaiChat.NewStreamEncoder(structure.Call{Model: "gpt-4o", Streaming: true, Endpoint: "azure.conversation.chat_completions.create"})
	require.NoError(t, err)
	var azOut []string
	for _, frame := range []string{
		`{"choices":[],"prompt_filter_results":[{"prompt_index":0,"content_filter_results":{"hate":{"filtered":false,"severity":"safe"}}}]}`,
		`{"id":"chatcmpl-az","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"hi"},"finish_reason":null}]}`,
		`{"id":"chatcmpl-az","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop","content_filter_results":{"violence":{"filtered":false,"severity":"safe"}}}]}`,
		`[DONE]`,
	} {
		evs, decErr := azDec.Decode(structure.Frame{Data: []byte(frame)})
		require.NoError(t, decErr)
		for _, ev := range evs {
			fs, encErr := azEnc.Encode(ev)
			require.NoError(t, encErr)
			for _, f := range fs {
				azOut = append(azOut, string(f.Data))
			}
		}
	}
	closeEvs, err := azDec.Close()
	require.NoError(t, err)
	for _, ev := range closeEvs {
		fs, encErr := azEnc.Encode(ev)
		require.NoError(t, encErr)
		for _, f := range fs {
			azOut = append(azOut, string(f.Data))
		}
	}
	joinedAz := strings.Join(azOut, "\n")
	require.Contains(t, joinedAz, `"prompt_filter_results"`)
	require.Contains(t, joinedAz, `"content_filter_results"`)

	// 2. Azure Responses strips stream_options.include_usage & preserves content_filters[]; Bedrock Runtime rejects background=true.
	baseRespReq, _, err := oaiResp.DecodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.responses.create"}, &structure.Wire{Body: []byte(`{
		"model":"gpt-4o","stream":true,"stream_options":{"include_usage":true},"input":"hello"
	}`)})
	require.NoError(t, err)
	azRespWire, _, err := oaiResp.EncodeRequest(structure.Call{Model: "gpt-4o", Streaming: true, Endpoint: "azure.conversation.responses.create"}, baseRespReq)
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(azRespWire.Body, "stream_options").Exists(), string(azRespWire.Body))

	azDecodedResp, _, err := oaiResp.DecodeResponse(structure.Call{Model: "gpt-4o", Endpoint: "azure.conversation.responses.create"}, &structure.Wire{Body: []byte(`{
		"id":"resp_az1","object":"response","created_at":1700000000,"model":"gpt-4o","status":"completed",
		"output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok","annotations":[]}]}],
		"content_filters":[{"blocked":false,"source_type":"prompt"}],
		"usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}
	}`)})
	require.NoError(t, err)
	azEncodedResp, _, err := oaiResp.EncodeResponse(structure.Call{Model: "gpt-4o", Endpoint: "azure.conversation.responses.create"}, azDecodedResp)
	require.NoError(t, err)
	require.True(t, gjson.GetBytes(azEncodedResp.Body, "content_filters").IsArray())

	bgRespReq, _, err := oaiResp.DecodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.responses.create"}, &structure.Wire{Body: []byte(`{
		"model":"gpt-4o","background":true,"input":"hello"
	}`)})
	require.NoError(t, err)
	_, _, err = oaiResp.EncodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "amazon_bedrock.conversation.responses.create"}, bgRespReq)
	var unsupported *structure.UnsupportedError
	require.True(t, errors.As(err, &unsupported) && unsupported.Field == "background")

	// 3. azure_inference finish reasons & FitsEndpoint.
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedStop, openaichat.MapFinishReason("stopped"))
	require.Equal(t, v4.LanguageModelFinishReasonUnifiedLength, openaichat.MapFinishReason("token_limit"))
	require.False(t, openaichat.FitsEndpoint("azure_inference.conversation.chat_completions.create", []byte(`{"model":"Phi-4","stop":"\n","messages":[{"role":"user","content":"hi"}]}`)))

	// 4. Vertex <-> Gemini citationMetadata & MODEL_ARMOR -> SAFETY on non-Vertex (CONV-1204..1205).
	vtxResp, _, err := gcCodec.DecodeResponse(structure.Call{Model: "gemini-2.5-pro", Endpoint: "google.conversation.gemini_generate_content.create~vertex"}, &structure.Wire{Body: []byte(`{
		"candidates":[{
			"index":0,
			"content":{"role":"model","parts":[{"text":"quoted"}]},
			"finishReason":"MODEL_ARMOR",
			"citationMetadata":{"citations":[{"startIndex":0,"endIndex":6,"uri":"https://example.com/a"}]}
		}],
		"usageMetadata":{"promptTokenCount":4,"candidatesTokenCount":2,"totalTokenCount":6}
	}`)})
	require.NoError(t, err)
	gemOut, _, err := gcCodec.EncodeResponse(structure.Call{Model: "gemini-2.5-pro", Endpoint: "google.conversation.gemini_generate_content.create"}, vtxResp)
	require.NoError(t, err)
	require.Equal(t, "SAFETY", gjson.GetBytes(gemOut.Body, "candidates.0.finishReason").String())
	require.True(t, gjson.GetBytes(gemOut.Body, "candidates.0.citationMetadata.citationSources").IsArray())
	require.False(t, gjson.GetBytes(gemOut.Body, "candidates.0.citationMetadata.citations").Exists())

	vtxOut, _, err := gcCodec.EncodeResponse(structure.Call{Model: "gemini-2.5-pro", Endpoint: "google.conversation.gemini_generate_content.create~vertex"}, vtxResp)
	require.NoError(t, err)
	require.Equal(t, "MODEL_ARMOR", gjson.GetBytes(vtxOut.Body, "candidates.0.finishReason").String())
	require.True(t, gjson.GetBytes(vtxOut.Body, "candidates.0.citationMetadata.citations").IsArray())

	// 5. Baidu Qianfan V2 Chat limits (CONV-1354..1379).
	require.False(t, openaichat.FitsEndpoint("qianfan.conversation.chat_completions.create", []byte(`{"model":"ernie-4.5","messages":[{"role":"developer","content":"sys"},{"role":"user","content":"hi"}]}`)))
	qfReq, _, err := oaiChat.DecodeRequest(structure.Call{Model: "ernie-4.5-turbo-128k", Endpoint: "openai.conversation.chat_completions.create"}, &structure.Wire{Body: []byte(`{
		"model":"ernie-4.5-turbo-128k",
		"max_completion_tokens":1,
		"seed":0,
		"stop":"END",
		"web_search_options":{},
		"messages":[{"role":"developer","content":"be concise"},{"role":"user","content":"hello"}]
	}`)})
	require.NoError(t, err)
	qfWire, _, err := oaiChat.EncodeRequest(structure.Call{Model: "ernie-4.5-turbo-128k", WriteModel: true, Endpoint: "qianfan.conversation.chat_completions.create"}, qfReq)
	require.NoError(t, err)
	require.Equal(t, "system", gjson.GetBytes(qfWire.Body, "messages.0.role").String())
	require.Equal(t, int64(2), gjson.GetBytes(qfWire.Body, "max_tokens").Int())
	require.True(t, gjson.GetBytes(qfWire.Body, "stop").IsArray())
	require.True(t, gjson.GetBytes(qfWire.Body, "web_search.enable").Bool())
	require.Greater(t, gjson.GetBytes(qfWire.Body, "seed").Int(), int64(0))

	// 6. Client rules citation path (#48 item 1).
	foundRule := false
	for _, r := range clientrules.All() {
		if r.ID == "gemini.request.parameters_json_schema" {
			foundRule = true
			hasMovedPath := false
			for _, src := range r.Sources {
				if strings.Contains(src.Location, "packages/core/src/tools/definitions/model-family-sets/gemini-3.ts") {
					hasMovedPath = true
				}
			}
			require.True(t, hasMovedPath, "expected updated gemini-3.ts path in %+v", r.Sources)
		}
	}
	require.True(t, foundRule)
}
