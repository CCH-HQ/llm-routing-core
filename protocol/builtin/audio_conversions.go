// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"sort"
	"sync"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var audioConversions = sync.OnceValue(func() []CrossFormatConversion {
	var eps []*catgen.Endpoint
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if ep.EndpointType != "audio" || ep.Codec == "" || !ep.Runtime.Supported {
			continue
		}
		if ep.Operation != "audio.speech" && ep.Operation != "audio.transcribe" {
			continue
		}
		eps = append(eps, ep)
	}
	var out []CrossFormatConversion
	for _, in := range eps {
		if !in.Eligibility.ClientInbound {
			continue
		}
		for _, o := range eps {

			if !o.Eligibility.ProviderOutbound || o == in || o.Operation != in.Operation || o.Format == in.Format && catalog.RequestShapeCompatible(in, o) {
				continue
			}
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

// AudioConversions handles audio conversions.
func AudioConversions() []CrossFormatConversion {
	return append([]CrossFormatConversion(nil), audioConversions()...)
}
