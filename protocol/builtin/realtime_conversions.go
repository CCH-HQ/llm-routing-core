// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"slices"
	"sort"
	"sync"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/geminilive"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/codecs"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/dashscopeinference"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/elevenlabs"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/minimax"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/mistral"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/openai"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/openailive"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/volcsauc"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/volctts"
)

type realtimeSessions uint8

const (
	realtimeSpeech realtimeSessions = 1 << iota

	realtimeTranscription

	realtimeSynthesis
)

type realtimeDialect struct {
	client realtimeSessions

	upstream realtimeSessions
}

var realtimeDialects = map[string]realtimeDialect{
	realtimeWireOpenAI:        {client: realtimeSpeech | realtimeTranscription, upstream: realtimeSpeech | realtimeTranscription},
	realtimeWireXAI:           {client: realtimeSpeech, upstream: realtimeSpeech},
	realtimeWireDashScope:     {client: realtimeSpeech | realtimeTranscription | realtimeSynthesis, upstream: realtimeSpeech | realtimeTranscription | realtimeSynthesis},
	geminilive.Format:         {client: realtimeSpeech, upstream: realtimeSpeech},
	openailive.Format:         {client: realtimeSpeech, upstream: realtimeSpeech},
	dashscopeinference.Format: {client: realtimeTranscription | realtimeSynthesis, upstream: realtimeTranscription | realtimeSynthesis},
	volcsauc.Format:           {client: realtimeTranscription, upstream: realtimeTranscription},
	mistral.Format:            {client: realtimeTranscription, upstream: realtimeTranscription},
	elevenlabs.Format:         {client: realtimeSynthesis, upstream: realtimeSynthesis},
	minimax.Format:            {client: realtimeSynthesis, upstream: realtimeSynthesis},
	volctts.Format:            {client: realtimeSynthesis, upstream: realtimeSynthesis},
}

const (
	realtimeWireOpenAI    = openai.Format + "/" + openai.DialectOpenAI
	realtimeWireXAI       = openai.Format + "/" + openai.DialectXAI
	realtimeWireDashScope = openai.Format + "/" + openai.DialectDashScope
)

func realtimeSessionsOf(kind canonical.RealtimeSessionKind) realtimeSessions {
	switch kind {
	case canonical.RealtimeSessionConversation:
		return realtimeSpeech
	case canonical.RealtimeSessionTranscription:
		return realtimeTranscription
	case canonical.RealtimeSessionTTS:
		return realtimeSynthesis
	}
	return 0
}

// RealtimeSessionKindOfModel handles realtime session kind of model.
func RealtimeSessionKindOfModel(inputModalities, outputModalities []string) canonical.RealtimeSessionKind {
	if len(inputModalities) == 0 || len(outputModalities) == 0 {
		return ""
	}
	const audio = "audio"
	in, out := slices.Contains(inputModalities, audio), slices.Contains(outputModalities, audio)
	switch {
	case in && out:
		return canonical.RealtimeSessionConversation
	case in:
		return canonical.RealtimeSessionTranscription
	case out:
		return canonical.RealtimeSessionTTS
	}
	return ""
}

func RealtimeSessionServed(in, out *catgen.Endpoint, kind canonical.RealtimeSessionKind) bool {
	if in == nil || out == nil || codecs.Wire(in) == codecs.Wire(out) {
		return true
	}
	inWire, outWire := codecs.Wire(in), codecs.Wire(out)
	client, known := realtimeDialects[inWire]
	upstream, served := realtimeDialects[outWire]
	if !known || !served {
		return true
	}

	if inWire == realtimeWireOpenAI && outWire == mistral.Format {
		return false
	}

	if in.Format == openai.Format && outWire == openailive.Format {
		return false
	}
	if want := realtimeSessionsOf(kind); want != 0 {
		return client.client&want != 0 && upstream.upstream&want != 0
	}
	return client.client&upstream.upstream != 0
}

// RealtimeSharedSessionKind handles realtime shared session kind.
func RealtimeSharedSessionKind(in, out *catgen.Endpoint, kind canonical.RealtimeSessionKind) canonical.RealtimeSessionKind {
	if kind != "" || in == nil || out == nil || codecs.Wire(in) == codecs.Wire(out) {
		return kind
	}
	if !RealtimeSessionServed(in, out, "") {
		return ""
	}
	switch realtimeDialects[codecs.Wire(in)].client & realtimeDialects[codecs.Wire(out)].upstream {
	case realtimeSpeech:
		return canonical.RealtimeSessionConversation
	case realtimeTranscription:
		return canonical.RealtimeSessionTranscription
	case realtimeSynthesis:
		return canonical.RealtimeSessionTTS
	}
	return ""
}

func RealtimeNeedsClientSessionKind(in, out *catgen.Endpoint) bool {
	if in == nil || out == nil || codecs.Wire(in) == codecs.Wire(out) {
		return false
	}
	client, known := realtimeDialects[codecs.Wire(in)]
	upstream, served := realtimeDialects[codecs.Wire(out)]
	if !known || !served {
		return false
	}
	return client.client&^upstream.upstream != 0
}

func realtimeSessionEndpoint(ep *catgen.Endpoint) bool {
	return ep.EndpointType == catgen.EndpointTypeIDRealtime && ep.Transport == catgen.EndpointTransportWebsocket &&
		ep.Runtime.Supported && ep.VersionOf == nil && codecs.Supported(ep)
}

func realtimeDefaultDialect(ep *catgen.Endpoint) bool {
	if ep.Format == "openai_realtime" {
		return ep.Provider == "openai"
	}
	return codecs.Wire(ep) == codecs.Wire(&catgen.Endpoint{Format: ep.Format})
}

func realtimePair(in, out *catgen.Endpoint) bool {
	if in.Format == out.Format && in.Operation == out.Operation && out.Eligibility.ClientInbound {
		return false
	}
	if !catalog.ResourceAddressCompatible(in, out) {
		return false
	}
	return RealtimeSessionServed(in, out, "")
}

var realtimeConversions = sync.OnceValue(func() []CrossFormatConversion {
	var inbound, outbound []*catgen.Endpoint
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !realtimeSessionEndpoint(ep) {
			continue
		}
		if ep.Eligibility.ClientInbound {
			inbound = append(inbound, ep)
		}
		if ep.Eligibility.ProviderOutbound {
			outbound = append(outbound, ep)
		}
	}
	sort.Slice(inbound, func(i, j int) bool {
		if a, b := realtimeDefaultDialect(inbound[i]), realtimeDefaultDialect(inbound[j]); a != b {
			return a
		}
		return inbound[i].Key < inbound[j].Key
	})
	type groupOut struct{ format, operation, outbound string }
	seen := map[groupOut]bool{}
	var out []CrossFormatConversion
	for _, in := range inbound {
		for _, o := range outbound {
			key := groupOut{in.Format, in.Operation, o.Key}
			if seen[key] || !realtimePair(in, o) {
				continue
			}
			seen[key] = true
			out = append(out, CrossFormatConversion{InboundCatalogEndpointID: in.Key, OutboundCatalogEndpointID: o.Key})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InboundCatalogEndpointID != out[j].InboundCatalogEndpointID {
			return out[i].InboundCatalogEndpointID < out[j].InboundCatalogEndpointID
		}
		return out[i].OutboundCatalogEndpointID < out[j].OutboundCatalogEndpointID
	})
	return out
})

// RealtimeConversions handles realtime conversions.
func RealtimeConversions() []CrossFormatConversion {
	return append([]CrossFormatConversion(nil), realtimeConversions()...)
}
