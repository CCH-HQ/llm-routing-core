// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// statelessHistory reports endpoints that cannot resolve assistant item references.
func statelessHistory(endpoint string) bool {
	switch endpoint {
	case "mistral.conversation.responses.create",
		"deepinfra.conversation.responses.create",
		"fireworks.conversation.responses.create",
		"huggingface.conversation.responses.create",
		"ollama.conversation.responses.create",
		"together.conversation.responses.create",
		"amazon_bedrock.conversation.responses.create",
		"amazon_bedrock.conversation.responses.create~sigv4":
		return true
	default:
		return false
	}
}

func applyEndpointLimits(x *structure.Exchange) error {
	if err := OpenAI.applyResponsesEndpointLimits(x); err != nil {
		return err
	}
	if statelessHistory(x.Call.Endpoint) {
		store := x.Wire.Get("store")
		if store.Type == gjson.True {
			x.AuditTransformed("$.store", "set store=false for stateless Responses endpoint")
		}
		// Mistral requires an explicit false. Other endpoints also accept an omitted store field.
		if store.Type == gjson.True || x.Call.Endpoint == "mistral.conversation.responses.create" {
			if err := x.Wire.Set("store", false); err != nil {
				return err
			}
		}
	}
	switch x.Call.Endpoint {
	case "mistral.conversation.responses.create":
		for _, pair := range [][2]string{
			{"previous_response_id", "providerOptions.openai.previousResponseId"},
			{"previous_response_id", "ext.SessionFacts.previousResponseId"},
			{"conversation", "providerOptions.openai.conversation"},
		} {
			if v := x.Wire.Get(pair[0]); v.Exists() && v.Type != gjson.Null && v.String() != "" {
				return &structure.UnsupportedError{
					Field:  pair[0],
					Reason: "Mistral POST /v1/responses is stateless and rejects " + pair[0] + " (https://docs.mistral.ai/openapi.yaml)",
				}
			}
			if cv := x.Canonical.Get(pair[1]); cv.Exists() && cv.Type != gjson.Null && cv.String() != "" {
				return &structure.UnsupportedError{
					Field:  pair[0],
					Reason: "Mistral POST /v1/responses is stateless and rejects " + pair[0] + " (https://docs.mistral.ai/openapi.yaml)",
				}
			}
			_ = x.Wire.Delete(pair[0])
		}
		if x.Wire.Get("background").Type == gjson.True || x.Canonical.Get("providerOptions.openai.background").Type == gjson.True {
			return &structure.UnsupportedError{
				Field:  "background",
				Reason: "Mistral POST /v1/responses rejects background=true",
			}
		}
		_ = x.Wire.Delete("background")
		_ = x.Wire.Delete("prompt")
		if t := x.Wire.Get("temperature"); t.Type == gjson.Number {
			v := t.Float()
			c := min(max(v, 0.0), 1.5)
			if c != v {
				_ = x.Wire.Set("temperature", c)
				x.AuditTransformed("$.temperature", fmt.Sprintf("clamped temperature %v to [0, 1.5] for Mistral /v1/responses", v))
			}
		}
		if p := x.Wire.Get("top_p"); p.Type == gjson.Number {
			v := p.Float()
			c := v
			if c <= 0 {
				c = 1e-6
			} else if c > 1 {
				c = 1
			}
			if c != v {
				_ = x.Wire.Set("top_p", c)
				x.AuditTransformed("$.top_p", fmt.Sprintf("clamped top_p %v to (0, 1] for Mistral /v1/responses", v))
			}
		}
		if tlp := x.Wire.Get("top_logprobs"); tlp.Type == gjson.Number && tlp.Int() > 0 {
			_ = x.Wire.Set("top_logprobs", 0)
			x.AuditLossy("$.top_logprobs", "Mistral /v1/responses allows top_logprobs=0 only")
		}
	case "amazon_bedrock.conversation.responses.create",
		"amazon_bedrock.conversation.responses.create~sigv4":

		if x.Wire.Get("background").Type == gjson.True || x.Canonical.Get("providerOptions.openai.background").Type == gjson.True {
			return &structure.UnsupportedError{
				Field:  "background",
				Reason: "Amazon Bedrock Runtime /openai/v1/responses rejects background=true",
			}
		}
		_ = x.Wire.Delete("background")
		for _, tool := range x.Wire.Get("tools").Array() {
			if typ := tool.Get("type").String(); typ != "" && typ != "function" {
				return &structure.UnsupportedError{
					Field:  "tools[].type",
					Reason: "Amazon Bedrock Runtime /openai/v1/responses supports function tools only (got " + typ + ")",
				}
			}
		}
	case "azure.conversation.responses.create",
		"azure.conversation.responses.create~dated":

		if x.Wire.Get("stream_options.include_usage").Exists() {
			_ = x.Wire.Delete("stream_options.include_usage")
			x.AuditLossy("$.stream_options.include_usage", "Azure OpenAI Responses rejects stream_options.include_usage (streams include usage automatically)")
			if so := x.Wire.Get("stream_options"); so.IsObject() && len(so.Map()) == 0 {
				_ = x.Wire.Delete("stream_options")
			}
		}
		if x.Call.Endpoint == "azure.conversation.responses.create~dated" {
			if x.Wire.Get("background").Type == gjson.True || x.Canonical.Get("providerOptions.openai.background").Type == gjson.True {
				return &structure.UnsupportedError{
					Field:  "background",
					Reason: "Azure OpenAI dated Responses endpoint does not support background=true",
				}
			}
			_ = x.Wire.Delete("background")
			for _, field := range []string{"conversation", "prompt", "context_management"} {
				if v := x.Wire.Get(field); v.Exists() && v.Type != gjson.Null {
					return &structure.UnsupportedError{
						Field:  field,
						Reason: "Azure OpenAI dated Responses endpoint rejects " + field,
					}
				}
			}
		}
	}
	return nil
}
