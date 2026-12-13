// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var nativeCodecSpecs = []convPBTSpec{
	{"hunyuan_chat", "hunyuan.conversation.chat_completions.create~tc3", "hunyuan-turbos-latest"},
	{"dashscope_generation", "dashscope.conversation.chat_completions.create~native", "qwen-max"},
	{"cohere_chat", "cohere.conversation.cohere_chat.create", "command-a-03-2025"},
	{"mistral_chat", "mistral.conversation.chat_completions.create", "mistral-large-latest"},
	{"ollama_chat", "ollama.conversation.ollama_chat.create", "qwen3:8b"},
	{"bedrock_converse", "amazon_bedrock.conversation.converse.create", "anthropic.claude-sonnet-4-5-20250929-v1:0"},
}

func TestW10NativeCodecsParallelToolStreamRoundTrip(t *testing.T) {
	events := []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeResponseMetadata, ID: structure.Ptr("resp_w10"), ModelID: structure.Ptr("test-model"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_a"), ToolName: structure.Ptr("lookup_weather"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_a"), Delta: structure.Ptr(`{"city":`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_a"), Delta: structure.Ptr(`"Tokyo"}`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("call_a"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_a"), ToolName: structure.Ptr("lookup_weather"), Input: structure.Ptr(`{"city":"Tokyo"}`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_b"), ToolName: structure.Ptr("brew_teapot"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_b"), Delta: structure.Ptr(`{"temp":95}`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("call_b"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_b"), ToolName: structure.Ptr("brew_teapot"), Input: structure.Ptr(`{"temp":95}`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedToolCalls},
			Usage: &v4.LanguageModelUsage{
				InputTokens:  v4.LanguageModelUsageInputTokens{Total: structure.Ptr(int64(25)), NoCache: structure.Ptr(int64(25))},
				OutputTokens: v4.LanguageModelUsageOutputTokens{Total: structure.Ptr(int64(14)), Text: structure.Ptr(int64(14))},
			},
		}},
	}

	for _, spec := range nativeCodecSpecs {
		t.Run(spec.codec, func(t *testing.T) {
			codec, err := engine.Codec(spec.codec)
			require.NoError(t, err)
			call := structure.Call{Model: spec.model, Endpoint: spec.endpoint, Streaming: true}
			enc, err := codec.NewStreamEncoder(call)
			require.NoError(t, err)

			var frames []structure.Frame
			for _, ev := range events {
				fs, err := enc.Encode(ev)
				require.NoError(t, err)
				frames = append(frames, fs...)
			}
			closeFrames, err := enc.Close()
			require.NoError(t, err)
			frames = append(frames, closeFrames...)

			dec, err := codec.NewStreamDecoder(call)
			require.NoError(t, err)
			var decoded []*composite.StreamEvent
			for _, f := range frames {
				evs, err := dec.Decode(f)
				require.NoError(t, err)
				decoded = append(decoded, evs...)
			}
			tailEvs, err := dec.Close()
			require.NoError(t, err)
			decoded = append(decoded, tailEvs...)

			type gotCall struct{ name, args string }
			var calls []gotCall
			var finish *composite.StreamEvent
			for _, ev := range decoded {
				switch ev.Type {
				case v4.LanguageModelStreamPartTypeToolCall:
					require.False(t, ev.Interrupted, "completed tool call must not be marked Interrupted")
					calls = append(calls, gotCall{structure.Deref(ev.ToolName), structure.Deref(ev.Input)})
				case v4.LanguageModelStreamPartTypeFinish:
					finish = ev
				}
			}
			require.Len(t, calls, 2, "expected 2 distinct parallel tool calls")
			require.Equal(t, "lookup_weather", calls[0].name)
			require.JSONEq(t, `{"city":"Tokyo"}`, calls[0].args)
			require.Equal(t, "brew_teapot", calls[1].name)
			require.JSONEq(t, `{"temp":95}`, calls[1].args)
			require.NotNil(t, finish)
			require.False(t, finish.Interrupted)
			require.Equal(t, v4.LanguageModelFinishReasonUnifiedToolCalls, finish.FinishReason.Unified)
		})
	}
}

func TestW10NativeCodecsCutStreamAndMidStreamError(t *testing.T) {

	partialEvents := []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeResponseMetadata, ID: structure.Ptr("resp_cut"), ModelID: structure.Ptr("test-model"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_cut"), ToolName: structure.Ptr("lookup_weather"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_cut"), Delta: structure.Ptr(`{"city":"Tok`),
		}},
	}

	for _, spec := range nativeCodecSpecs {
		t.Run("cut_stream/"+spec.codec, func(t *testing.T) {
			codec, err := engine.Codec(spec.codec)
			require.NoError(t, err)
			call := structure.Call{Model: spec.model, Endpoint: spec.endpoint, Streaming: true}

			if spec.codec != "ollama_chat" {
				enc, err := codec.NewStreamEncoder(call)
				require.NoError(t, err)
				var cutFrames []structure.Frame
				for _, ev := range partialEvents {
					fs, err := enc.Encode(ev)
					require.NoError(t, err)
					cutFrames = append(cutFrames, fs...)
				}

				dec, err := codec.NewStreamDecoder(call)
				require.NoError(t, err)
				var got []*composite.StreamEvent
				for _, f := range cutFrames {
					evs, err := dec.Decode(f)
					require.NoError(t, err)
					got = append(got, evs...)
				}
				closed, err := dec.Close()
				require.NoError(t, err)
				got = append(got, closed...)

				var sawFinishInterrupted bool
				for _, ev := range got {
					if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
						require.True(t, ev.Interrupted, "%s cut tool call must have Interrupted=true", spec.codec)
					}
					if ev.Type == v4.LanguageModelStreamPartTypeFinish {
						sawFinishInterrupted = ev.Interrupted
					}
				}
				require.True(t, sawFinishInterrupted, "%s cut stream Finish must have Interrupted=true", spec.codec)
			}

			clientEnc, err := codec.NewStreamEncoder(call)
			require.NoError(t, err)
			interruptedSeq := append([]*composite.StreamEvent(nil), partialEvents...)
			interruptedSeq = append(interruptedSeq,
				&composite.StreamEvent{
					LanguageModelStreamPart: v4.LanguageModelStreamPart{
						Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("call_cut"),
					},
				},
				&composite.StreamEvent{
					LanguageModelStreamPart: v4.LanguageModelStreamPart{
						Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_cut"), ToolName: structure.Ptr("lookup_weather"), Input: structure.Ptr(`{"city":"Tok`),
					},
					Interrupted: true,
				},
				&composite.StreamEvent{
					LanguageModelStreamPart: v4.LanguageModelStreamPart{
						Type:         v4.LanguageModelStreamPartTypeFinish,
						FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther},
						Usage:        &v4.LanguageModelUsage{},
					},
					Interrupted: true,
				},
			)
			var outFrames []structure.Frame
			for _, ev := range interruptedSeq {
				fs, err := clientEnc.Encode(ev)
				require.NoError(t, err)
				outFrames = append(outFrames, fs...)
			}
			tail, err := clientEnc.Close()
			require.NoError(t, err)
			outFrames = append(outFrames, tail...)

			verifyDec, err := codec.NewStreamDecoder(call)
			require.NoError(t, err)
			var clientDecoded []*composite.StreamEvent
			for _, f := range outFrames {
				evs, err := verifyDec.Decode(f)
				require.NoError(t, err)
				clientDecoded = append(clientDecoded, evs...)
			}
			closedEvs, err := verifyDec.Close()
			require.NoError(t, err)
			clientDecoded = append(clientDecoded, closedEvs...)

			var sawError bool
			for _, ev := range clientDecoded {
				if ev.Type == v4.LanguageModelStreamPartTypeError {
					sawError = true
				}
				if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
					require.True(t, ev.Interrupted, "%s client stream must not deliver an interrupted tool call as completed", spec.codec)
				}
			}
			require.True(t, sawError, "%s must emit a stream error frame on interrupted finish, frames=%v", spec.codec, outFrames)
		})
	}
}

func TestCohereCitationStreamIncrementsIndex(t *testing.T) {
	codec, err := engine.Codec("cohere_chat")
	require.NoError(t, err)
	enc, err := codec.NewStreamEncoder(structure.Call{Model: "command-a-03-2025", Endpoint: "cohere.conversation.cohere_chat.create", Streaming: true})
	require.NoError(t, err)

	var frames []structure.Frame
	for i, u := range []string{"https://example.com/a", "https://example.com/b"} {
		fs, err := enc.Encode(&composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:  v4.LanguageModelStreamPartTypeSource,
				ID:    structure.Ptr("src_" + string(rune('0'+i))),
				URL:   structure.Ptr(u),
				Title: structure.Ptr("doc"),
			},
		})
		require.NoError(t, err)
		frames = append(frames, fs...)
	}

	var startIndices []int64
	for _, f := range frames {
		if f.Event == "citation-start" {
			startIndices = append(startIndices, gjson.GetBytes(f.Data, "index").Int())
		}
	}
	require.Equal(t, []int64{0, 1}, startIndices)
}

func TestW10NativeCodecsDecodeToolResultPreservesToolNameForGemini(t *testing.T) {
	geminiCodec, err := engine.Codec("google_generate_content")
	require.NoError(t, err)

	cases := []struct {
		codec    string
		endpoint string
		body     string
	}{
		{
			codec:    "cohere_chat",
			endpoint: "cohere.conversation.cohere_chat.create",
			body:     `{"model":"command-a-03-2025","messages":[{"role":"user","content":"weather?"},{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup_weather","arguments":"{\"city\":\"Tokyo\"}"}}]},{"role":"tool","tool_call_id":"call_1","content":"22C"}]}`,
		},
		{
			codec:    "dashscope_generation",
			endpoint: "dashscope.conversation.chat_completions.create~native",
			body:     `{"model":"qwen-max","input":{"messages":[{"role":"user","content":"weather?"},{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup_weather","arguments":"{\"city\":\"Tokyo\"}"}}]},{"role":"tool","tool_call_id":"call_1","content":"22C"}]}}`,
		},
		{
			codec:    "hunyuan_chat",
			endpoint: "hunyuan.conversation.chat_completions.create~tc3",
			body:     `{"Model":"hunyuan-turbos-latest","Messages":[{"Role":"user","Content":"weather?"},{"Role":"assistant","ToolCalls":[{"Id":"call_1","Type":"function","Function":{"Name":"lookup_weather","Arguments":"{\"city\":\"Tokyo\"}"}}]},{"Role":"tool","ToolCallId":"call_1","Content":"22C"}]}`,
		},
		{
			codec:    "mistral_chat",
			endpoint: "mistral.conversation.chat_completions.create",
			body:     `{"model":"mistral-large-latest","messages":[{"role":"user","content":"weather?"},{"role":"assistant","tool_calls":[{"id":"call12345","type":"function","function":{"name":"lookup_weather","arguments":"{\"city\":\"Tokyo\"}"}}]},{"role":"tool","tool_call_id":"call12345","content":"22C"}]}`,
		},
		{
			codec:    "ollama_chat",
			endpoint: "ollama.conversation.ollama_chat.create",
			body:     `{"model":"qwen3:8b","messages":[{"role":"user","content":"weather?"},{"role":"assistant","tool_calls":[{"id":"call_1","function":{"name":"lookup_weather","arguments":{"city":"Tokyo"}}}]},{"role":"tool","tool_call_id":"call_1","content":"22C"}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.codec, func(t *testing.T) {
			srcCodec, err := engine.Codec(tc.codec)
			require.NoError(t, err)
			canonicalJSON, _, err := srcCodec.DecodeRequest(structure.Call{Endpoint: tc.endpoint, Model: "test"}, &structure.Wire{Body: []byte(tc.body), Header: http.Header{}})
			require.NoError(t, err)

			wire, _, err := geminiCodec.EncodeRequest(structure.Call{Endpoint: "google.conversation.gemini_generate_content.create", Model: "gemini-2.5-pro"}, canonicalJSON)
			require.NoError(t, err)

			fnRespName := gjson.GetBytes(wire.Body, "contents.2.parts.0.functionResponse.name").String()
			require.Equal(t, "lookup_weather", fnRespName, "%s -> Gemini lost tool result function name: %s", tc.codec, wire.Body)
		})
	}
	_ = json.RawMessage{}
}

func TestOllamaStreamEncoderFlushesBufferedToolsAndDropsInterrupted(t *testing.T) {
	codec, err := engine.Codec("ollama_chat")
	require.NoError(t, err)
	call := structure.Call{Endpoint: "ollama.conversation.ollama_chat.create", Model: "qwen3:8b"}

	events := []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_keep_1"), ToolName: structure.Ptr("tool_one"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_keep_1"), Delta: structure.Ptr(`{"a":1}`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("call_keep_1"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_drop"), ToolName: structure.Ptr("tool_broken"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_drop"), Delta: structure.Ptr(`{"broken":`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_drop"), ToolName: structure.Ptr("tool_broken"),
		}, Interrupted: true},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_keep_2"), ToolName: structure.Ptr("tool_two"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_keep_2"), Delta: structure.Ptr(`{"b":2}`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("call_keep_2"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedToolCalls},
		}},
	}

	enc, err := codec.NewStreamEncoder(call)
	require.NoError(t, err)
	var frames []structure.Frame
	for _, evt := range events {
		fs, err := enc.Encode(evt)
		require.NoError(t, err)
		frames = append(frames, fs...)
	}
	closeFrames, err := enc.Close()
	require.NoError(t, err)
	frames = append(frames, closeFrames...)

	dec, err := codec.NewStreamDecoder(call)
	require.NoError(t, err)
	var decoded []*composite.StreamEvent
	for _, fr := range frames {
		evs, err := dec.Decode(fr)
		require.NoError(t, err)
		decoded = append(decoded, evs...)
	}
	tailEvs, err := dec.Close()
	require.NoError(t, err)
	decoded = append(decoded, tailEvs...)

	var gotIDs, gotNames []string
	for _, ev := range decoded {
		if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
			gotIDs = append(gotIDs, structure.Deref(ev.ToolCallID))
			gotNames = append(gotNames, structure.Deref(ev.ToolName))
		}
	}
	require.Equal(t, []string{"call_keep_1", "call_keep_2"}, gotIDs)
	require.Equal(t, []string{"tool_one", "tool_two"}, gotNames)
}
