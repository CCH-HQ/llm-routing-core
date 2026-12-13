// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package contextbreakdown

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	formatAnthropic           = "anthropic"
	formatAnthropicMessages   = "anthropic_messages"
	formatOpenAI              = "openai"
	formatOpenAIChat          = "openaicompat"
	formatOpenAIChatCodec     = "openai_chat"
	formatOpenAIResponses     = "openairesponses"
	formatOpenAIResponsesCode = "openai_responses"
	formatXAIResponses        = "xai_responses"
	formatGemini              = "gemini"
	formatGeminiGenerate      = "google_generate_content"
	formatGoogleInteractions  = "google_interactions"
	formatBedrockConverse     = "bedrock_converse"
	formatOllama              = "ollama"
	formatOllamaChat          = "ollama_chat"
	formatCohere              = "cohere"
	formatCohereChat          = "cohere_chat"
	formatMistral             = "mistral"
	formatMistralChat         = "mistral_chat"
	formatDashScopeGeneration = "dashscope_generation"
	formatHunyuanChat         = "hunyuan_chat"
)

// MaxOutputTokenFields handles max output token fields.
func MaxOutputTokenFields(format string) []string {
	switch format {
	case formatAnthropic, formatAnthropicMessages:
		return []string{"max_tokens"}
	case formatOpenAIChat, formatOpenAI, formatOpenAIChatCodec:
		return []string{"max_completion_tokens", "max_tokens"}
	case formatOpenAIResponses, formatOpenAIResponsesCode, formatXAIResponses:
		return []string{"max_output_tokens"}
	case formatGemini, formatGeminiGenerate:
		return []string{"generationConfig.maxOutputTokens", "generation_config.max_output_tokens"}
	case formatGoogleInteractions:
		return []string{"generation_config.max_output_tokens"}
	case formatBedrockConverse:
		return []string{"inferenceConfig.maxTokens"}
	case formatOllama, formatOllamaChat:
		return []string{"options.num_predict"}
	case formatCohere, formatCohereChat, formatMistral, formatMistralChat:
		return []string{"max_tokens"}
	case formatDashScopeGeneration:
		return []string{"parameters.max_tokens"}
	case formatHunyuanChat:
		return []string{"MaxTokens"}
	}
	return nil
}

// MaxOutputTokens handles max output tokens.
func MaxOutputTokens(format string, request []byte) (int64, bool) {
	for _, p := range MaxOutputTokenFields(format) {
		if v := gjson.GetBytes(request, p); v.Type == gjson.Number {
			return v.Int(), true
		}
	}
	return 0, false
}

func responseFormatOf(format string, root gjson.Result) (gjson.Result, string, string) {
	var v gjson.Result
	var path, name string
	switch format {
	case formatAnthropic:
		path = "output_config.format"
		v = root.Get(path)
	case formatOpenAIChat, formatOpenAI:
		path = "response_format"
		v = root.Get(path)
		name = v.Get("json_schema.name").String()
	case formatOpenAIResponses:
		path = "text.format"
		v = root.Get(path)
		name = v.Get("name").String()
	case formatGemini:
		path = "generationConfig.responseJsonSchema"
		v = root.Get(path)
		if !v.Exists() {
			path = "generationConfig.responseSchema"
			v = root.Get(path)
		}
	}
	if !v.IsObject() || v.Get("type").String() == "text" {
		return gjson.Result{}, "", ""
	}
	return v, "request." + path, name
}

var messagePath = regexp.MustCompile(`^request\.(messages|input|contents)\[(\d+)\]`)

func messageOf(path string) (string, int) {
	m := messagePath.FindStringSubmatch(path)
	if m == nil {
		return "", -1
	}
	i, err := strconv.Atoi(m[2])
	if err != nil {
		return "", -1
	}
	return m[0], i
}

var topArrayElement = regexp.MustCompile(`^request\.([A-Za-z_]+)\[(\d+)\](.*)$`)

func topArrayPath(path string) (string, int, string, bool) {
	m := topArrayElement.FindStringSubmatch(path)
	if m == nil {
		return "", 0, "", false
	}
	i, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, "", false
	}
	return m[1], i, gjsonPath("request" + m[3]), true
}

func gjsonPath(path string) string {
	rest := strings.ReplaceAll(strings.TrimPrefix(path, "request"), "]", "")
	return strings.TrimPrefix(strings.ReplaceAll(rest, "[", "."), ".")
}

func jsonText(raw json.RawMessage) string {
	v := gjson.ParseBytes(raw)
	switch {
	case !v.Exists() || v.Type == gjson.Null:
		return ""
	case v.Type == gjson.String:
		return v.Str
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return strings.TrimSpace(string(raw))
	}
	return buf.String()
}

func joinText(parts ...string) string {
	out := parts[:0:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n")
}
