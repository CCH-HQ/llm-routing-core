// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"sync"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

const imageURLProbe = "https://image-reference-probe.invalid/reference.png"

var imageURLProbePNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01,
	0x00, 0x00, 0x00, 0x01, 0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x44, 0x41,
	0x54, 0x78, 0xda, 0x63, 0x64, 0x60, 0xf8, 0x5f, 0x0f, 0x00, 0x02, 0x87, 0x01, 0x80, 0xeb, 0x47, 0xba, 0x92, 0x00, 0x00,
	0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

type imageURLCarriage struct {
	source, mask bool
}

var imageURLCarriages sync.Map

// ImageURLReferenceServedBy reports whether image URL reference served by.
func ImageURLReferenceServedBy(inboundKey, outboundKey string, source, mask bool) bool {
	if !source && !mask {
		return true
	}
	out, ok := catalog.EndpointByID(outboundKey)
	if !ok || out == nil {
		return false
	}
	if out.EndpointType != "image" {
		return true
	}
	if in, ok := catalog.EndpointByID(inboundKey); ok && in != nil &&
		in.Format == out.Format && in.RequestBodyKind == out.RequestBodyKind && catalog.RequestShapeCompatible(in, out) {
		return true
	}
	return ImageURLReferenceCarried(out.Key, source, mask)
}

// ImageURLReferenceCarried reports whether image URL reference carried.
func ImageURLReferenceCarried(outboundKey string, source, mask bool) bool {
	if !source && !mask {
		return true
	}
	ep, ok := catalog.EndpointByID(outboundKey)
	if !ok || ep == nil || ep.EndpointType != "image" {
		return false
	}
	cached, ok := imageURLCarriages.Load(ep.Key)
	if !ok {
		cached, _ = imageURLCarriages.LoadOrStore(ep.Key, probeImageURLCarriage(ep.Key))
	}
	carriage := cached.(imageURLCarriage)
	return (!source || carriage.source) && (!mask || carriage.mask)
}

func probeImageURLCarriage(key string) imageURLCarriage {
	remote := canonical.MediaRef{Kind: canonical.MediaKindImage, MIMEType: "image/png", SourcePath: imageURLProbe}
	inline := canonical.MediaRef{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: imageURLProbePNG, SizeBytes: int64(len(imageURLProbePNG))}
	maskBytes := append(append([]byte(nil), imageURLProbePNG...), "mask-reference-probe"...)
	inlineMask := canonical.MediaRef{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: maskBytes, SizeBytes: int64(len(maskBytes))}

	var out imageURLCarriage
	body, err := encodeImageProbe(key, []canonical.MediaRef{remote}, nil)
	out.source = err == nil && bytes.Contains(body, []byte(imageURLProbe))

	if _, err := encodeImageProbe(key, []canonical.MediaRef{inline}, nil); err != nil {
		return out
	}
	body, err = encodeImageProbe(key, []canonical.MediaRef{inline}, &inlineMask)
	carriesMasks := err == nil && (bytes.Contains(body, maskBytes) || bytes.Contains(body, []byte(base64.StdEncoding.EncodeToString(maskBytes))))
	if !carriesMasks {
		out.mask = true
		return out
	}
	body, err = encodeImageProbe(key, []canonical.MediaRef{inline}, &remote)
	out.mask = err == nil && bytes.Contains(body, []byte(imageURLProbe))
	return out
}

func encodeImageProbe(key string, sources []canonical.MediaRef, mask *canonical.MediaRef) ([]byte, error) {
	ep, ok := catalog.EndpointByID(key)
	if !ok {
		return nil, fmt.Errorf("builtin: catalog endpoint %q not found", key)
	}
	adapter, ok := NewAdapter(catalog.AdapterFor(ep))
	if !ok {
		return nil, fmt.Errorf("builtin: endpoint %s has no adapter", ep.Key)
	}
	bound, err := protocol.BindEndpoint(adapter, ep.Key)
	if err != nil {
		return nil, err
	}
	req := &canonical.Request{
		Operation:           canonical.OperationGenerate,
		OperationID:         ep.Operation,
		InboundEndpointType: ep.EndpointType,
		InboundOperation:    ep.Operation,
		Model:               "image-reference-probe",
		Image: &canonical.ImageRequest{
			Verb:         canonical.ImageVerbEdit,
			Prompt:       "probe",
			SourceImages: sources,
			Mask:         mask,
		},
		ProviderScopedFields: map[string]any{},
	}
	req.Resource.OperationID = ep.Operation
	body, err := bound.EncodeRequest(req)
	if err != nil || len(body) > 0 {
		return body, err
	}
	if qp, ok := bound.(protocol.OutboundQueryProvider); ok {
		if q := qp.OutboundQuery(req); len(q) > 0 {
			var buf bytes.Buffer
			for _, vals := range q {
				for _, v := range vals {
					buf.WriteString(v)
					buf.WriteByte('\n')
				}
			}
			return buf.Bytes(), nil
		}
	}
	return body, nil
}
