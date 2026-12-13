// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"sort"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var evaluationProjections = buildEvaluationProjections()

func buildEvaluationProjections() []CrossFormatConversion {
	var inbound, outbound []*catgen.Endpoint
	seen := map[retrievalIdentity]struct{}{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Runtime.Supported || ep.VersionOf != nil {
			continue
		}
		switch {
		case ep.EndpointType == catgen.EndpointTypeIDEvaluation && ep.Eligibility.ClientInbound:
			identity := retrievalIdentity{ep.Provider, ep.Format, ep.EndpointType, ep.Operation}
			if _, dup := seen[identity]; dup {
				continue
			}
			seen[identity] = struct{}{}
			inbound = append(inbound, ep)
		case ep.EndpointType == catgen.EndpointTypeIDConversation &&
			ep.Eligibility.ProviderOutbound &&
			ep.Codec != "" &&
			ep.Transport == catgen.EndpointTransportHTTP &&
			catalog.OperationOf(ep).Inference:
			outbound = append(outbound, ep)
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
	sort.Slice(out, func(i, j int) bool {
		if out[i].InboundCatalogEndpointID != out[j].InboundCatalogEndpointID {
			return out[i].InboundCatalogEndpointID < out[j].InboundCatalogEndpointID
		}
		return out[i].OutboundCatalogEndpointID < out[j].OutboundCatalogEndpointID
	})
	return out
}

// EvaluationProjections returns cross-endpoint projections from client-inbound
// evaluation endpoints to provider-outbound conversation inference endpoints.
func EvaluationProjections() []CrossFormatConversion {
	return append([]CrossFormatConversion(nil), evaluationProjections...)
}
