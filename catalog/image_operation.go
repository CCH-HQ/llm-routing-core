// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"

const (
	imageGenerateOperation = "image.generate"
	imageEditOperation     = "image.edit"
)

var imageOutputOperations = map[string]bool{
	imageGenerateOperation: true,
	imageEditOperation:     true,
	"image.variation":      true,
	"image.upscale":        true,
}

var referenceImageGenerateFormats = map[string]bool{
	"ark": true, "dashscope": true, "minimax": true, "kling": true, "runway": true, "replicate": true,
	"fal": true, "google_gemini": true, "siliconflow": true, "aliyun_yike": true,
}

var referenceImageGenerateEndpoints = map[string]bool{
	"stability.image.generate~ultra": true,
	"stability.image.generate~sd3":   true,
}

func ImageGenerateAcceptsReference(ep *catgen.Endpoint) bool {
	return ep != nil && SameOperation(ep.Operation, imageGenerateOperation) &&
		(referenceImageGenerateFormats[ep.Format] || referenceImageGenerateEndpoints[ep.Key])
}

func ImageOutputOperation(operation string) bool {
	return imageOutputOperations[OperationID(operation)]
}

func ImageOperationServedBy(needed string, inbound, outbound *catgen.Endpoint) bool {
	if outbound == nil {
		return false
	}
	if inbound != nil && inbound.Format == outbound.Format && SameOperation(inbound.Operation, outbound.Operation) {
		if needed == imageEditOperation && SameOperation(outbound.Operation, imageGenerateOperation) {
			return inbound.Key == outbound.Key || ImageGenerateAcceptsReference(outbound)
		}
		return true
	}
	if SameOperation(needed, outbound.Operation) {
		return true
	}
	return needed == imageEditOperation && ImageGenerateAcceptsReference(outbound)
}

func ImageFileReferenceServedBy(inbound, outbound *catgen.Endpoint) bool {
	if inbound == nil || outbound == nil {
		return false
	}
	return outbound.EndpointType == catgen.EndpointTypeIDImage &&
		outbound.Format == inbound.Format &&
		outbound.RequestBodyKind != catgen.EndpointRequestBodyKindMultipart
}
