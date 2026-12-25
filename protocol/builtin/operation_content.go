// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

const (
	openAIDecisionsEndpointID                 = "openai.evaluation.create"
	typeSafeSystemOneEndpointID               = "typesafe.evaluation.create"
	googleDecisionsEndpointID                 = "google.evaluation.create"
	dashScopeSystemOneEndpointID              = "dashscope.evaluation.create"
	cloudflareClefEndpointID                  = "cloudflare.evaluation.create"
	openAIModerationEndpointID                = "openai.moderation.create"
	mistralModerationEndpointID               = "mistral.moderation.create"
	mistralChatModerationEndpointID           = "mistral.moderation.create~chat"
	googleModelArmorEndpointID                = "google.moderation.create~model_armor"
	azureContentSafetyModerationEndpointID    = "azure_content_safety.moderation.create"
	anthropicTokenCountEndpointID             = "anthropic.token_count.create"
	googleTokenCountEndpointID                = "google.token_count.create"
	googleVertexTokenCountEndpointID          = "google.token_count.create~vertex"
	googleVertexExpressTokenCountEndpointID   = "google.token_count.create~vertex_express"
	googleVertexAnthropicTokenCountEndpointID = "google.token_count.create~vertex_anthropic"
	gnfziqdAnthropicTokenCountID              = "amazon_bedrock.token_count.create~anthropic"
	gnfziqdAnthropicTokenCountSigV4           = "amazon_bedrock.token_count.create~anthropic_sigv4"
	bedrockTokenCountEndpointID               = "amazon_bedrock.token_count.create"
	bedrockTokenCountSigV4EndpointID          = "amazon_bedrock.token_count.create~sigv4"
	azureAnthropicTokenCountEndpointID        = "azure.token_count.create~anthropic"
	arkTokenCountEndpointID                   = "ark.token_count.create"
)

var operationContentConversions = []CrossFormatConversion{
	{InboundCatalogEndpointID: openAIDecisionsEndpointID, OutboundCatalogEndpointID: typeSafeSystemOneEndpointID},
	{InboundCatalogEndpointID: typeSafeSystemOneEndpointID, OutboundCatalogEndpointID: openAIDecisionsEndpointID},
	{InboundCatalogEndpointID: openAIDecisionsEndpointID, OutboundCatalogEndpointID: googleDecisionsEndpointID},
	{InboundCatalogEndpointID: googleDecisionsEndpointID, OutboundCatalogEndpointID: openAIDecisionsEndpointID},
	{InboundCatalogEndpointID: typeSafeSystemOneEndpointID, OutboundCatalogEndpointID: googleDecisionsEndpointID},
	{InboundCatalogEndpointID: googleDecisionsEndpointID, OutboundCatalogEndpointID: typeSafeSystemOneEndpointID},
	{InboundCatalogEndpointID: openAIDecisionsEndpointID, OutboundCatalogEndpointID: dashScopeSystemOneEndpointID},
	{InboundCatalogEndpointID: dashScopeSystemOneEndpointID, OutboundCatalogEndpointID: openAIDecisionsEndpointID},
	{InboundCatalogEndpointID: googleDecisionsEndpointID, OutboundCatalogEndpointID: dashScopeSystemOneEndpointID},
	{InboundCatalogEndpointID: dashScopeSystemOneEndpointID, OutboundCatalogEndpointID: googleDecisionsEndpointID},
	{InboundCatalogEndpointID: openAIDecisionsEndpointID, OutboundCatalogEndpointID: cloudflareClefEndpointID},
	{InboundCatalogEndpointID: cloudflareClefEndpointID, OutboundCatalogEndpointID: openAIDecisionsEndpointID},
	{InboundCatalogEndpointID: typeSafeSystemOneEndpointID, OutboundCatalogEndpointID: cloudflareClefEndpointID},
	{InboundCatalogEndpointID: cloudflareClefEndpointID, OutboundCatalogEndpointID: typeSafeSystemOneEndpointID},
	{InboundCatalogEndpointID: googleDecisionsEndpointID, OutboundCatalogEndpointID: cloudflareClefEndpointID},
	{InboundCatalogEndpointID: cloudflareClefEndpointID, OutboundCatalogEndpointID: googleDecisionsEndpointID},
	{InboundCatalogEndpointID: dashScopeSystemOneEndpointID, OutboundCatalogEndpointID: cloudflareClefEndpointID},
	{InboundCatalogEndpointID: cloudflareClefEndpointID, OutboundCatalogEndpointID: dashScopeSystemOneEndpointID},
	{InboundCatalogEndpointID: openAIModerationEndpointID, OutboundCatalogEndpointID: mistralModerationEndpointID},
	{InboundCatalogEndpointID: mistralModerationEndpointID, OutboundCatalogEndpointID: openAIModerationEndpointID},
	{InboundCatalogEndpointID: openAIModerationEndpointID, OutboundCatalogEndpointID: mistralChatModerationEndpointID},
	{InboundCatalogEndpointID: mistralModerationEndpointID, OutboundCatalogEndpointID: mistralChatModerationEndpointID},
	{InboundCatalogEndpointID: mistralChatModerationEndpointID, OutboundCatalogEndpointID: mistralModerationEndpointID},
	{InboundCatalogEndpointID: openAIModerationEndpointID, OutboundCatalogEndpointID: googleModelArmorEndpointID},
	{InboundCatalogEndpointID: googleModelArmorEndpointID, OutboundCatalogEndpointID: openAIModerationEndpointID},
	{InboundCatalogEndpointID: mistralModerationEndpointID, OutboundCatalogEndpointID: googleModelArmorEndpointID},
	{InboundCatalogEndpointID: googleModelArmorEndpointID, OutboundCatalogEndpointID: mistralModerationEndpointID},
	{InboundCatalogEndpointID: mistralChatModerationEndpointID, OutboundCatalogEndpointID: googleModelArmorEndpointID},
	{InboundCatalogEndpointID: googleModelArmorEndpointID, OutboundCatalogEndpointID: mistralChatModerationEndpointID},
	{InboundCatalogEndpointID: openAIModerationEndpointID, OutboundCatalogEndpointID: azureContentSafetyModerationEndpointID},
	{InboundCatalogEndpointID: azureContentSafetyModerationEndpointID, OutboundCatalogEndpointID: openAIModerationEndpointID},
	{InboundCatalogEndpointID: mistralModerationEndpointID, OutboundCatalogEndpointID: azureContentSafetyModerationEndpointID},
	{InboundCatalogEndpointID: mistralChatModerationEndpointID, OutboundCatalogEndpointID: azureContentSafetyModerationEndpointID},
	{InboundCatalogEndpointID: azureContentSafetyModerationEndpointID, OutboundCatalogEndpointID: mistralModerationEndpointID},
	{InboundCatalogEndpointID: azureContentSafetyModerationEndpointID, OutboundCatalogEndpointID: mistralChatModerationEndpointID},
	{InboundCatalogEndpointID: googleModelArmorEndpointID, OutboundCatalogEndpointID: azureContentSafetyModerationEndpointID},
	{InboundCatalogEndpointID: azureContentSafetyModerationEndpointID, OutboundCatalogEndpointID: googleModelArmorEndpointID},
	{InboundCatalogEndpointID: anthropicTokenCountEndpointID, OutboundCatalogEndpointID: googleTokenCountEndpointID},
	{InboundCatalogEndpointID: googleTokenCountEndpointID, OutboundCatalogEndpointID: anthropicTokenCountEndpointID},
	{InboundCatalogEndpointID: anthropicTokenCountEndpointID, OutboundCatalogEndpointID: googleVertexTokenCountEndpointID},
	{InboundCatalogEndpointID: anthropicTokenCountEndpointID, OutboundCatalogEndpointID: googleVertexExpressTokenCountEndpointID},
	{InboundCatalogEndpointID: googleTokenCountEndpointID, OutboundCatalogEndpointID: googleVertexAnthropicTokenCountEndpointID},
	{InboundCatalogEndpointID: googleTokenCountEndpointID, OutboundCatalogEndpointID: gnfziqdAnthropicTokenCountID},
	{InboundCatalogEndpointID: googleTokenCountEndpointID, OutboundCatalogEndpointID: gnfziqdAnthropicTokenCountSigV4},
	{InboundCatalogEndpointID: googleTokenCountEndpointID, OutboundCatalogEndpointID: azureAnthropicTokenCountEndpointID},
	{InboundCatalogEndpointID: googleTokenCountEndpointID, OutboundCatalogEndpointID: arkTokenCountEndpointID},
	{InboundCatalogEndpointID: anthropicTokenCountEndpointID, OutboundCatalogEndpointID: bedrockTokenCountEndpointID},
	{InboundCatalogEndpointID: anthropicTokenCountEndpointID, OutboundCatalogEndpointID: bedrockTokenCountSigV4EndpointID},
}

// OperationContentConversions handles operation content conversions.
func OperationContentConversions() []CrossFormatConversion {
	return append([]CrossFormatConversion(nil), operationContentConversions...)
}
