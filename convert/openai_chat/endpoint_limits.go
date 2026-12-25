// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type chatEndpointLimits struct {
	source string

	maxTokensOnly bool

	maxCompletionTokensOnly bool

	noDeveloperRole          bool
	developerOnlyModelPrefix string

	assistantReasoningField string

	replayReasoningDetails bool

	noMessageName bool

	noInputAudio      bool
	wavInputAudioOnly bool

	noFilePart               bool
	perplexityFileURL        bool
	xaiFileRefOnly           bool
	noToolChoiceWithoutTools bool
	rejectHostedWebSearch    bool

	noClientTools bool

	strictAlternatingRoles bool

	maxN int64

	dropTopLevel []string

	allowedServiceTiers []string
	defaultToOnDemand   bool
	dropAutoServiceTier bool

	integerLogprobs bool

	maxTopLogprobs int64

	requireLogprobsForTop bool

	streamOptionsOnlyWhenStream bool

	stripEmptyStop bool

	stopAsArray bool

	jsonObjectNoStream bool

	jsonObjectToSchema bool

	openrouterReasoning bool

	togetherReasoningNone bool

	effortMap map[string]string
}

var narrowerChatEndpoints = map[string]*chatEndpointLimits{
	"groq.conversation.chat_completions.create": {
		source:                  "https://console.groq.com/docs/api-reference#chat-create",
		maxCompletionTokensOnly: true,
		assistantReasoningField: "reasoning",
		noMessageName:           true,
		noInputAudio:            true,
		noFilePart:              true,
		maxN:                    1,
		dropTopLevel: []string{
			"logprobs", "top_logprobs", "logit_bias", "metadata", "store",
			"audio", "modalities", "web_search_options", "verbosity",
			"safety_identifier", "prediction", "prompt_cache_key", "prompt_cache_retention",
		},
		allowedServiceTiers: []string{"auto", "on_demand", "flex", "performance"},
		defaultToOnDemand:   true,
		effortMap: map[string]string{
			"minimal": "low",
			"xhigh":   "high",
		},
	},
	"cerebras.conversation.chat_completions.create": {
		source:                   "https://inference-docs.cerebras.ai/api-reference/chat-completions",
		noDeveloperRole:          true,
		developerOnlyModelPrefix: "gpt-oss-120b",
		assistantReasoningField:  "reasoning",
		noInputAudio:             true,
		noFilePart:               true,
		maxN:                     1,
		jsonObjectNoStream:       true,
		dropTopLevel: []string{
			"logit_bias", "presence_penalty", "frequency_penalty", "metadata", "store",
			"audio", "modalities", "web_search_options", "verbosity",
			"safety_identifier", "prompt_cache_retention", "function_call", "functions",
		},
		allowedServiceTiers: []string{"auto", "default", "priority", "flex"},
		effortMap: map[string]string{
			"minimal": "low",
			"xhigh":   "max",
		},
	},
	"fireworks.conversation.chat_completions.create": {
		source:          "https://docs.fireworks.ai/api-reference/post-chatcompletions",
		noDeveloperRole: true,
		noMessageName:   true,
		noInputAudio:    true,
		noFilePart:      true,
		dropTopLevel: []string{
			"store", "modalities", "audio", "web_search_options", "verbosity",
			"safety_identifier", "prompt_cache_key", "prompt_cache_retention",
		},
		allowedServiceTiers: []string{"priority"},
		effortMap: map[string]string{
			"minimal": "low",
		},
	},
	"together.conversation.chat_completions.create": {
		source:                "https://docs.together.ai/openapi.yaml#/components/schemas/ChatCompletionRequest",
		maxTokensOnly:         true,
		noDeveloperRole:       true,
		wavInputAudioOnly:     true,
		noFilePart:            true,
		integerLogprobs:       true,
		togetherReasoningNone: true,
		dropTopLevel: []string{
			"store", "metadata", "modalities", "audio", "web_search_options",
			"verbosity", "safety_identifier", "prediction", "prompt_cache_key", "prompt_cache_retention",
		},
		effortMap: map[string]string{
			"minimal": "low",
			"xhigh":   "high",
		},
	},
	"deepinfra.conversation.chat_completions.create": {
		source:              "https://api.deepinfra.com/openapi.json#/components/schemas/OpenAIChatCompletionsIn",
		maxTokensOnly:       true,
		noDeveloperRole:     true,
		noFilePart:          true,
		maxN:                4,
		dropAutoServiceTier: true,
		dropTopLevel: []string{
			"logit_bias", "parallel_tool_calls", "store", "metadata",
			"audio", "modalities", "prediction", "web_search_options",
			"verbosity", "safety_identifier", "prompt_cache_retention",
		},
		effortMap: map[string]string{
			"minimal": "low",
			"xhigh":   "high",
		},
	},
	"nvidia_nim.conversation.chat_completions.create": {
		source:          "https://docs.api.nvidia.com/nim/reference/llm-apis",
		maxTokensOnly:   true,
		noDeveloperRole: true,
		noInputAudio:    true,
		noFilePart:      true,
		dropTopLevel: []string{
			"n", "logit_bias", "logprobs", "top_logprobs", "parallel_tool_calls",
			"user", "metadata", "store", "service_tier", "audio", "modalities",
			"web_search_options", "verbosity", "safety_identifier", "prediction",
			"prompt_cache_key", "prompt_cache_retention",
		},
		effortMap: map[string]string{
			"minimal": "low",
			"xhigh":   "high",
		},
	},
	"huggingface.conversation.chat_completions.create": {
		source:                "https://huggingface.co/docs/inference-providers/tasks/chat-completion",
		maxTokensOnly:         true,
		noDeveloperRole:       true,
		noInputAudio:          true,
		noFilePart:            true,
		maxTopLogprobs:        5,
		requireLogprobsForTop: true,
		dropTopLevel: []string{
			"n", "logit_bias", "store", "metadata", "service_tier",
			"audio", "modalities", "web_search_options", "verbosity",
			"safety_identifier", "prediction", "prompt_cache_key", "prompt_cache_retention",
		},
		effortMap: map[string]string{
			"minimal": "low",
			"xhigh":   "high",
		},
	},
	"openrouter.conversation.chat_completions.create": {
		source:                  "https://openrouter.ai/openapi.json#/components/schemas/ChatGenerationParams",
		assistantReasoningField: "reasoning",
		replayReasoningDetails:  true,
		openrouterReasoning:     true,
		dropTopLevel: []string{
			"store", "audio", "safety_identifier", "prompt_cache_retention",
		},
	},
	"ollama.conversation.chat_completions.create": {
		source:                  "https://docs.ollama.com/api/openai-compatibility",
		maxTokensOnly:           true,
		noDeveloperRole:         true,
		assistantReasoningField: "reasoning",
		noFilePart:              true,
		maxTopLogprobs:          20,
		dropTopLevel: []string{
			"n", "user", "logit_bias", "parallel_tool_calls", "tool_choice",
			"metadata", "store", "service_tier", "modalities", "audio",
			"prediction", "web_search_options", "verbosity", "safety_identifier",
			"prompt_cache_key", "prompt_cache_retention",
		},
		effortMap: map[string]string{
			"minimal": "low",
			"xhigh":   "max",
		},
	},
	"perplexity.conversation.chat_completions.create":       perplexityLimits,
	"perplexity.conversation.chat_completions.create~sonar": perplexityLimits,
	"vllm.conversation.chat_completions.create": {
		source:                      "https://docs.vllm.ai/en/latest/serving/openai_compatible_server.html",
		assistantReasoningField:     "reasoning",
		requireLogprobsForTop:       true,
		streamOptionsOnlyWhenStream: true,
		stripEmptyStop:              true,
		dropTopLevel: []string{
			"store", "web_search_options", "safety_identifier", "prompt_cache_retention",
		},
	},
	"xai.conversation.chat_completions.create": {
		source:                   "https://docs.x.ai/docs/api-reference#chat-completions",
		noInputAudio:             true,
		xaiFileRefOnly:           true,
		noToolChoiceWithoutTools: true,
		rejectHostedWebSearch:    true,
		allowedServiceTiers:      []string{"default", "priority", "fast"},
		dropTopLevel: []string{
			"store", "metadata", "audio", "modalities", "prediction",
			"verbosity", "prompt_cache_retention", "prompt_cache_options",
			"moderation", "functions", "function_call",
		},
	},
	"amazon_bedrock.conversation.chat_completions.create":              bedrockRuntimeChatLimits,
	"amazon_bedrock.conversation.chat_completions.create~sigv4":        bedrockRuntimeChatLimits,
	"amazon_bedrock.conversation.chat_completions.create~mantle":       bedrockRuntimeChatLimits,
	"amazon_bedrock.conversation.chat_completions.create~mantle_sigv4": bedrockRuntimeChatLimits,
	"azure.conversation.chat_completions.create": {
		source: "https://learn.microsoft.com/en-us/azure/ai-services/openai/reference#chat-completions",
		dropTopLevel: []string{
			"service_tier", "safety_identifier", "prompt_cache_retention", "web_search_options",
		},
	},
	"azure.conversation.chat_completions.create~dated": {
		source:     "https://learn.microsoft.com/en-us/azure/ai-services/openai/reference#chat-completions",
		noFilePart: true,
		dropTopLevel: []string{
			"service_tier", "safety_identifier", "prompt_cache_retention", "web_search_options",
		},
	},
	"azure_inference.conversation.chat_completions.create": {
		source:                      "https://learn.microsoft.com/en-us/rest/api/aifoundry/model-inference/get-chat-completions/get-chat-completions",
		maxTokensOnly:               true,
		noDeveloperRole:             true,
		noInputAudio:                true,
		noFilePart:                  true,
		stopAsArray:                 true,
		rejectHostedWebSearch:       true,
		streamOptionsOnlyWhenStream: true,
		dropTopLevel: []string{
			"store", "metadata", "service_tier", "audio", "modalities",
			"prediction", "verbosity", "safety_identifier", "prompt_cache_key", "prompt_cache_retention",
		},
	},
}

var bedrockRuntimeChatLimits = &chatEndpointLimits{
	source:                "https://docs.aws.amazon.com/bedrock/latest/userguide/inference-chat-completions.html",
	noInputAudio:          true,
	noFilePart:            true,
	rejectHostedWebSearch: true,
	dropTopLevel: []string{
		"store", "audio", "modalities", "web_search_options", "prediction",
		"service_tier", "safety_identifier", "prompt_cache_retention",
	},
}

var perplexityLimits = &chatEndpointLimits{
	source:                 "https://docs.perplexity.ai/api-reference/sonar-post",
	maxTokensOnly:          true,
	noDeveloperRole:        true,
	noMessageName:          true,
	noInputAudio:           true,
	perplexityFileURL:      true,
	noClientTools:          true,
	strictAlternatingRoles: true,
	jsonObjectToSchema:     true,
	dropTopLevel: []string{
		"n", "logprobs", "top_logprobs", "logit_bias", "parallel_tool_calls",
		"tool_choice", "user", "metadata", "store", "service_tier",
		"stream_options", "audio", "modalities", "prediction", "verbosity",
		"safety_identifier", "prompt_cache_key", "prompt_cache_retention",
	},
	effortMap: map[string]string{
		"none":  "minimal",
		"xhigh": "high",
	},
}

func limitsFor(endpoint string) *chatEndpointLimits {
	return narrowerChatEndpoints[endpoint]
}

// AcceptsInlinePDF reports whether the endpoint accepts a regular file.file_data part.
func AcceptsInlinePDF(endpoint string) bool {
	limits := limitsFor(endpoint)
	return limits == nil || (!limits.noFilePart && !limits.xaiFileRefOnly && !limits.perplexityFileURL)
}

// AcceptsDeveloperRole 判断端点和实际模型能否使用 developer 角色。
func AcceptsDeveloperRole(endpoint, model string) bool {
	return endpoint != qianfanChatEndpoint && limitsFor(endpoint).allowsDeveloperRole(model)
}

func (l *chatEndpointLimits) allowsDeveloperRole(model string) bool {
	if l == nil || !l.noDeveloperRole {
		return true
	}
	if l.developerOnlyModelPrefix != "" && strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), l.developerOnlyModelPrefix) {
		return true
	}
	return false
}

func fitsCommonChatToolRules(doc gjson.Result) bool {
	tools := doc.Get("tools")
	hasTools := tools.IsArray() && len(tools.Array()) > 0
	if tools.IsArray() && !hasTools {
		return false
	}
	if ptc := doc.Get("parallel_tool_calls"); ptc.Exists() && ptc.Type != gjson.Null && !hasTools {
		return false
	}
	if tc := doc.Get("tool_choice"); tc.Exists() && tc.Type != gjson.Null && !hasTools {
		return false
	}
	return true
}

// endpointRejectsImageURL 按端点目录的 x-cchp-imageInput.sources 判断是否拒绝外部 HTTP(S) 图片链接。
func endpointRejectsImageURL(endpoint string) bool {
	ep, ok := catalog.Endpoint(endpoint)
	if !ok || ep.ImageInput == nil || len(ep.ImageInput.Sources) == 0 {
		return false
	}
	return !slices.Contains(ep.ImageInput.Sources, catgen.ImageInputSourceURL)
}

// hasHTTPImageURLScheme 报告图片链接是否以 http:// 或 https:// 开头;URI 的协议名不区分大小写。
// 只比较前缀，不把整个值转成小写，避免为大段 base64 数据分配内存。
func hasHTTPImageURLScheme(u string) bool {
	return (len(u) >= len("http://") && strings.EqualFold(u[:len("http://")], "http://")) ||
		(len(u) >= len("https://") && strings.EqualFold(u[:len("https://")], "https://"))
}

func fitsEndpointImageURL(doc gjson.Result) bool {
	for _, m := range doc.Get("messages").Array() {
		content := m.Get("content")
		if !content.IsArray() {
			continue
		}
		for _, p := range content.Array() {
			if p.Get("type").String() == "image_url" {
				u := p.Get("image_url.url").String()
				if hasHTTPImageURLScheme(u) {
					return false
				}
			}
		}
	}
	return true
}

func FitsEndpoint(endpoint string, body []byte) bool {
	return fitsEndpointBytesFast(endpoint, body)
}

func fitsEndpointGJSON(endpoint string, doc gjson.Result) bool {
	if !fitsCommonChatToolRules(doc) {
		return false
	}
	if endpoint == infiniaiChatEndpoint {
		return fitsInfiniAIChatEndpointGJSON(doc)
	}
	if endpoint == qianfanChatEndpoint {
		return fitsQianfanChatEndpointGJSON(doc)
	}
	rejectsImageURL := endpointRejectsImageURL(endpoint)
	l := narrowerChatEndpoints[endpoint]
	if l == nil {
		if rejectsImageURL {
			return fitsEndpointImageURL(doc)
		}
		return true
	}
	if endpoint == "azure_inference.conversation.chat_completions.create" && doc.Get("parallel_tool_calls").Exists() {
		return false
	}
	if l.stopAsArray {
		if st := doc.Get("stop"); st.Exists() && st.Type != gjson.Null {
			if !st.IsArray() || len(st.Array()) == 0 {
				return false
			}
		}
	}
	if l.maxTokensOnly && doc.Get("max_completion_tokens").Exists() {
		return false
	}
	if l.maxCompletionTokensOnly && doc.Get("max_tokens").Exists() {
		return false
	}
	if l.maxN > 0 {
		if n := doc.Get("n"); n.Type == gjson.Number && n.Int() > l.maxN {
			return false
		}
	}
	for _, k := range l.dropTopLevel {
		if v := doc.Get(k); v.Exists() && v.Type != gjson.Null {
			return false
		}
	}
	if l.noClientTools && len(doc.Get("tools").Array()) > 0 {
		return false
	}
	if l.rejectHostedWebSearch && (doc.Get("web_search_options").Exists() || doc.Get("search_parameters").Exists()) {
		return false
	}
	if l.noToolChoiceWithoutTools && doc.Get("tool_choice").Exists() && len(doc.Get("tools").Array()) == 0 {
		return false
	}
	if st := doc.Get("service_tier"); st.Type == gjson.String {
		if l.dropAutoServiceTier && st.Str == "auto" {
			return false
		}
		if l.defaultToOnDemand && st.Str == "default" {
			return false
		}
		if l.allowedServiceTiers != nil && !slices.Contains(l.allowedServiceTiers, st.Str) {
			return false
		}
	}
	if l.integerLogprobs {
		if lp := doc.Get("logprobs"); lp.Type == gjson.True || lp.Type == gjson.False || doc.Get("top_logprobs").Exists() {
			return false
		}
	}
	if l.requireLogprobsForTop && doc.Get("top_logprobs").Exists() && doc.Get("logprobs").Type != gjson.True {
		return false
	}
	if l.maxTopLogprobs > 0 && doc.Get("top_logprobs").Int() > l.maxTopLogprobs {
		return false
	}
	if l.streamOptionsOnlyWhenStream && doc.Get("stream_options").Exists() && doc.Get("stream").Type != gjson.True {
		return false
	}
	if l.stripEmptyStop {
		for _, s := range doc.Get("stop").Array() {
			if s.Type == gjson.String && s.Str == "" {
				return false
			}
		}
	}
	if l.jsonObjectToSchema && doc.Get("response_format.type").String() == "json_object" {
		return false
	}
	if l.jsonObjectNoStream && doc.Get("stream").Type == gjson.True && doc.Get("response_format.type").String() == "json_object" {
		return false
	}
	if eff := doc.Get("reasoning_effort"); eff.Type == gjson.String {
		if l.togetherReasoningNone && eff.Str == "none" {
			return false
		}
		if _, mapped := l.effortMap[eff.Str]; mapped {
			return false
		}
		if l.openrouterReasoning && doc.Get("reasoning").IsObject() {
			return false
		}
	}
	if l.openrouterReasoning && doc.Get("reasoning.effort").Exists() && doc.Get("reasoning.max_tokens").Exists() {
		return false
	}
	model := doc.Get("model").String()
	msgs := doc.Get("messages").Array()
	prevRole := ""
	seenNonSystem := false
	for _, m := range msgs {
		role := m.Get("role").String()
		if role == "developer" && !l.allowsDeveloperRole(model) {
			return false
		}
		if l.noMessageName && m.Get("name").Exists() {
			return false
		}
		if l.assistantReasoningField == "reasoning" && m.Get("reasoning_content").Exists() {
			return false
		}
		if l.strictAlternatingRoles {
			if role != "system" && role != "user" && role != "assistant" {
				return false
			}
			if role == "system" && seenNonSystem {
				return false
			}
			if role == "user" || role == "assistant" {
				if !seenNonSystem && role != "user" {
					return false
				}
				if seenNonSystem && role == prevRole {
					return false
				}
				seenNonSystem = true
				prevRole = role
			}
		}
		if content := m.Get("content"); content.IsArray() {
			for _, p := range content.Array() {
				switch p.Get("type").String() {
				case "input_audio":
					if l.noInputAudio || (l.wavInputAudioOnly && !strings.EqualFold(p.Get("input_audio.format").String(), "wav")) {
						return false
					}
				case "file":
					if l.noFilePart || l.perplexityFileURL || (l.xaiFileRefOnly && p.Get("file.file_data").Exists()) {
						return false
					}
				case "image_url":
					u := p.Get("image_url.url").String()
					if rejectsImageURL && hasHTTPImageURLScheme(u) {
						return false
					}
				}
			}
		}
	}
	if l.strictAlternatingRoles && prevRole != "user" {
		return false
	}
	return true
}

func applyEndpointLimits(x *structure.Exchange) error {
	if err := applyChatEndpointLimits(x); err != nil {
		return err
	}
	if l := narrowerChatEndpoints[x.Call.Endpoint]; l != nil {
		if err := applyNarrowerChatEndpointLimits(x, l); err != nil {
			return err
		}
	}
	enforceChatToolWireInvariants(x)
	return nil
}

func enforceChatToolWireInvariants(x *structure.Exchange) {
	tools := x.Wire.Get("tools")
	if tools.IsArray() && len(tools.Array()) > 0 {
		return
	}
	if tools.Exists() {
		_ = x.Wire.Delete("tools")
	}
	if ptc := x.Wire.Get("parallel_tool_calls"); ptc.Exists() {
		_ = x.Wire.Delete("parallel_tool_calls")
		if ptc.Type != gjson.Null {
			x.AuditLossy("$.parallel_tool_calls", "omitted parallel_tool_calls because Chat Completions requires non-empty tools")
		}
	}
	if tc := x.Wire.Get("tool_choice"); tc.Exists() {
		_ = x.Wire.Delete("tool_choice")
		if tc.Type != gjson.Null {
			x.AuditLossy("$.tool_choice", "omitted tool_choice because Chat Completions requires non-empty tools")
		}
	}
}

func applyNarrowerChatEndpointLimits(x *structure.Exchange, l *chatEndpointLimits) error {
	if l.noClientTools {
		if tools := x.Wire.Get("tools"); tools.IsArray() && len(tools.Array()) > 0 {
			return &structure.UnsupportedError{
				Field:  "tools",
				Reason: "client function tools cannot be sent to " + x.Call.Endpoint + " (" + l.source + ")",
			}
		}
	}
	if l.rejectHostedWebSearch {
		if wso := x.Wire.Get("web_search_options"); wso.Exists() && wso.Type != gjson.Null {
			return &structure.UnsupportedError{
				Field:  "web_search_options",
				Reason: "hosted web search cannot be sent to " + x.Call.Endpoint + " (" + l.source + ")",
			}
		}
		if sp := x.Wire.Get("search_parameters"); sp.Exists() && sp.Type != gjson.Null {
			return &structure.UnsupportedError{
				Field:  "search_parameters",
				Reason: "deprecated search_parameters is rejected on " + x.Call.Endpoint + " (" + l.source + ")",
			}
		}
	}
	if l.noToolChoiceWithoutTools && x.Wire.Get("tool_choice").Exists() && len(x.Wire.Get("tools").Array()) == 0 {
		_ = x.Wire.Delete("tool_choice")
		x.AuditLossy("$.tool_choice", "omitted tool_choice when tools array is empty on "+x.Call.Endpoint)
	}
	if l.maxN > 0 {
		if n := x.Wire.Get("n"); n.Type == gjson.Number && n.Int() > l.maxN {
			return &structure.UnsupportedError{
				Field:  "n",
				Reason: fmt.Sprintf("n=%d exceeds maximum %d on %s (%s)", n.Int(), l.maxN, x.Call.Endpoint, l.source),
			}
		}
	}
	if l.maxTokensOnly {
		if mct := x.Wire.Get("max_completion_tokens"); mct.Exists() {
			if !x.Wire.Get("max_tokens").Exists() && mct.Type == gjson.Number {
				if err := x.Wire.Set("max_tokens", mct.Int()); err != nil {
					return err
				}
			}
			_ = x.Wire.Delete("max_completion_tokens")
			x.AuditTransformed("$.max_completion_tokens", "mapped to max_tokens for "+x.Call.Endpoint+" ("+l.source+")")
		}
	}
	if l.maxCompletionTokensOnly {
		if mt := x.Wire.Get("max_tokens"); mt.Exists() {
			if !x.Wire.Get("max_completion_tokens").Exists() && mt.Type == gjson.Number {
				if err := x.Wire.Set("max_completion_tokens", mt.Int()); err != nil {
					return err
				}
			}
			_ = x.Wire.Delete("max_tokens")
			x.AuditTransformed("$.max_tokens", "mapped to max_completion_tokens for "+x.Call.Endpoint+" ("+l.source+")")
		}
	}
	for _, k := range l.dropTopLevel {
		if v := x.Wire.Get(k); v.Exists() && v.Type != gjson.Null {
			_ = x.Wire.Delete(k)
			x.AuditLossy("$."+k, "omitted unsupported field on "+x.Call.Endpoint+" ("+l.source+")")
		} else if v.Exists() {
			_ = x.Wire.Delete(k)
		}
	}
	if !slices.Contains(l.dropTopLevel, "service_tier") && !x.Wire.Get("service_tier").Exists() {
		if st := option(x, "serviceTier"); st.Type == gjson.String && st.Str == "default" {
			_ = x.Wire.Set("service_tier", "default")
		} else if st := x.Canonical.Get("ext.GatewayFacts.serviceTier"); st.Type == gjson.String && st.Str != "" {
			_ = x.Wire.Set("service_tier", st.Str)
		}
	}
	if st := x.Wire.Get("service_tier"); st.Type == gjson.String {
		val := st.Str
		if l.defaultToOnDemand && val == "default" {
			val = "on_demand"
			if err := x.Wire.Set("service_tier", val); err != nil {
				return err
			}
			x.AuditTransformed("$.service_tier", "mapped default to on_demand for "+x.Call.Endpoint)
		}
		if (l.dropAutoServiceTier && val == "auto") || (l.allowedServiceTiers != nil && !slices.Contains(l.allowedServiceTiers, val)) {
			_ = x.Wire.Delete("service_tier")
			x.AuditLossy("$.service_tier", fmt.Sprintf("omitted service_tier=%q unsupported on %s (%s)", val, x.Call.Endpoint, l.source))
		}
	}
	if l.integerLogprobs {
		lp := x.Wire.Get("logprobs")
		if !lp.Exists() {
			lp = option(x, "logprobs")
		}
		top := x.Wire.Get("top_logprobs")
		if !top.Exists() {
			top = option(x, "topLogprobs")
		}
		switch {
		case lp.Type == gjson.Number && lp.Int() > 0:
			k := min(max(lp.Int(), 1), 20)
			if err := x.Wire.Set("logprobs", k); err != nil {
				return err
			}
			_ = x.Wire.Delete("top_logprobs")
		case lp.Type == gjson.True:
			k := int64(1)
			if top.Type == gjson.Number && top.Int() > 0 {
				k = min(max(top.Int(), 1), 20)
			}
			if err := x.Wire.Set("logprobs", k); err != nil {
				return err
			}
			_ = x.Wire.Delete("top_logprobs")
			x.AuditTransformed("$.logprobs", "converted boolean logprobs + top_logprobs to integer logprobs for Together")
		case lp.Type == gjson.False:
			_ = x.Wire.Delete("logprobs")
			_ = x.Wire.Delete("top_logprobs")
		case top.Type == gjson.Number && !lp.Exists():
			k := min(max(top.Int(), 1), 20)
			if err := x.Wire.Set("logprobs", k); err != nil {
				return err
			}
			_ = x.Wire.Delete("top_logprobs")
		}
	}
	if l.requireLogprobsForTop && x.Wire.Get("top_logprobs").Exists() && x.Wire.Get("logprobs").Type != gjson.True {
		_ = x.Wire.Delete("top_logprobs")
		x.AuditLossy("$.top_logprobs", "omitted top_logprobs without logprobs=true ("+l.source+")")
	}
	if l.maxTopLogprobs > 0 {
		if top := x.Wire.Get("top_logprobs"); top.Type == gjson.Number && top.Int() > l.maxTopLogprobs {
			if err := x.Wire.Set("top_logprobs", l.maxTopLogprobs); err != nil {
				return err
			}
			x.AuditTransformed("$.top_logprobs", fmt.Sprintf("clamped top_logprobs to %d (%s)", l.maxTopLogprobs, l.source))
		}
	}
	if l.streamOptionsOnlyWhenStream && x.Wire.Get("stream_options").Exists() && x.Wire.Get("stream").Type != gjson.True {
		_ = x.Wire.Delete("stream_options")
	}
	if l.stripEmptyStop {
		if stop := x.Wire.Get("stop"); stop.IsArray() {
			arr := stop.Array()
			kept := make([]string, 0, len(arr))
			dropped := false
			for _, item := range arr {
				if item.Str == "" {
					dropped = true
					continue
				}
				kept = append(kept, item.Str)
			}
			if dropped {
				if len(kept) == 0 {
					_ = x.Wire.Delete("stop")
				} else if err := x.Wire.Set("stop", kept); err != nil {
					return err
				}
			}
		}
	}
	if l.stopAsArray {
		if st := x.Wire.Get("stop"); st.Type == gjson.String {
			if st.Str == "" {
				_ = x.Wire.Delete("stop")
			} else if err := x.Wire.Set("stop", []string{st.Str}); err != nil {
				return err
			}
		} else if st.IsArray() && len(st.Array()) == 0 {
			_ = x.Wire.Delete("stop")
		}
	}
	if strings.HasPrefix(x.Call.Endpoint, azureEndpointPrefix) {
		for _, key := range []string{"data_sources", "user_security_context"} {
			if opt := x.Canonical.Get("providerOptions.azure." + key); opt.Exists() && opt.Type != gjson.Null {
				if err := x.Wire.SetRaw(key, []byte(opt.Raw)); err != nil {
					return err
				}
			}
		}
	}
	if (l.jsonObjectToSchema || (l.jsonObjectNoStream && x.Wire.Get("stream").Type == gjson.True)) &&
		x.Wire.Get("response_format.type").String() == "json_object" {
		if err := x.Wire.Set("response_format", map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "response",
				"schema": map[string]any{"type": "object"},
				"strict": false,
			},
		}); err != nil {
			return err
		}
		x.AuditTransformed("$.response_format", "converted json_object to non-strict object json_schema ("+l.source+")")
	}
	if eff := x.Wire.Get("reasoning_effort"); eff.Type == gjson.String {
		val := eff.Str
		if l.togetherReasoningNone && val == "none" {
			_ = x.Wire.Delete("reasoning_effort")
			if err := x.Wire.Set("reasoning", map[string]any{"enabled": false}); err != nil {
				return err
			}
			x.AuditTransformed("$.reasoning_effort", "mapped reasoning_effort=none to reasoning.enabled=false for Together")
		} else if mapped, ok := l.effortMap[val]; ok {
			if err := x.Wire.Set("reasoning_effort", mapped); err != nil {
				return err
			}
			x.AuditTransformed("$.reasoning_effort", fmt.Sprintf("mapped reasoning_effort %q to %q (%s)", val, mapped, l.source))
		}
	}
	if l.openrouterReasoning {
		if err := normalizeOpenRouterReasoning(x); err != nil {
			return err
		}
	}
	return nil
}

func normalizeOpenRouterReasoning(x *structure.Exchange) error {
	r := x.Wire.Get("reasoning")
	eff := x.Wire.Get("reasoning_effort")

	if !r.IsObject() {
		if bt := x.Canonical.Get("ext.ReasoningConfig.budgetTokens"); bt.Type == gjson.Number && bt.Int() > 0 {
			_ = x.Wire.Delete("reasoning_effort")
			return x.Wire.Set("reasoning", map[string]any{"max_tokens": max(bt.Int(), 1024)})
		}
	}
	if !r.IsObject() {
		return nil
	}
	if eff.Type == gjson.String {
		if !r.Get("effort").Exists() && !r.Get("max_tokens").Exists() {
			if err := x.Wire.Set("reasoning.effort", eff.Str); err != nil {
				return err
			}
		}
		_ = x.Wire.Delete("reasoning_effort")
	}

	if x.Wire.Get("reasoning.effort").Exists() && x.Wire.Get("reasoning.max_tokens").Exists() {
		_ = x.Wire.Delete("reasoning.effort")
		x.AuditTransformed("$.reasoning", "dropped reasoning.effort in favor of explicit reasoning.max_tokens for OpenRouter")
	}
	return nil
}

func normalizePerplexityMessages(x *structure.Exchange, messages []chatOutMessage) []chatOutMessage {
	var sysParts []string
	var turns []chatOutMessage
	for _, m := range messages {
		switch m.Role {
		case "system", "developer":
			if s := messagePlainText(m.Content); s != "" {
				sysParts = append(sysParts, s)
			}
		case "tool":
			txt := messagePlainText(m.Content)
			if m.ToolCallID != "" {
				txt = "[Tool result " + m.ToolCallID + "]: " + txt
			}
			turns = appendMergedTurn(turns, chatOutMessage{Role: "user", Content: txt})
		case "assistant":
			var parts []string
			if s := messagePlainText(m.Content); s != "" {
				parts = append(parts, s)
			}
			for _, tc := range m.ToolCalls {
				parts = append(parts, fmt.Sprintf("[Tool call %s(%s)]", tc.Function.Name, tc.Function.Arguments))
			}
			if len(parts) == 0 {
				continue
			}
			turns = appendMergedTurn(turns, chatOutMessage{Role: "assistant", Content: strings.Join(parts, "\n")})
		case "user":
			turns = appendMergedTurn(turns, chatOutMessage{Role: "user", Content: m.Content})
		}
	}
	if len(turns) == 0 {
		turns = []chatOutMessage{{Role: "user", Content: " "}}
	} else {
		if turns[0].Role == "assistant" {
			turns = append([]chatOutMessage{{Role: "user", Content: "Continue."}}, turns...)
			x.AuditTransformed("$.messages", "prepended user turn before leading assistant message for Perplexity Sonar role alternation")
		}
		if turns[len(turns)-1].Role == "assistant" {
			turns = append(turns, chatOutMessage{Role: "user", Content: "Continue."})
			x.AuditTransformed("$.messages", "appended user turn after trailing assistant message for Perplexity Sonar role alternation")
		}
	}
	out := make([]chatOutMessage, 0, len(turns)+1)
	if len(sysParts) > 0 {
		out = append(out, chatOutMessage{Role: "system", Content: strings.Join(sysParts, "\n\n")})
	}
	out = append(out, turns...)
	return out
}

func appendMergedTurn(turns []chatOutMessage, next chatOutMessage) []chatOutMessage {
	if len(turns) == 0 || turns[len(turns)-1].Role != next.Role {
		return append(turns, next)
	}
	prev := &turns[len(turns)-1]
	prev.Content = mergeMessageContent(prev.Content, next.Content)
	return turns
}

func mergeMessageContent(a, b any) any {
	as, aStr := a.(string)
	bs, bStr := b.(string)
	if aStr && bStr {
		switch {
		case as == "":
			return bs
		case bs == "":
			return as
		default:
			return as + "\n\n" + bs
		}
	}
	return append(toContentParts(a), toContentParts(b)...)
}

func toContentParts(v any) []chatContentPart {
	switch c := v.(type) {
	case []chatContentPart:
		return c
	case string:
		if c == "" {
			return nil
		}
		return []chatContentPart{{Type: "text", Text: structure.Ptr(c)}}
	default:
		return nil
	}
}

func messagePlainText(v any) string {
	switch c := v.(type) {
	case string:
		return c
	case []chatContentPart:
		var b strings.Builder
		for _, p := range c {
			if p.Type == "text" && p.Text != nil {
				if b.Len() > 0 {
					b.WriteByte('\n')
				}
				b.WriteString(*p.Text)
			}
		}
		return b.String()
	case json.RawMessage:
		if string(c) == "null" {
			return ""
		}
		return string(c)
	default:
		return ""
	}
}
