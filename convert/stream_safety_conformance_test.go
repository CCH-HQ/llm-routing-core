// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	rulesgen "github.com/CCH-HQ/llm-routing-core/convert/rules/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type streamingLanguageCodec struct {
	id       string
	endpoint string
	codec    *convert.Codec
}

func allStreamingLanguageCodecs(t *testing.T) []streamingLanguageCodec {
	t.Helper()
	var out []streamingLanguageCodec
	for i := range rulesgen.Codecs {
		g := &rulesgen.Codecs[i]
		if g.ModelKind != rulesgen.CodecModelKindLanguage || len(g.Endpoints) == 0 {
			continue
		}
		codec, err := engine.Codec(g.ID)
		require.NoError(t, err)
		encFuncs, err := codec.StructureFuncs(structure.EncodeClientStream)
		require.NoError(t, err)
		decFuncs, err := codec.StructureFuncs(structure.DecodeUpstreamStream)
		require.NoError(t, err)
		if len(encFuncs) == 0 || len(decFuncs) == 0 {
			continue
		}
		out = append(out, streamingLanguageCodec{
			id:       g.ID,
			endpoint: g.Endpoints[0],
			codec:    codec,
		})
	}
	require.NotEmpty(t, out, "expected at least one streaming language codec")
	return out
}

func roundTripStream(
	t *testing.T,
	spec streamingLanguageCodec,
	events []*composite.StreamEvent,
) ([]structure.Frame, []*composite.StreamEvent) {
	t.Helper()
	call := structure.Call{Model: "conformance-model", Endpoint: spec.endpoint, Streaming: true}
	enc, err := spec.codec.NewStreamEncoder(call)
	require.NoError(t, err)

	var frames []structure.Frame
	for _, ev := range events {
		fs, encErr := enc.Encode(ev)
		require.NoError(t, encErr)
		frames = append(frames, fs...)
	}
	tail, err := enc.Close()
	require.NoError(t, err)
	frames = append(frames, tail...)

	dec, err := spec.codec.NewStreamDecoder(call)
	require.NoError(t, err)
	var decoded []*composite.StreamEvent
	for _, f := range frames {
		evs, decErr := dec.Decode(f)
		require.NoError(t, decErr)
		decoded = append(decoded, evs...)
	}
	closed, err := dec.Close()
	require.NoError(t, err)
	decoded = append(decoded, closed...)
	return frames, decoded
}

// TestAllLanguageCodecsDoNotLeakProviderExecutedServerTools enforces across every
// registered streaming language codec that ProviderExecuted upstream server tools
// never leak to the client as client-executable function tool calls.
func TestAllLanguageCodecsDoNotLeakProviderExecutedServerTools(t *testing.T) {
	events := []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeResponseMetadata, ID: structure.Ptr("resp_srv_1"), ModelID: structure.Ptr("conformance-model"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("srvtoolu_leak_check"), ToolName: structure.Ptr("web_search"), ProviderExecuted: structure.Ptr(true),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("srvtoolu_leak_check"), Delta: structure.Ptr(`{"query":"cchp"}`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("srvtoolu_leak_check"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("srvtoolu_leak_check"), ToolName: structure.Ptr("web_search"), Input: structure.Ptr(`{"query":"cchp"}`), ProviderExecuted: structure.Ptr(true),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeTextStart, ID: structure.Ptr("txt_1"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("txt_1"), Delta: structure.Ptr("ok"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeTextEnd, ID: structure.Ptr("txt_1"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop},
		}},
	}

	for _, spec := range allStreamingLanguageCodecs(t) {
		t.Run(spec.id, func(t *testing.T) {
			frames, decoded := roundTripStream(t, spec, events)
			var text strings.Builder
			for _, ev := range decoded {
				switch ev.Type {
				case v4.LanguageModelStreamPartTypeTextDelta:
					text.WriteString(structure.Deref(ev.Delta))
				case v4.LanguageModelStreamPartTypeToolInputStart, v4.LanguageModelStreamPartTypeToolCall:
					require.True(
						t,
						structure.ProviderExecuted(ev),
						"%s leaked ProviderExecuted server tool as client-executable %s (frames=%v)",
						spec.id, ev.Type, frames,
					)
				}
			}
			require.Equal(t, "ok", text.String(), "%s dropped normal text after ProviderExecuted tool", spec.id)
		})
	}
}

// TestAllLanguageCodecsDoNotCompleteInterruptedToolCalls enforces across every
// registered streaming language codec that interrupted tool calls are never
// delivered as completed client tool calls and that stream failure is signalled.
func TestAllLanguageCodecsDoNotCompleteInterruptedToolCalls(t *testing.T) {
	events := []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeResponseMetadata, ID: structure.Ptr("resp_cut_1"), ModelID: structure.Ptr("conformance-model"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: structure.Ptr("call_cut_1"), ToolName: structure.Ptr("lookup_weather"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: structure.Ptr("call_cut_1"), Delta: structure.Ptr(`{"city":"Tok`),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr("call_cut_1"),
		}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: structure.Ptr("call_cut_1"), ToolName: structure.Ptr("lookup_weather"), Input: structure.Ptr(`{"city":"Tok`),
		}, Interrupted: true},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther},
		}, Interrupted: true},
	}

	for _, spec := range allStreamingLanguageCodecs(t) {
		t.Run(spec.id, func(t *testing.T) {
			frames, decoded := roundTripStream(t, spec, events)
			var sawFailure bool
			for _, ev := range decoded {
				switch ev.Type {
				case v4.LanguageModelStreamPartTypeToolCall:
					require.True(
						t,
						ev.Interrupted,
						"%s emitted Interrupted tool call as completed (frames=%v)",
						spec.id, frames,
					)
				case v4.LanguageModelStreamPartTypeError:
					sawFailure = true
				case v4.LanguageModelStreamPartTypeFinish:
					if ev.Interrupted || (ev.FinishReason != nil && ev.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedError) {
						sawFailure = true
					}
				}
			}
			require.True(t, sawFailure, "%s did not signal error/interruption on interrupted stream (frames=%v)", spec.id, frames)
		})
	}
}
