// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestEvaluationProjectionsCoverEvaluationInboundsAndConversationExits(t *testing.T) {
	t.Parallel()
	projections := EvaluationProjections()
	require.NotEmpty(t, projections)

	copyCheck := EvaluationProjections()
	copyCheck[0] = CrossFormatConversion{}
	require.NotEqual(t, CrossFormatConversion{}, EvaluationProjections()[0])

	seen := make(map[CrossFormatConversion]struct{}, len(projections))
	pairs := make(map[[2]string]bool, len(projections))
	type inboundIdentity struct{ provider, format, endpointType, operation string }
	inboundByIdentity := map[inboundIdentity]string{}

	for _, projection := range projections {
		_, duplicate := seen[projection]
		require.False(t, duplicate, "duplicate projection %+v", projection)
		seen[projection] = struct{}{}
		pairs[[2]string{projection.InboundCatalogEndpointID, projection.OutboundCatalogEndpointID}] = true

		inbound := resolveCrossFormatEndpoint(t, projection.InboundCatalogEndpointID)
		outbound := resolveCrossFormatEndpoint(t, projection.OutboundCatalogEndpointID)
		require.True(t, inbound.Endpoint.Eligibility.ClientInbound)
		require.Equal(t, catgen.EndpointTypeIDEvaluation, inbound.Endpoint.EndpointType)
		require.Nil(t, inbound.Endpoint.VersionOf)

		require.True(t, outbound.Endpoint.Eligibility.ProviderOutbound)
		require.True(t, outbound.Endpoint.Runtime.Supported)
		require.Equal(t, catgen.EndpointTypeIDConversation, outbound.Endpoint.EndpointType)
		require.Nil(t, outbound.Endpoint.VersionOf)
		require.NotEmpty(t, outbound.Endpoint.Codec)
		require.Equal(t, catgen.EndpointTransportHTTP, outbound.Endpoint.Transport)
		require.True(t, catalog.OperationOf(outbound.Endpoint).Inference)
		require.True(t, catalog.CrossEndpointTypeAllowed(inbound.Endpoint, outbound.Endpoint))

		id := inboundIdentity{inbound.Endpoint.Provider, inbound.Endpoint.Format, inbound.Endpoint.EndpointType, inbound.Endpoint.Operation}
		if prev, ok := inboundByIdentity[id]; ok {
			require.Equal(t, prev, inbound.Endpoint.Key, "inbound identity %+v declared by two endpoints", id)
		}
		inboundByIdentity[id] = inbound.Endpoint.Key
	}

	// All four client-inbound evaluation endpoints project onto core and engine-backed conversation exits.
	for _, inKey := range []string{
		openAIDecisionsEndpointID,
		typeSafeSystemOneEndpointID,
		googleDecisionsEndpointID,
		dashScopeSystemOneEndpointID,
	} {
		for _, outID := range []string{
			openAIChatEndpointID,
			openAIResponsesEndpointID,
			anthropicMessagesEndpointID,
			geminiGenerateContentEndpoint,
			geminiInteractionsEndpointID,
			gnfziqdConverseEndpointID,
			mistralChatEndpointID,
			cohereChatEndpointID,
			ollamaNativeChatEndpointID,
			dashscopeNativeChatEndpointID,
			hunyuanTC3ChatEndpointID,
		} {
			outKey := resolveCrossFormatEndpoint(t, outID).Endpoint.Key
			require.True(t, pairs[[2]string{inKey, outKey}], "%s -> %s", inKey, outKey)
		}
	}

	// Non-inference conversation resource endpoints, version variants, websocket-only endpoints,
	// and non-conversation endpoints must NOT appear as evaluation projection targets.
	for _, excluded := range []string{
		"google.conversation.interactions.get",
		"google.conversation.interactions.delete",
		"google.conversation.interactions.cancel",
		"xai.conversation.deferred_completion.get",
		"google.conversation.gemini_generate_content.create~v1",
		"google.conversation.interactions.create~v1",
		"openai.conversation.responses.create~websocket",
		"openai.embedding.create",
		"openai.image.generate",
		"openai.audio.speech",
		"openai.moderation.create",
	} {
		require.False(t, pairs[[2]string{openAIDecisionsEndpointID, excluded}], "must not project evaluation onto %s", excluded)
	}
}
