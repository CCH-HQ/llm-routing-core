// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"sort"
	"sync"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol/imagegen"
)

func imageAdapterCarries(ep *catgen.Endpoint) bool {
	switch catalog.AdapterFor(ep) {
	case "openaicompat":
		return ep.Format == "openai_compatible" || ep.Format == "xai"
	case "gemini":
		return ep.Format == "google_gemini"
	}
	return imagegen.Handles(ep.Key)
}

var imageConversions = sync.OnceValue(func() []CrossFormatConversion {
	var inbound, outbound []*catgen.Endpoint
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if ep.EndpointType != "image" || !ep.Runtime.Supported || ep.TaskBinding != nil || !imageAdapterCarries(ep) {
			continue
		}
		if ep.Operation != "image.generate" && ep.Operation != "image.edit" {
			continue
		}
		if ep.Eligibility.ClientInbound && ep.AsyncTask == nil {
			inbound = append(inbound, ep)
		}
		if ep.Eligibility.ProviderOutbound {
			outbound = append(outbound, ep)
		}
	}
	var out []CrossFormatConversion
	for _, in := range inbound {
		for _, o := range outbound {
			if in.Key == o.Key || (catalog.SameFormat(in, o) && catalog.RequestShapeCompatible(in, o)) {
				continue
			}
			if !imagePairConvertible(in, o) {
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

func imagePairConvertible(in, out *catgen.Endpoint) bool {
	switch in.Operation {
	case "image.generate":
		if out.Operation == "image.generate" {
			return true
		}
		return out.Operation == "image.edit" && catalog.ImageGenerateAcceptsReference(in)
	case "image.edit":
		return catalog.ImageOperationServedBy("image.edit", nil, out)
	}
	return false
}

// ImageConversions handles image conversions.
func ImageConversions() []CrossFormatConversion {
	return append([]CrossFormatConversion(nil), imageConversions()...)
}
