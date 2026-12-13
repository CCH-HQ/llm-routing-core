// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const anthropicClaudeEndpoint = "anthropic.conversation.anthropic_messages.create"

func TestClaudeThinkingToolHistoryCrossesMessagesAndConverse(t *testing.T) {
	messages, err := testEngine.Codec("anthropic_messages")
	require.NoError(t, err)
	converse, err := testEngine.Codec("bedrock_converse")
	require.NoError(t, err)
	const request = `{"model":"claude-sonnet-4-5","max_tokens":2048,"tools":[{"name":"lookup","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"question"},{"role":"assistant","content":[{"type":"thinking","thinking":"check a fact","signature":"opaque-signed-block"},{"type":"redacted_thinking","data":"b3BhcXVl"},{"type":"tool_use","id":"toolu_1","name":"lookup","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"fact"}]}]}`
	anthropic := structure.Call{Model: "claude-sonnet-4-5", Endpoint: anthropicClaudeEndpoint}
	bedrock := structure.Call{Model: claudeBedrockModel, Endpoint: converseEndpoint}
	canonical, _, err := messages.DecodeRequest(anthropic, &structure.Wire{Body: []byte(request)})
	require.NoError(t, err)
	wire, _, err := converse.EncodeRequest(bedrock, canonical)
	require.NoError(t, err)
	require.Equal(t, "opaque-signed-block", gjson.GetBytes(wire.Body, "messages.1.content.0.reasoningContent.reasoningText.signature").String())
	require.Equal(t, "b3BhcXVl", gjson.GetBytes(wire.Body, "messages.1.content.1.reasoningContent.redactedContent").String())
	canonical, _, err = converse.DecodeRequest(bedrock, wire)
	require.NoError(t, err)
	wire, _, err = messages.EncodeRequest(anthropic, canonical)
	require.NoError(t, err)
	require.Equal(t, "opaque-signed-block", gjson.GetBytes(wire.Body, "messages.1.content.0.signature").String())
	require.Equal(t, "b3BhcXVl", gjson.GetBytes(wire.Body, "messages.1.content.1.data").String())
	require.Equal(t, "toolu_1", gjson.GetBytes(wire.Body, "messages.1.content.2.id").String())
	require.Equal(t, "toolu_1", gjson.GetBytes(wire.Body, "messages.2.content.0.tool_use_id").String())
}

func TestConverseClaudeSignsBufferedAndStreamedMessages(t *testing.T) {
	messages, err := testEngine.Codec("anthropic_messages")
	require.NoError(t, err)
	converse, err := testEngine.Codec("bedrock_converse")
	require.NoError(t, err)
	for _, tc := range []struct {
		model         string
		wantSignature bool
	}{
		{claudeBedrockModel, true},
		{"amazon.nova-pro-v1:0", false},
	} {
		t.Run(tc.model, func(t *testing.T) {
			bedrock := structure.Call{Model: tc.model, Endpoint: converseEndpoint}
			anthropic := structure.Call{Model: "claude-sonnet-4-5", Endpoint: anthropicClaudeEndpoint}
			const source = `{"output":{"message":{"role":"assistant","content":[{"reasoningContent":{"reasoningText":{"text":"think","signature":"signed"}}},{"toolUse":{"toolUseId":"toolu_1","name":"lookup","input":{}}}]}},"stopReason":"tool_use","usage":{"inputTokens":2,"outputTokens":3,"totalTokens":5}}`
			resp, _, err := converse.DecodeResponse(bedrock, &structure.Wire{Body: []byte(source)})
			require.NoError(t, err)
			wire, _, err := messages.EncodeResponse(anthropic, resp)
			require.NoError(t, err)
			require.Equal(t, tc.wantSignature, strings.Contains(string(wire.Body), `"signature":"signed"`), string(wire.Body))
			require.Contains(t, string(wire.Body), `"id":"toolu_1"`)

			bedrock.Streaming, anthropic.Streaming = true, true
			decoder, err := converse.NewStreamDecoder(bedrock)
			require.NoError(t, err)
			encoder, err := messages.NewStreamEncoder(anthropic)
			require.NoError(t, err)
			var s strings.Builder
			for _, frame := range []structure.Frame{
				{Event: "messageStart", Data: []byte(`{"role":"assistant"}`)},
				{Event: "contentBlockDelta", Data: []byte(`{"contentBlockIndex":0,"delta":{"reasoningContent":{"text":"think"}}}`)},
				{Event: "contentBlockDelta", Data: []byte(`{"contentBlockIndex":0,"delta":{"reasoningContent":{"signature":"signed"}}}`)},
				{Event: "contentBlockStop", Data: []byte(`{"contentBlockIndex":0}`)},
				{Event: "contentBlockStart", Data: []byte(`{"contentBlockIndex":1,"start":{"toolUse":{"toolUseId":"toolu_1","name":"lookup"}}}`)},
				{Event: "contentBlockDelta", Data: []byte(`{"contentBlockIndex":1,"delta":{"toolUse":{"input":"{}"}}}`)},
				{Event: "contentBlockStop", Data: []byte(`{"contentBlockIndex":1}`)},
				{Event: "messageStop", Data: []byte(`{"stopReason":"tool_use"}`)},
				{Event: "metadata", Data: []byte(`{"usage":{"inputTokens":2,"outputTokens":3,"totalTokens":5}}`)},
			} {
				parts, err := decoder.Decode(frame)
				require.NoError(t, err)
				for _, part := range parts {
					frames, err := encoder.Encode(part)
					require.NoError(t, err)
					for _, out := range frames {
						s.Write(out.Data)
					}
				}
			}
			require.Equal(t, tc.wantSignature, strings.Contains(s.String(), `"signature":"signed"`), s.String())
			require.Contains(t, s.String(), `"id":"toolu_1"`)
		})
	}
}

func TestMessagesThinkingStreamOnlyCarriesSignatureToConverseClaude(t *testing.T) {
	messages, err := testEngine.Codec("anthropic_messages")
	require.NoError(t, err)
	converse, err := testEngine.Codec("bedrock_converse")
	require.NoError(t, err)
	for _, model := range []string{claudeBedrockModel, "amazon.nova-pro-v1:0"} {
		t.Run(model, func(t *testing.T) {
			decoder, err := messages.NewStreamDecoder(structure.Call{Endpoint: anthropicClaudeEndpoint, Streaming: true})
			require.NoError(t, err)
			encoder, err := converse.NewStreamEncoder(structure.Call{Endpoint: converseEndpoint, Model: model, Streaming: true})
			require.NoError(t, err)
			var wire strings.Builder
			for _, raw := range []string{
				`{"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-5","usage":{"input_tokens":2}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"fact check"}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"opaque-messages"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"lookup","input":{}}}`,
				`{"type":"content_block_stop","index":1}`,
			} {
				parts, err := decoder.Decode(structure.Frame{Data: []byte(raw)})
				require.NoError(t, err)
				for _, part := range parts {
					frames, err := encoder.Encode(part)
					require.NoError(t, err)
					for _, frame := range frames {
						wire.Write(frame.Data)
					}
				}
			}
			require.Equal(t, model == claudeBedrockModel, strings.Contains(wire.String(), `"signature":"opaque-messages"`), wire.String())
			require.Contains(t, wire.String(), `"toolUseId":"toolu_1"`)
		})
	}
}
