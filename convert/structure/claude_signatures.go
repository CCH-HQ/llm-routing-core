// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"
)

// BedrockClaudeSignatureNamespace retains the wire origin and identifies the
// known Claude signer, separately from other models served over Converse.
const BedrockClaudeSignatureNamespace = "bedrockClaude"

var (
	bedrockClaudeModelID = regexp.MustCompile(
		`^(?:(?:arn:aws(?:-[a-z]+)*:bedrock:[a-z0-9-]+:[0-9]*:)?(?:foundation-model|inference-profile|application-inference-profile)/)?(?:(?:[a-z]{2}(?:-[a-z]+)?|apac|global)\.)?(?:anthropic\.|[a-z0-9._-]*-)?claude-[a-z0-9._-]+(?::[0-9]+)?$`,
	)
	bedrockApplicationInferenceProfile = regexp.MustCompile(
		`^(?:arn:aws(?:-[a-z]+)*:bedrock:[a-z0-9-]+:[0-9]*:)?application-inference-profile/`,
	)
)

func BedrockClaudeModel(model string) bool {
	return bedrockClaudeModelID.MatchString(strings.ToLower(strings.TrimSpace(model)))
}

// BedrockRejectsUnsignedReasoning reports whether a Bedrock Converse model ID
// may require signatures on assistant reasoningText blocks and therefore must
// not receive stripped unsigned plaintext reasoning. Opaque
// application-inference-profile identifiers hide the underlying foundation model
// ID (which may be Claude), so they fail safe by omitting unsigned reasoning.
func BedrockRejectsUnsignedReasoning(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return bedrockClaudeModelID.MatchString(m) || bedrockApplicationInferenceProfile.MatchString(m)
}

// AnthropicClaudeEndpoint identifies Messages endpoints backed by Claude.
func AnthropicClaudeEndpoint(endpoint string) bool {
	base, _, _ := strings.Cut(endpoint, "~")
	switch base {
	case "", "anthropic.conversation.anthropic_messages.create", "amazon_bedrock.conversation.anthropic_messages.create":
		return true
	default:
		return false
	}
}

func AnthropicThinkingOption(options map[string]json.RawMessage, key, endpoint string) gjson.Result {
	if AnthropicClaudeEndpoint(endpoint) {
		return ProviderOption(options, key, "anthropic", BedrockClaudeSignatureNamespace)
	}
	return gjson.Result{}
}

func AnthropicResponseThinkingOption(options map[string]json.RawMessage, key string, call Call) gjson.Result {
	if value := AnthropicThinkingOption(options, key, call.Endpoint); value.Exists() {
		return value
	}
	if key == "signature" && call.ProjectGeminiThoughtSignature {
		return ProviderOption(options, "thoughtSignature", "google")
	}
	return gjson.Result{}
}

func BedrockThinkingOption(options map[string]json.RawMessage, key, model string) gjson.Result {
	if BedrockClaudeModel(model) {
		return ProviderOption(options, key, BedrockClaudeSignatureNamespace, "anthropic")
	}
	return ProviderOption(options, key, "bedrock")
}

func BedrockThinkingNamespace(model string) string {
	if BedrockClaudeModel(model) {
		return BedrockClaudeSignatureNamespace
	}
	return "bedrock"
}
