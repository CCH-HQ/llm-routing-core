// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type protocolSpec struct {
	codec string

	namespace string

	format canonical.ClientFormat

	modelInBody bool

	engineOnly bool
}

const (
	xaiResponsesCodec = "xai_responses"
	xaiNamespace      = "xai"

	chatAudioPartKind = "openai.audio"
)

var protocols = map[string]protocolSpec{
	"anthropic":            {codec: "anthropic_messages", namespace: "anthropic", format: canonical.FormatAnthropic, modelInBody: true},
	"openaicompat":         {codec: "openai_chat", namespace: "openai", format: canonical.FormatOpenAI, modelInBody: true},
	"openairesponses":      {codec: "openai_responses", namespace: "openai", format: canonical.FormatOpenAIResponses, modelInBody: true},
	"gemini":               {codec: "google_generate_content", namespace: "google", format: canonical.FormatGemini},
	"google_interactions":  {codec: "google_interactions", namespace: "google", format: canonical.FormatGoogleInteractions, modelInBody: true, engineOnly: true},
	"bedrock_converse":     {codec: "bedrock_converse", namespace: "bedrock", format: canonical.FormatBedrockConverse, modelInBody: false, engineOnly: true},
	"dashscope_generation": {codec: "dashscope_generation", namespace: "alibaba", format: canonical.FormatDashScopeGeneration, modelInBody: true, engineOnly: true},
	"hunyuan_chat":         {codec: "hunyuan_chat", namespace: "hunyuan", format: canonical.FormatHunyuanChat, modelInBody: true, engineOnly: true},
	"mistral":              {codec: "mistral_chat", namespace: "mistral", format: canonical.FormatMistral, modelInBody: true, engineOnly: true},
	"cohere":               {codec: "cohere_chat", namespace: "cohere", format: canonical.FormatCohere, modelInBody: true, engineOnly: true},
	"ollama":               {codec: "ollama_chat", namespace: "ollama", format: canonical.FormatOllama, modelInBody: true, engineOnly: true},
}

func namespaceOf(format canonical.ClientFormat) string {
	for _, p := range protocols {
		if p.format == format {
			return p.namespace
		}
	}
	return ""
}

func codecOfFormat(format canonical.ClientFormat) string {
	for _, p := range protocols {
		if p.format == format {
			return p.codec
		}
	}
	return ""
}
