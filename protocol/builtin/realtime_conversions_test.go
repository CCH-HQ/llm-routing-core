// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/codecs"
)

var wantRealtimeConversions = map[string][]string{
	"openai.realtime.session.connect": {
		"dashscope.realtime.session.connect~inference",
		"google.realtime.connect",
		"google.realtime.connect~vertex",
		"volcspeech.realtime.session.connect~sauc",
		"volcspeech.realtime.session.connect~sauc_async",
		"volcspeech.realtime.session.connect~sauc_nostream",
		"xai.realtime.session.connect",
	},
	"dashscope.realtime.session.connect": {
		"elevenlabs.realtime.session.connect~stream_input",
		"minimax.realtime.session.connect~ws",
		"mistral.realtime.session.connect",
		"volcspeech.realtime.session.connect~tts",
	},
	"google.realtime.connect": {
		"azure.realtime.session.connect",
		"dashscope.realtime.session.connect",
		"openai.realtime.live.connect",
		"openai.realtime.session.connect",
		"xai.realtime.session.connect",
	},
	"openai.realtime.live.connect": {
		"azure.realtime.session.connect",
		"dashscope.realtime.session.connect",
		"google.realtime.connect",
		"google.realtime.connect~vertex",
		"openai.realtime.session.connect",
		"xai.realtime.session.connect",
	},
	"dashscope.realtime.session.connect~inference": {
		"azure.realtime.session.connect",
		"dashscope.realtime.session.connect",
		"elevenlabs.realtime.session.connect~stream_input",
		"minimax.realtime.session.connect~ws",
		"mistral.realtime.session.connect",
		"openai.realtime.session.connect",
		"volcspeech.realtime.session.connect~sauc",
		"volcspeech.realtime.session.connect~sauc_async",
		"volcspeech.realtime.session.connect~sauc_nostream",
		"volcspeech.realtime.session.connect~tts",
	},
	"mistral.realtime.session.connect": {
		"azure.realtime.session.connect",
		"dashscope.realtime.session.connect",
		"dashscope.realtime.session.connect~inference",
		"openai.realtime.session.connect",
		"volcspeech.realtime.session.connect~sauc",
		"volcspeech.realtime.session.connect~sauc_async",
		"volcspeech.realtime.session.connect~sauc_nostream",
	},
	"volcspeech.realtime.session.connect~sauc": {
		"azure.realtime.session.connect",
		"dashscope.realtime.session.connect",
		"dashscope.realtime.session.connect~inference",
		"mistral.realtime.session.connect",
		"openai.realtime.session.connect",
	},
	"elevenlabs.realtime.session.connect~stream_input": {
		"dashscope.realtime.session.connect",
		"dashscope.realtime.session.connect~inference",
		"minimax.realtime.session.connect~ws",
		"volcspeech.realtime.session.connect~tts",
	},
	"minimax.realtime.session.connect~ws": {
		"dashscope.realtime.session.connect",
		"dashscope.realtime.session.connect~inference",
		"elevenlabs.realtime.session.connect~stream_input",
		"volcspeech.realtime.session.connect~tts",
	},
	"volcspeech.realtime.session.connect~tts": {
		"dashscope.realtime.session.connect",
		"dashscope.realtime.session.connect~inference",
		"elevenlabs.realtime.session.connect~stream_input",
		"minimax.realtime.session.connect~ws",
	},
}

func realtimeSessionEndpoints() []*catgen.Endpoint {
	var out []*catgen.Endpoint
	for i := range catgen.Endpoints {
		if ep := &catgen.Endpoints[i]; realtimeSessionEndpoint(ep) {
			out = append(out, ep)
		}
	}
	return out
}

func TestRealtimeConversionsPairDialectsBySessionPurpose(t *testing.T) {
	t.Parallel()

	var want []CrossFormatConversion
	for in, outs := range wantRealtimeConversions {
		for _, out := range outs {
			want = append(want, CrossFormatConversion{InboundCatalogEndpointID: in, OutboundCatalogEndpointID: out})
		}
	}
	sort.Slice(want, func(i, j int) bool {
		if want[i].InboundCatalogEndpointID != want[j].InboundCatalogEndpointID {
			return want[i].InboundCatalogEndpointID < want[j].InboundCatalogEndpointID
		}
		return want[i].OutboundCatalogEndpointID < want[j].OutboundCatalogEndpointID
	})
	got := RealtimeConversions()
	require.Equal(t, want, got)

	got[0] = CrossFormatConversion{}
	require.NotEqual(t, CrossFormatConversion{}, RealtimeConversions()[0])
}

func TestRealtimeConversionsLeaveOutUnsupportedSessionPairs(t *testing.T) {
	t.Parallel()

	listed := map[CrossFormatConversion]bool{}
	for _, c := range RealtimeConversions() {
		listed[c] = true
	}
	speech := []string{"azure.realtime.session.connect", "openai.realtime.session.connect", "google.realtime.connect", "openai.realtime.live.connect", "xai.realtime.session.connect"}
	transcriptionOnly := []string{"mistral.realtime.session.connect", "volcspeech.realtime.session.connect~sauc"}
	synthesisOnly := []string{"elevenlabs.realtime.session.connect~stream_input", "minimax.realtime.session.connect~ws", "volcspeech.realtime.session.connect~tts"}
	absent := func(ins, outs []string) {
		for _, in := range ins {
			for _, out := range outs {
				require.False(t, listed[CrossFormatConversion{InboundCatalogEndpointID: in, OutboundCatalogEndpointID: out}], "%s -> %s", in, out)
			}
		}
	}
	speechOnly := []string{"google.realtime.connect", "openai.realtime.live.connect", "xai.realtime.session.connect"}
	absent(speechOnly, transcriptionOnly)
	absent(speechOnly, []string{"dashscope.realtime.session.connect~inference"})
	absent(speech, synthesisOnly)
	absent(transcriptionOnly, speechOnly)
	absent([]string{"dashscope.realtime.session.connect~inference"}, speechOnly)
	absent(transcriptionOnly, synthesisOnly)
	absent(synthesisOnly, speechOnly)
	absent(synthesisOnly, []string{"azure.realtime.session.connect", "openai.realtime.session.connect"})
	absent(synthesisOnly, transcriptionOnly)
	absent([]string{"azure.realtime.session.connect", "openai.realtime.session.connect"}, []string{"mistral.realtime.session.connect"})
	absent([]string{"azure.realtime.session.connect", "dashscope.realtime.session.connect", "openai.realtime.session.connect"}, []string{"openai.realtime.live.connect"})
}

func TestRealtimeConversionsPairSessionEndpointsOnly(t *testing.T) {
	t.Parallel()

	sessionOperations := map[string]bool{"realtime.connect": true, "realtime.session.connect": true, "realtime.live.connect": true}
	for _, c := range RealtimeConversions() {
		in, out := catalog.MustEndpoint(c.InboundCatalogEndpointID), catalog.MustEndpoint(c.OutboundCatalogEndpointID)
		for _, ep := range []*catgen.Endpoint{in, out} {
			require.Equal(t, catgen.EndpointTypeIDRealtime, ep.EndpointType, ep.Key)
			require.Equal(t, catgen.EndpointTransportWebsocket, ep.Transport, ep.Key)
			require.True(t, sessionOperations[ep.Operation], "%s has operation %s", ep.Key, ep.Operation)
			require.True(t, codecs.Supported(ep), ep.Key)
		}
		require.True(t, in.Eligibility.ClientInbound, in.Key)
		require.True(t, out.Eligibility.ProviderOutbound, out.Key)
		require.NotEqual(t, codecs.Wire(in), codecs.Wire(out), "%s -> %s", in.Key, out.Key)
	}
}

func TestRealtimeDialectsCoverTheCodecRegistry(t *testing.T) {
	t.Parallel()

	used := map[string]bool{}
	for _, ep := range realtimeSessionEndpoints() {
		wire := codecs.Wire(ep)
		_, ok := realtimeDialects[wire]
		require.True(t, ok, "%s speaks %s, which realtimeDialects does not classify", ep.Key, wire)
		used[wire] = true
	}
	for wire := range realtimeDialects {
		require.True(t, used[wire], "realtimeDialects classifies %s, which no catalog endpoint speaks", wire)
	}
}

func TestRealtimeConversionsRespectCodecAudioDirections(t *testing.T) {
	t.Parallel()

	endpoints := realtimeSessionEndpoints()
	require.NotEmpty(t, endpoints)
	listed := map[CrossFormatConversion]bool{}
	for _, c := range RealtimeConversions() {
		listed[c] = true
	}
	kinds := []canonical.RealtimeSessionKind{
		canonical.RealtimeSessionConversation,
		canonical.RealtimeSessionTranscription,
		canonical.RealtimeSessionTTS,
	}
	rapid.Check(t, func(rt *rapid.T) {
		in := rapid.SampledFrom(endpoints).Draw(rt, "inbound")
		out := rapid.SampledFrom(endpoints).Draw(rt, "outbound")
		if !listed[CrossFormatConversion{InboundCatalogEndpointID: in.Key, OutboundCatalogEndpointID: out.Key}] {
			return
		}
		served := 0
		for _, kind := range kinds {
			if !RealtimeSessionServed(in, out, kind) {
				continue
			}
			served++
			client, err := codecs.ForClient(in)
			if err != nil {
				rt.Fatalf("client codec of %s: %v", in.Key, err)
			}
			upstream, err := codecs.ForUpstream(out)
			if err != nil {
				rt.Fatalf("upstream codec of %s: %v", out.Key, err)
			}
			if ska, ok := client.(realtime.SessionKindAware); ok {
				ska.SetSessionKind(kind)
			}
			if ska, ok := upstream.(realtime.SessionKindAware); ok {
				ska.SetSessionKind(kind)
			}
			clientIn, _ := client.DefaultAudioFormats()
			upstreamIn, upstreamOut := upstream.DefaultAudioFormats()
			if !clientIn.IsZero() && upstreamIn.IsZero() {
				rt.Fatalf("%s -> %s (%s): the client sends audio and the upstream takes none", in.Key, out.Key, kind)
			}
			if clientIn.IsZero() && upstreamOut.IsZero() {
				rt.Fatalf("%s -> %s (%s): the client sends text only and the upstream returns no audio", in.Key, out.Key, kind)
			}
		}
		if served == 0 {
			rt.Fatalf("%s -> %s is listed, yet RealtimeSessionServed accepts no session kind", in.Key, out.Key)
		}
	})
}

func TestRealtimePairRefusalProperty(t *testing.T) {
	t.Parallel()

	endpoints := realtimeSessionEndpoints()
	require.NotEmpty(t, endpoints)
	concreteKinds := []canonical.RealtimeSessionKind{
		canonical.RealtimeSessionConversation,
		canonical.RealtimeSessionTranscription,
		canonical.RealtimeSessionTTS,
	}
	allKinds := append([]canonical.RealtimeSessionKind{"", canonical.RealtimeSessionTranslation}, concreteKinds...)

	rapid.Check(t, func(rt *rapid.T) {
		in := rapid.SampledFrom(endpoints).Draw(rt, "inbound")
		out := rapid.SampledFrom(endpoints).Draw(rt, "outbound")
		kind := rapid.SampledFrom(allKinds).Draw(rt, "kind")
		if codecs.Wire(in) == codecs.Wire(out) {
			if !RealtimeSessionServed(in, out, kind) {
				rt.Fatalf("same-wire pair %s -> %s refused kind %q", in.Key, out.Key, kind)
			}
			return
		}
		inCaps, outCaps := realtimeDialects[codecs.Wire(in)], realtimeDialects[codecs.Wire(out)]
		if inCaps.client&outCaps.upstream == 0 {
			if RealtimeSessionServed(in, out, kind) {
				rt.Fatalf("disjoint-modality pair %s -> %s accepted kind %q", in.Key, out.Key, kind)
			}
			return
		}
		var matched []canonical.RealtimeSessionKind
		for _, k := range concreteKinds {
			if RealtimeSessionServed(in, out, k) {
				matched = append(matched, k)
			}
		}
		if RealtimeSessionServed(in, out, "") && len(matched) == 0 {
			rt.Fatalf("%s -> %s accepted at protocol level without any concrete session kind", in.Key, out.Key)
		}
		if !RealtimeSessionServed(in, out, "") && len(matched) != 0 {
			rt.Fatalf("%s -> %s rejected at protocol level yet accepted %v", in.Key, out.Key, matched)
		}
		shared := RealtimeSharedSessionKind(in, out, "")
		if len(matched) == 1 && shared != matched[0] {
			rt.Fatalf("%s -> %s unique shared kind = %q, want %q", in.Key, out.Key, shared, matched[0])
		}
		if len(matched) != 1 && shared != "" {
			rt.Fatalf("%s -> %s shared kind = %q for matches %v, want empty", in.Key, out.Key, shared, matched)
		}
	})
}
