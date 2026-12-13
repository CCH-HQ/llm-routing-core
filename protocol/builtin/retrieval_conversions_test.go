// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestRetrievalConversionsRegisterEachInboundIdentityOnce(t *testing.T) {
	t.Parallel()
	type identity struct{ provider, format, endpointType, operation string }
	inboundOf := map[identity]string{}
	for _, conversion := range RetrievalConversions() {
		ep := catalog.MustEndpoint(conversion.InboundCatalogEndpointID)
		id := identity{ep.Provider, ep.Format, ep.EndpointType, ep.Operation}
		if prev, ok := inboundOf[id]; ok {
			require.Equal(t, prev, ep.Key, "inbound identity %+v is declared by two endpoints", id)
		}
		inboundOf[id] = ep.Key
	}
	pairs := map[[2]string]bool{}
	for _, conversion := range RetrievalConversions() {
		pairs[[2]string{conversion.InboundCatalogEndpointID, conversion.OutboundCatalogEndpointID}] = true
	}
	require.True(t, pairs[[2]string{"openai.embedding.create", "google.embedding.batch_create"}])
	require.True(t, pairs[[2]string{"google.embedding.batch_create", "cohere.embedding.create"}])
	require.True(t, pairs[[2]string{"cohere.rerank.create", "tei.rerank.create"}])
	require.False(t, pairs[[2]string{"cohere.rerank.create~v1", "tei.rerank.create"}], "the v1 variant shares the /v2/rerank inbound identity")
	require.True(t, pairs[[2]string{"openai.embedding.create", "voyage.embedding.create~contextualized"}])
	require.False(t, pairs[[2]string{"voyage.embedding.create~contextualized", "openai.embedding.create"}], "the contextualized variant shares the text embedding inbound identity")
	require.True(t, pairs[[2]string{"google.embedding.batch_create", "google.embedding.create"}], "one wire format, two operations")
	require.True(t, pairs[[2]string{"google.embedding.create", "google.embedding.batch_create"}], "one wire format, two operations")
	require.False(t, pairs[[2]string{"google.embedding.create", "google.embedding.create~vertex"}], "same format and operation: passthrough")
	require.False(t, pairs[[2]string{"openai.embedding.create", "cohere.rerank.create"}])
}

func TestEmbeddingProjectionsCoverConversationAndRerankInbounds(t *testing.T) {
	t.Parallel()
	projections := EmbeddingProjections()
	require.NotEmpty(t, projections)

	copyCheck := EmbeddingProjections()
	copyCheck[0] = CrossFormatConversion{}
	require.NotEqual(t, CrossFormatConversion{}, EmbeddingProjections()[0])

	seen := make(map[CrossFormatConversion]struct{}, len(projections))
	pairs := make(map[[2]string]bool, len(projections))
	for _, projection := range projections {
		_, duplicate := seen[projection]
		require.False(t, duplicate, "duplicate projection %+v", projection)
		seen[projection] = struct{}{}
		pairs[[2]string{projection.InboundCatalogEndpointID, projection.OutboundCatalogEndpointID}] = true

		inbound := resolveCrossFormatEndpoint(t, projection.InboundCatalogEndpointID)
		outbound := resolveCrossFormatEndpoint(t, projection.OutboundCatalogEndpointID)
		require.True(t, inbound.Endpoint.Eligibility.ClientInbound)
		require.True(t, outbound.Endpoint.Eligibility.ProviderOutbound)
		require.Equal(t, catgen.EndpointTypeIDEmbedding, outbound.Endpoint.EndpointType)
		require.Nil(t, outbound.Endpoint.VersionOf)
		require.True(t, catalog.CrossEndpointTypeAllowed(inbound.Endpoint, outbound.Endpoint))
	}

	for _, id := range []string{
		anthropicMessagesEndpointID,
		openAIChatEndpointID,
		openAIResponsesEndpointID,
		geminiGenerateContentEndpoint,
		geminiInteractionsEndpointID,
		"cohere.rerank.create",
	} {
		inKey := resolveCrossFormatEndpoint(t, id).Endpoint.Key
		require.True(t, pairs[[2]string{inKey, "openai.embedding.create"}], "%s -> openai.embedding.create", inKey)
		require.True(t, pairs[[2]string{inKey, "google.embedding.batch_create"}], "%s -> google.embedding.batch_create", inKey)
	}
	require.True(t, pairs[[2]string{geminiInteractionsEndpointID, "voyage.embedding.create~contextualized"}])
}

func boundBuiltinAdapter(t *testing.T, resolved catalog.Resolved) protocol.Adapter {
	t.Helper()
	adapter, err := protocol.BindEndpoint(builtinAdapter(t, resolved.Adapter), resolved.Endpoint.Key)
	require.NoError(t, err)
	return adapter
}
