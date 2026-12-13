// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"sort"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
)

var retrievalConversions = buildRetrievalConversions()

type retrievalIdentity struct {
	provider, format, endpointType, operation string
}

func buildRetrievalConversions() []CrossFormatConversion {
	keys := embedrerank.EndpointKeys()
	sort.Strings(keys)
	var inbound, outbound []*catgen.Endpoint
	seen := map[retrievalIdentity]struct{}{}
	for _, key := range keys {
		if _, err := embedrerank.ForEndpoint(key); err != nil {
			panic("builtin: " + err.Error())
		}
		ep := catalog.MustEndpoint(key)
		if ep.VersionOf != nil {
			continue
		}
		if ep.Eligibility.ProviderOutbound {
			outbound = append(outbound, ep)
		}
		if !ep.Eligibility.ClientInbound {
			continue
		}
		identity := retrievalIdentity{ep.Provider, ep.Format, ep.EndpointType, ep.Operation}
		if _, dup := seen[identity]; dup {
			continue
		}
		seen[identity] = struct{}{}
		inbound = append(inbound, ep)
	}
	var out []CrossFormatConversion
	for _, in := range inbound {
		for _, ob := range outbound {
			if in.EndpointType != ob.EndpointType || catalog.SameFormat(in, ob) {
				continue
			}
			out = append(out, CrossFormatConversion{InboundCatalogEndpointID: in.Key, OutboundCatalogEndpointID: ob.Key})
		}
	}
	return out
}

// RetrievalConversions handles retrieval conversions.
func RetrievalConversions() []CrossFormatConversion {
	return append([]CrossFormatConversion(nil), retrievalConversions...)
}

var embeddingProjections = buildEmbeddingProjections()

func buildEmbeddingProjections() []CrossFormatConversion {
	keys := embedrerank.EndpointKeys()
	sort.Strings(keys)
	var inbound []*catgen.Endpoint
	for _, id := range []string{anthropicMessagesEndpointID, openAIChatEndpointID, openAIResponsesEndpointID, geminiGenerateContentEndpoint, geminiInteractionsEndpointID} {
		ep, ok := catalog.EndpointByID(id)
		if !ok {
			panic("builtin: conversation endpoint " + id + " is not in the endpoint catalog")
		}
		inbound = append(inbound, ep)
	}
	var outbound []*catgen.Endpoint
	seen := map[retrievalIdentity]struct{}{}
	for _, key := range keys {
		if _, err := embedrerank.ForEndpoint(key); err != nil {
			panic("builtin: " + err.Error())
		}
		ep := catalog.MustEndpoint(key)
		if ep.VersionOf != nil {
			continue
		}
		switch {
		case ep.EndpointType == catgen.EndpointTypeIDEmbedding && ep.Eligibility.ProviderOutbound:
			outbound = append(outbound, ep)
		case ep.EndpointType == catgen.EndpointTypeIDRerank && ep.Eligibility.ClientInbound:
			identity := retrievalIdentity{ep.Provider, ep.Format, ep.EndpointType, ep.Operation}
			if _, dup := seen[identity]; !dup {
				seen[identity] = struct{}{}
				inbound = append(inbound, ep)
			}
		}
	}
	var out []CrossFormatConversion
	for _, in := range inbound {
		for _, ob := range outbound {
			if !catalog.CrossEndpointTypeAllowed(in, ob) {
				panic("builtin: the endpoint catalog does not declare the projection " + in.Key + " -> " + ob.Key)
			}
			out = append(out, CrossFormatConversion{InboundCatalogEndpointID: in.Key, OutboundCatalogEndpointID: ob.Key})
		}
	}
	return out
}

// EmbeddingProjections handles embedding projections.
func EmbeddingProjections() []CrossFormatConversion {
	return append([]CrossFormatConversion(nil), embeddingProjections...)
}
