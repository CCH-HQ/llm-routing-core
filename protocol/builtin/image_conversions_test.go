// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestImageConversionsIncludeVertexImagenInboundAndOutbound(t *testing.T) {
	t.Parallel()

	conversions := ImageConversions()
	require.NotEmpty(t, conversions)

	copyCheck := ImageConversions()
	copyCheck[0] = CrossFormatConversion{}
	require.NotEqual(t, CrossFormatConversion{}, ImageConversions()[0])

	seen := make(map[CrossFormatConversion]struct{}, len(conversions))
	pairs := make(map[[2]string]bool, len(conversions))
	for _, conversion := range conversions {
		_, duplicate := seen[conversion]
		require.False(t, duplicate, "duplicate image conversion %+v", conversion)
		seen[conversion] = struct{}{}
		pairs[[2]string{conversion.InboundCatalogEndpointID, conversion.OutboundCatalogEndpointID}] = true

		inbound := resolveCrossFormatEndpoint(t, conversion.InboundCatalogEndpointID)
		outbound := resolveCrossFormatEndpoint(t, conversion.OutboundCatalogEndpointID)
		require.Equal(t, catgen.EndpointTypeIDImage, inbound.Endpoint.EndpointType)
		require.Equal(t, catgen.EndpointTypeIDImage, outbound.Endpoint.EndpointType)
		require.False(t, catalog.SameFormat(inbound.Endpoint, outbound.Endpoint) && catalog.RequestShapeCompatible(inbound.Endpoint, outbound.Endpoint))
		require.True(t, inbound.Endpoint.Eligibility.ClientInbound)
		require.Nil(t, inbound.Endpoint.AsyncTask)
		require.True(t, outbound.Endpoint.Eligibility.ProviderOutbound)
		if inbound.Endpoint.Operation == "image.generate" && outbound.Endpoint.Operation == "image.edit" {
			require.True(t, catalog.ImageGenerateAcceptsReference(inbound.Endpoint))
			require.True(t, catalog.ImageOperationServedBy("image.edit", inbound.Endpoint, outbound.Endpoint))
		} else {
			require.True(t, catalog.ImageOperationServedBy(inbound.Endpoint.Operation, nil, outbound.Endpoint))
		}
	}

	const vertexImagen = "google.image.generate~vertex"
	for _, outKey := range []string{
		"openai.image.generate",
		"xai.image.generate",
		"ark.image.generate",
		"dashscope.image.generate",
		"minimax.image.generate",
		"stability.image.generate",
		"fal.image.generate",
		"replicate.image.generate",
		"runway.image.generate",
	} {
		require.True(t, pairs[[2]string{vertexImagen, outKey}], "%s -> %s", vertexImagen, outKey)
	}
	for _, inKey := range []string{
		"openai.image.generate",
		"openai.image.edit",
		"stability.image.edit",
	} {
		require.True(t, pairs[[2]string{inKey, vertexImagen}], "%s -> %s", inKey, vertexImagen)
	}
	require.True(t, pairs[[2]string{vertexImagen, "openai.image.edit"}])
	require.True(t, pairs[[2]string{"dashscope.image.generate", "dashscope.image.generate~async"}])
	require.True(t, pairs[[2]string{"stability.image.generate~sd3", "openai.image.edit"}])
	require.False(t, pairs[[2]string{"stability.image.generate", "openai.image.edit"}])
	require.False(t, pairs[[2]string{"openai.image.edit", "xai.image.generate"}])
	require.False(t, pairs[[2]string{"xai.image.generate", "openai.image.edit"}])
}

func TestVertexImagenInboundRoundTripThroughBuiltinAdapters(t *testing.T) {
	t.Parallel()

	inbound := resolveCrossFormatEndpoint(t, "google.image.generate~vertex")
	outbound := resolveCrossFormatEndpoint(t, "openai.image.generate")
	inAdapter := boundBuiltinAdapter(t, inbound)
	outAdapter := boundBuiltinAdapter(t, outbound)

	headers := http.Header{
		"X-Gateway-Request-Path": {"/v1/projects/demo/locations/us-central1/publishers/google/models/imagen-3.0-generate-002:predict"},
	}
	reqBody := []byte(`{"instances":[{"prompt":"a ceramic teapot on a wooden desk"}],"parameters":{"sampleCount":1,"aspectRatio":"1:1"}}`)
	decoded, err := inAdapter.DecodeRequest(reqBody, headers)
	require.NoError(t, err)
	require.NotNil(t, decoded.Image)
	require.Equal(t, "a ceramic teapot on a wooden desk", decoded.Image.Prompt)

	decoded.Model = "gpt-image-1"
	encodedReq, err := outAdapter.EncodeRequest(decoded)
	require.NoError(t, err)
	require.NotEmpty(t, encodedReq)

	const png1x1 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="
	resp := &canonical.Response{
		Resource: canonical.CanonicalResource{OperationID: "image.generate"},
		Choices: []canonical.Choice{{
			Index: 0,
			Message: canonical.Message{
				Role: canonical.RoleAssistant,
				Content: []canonical.ContentBlock{{
					Type:  canonical.ContentTypeImage,
					Image: &canonical.ImageContent{Data: png1x1, MediaType: "image/png", RevisedPrompt: "a ceramic teapot"},
				}},
			},
		}},
	}
	clientBody, err := inAdapter.EncodeResponse(resp)
	require.NoError(t, err)

	var wire struct {
		Predictions []struct {
			BytesBase64Encoded string `json:"bytesBase64Encoded"`
			MimeType           string `json:"mimeType"`
			Prompt             string `json:"prompt"`
		} `json:"predictions"`
	}
	require.NoError(t, json.Unmarshal(clientBody, &wire))
	require.Len(t, wire.Predictions, 1)
	require.Equal(t, png1x1, wire.Predictions[0].BytesBase64Encoded)
	require.Equal(t, "image/png", wire.Predictions[0].MimeType)
	require.Equal(t, "a ceramic teapot", wire.Predictions[0].Prompt)
}
