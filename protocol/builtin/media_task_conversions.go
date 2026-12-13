// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"sort"
	"sync"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	taskcodec "github.com/CCH-HQ/llm-routing-core/convert/mediatask"
)

func mediaTaskOutbound(ep *catgen.Endpoint) bool {
	if !ep.Eligibility.ProviderOutbound || !ep.Runtime.Supported || ep.VersionOf != nil {
		return false
	}
	if ep.AsyncTask != nil {
		return taskcodec.HasVendorCodec(ep.Key)
	}
	return syncModel3D(ep) || syncImageOutbound(ep)
}

func syncModel3D(ep *catgen.Endpoint) bool {
	return ep.AsyncTask == nil && ep.EndpointType == "model3d" && ep.Codec != "" && ep.TaskBinding == nil && ep.Operation == "model3d.generate"
}

func syncImageOutbound(ep *catgen.Endpoint) bool {
	if ep.AsyncTask != nil || ep.EndpointType != "image" || ep.Codec == "" || ep.TaskBinding != nil {
		return false
	}
	if ep.Operation != "image.generate" && ep.Operation != "image.edit" && ep.Operation != "image.upscale" {
		return false
	}
	_, ok := taskcodec.LookupSync(ep.Key)
	return ok
}

func mediaTaskInbound(ep *catgen.Endpoint) bool {
	if !ep.Eligibility.ClientInbound || !ep.Runtime.Supported {
		return false
	}
	if ep.AsyncTask == nil {
		return syncModel3D(ep)
	}
	_, err := taskcodec.LookupClient(ep.Key)
	return err == nil
}

var textOnlyModel3D = map[string]bool{"meshy.model3d.generate": true}

func syncInboundExcluded(in, out *catgen.Endpoint) bool {
	return in.AsyncTask == nil && (out.AsyncTask == nil || textOnlyModel3D[out.Key])
}

func mediaCodecConvertibleOperation(in, out *catgen.Endpoint) bool {
	switch in.EndpointType {
	case "video":
		return in.Operation == "video.generate" && out.Operation == "video.generate"
	case "model3d":
		return in.Operation == "model3d.generate" && out.Operation == "model3d.generate"
	case "image":
		return true
	default:
		return false
	}
}

func crossFormat(in, out *catgen.Endpoint) bool {
	return in.Codec != "" && out.Codec != "" && in.TaskBinding == nil && out.TaskBinding == nil &&
		in.Format != out.Format && mediaCodecConvertibleOperation(in, out)
}

func otherShape(in, out *catgen.Endpoint) bool {
	if in.Codec == "" || out.Codec == "" || in.TaskBinding != nil || out.TaskBinding != nil ||
		in.Format != out.Format || !mediaCodecConvertibleOperation(in, out) {
		return false
	}
	if in.Codec != out.Codec {
		return true
	}
	return in.EndpointType == "image" && in.Operation == out.Operation && !catalog.RequestShapeCompatible(in, out)
}

func asyncImagePairConvertible(in, out *catgen.Endpoint) bool {
	if in.Operation == "image.upscale" || out.Operation == "image.upscale" {
		return in.Operation == "image.upscale" && out.Operation == "image.upscale"
	}
	if in.Operation == "image.generate" && out.Operation == "image.edit" {
		return catalog.ImageGenerateAcceptsReference(in)
	}
	if in.Operation == "image.edit" {
		return catalog.ImageOperationServedBy("image.edit", nil, out)
	}
	return out.Operation == "image.generate"
}

func sameShapeElsewhere(in, out *catgen.Endpoint) bool {
	if (in.TaskBinding == nil) != (out.TaskBinding == nil) {
		return false
	}
	if in.TaskBinding != nil && (in.TaskBinding.Role != catgen.TaskBindingRoleDerive || out.TaskBinding.Role != catgen.TaskBindingRoleDerive) {
		return false
	}
	return catalog.SameRequestShape(in, out)
}

var mediaTaskConversions = sync.OnceValue(func() []CrossFormatConversion {
	var inbound, outbound []*catgen.Endpoint
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if ep.EndpointType != "video" && ep.EndpointType != "model3d" &&
			(ep.EndpointType != "image" || ep.Operation != "image.generate" && ep.Operation != "image.edit" && ep.Operation != "image.upscale") {
			continue
		}
		if mediaTaskInbound(ep) {
			inbound = append(inbound, ep)
		}
		if mediaTaskOutbound(ep) {
			outbound = append(outbound, ep)
		}
	}

	type pair struct{ provider, format, operation, outbound string }
	seen := map[pair]bool{}
	var out []CrossFormatConversion
	for _, in := range inbound {
		for _, o := range outbound {
			if in.EndpointType != o.EndpointType || syncInboundExcluded(in, o) {
				continue
			}
			if in.EndpointType == "image" && !asyncImagePairConvertible(in, o) {
				continue
			}
			if otherShape(in, o) {
				out = append(out, CrossFormatConversion{InboundCatalogEndpointID: in.Key, OutboundCatalogEndpointID: o.Key})
				continue
			}
			if !crossFormat(in, o) && !sameShapeElsewhere(in, o) {
				continue
			}
			if in.EndpointType != "image" {
				id := pair{in.Provider, in.Format, in.Operation, o.Key}
				if seen[id] {
					continue
				}
				seen[id] = true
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

// MediaTaskConversions handles media task conversions.
func MediaTaskConversions() []CrossFormatConversion {
	return append([]CrossFormatConversion(nil), mediaTaskConversions()...)
}
