// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

func init() {
	Register(anthropicHeaderRules()...)
	Register(anthropicTopLevelRules()...)
	Register(anthropicMessageRules()...)
	Register(anthropicToolRules()...)
	Register(anthropicToolBlockRules()...)
	Register(anthropicMediaRules()...)
	Register(anthropicCacheRules()...)
	Register(anthropicThinkingRules()...)
	Register(anthropicOutputRules()...)
	Register(anthropicCountTokensRules()...)
	Register(anthropicXAIRules()...)
}

var anthropicMessagesFields = []string{"cache_control", "container", "context_management", "diagnostics", "fallback_credit_token", "fallbacks", "inference_geo", "max_tokens", "mcp_servers", "messages", "metadata", "model", "output_config", "output_format", "service_tier", "speed", "stop_sequences", "stream", "system", "temperature", "thinking", "tool_choice", "tools", "top_k", "top_p"}

var anthropicCountFields = []string{"cache_control", "context_management", "mcp_servers", "messages", "model", "output_config", "output_format", "speed", "system", "thinking", "tool_choice", "tools"}

var anthropicSamplingFields = []string{"temperature", "top_p", "top_k"}

var anthropicMetadataFields = []string{"user_id"}

var anthropicRoles = []string{"user", "assistant", "system"}

var anthropicBlockTypes = []string{"text", "image", "document", "search_result", "thinking", "redacted_thinking", "tool_use", "tool_result", "server_tool_use", "web_search_tool_result", "web_fetch_tool_result", "code_execution_tool_result", "bash_code_execution_tool_result", "text_editor_code_execution_tool_result", "tool_search_tool_result", "container_upload", "advisor_tool_result", "mcp_tool_use", "mcp_tool_result", "compaction", "tool_addition", "tool_removal", "fallback"}

var anthropicToolFields = []string{"allowed_callers", "cache_control", "defer_loading", "description", "eager_input_streaming", "input_examples", "input_schema", "name", "strict", "type"}

var anthropicToolChoiceTypes = []string{"auto", "any", "tool", "none"}

var anthropicServerToolResultTypes = []string{"web_search_tool_result", "web_fetch_tool_result", "code_execution_tool_result", "bash_code_execution_tool_result", "text_editor_code_execution_tool_result", "tool_search_tool_result"}

var anthropicToolResultContentTypes = []string{"text", "image", "search_result", "document", "tool_reference", "browser_state"}

var anthropicImageMediaTypes = []string{"image/jpeg", "image/png", "image/gif", "image/webp"}

var anthropicCacheControlFields = []string{"ttl", "type"}

var anthropicThinkingTypes = []string{"enabled", "disabled", "adaptive", "between_tools"}

var anthropicThinkingDisplays = []string{"summarized", "omitted", "updates"}

var anthropicThinkingEnabledFields = []string{"block_binding", "budget_tokens", "display", "type"}

var anthropicThinkingAdaptiveFields = []string{"block_binding", "display", "type"}

var anthropicThinkingDisabledFields = []string{"type"}

var anthropicOutputConfigFields = []string{"effort", "format", "task_budget"}

var anthropicOutputFormatFields = []string{"schema", "type"}

var anthropicEffortLevels = []string{"low", "medium", "high", "xhigh", "max"}

var anthropicCountRejectedToolPrefixes = []string{"web_search_", "web_fetch_", "code_execution_", "tool_search_tool_"}

var anthropicXAIImageMediaTypes = []string{"image/jpeg", "image/png", "image/webp"}

var anthropicDocumentedModels = []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2", "claude-mythos-5-2", "claude-haiku-5-5", "claude-sonnet-5-5", "claude-fable-5-1", "claude-opus-5-5", "claude-mythos-5-1", "claude-sonnet-5", "claude-fable-5", "claude-mythos-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6", "claude-sonnet-4-6", "claude-haiku-4-5", "claude-opus-4-5", "claude-mythos-preview", "claude-sonnet-4-5"}

var anthropicSamplingLockedModels = []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2", "claude-mythos-5-2", "claude-fable-5-1", "claude-mythos-5-1", "claude-fable-5", "claude-mythos-5", "claude-mythos-preview", "claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-sonnet-5-5", "claude-sonnet-5", "claude-haiku-5-5"}

var anthropicNoExtendedThinkingModels = []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2", "claude-mythos-5-2", "claude-fable-5-1", "claude-mythos-5-1", "claude-fable-5", "claude-mythos-5", "claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-sonnet-5-5", "claude-sonnet-5", "claude-haiku-5-5"}

var anthropicExtendedThinkingOnlyModels = []string{"claude-opus-4-5", "claude-haiku-4-5", "claude-sonnet-4-5"}

var anthropicThinkingAlwaysOnModels = []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2", "claude-mythos-5-2", "claude-fable-5-1", "claude-mythos-5-1", "claude-fable-5", "claude-mythos-5", "claude-opus-5-5", "claude-mythos-preview", "claude-sonnet-5-5"}

var anthropicThinkingOffBelowXhighModels = []string{"claude-opus-5", "claude-haiku-5-5"}

var anthropicBetweenToolsModels = []string{"claude-sonnet-5-5"}

var anthropicNoForcedToolModels = []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-fable-5-2", "claude-mythos-5-2", "claude-opus-5-5", "claude-sonnet-5-5", "claude-fable-5-1", "claude-mythos-5-1"}

var anthropicNoPrefillModels = []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-opus-4-6", "claude-sonnet-4-6", "claude-fable-5-2", "claude-mythos-5-2", "claude-fable-5-1", "claude-mythos-5-1", "claude-fable-5", "claude-mythos-5", "claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-sonnet-5-5", "claude-sonnet-5", "claude-haiku-5-5", "claude-mythos-preview"}

var anthropicNoSystemMessageModels = []string{"claude-sonnet-5", "claude-opus-4-7", "claude-opus-4-6", "claude-sonnet-4-6", "claude-haiku-4-5", "claude-opus-4-5", "claude-sonnet-4-5"}

var anthropicTextBlockFields = []string{"cache_control", "citations", "text", "type"}

var anthropicImageBlockFields = []string{"cache_control", "source", "transformations", "type"}

var anthropicDocumentBlockFields = []string{"cache_control", "citations", "context", "source", "title", "type"}

var anthropicSearchResultBlockFields = []string{"cache_control", "citations", "content", "source", "title", "type"}

var anthropicThinkingBlockFields = []string{"signature", "thinking", "type"}

var anthropicRedactedThinkingBlockFields = []string{"data", "type"}

var anthropicToolUseBlockFields = []string{"cache_control", "caller", "id", "input", "name", "toolset_name", "type"}

var anthropicToolResultBlockFields = []string{"cache_control", "content", "is_error", "tool_use_id", "toolset_name", "type"}

func anthropicBlockFields(kind string) []string {
	switch kind {
	case "text":
		return anthropicTextBlockFields
	case "image":
		return anthropicImageBlockFields
	case "document":
		return anthropicDocumentBlockFields
	case "search_result":
		return anthropicSearchResultBlockFields
	case "thinking":
		return anthropicThinkingBlockFields
	case "redacted_thinking":
		return anthropicRedactedThinkingBlockFields
	case "tool_use":
		return anthropicToolUseBlockFields
	case "tool_result":
		return anthropicToolResultBlockFields
	}
	return nil
}

var anthropicToolNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

var anthropicToolUseIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

var anthropicServerToolUseIDPattern = regexp.MustCompile(`^srvtoolu_[a-zA-Z0-9_]+$`)

func anthropicHeaderRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.messages.anthropic_version_header",
			anthropicDoc("api/overview"),
			"| Header | Value | Required |\n| `anthropic-version` | API version (for example, `2026-10-21`) | Yes |",
			anthropicSharedEndpoints,
			anthropicCheckVersionHeader,
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`, "anthropic-version", "2023-06-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`, "content-type", "application/json"),
			},
		),
		anthropicRule(
			"anthropic.messages.beta_clear_at",
			anthropicDoc("build-with-claude/mid-conversation-system-messages"),
			"Turn-scoped system messages are in beta. Include the [beta header](https://platform.claude.com/docs/en/api/beta-headers) `mid-conversation-system-clear-at-2026-08-21`. Without it, `clear_at` is rejected as an unknown field.",
			anthropicMessagesEndpoints,
			anthropicNeedsBeta("clear_at", anthropicUsesClearAt, "mid-conversation-system-clear-at-2026-08-21"),
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence.","clear_at":"next_user_message"}]}`, "anthropic-beta", "mid-conversation-system-clear-at-2026-08-21"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`, "anthropic-version", "2023-06-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence.","clear_at":"next_user_message"}]}`, "anthropic-version", "2023-06-01"),
			},
		),
		anthropicRule(
			"anthropic.messages.beta_message_output_config",
			anthropicDoc("build-with-claude/effort-per-message"),
			"Without the beta header, a per-message `output_config` returns a 400 error: `messages.N.output_config: Extra inputs are not permitted`, where `N` is the index of the `system` message in `messages`.\nSend the `mid-conversation-output-config-2026-07-01` [beta header](https://platform.claude.com/docs/en/api/beta-headers).",
			anthropicMessagesEndpoints,
			anthropicNeedsBeta("a per-message output_config", anthropicUsesMessageOutputConfig, "mid-conversation-output-config-2026-07-01"),
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":[],"output_config":{"effort":"low"}}]}`, "anthropic-beta", "mid-conversation-output-config-2026-07-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":[],"output_config":{"effort":"low"}}]}`, "anthropic-beta", "context-management-2025-06-27"),
			},
		),
		anthropicRule(
			"anthropic.messages.beta_tool_changes",
			anthropicDoc("build-with-claude/preserved-thinking"),
			"These are [mid-conversation tool changes](https://platform.claude.com/docs/en/build-with-claude/mid-conversation-system-messages#mid-conversation-tool-changes) and need the beta header `inline-tools-2026-09-15`, which is available on the Claude API, Claude Platform on AWS, and Claude Models on Google Cloud (Anthropic managed). The `mid-conversation-tool-changes-2026-07-01` header works for changes that name a tool by reference, on the Claude API, Amazon Bedrock, Claude Platform on AWS, Claude Models on Google Cloud (Anthropic managed), and Claude Models on Google Cloud (Google managed).",
			anthropicMessagesEndpoints,
			anthropicNeedsBeta("a tool_addition or tool_removal block", anthropicUsesToolChanges, "inline-tools-2026-09-15", "mid-conversation-tool-changes-2026-07-01"),
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":[{"type":"tool_removal","tool":{"type":"tool_reference","name":"lookup_weather"}}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`, "anthropic-beta", "inline-tools-2026-09-15"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":[{"type":"tool_removal","tool":{"type":"tool_reference","name":"lookup_weather"}}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`, "anthropic-beta", "structured-outputs-2025-11-13,mid-conversation-tool-changes-2026-07-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":[{"type":"tool_removal","tool":{"type":"tool_reference","name":"lookup_weather"}}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`, "anthropic-beta", "mid-conversation-system-2026-04-07"),
			},
		),
		anthropicRule(
			"anthropic.messages.beta_thinking_block_binding",
			anthropicDoc("api/errors"),
			"Sending `thinking.block_binding` without the `thinking-binding-controls-2026-08-01` [beta header](https://platform.claude.com/docs/en/api/beta-headers) returns a 400 `invalid_request_error` whose message ends in:",
			anthropicMessagesEndpoints,
			anthropicNeedsBeta("thinking.block_binding", anthropicUsesBlockBinding, "thinking-binding-controls-2026-08-01"),
			[]Example{
				anthropicHeaderExample(`{"model":"claude-opus-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","block_binding":{"prefix_mismatch_behavior":"drop_block"}}}`, "anthropic-beta", "thinking-binding-controls-2026-08-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-opus-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","block_binding":{"prefix_mismatch_behavior":"drop_block"}}}`, "anthropic-version", "2023-06-01"),
			},
		),
		anthropicRule(
			"anthropic.messages.beta_thinking_display_updates",
			anthropicDoc("build-with-claude/thinking"),
			"Requires the beta header `thinking-display-updates-2026-08-18`.",
			anthropicMessagesEndpoints,
			anthropicNeedsBeta("thinking.display updates", anthropicUsesDisplayUpdates, "thinking-display-updates-2026-08-18"),
			[]Example{
				anthropicHeaderExample(`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","display":"updates"}}`, "anthropic-beta", "thinking-display-updates-2026-08-18"),
				anthropicHeaderExample(`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","display":"summarized"}}`, "anthropic-version", "2023-06-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","display":"updates"}}`, "anthropic-version", "2023-06-01"),
			},
		),
		anthropicRule(
			"anthropic.messages.beta_output_format",
			anthropicDoc("build-with-claude/structured-outputs"),
			"The `output_format` parameter is deprecated. To use it anyway, add the `structured-outputs-2025-11-13` beta header. Without it, the API returns a 400 error.",
			anthropicMessagesEndpoints,
			anthropicNeedsBeta("output_format", anthropicUsesOutputFormat, "structured-outputs-2025-11-13"),
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}`, "anthropic-beta", "structured-outputs-2025-11-13"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}}`, "anthropic-version", "2023-06-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}`, "anthropic-version", "2023-06-01"),
			},
		),
		anthropicRule(
			"anthropic.messages.beta_context_management",
			anthropicDoc("build-with-claude/context-editing"),
			"Context editing is in beta with support for tool result clearing and thinking block clearing. To enable it, use the beta header `context-management-2025-06-27` in your API requests.",
			anthropicMessagesEndpoints,
			anthropicNeedsBeta("context_management", anthropicUsesContextManagement, "context-management-2025-06-27"),
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"context_management":{"edits":[{"type":"clear_tool_uses_20250919"}]}}`, "anthropic-beta", "context-management-2025-06-27"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"context_management":{"edits":[{"type":"clear_tool_uses_20250919"}]}}`, "anthropic-version", "2023-06-01"),
			},
		),
	}
}

func anthropicTopLevelRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.messages.required_fields",
			anthropicSpec("/components/schemas/CreateMessageParams"),
			"CreateMessageParams: required [\"model\", \"messages\", \"max_tokens\"]",
			anthropicMessagesEndpoints,
			anthropicCheckMessagesRequired,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256}`,
			),
		),
		anthropicRule(
			"anthropic.count_tokens.required_fields",
			anthropicSpec("/components/schemas/CountMessageTokensParams"),
			"CountMessageTokensParams: required [\"messages\", \"model\"]",
			anthropicCountEndpoints,
			anthropicCheckCountRequired,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5"}`,
			),
		),
		anthropicRule(
			"anthropic.messages.known_fields",
			anthropicSpec("/components/schemas/CreateMessageParams"),
			"CreateMessageParams: additionalProperties false, properties model, messages, cache_control, container, inference_geo, max_tokens, metadata, output_config, service_tier, stop_sequences, stream, system, temperature, thinking, tool_choice, tools, top_k, top_p\nBetaCreateMessageParams: additionalProperties false, properties model, messages, cache_control, container, context_management, diagnostics, fallback_credit_token, fallbacks, inference_geo, max_tokens, mcp_servers, metadata, output_config, output_format, service_tier, speed, stop_sequences, stream, system, temperature, thinking, tool_choice, tools, top_k, top_p",
			anthropicMessagesEndpoints,
			anthropicCheckMessagesKnownFields,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stream":true,"metadata":{"user_id":"reader-17"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"context_management":{"edits":[{"type":"clear_tool_uses_20250919"}]}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"seed":7}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"parallel_tool_calls":false}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"response_format":{"type":"json_object"}}`,
			),
		),
		anthropicRule(
			"anthropic.count_tokens.known_fields",
			anthropicSpec("/components/schemas/CountMessageTokensParams"),
			"CountMessageTokensParams: additionalProperties false, properties cache_control, messages, model, output_config, system, thinking, tool_choice, tools\nBetaCountMessageTokensParams: additionalProperties false, properties cache_control, context_management, mcp_servers, messages, model, output_config, output_format, speed, system, thinking, tool_choice, tools",
			anthropicCountEndpoints,
			anthropicCheckCountKnownFields,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":"Answer briefly.","tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stream":false}`,
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":1}`,
			),
		),
		anthropicRule(
			"anthropic.messages.max_tokens_minimum",
			anthropicSpec("/components/schemas/CreateMessageParams/properties/max_tokens"),
			"max_tokens: type integer, minimum 0",
			anthropicMessagesEndpoints,
			anthropicCheckMaxTokensMinimum,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":0,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":-1,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":12.5,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":"256","messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.max_tokens_zero_restrictions",
			anthropicDoc("build-with-claude/prompt-caching"),
			"A `max_tokens: 0` request is rejected with an `invalid_request_error` if any of the following are set, because each implies output that a zero-token budget cannot produce:\n* `stream: true`\n* [Extended thinking](https://platform.claude.com/docs/en/build-with-claude/extended-thinking) (`thinking.type: \"enabled\"`)\n* [Structured outputs](https://platform.claude.com/docs/en/build-with-claude/structured-outputs) (`output_config.format`)\n* `tool_choice` of `{\"type\": \"tool\", ...}` or `{\"type\": \"any\"}`",
			anthropicMessagesEndpoints,
			anthropicCheckMaxTokensZero,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":0,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"text","text":"Reference shelf catalog.","cache_control":{"type":"ephemeral"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stream":true}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":0,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stream":true}`,
				`{"model":"claude-sonnet-4-5","max_tokens":0,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":0,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":0,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any"}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.temperature_range",
			anthropicSpec("/components/schemas/CreateMessageParams/properties/temperature"),
			"temperature: type number, minimum 0, maximum 1",
			anthropicMessagesEndpoints,
			anthropicCheckTemperatureRange,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":0}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":1}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":1.2}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":-0.1}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":"warm"}`,
			),
		),
		anthropicRule(
			"anthropic.messages.top_p_range",
			anthropicSpec("/components/schemas/CreateMessageParams/properties/top_p"),
			"top_p: type number, minimum 0, maximum 1",
			anthropicMessagesEndpoints,
			anthropicCheckTopPRange,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":0.9}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":1.5}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":-0.2}`,
			),
		),
		anthropicRule(
			"anthropic.messages.top_k_minimum",
			anthropicSpec("/components/schemas/CreateMessageParams/properties/top_k"),
			"top_k: type integer, minimum 0",
			anthropicMessagesEndpoints,
			anthropicCheckTopKMinimum,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_k":40}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_k":0}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_k":-1}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_k":2.5}`,
			),
		),
		anthropicRule(
			"anthropic.messages.sampling_removed_in_2026_10_21",
			anthropicDoc("api/versioning"),
			"The `temperature`, `top_p`, and `top_k` request parameters are removed. A request that sends any of them returns a 400 error on every model.",
			anthropicMessagesEndpoints,
			anthropicCheckSamplingRemoved,
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`, "anthropic-version", "2026-10-21"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":0.4}`, "anthropic-version", "2023-06-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":1}`, "anthropic-version", "2026-10-21"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":0.99}`, "anthropic-version", "2026-10-21"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_k":5}`, "anthropic-version", "2026-10-21"),
			},
		),
		anthropicRule(
			"anthropic.messages.sampling_locked_models",
			anthropicDoc("build-with-claude/thinking"),
			"On Claude Fable 5.2, Claude Mythos 5.2, Claude Fable 5.1, Claude Mythos 5.1, Claude Fable 5, Claude Mythos 5, Claude Mythos Preview, Claude Opus 5.5, Claude Opus 5, Claude Opus 4.8, Claude Opus 4.7, Claude Sonnet 5.5, Claude Sonnet 5, and Claude Haiku 5.5, non-default `temperature`, `top_p`, or `top_k` values return a 400 error on every request, regardless of whether thinking is used. On these models, the `top_p` default is `0.99`, so a `top_p` of `1` returns a 400 error, and so does a request that includes both `temperature` and `top_p`, even at their defaults.",
			anthropicMessagesEndpoints,
			anthropicCheckSamplingLockedModels,
			anthropicBodies(
				`{"model":"claude-opus-4-7","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-opus-4-7","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":1}`,
				`{"model":"claude-opus-4-7","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":0.99}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":0.3,"top_k":20}`,
			),
			anthropicBodies(
				`{"model":"claude-opus-4-7","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":0.3}`,
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_k":20}`,
				`{"model":"claude-fable-5-1","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":0.8}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":1,"top_p":0.99}`,
				`{"model":"claude-opus-4-7-20260115","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":0.2}`,
			),
		),
		anthropicRule(
			"anthropic.messages.sampling_with_thinking",
			anthropicDoc("build-with-claude/thinking"),
			"On older models in API versions before `2026-10-21`, the restriction applies only while thinking is on: `temperature` and `top_k` are incompatible with thinking, and `top_p` is allowed at values between 0.95 and 1.",
			anthropicMessagesEndpoints,
			anthropicCheckSamplingWithThinking,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024},"top_p":0.97}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":0.3,"top_k":20}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"},"temperature":0.3}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024},"temperature":0.3}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024},"top_k":20}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive"},"top_p":0.7}`,
			),
		),
		anthropicRule(
			"anthropic.messages.stop_sequences_type",
			anthropicSpec("/components/schemas/CreateMessageParams/properties/stop_sequences"),
			"stop_sequences: type array, items {\"type\": \"string\"}",
			anthropicMessagesEndpoints,
			anthropicCheckStopSequences,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stop_sequences":["END","STOP"]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stop_sequences":[]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stop_sequences":"END"}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stop_sequences":["END",7]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.stream_type",
			anthropicSpec("/components/schemas/CreateMessageParams/properties/stream"),
			"stream: type boolean",
			anthropicMessagesEndpoints,
			anthropicCheckStreamType,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stream":true}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stream":false}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stream":"true"}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stream":1}`,
			),
		),
		anthropicRule(
			"anthropic.messages.service_tier_enum",
			anthropicSpec("/components/schemas/CreateMessageParams/properties/service_tier"),
			"service_tier: type string, enum [\"auto\", \"standard_only\"]",
			anthropicMessagesEndpoints,
			anthropicCheckServiceTier,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"service_tier":"auto"}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"service_tier":"standard_only"}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"service_tier":"priority"}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"service_tier":"flex"}`,
			),
		),
		anthropicRule(
			"anthropic.messages.metadata_user_id",
			anthropicSpec("/components/schemas/Metadata/properties/user_id"),
			"user_id: anyOf [{\"maxLength\": 512, \"type\": \"string\"}, {\"type\": \"null\"}]",
			anthropicMessagesEndpoints,
			anthropicCheckMetadataUserID,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"metadata":{"user_id":"13803d75-b4b5-4c3e-b2a2-6f21399b021b"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"metadata":{"user_id":null}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"metadata":{}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"metadata":{"user_id":"rrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrrr"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"metadata":{"user_id":17}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.metadata_known_fields",
			anthropicSpec("/components/schemas/Metadata"),
			"Metadata: additionalProperties false, properties user_id",
			anthropicMessagesEndpoints,
			anthropicCheckMetadataKnownFields,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"metadata":{"user_id":"reader-17"}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"metadata":{"user_id":"reader-17","session":"lamp"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"metadata":"reader-17"}`,
			),
		),
	}
}

func anthropicMessageRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.messages.system_shape",
			anthropicSpec("/components/schemas/CreateMessageParams/properties/system"),
			"system: anyOf [{\"type\": \"string\"}, {\"items\": {\"$ref\": \"#/components/schemas/RequestTextBlock\"}, \"type\": \"array\"}]",
			anthropicSharedEndpoints,
			anthropicCheckSystemShape,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":"Answer briefly."}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"text","text":"Answer briefly."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":{"type":"text","text":"Answer briefly."}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"image","source":{"type":"url","url":"https://example.com/lamp.png"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":["Answer briefly."]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.text_block_non_empty",
			anthropicSpec("/components/schemas/RequestTextBlock/properties/text"),
			"text: type string, minLength 1",
			anthropicSharedEndpoints,
			anthropicCheckTextNonEmpty,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a brass lamp."}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"text","text":"Answer briefly."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":""}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"text","text":""}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"text","text":""}]}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"text","text":""},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.messages_limit",
			anthropicDoc("api/messages/create"),
			"There is a limit of 100,000 messages in a single request.",
			anthropicSharedEndpoints,
			anthropicCheckMessagesLimit,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			[]Example{
				{Body: anthropicRepeated(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[`, `{"role":"user","content":"Count the books."}`, `]}`, 100001)},
			},
		),
		anthropicRule(
			"anthropic.messages.message_shape",
			anthropicSpec("/components/schemas/InputMessage"),
			"InputMessage: required [\"content\", \"role\"]\nrole: enum [\"user\", \"assistant\", \"system\"]\ncontent: anyOf [{\"type\": \"string\"}, {\"items\": {\"$ref\": \"#/components/schemas/InputContentBlock\"}, \"type\": \"array\"}]",
			anthropicSharedEndpoints,
			anthropicCheckMessageShape,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a brass lamp."}]},{"role":"assistant","content":"It glows warmly."},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":{"role":"user","content":"Describe a teapot."}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"tool","content":"18 degrees"}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user"}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":{"type":"text","text":"Describe a teapot."}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"content":"Describe a teapot."}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.content_block_types",
			anthropicSpec("/components/schemas/InputContentBlock"),
			"InputContentBlock: oneOf type text, image, document, search_result, thinking, redacted_thinking, tool_use, tool_result, server_tool_use, web_search_tool_result, web_fetch_tool_result, code_execution_tool_result, bash_code_execution_tool_result, text_editor_code_execution_tool_result, tool_search_tool_result, container_upload\nBetaInputContentBlock: oneOf type text, image, document, search_result, thinking, redacted_thinking, tool_use, tool_result, server_tool_use, web_search_tool_result, web_fetch_tool_result, advisor_tool_result, code_execution_tool_result, bash_code_execution_tool_result, text_editor_code_execution_tool_result, tool_search_tool_result, mcp_tool_use, mcp_tool_result, container_upload, compaction, tool_addition, tool_removal, fallback",
			anthropicSharedEndpoints,
			anthropicCheckBlockTypes,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe this lamp."},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"input_text","text":"Describe a teapot."}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/lamp.png"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"text":"Describe a teapot."}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":["Describe a teapot."]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.system_message_not_first",
			anthropicDoc("build-with-claude/mid-conversation-system-messages"),
			"A `system` message that carries content cannot be the first entry in `messages`.",
			anthropicMessagesEndpoints,
			anthropicCheckSystemMessageNotFirst,
			anthropicBodies(
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence."}]}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"system","content":[],"output_config":{"effort":"low"}},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"system","content":"From now on, answer in one sentence."},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"system","content":[{"type":"text","text":"Answer in one sentence."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.system_message_placement",
			anthropicDoc("build-with-claude/mid-conversation-system-messages"),
			"A `system` message that carries content (`text`, `tool_addition`, or `tool_removal` blocks) must immediately follow a `user` turn (including a `user` turn that carries `tool_result` blocks) or an `assistant` turn ending in a server tool result, and must precede an `assistant` turn or end the array. It cannot sit between a `tool_use` block and its `tool_result`. Placing it elsewhere returns a 400 error.\nA message with empty `content` that only sets [`output_config.effort`](https://platform.claude.com/docs/en/build-with-claude/effort-per-message) renders nothing at its position and is accepted anywhere in `messages`, including first or between an `assistant` turn and a `user` turn. Consecutive `system` messages are judged together, so adding a text-carrying message next to an effort-only one makes the whole group follow the content rule.",
			anthropicMessagesEndpoints,
			anthropicCheckSystemMessagePlacement,
			anthropicBodies(
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence."}]}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]},{"role":"system","content":"From now on, answer in one sentence."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence."},{"role":"assistant","content":"It is a small white teapot."},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"A teapot."},{"role":"system","content":[],"output_config":{"effort":"low"}},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"A teapot."},{"role":"system","content":"From now on, answer in one sentence."},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence."},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"system","content":"From now on, answer in one sentence."},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"A teapot."},{"role":"system","content":[],"output_config":{"effort":"low"}},{"role":"system","content":"From now on, answer in one sentence."},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.system_message_models",
			anthropicDoc("build-with-claude/mid-conversation-system-messages"),
			"Mid-conversation system messages are available on Claude Fable 5.2, [Claude Mythos 5.2](https://platform.claude.com/docs/en/models/mythos-5-2/overview), Claude Fable 5.1, [Claude Mythos 5.1](https://platform.claude.com/docs/en/models/mythos-5-1/overview), Claude Fable 5, [Claude Mythos 5](https://platform.claude.com/docs/en/models/mythos-5/overview), Claude Opus 5.5, Claude Opus 5, Claude Opus 4.8, Claude Sonnet 5.5, and Claude Haiku 5.5. This feature is not available on Claude Sonnet 5. Use the top-level `system` field there instead.",
			anthropicMessagesEndpoints,
			anthropicCheckSystemMessageModels,
			anthropicBodies(
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":"Answer in one sentence."}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence."}]}`,
				`{"model":"claude-sonnet-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence."}]}`,
				`{"model":"claude-opus-4-7","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"system","content":"From now on, answer in one sentence."}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.prefill_rejected_models",
			anthropicDoc("api/errors"),
			"Claude 4.6 and later models and [Claude Mythos Preview](https://anthropic.com/glasswing) do not support prefilling assistant messages. Sending a request with a prefilled last assistant message to any of these models returns a 400 `invalid_request_error`:\n\"message\": \"This model does not support assistant message prefill. The conversation must end with a user message.\"",
			anthropicMessagesEndpoints,
			anthropicCheckPrefillModels,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"The best answer is ("}]}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"A teapot."},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"The best answer is ("}]}`,
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"text","text":"The best answer is ("}]}]}`,
				`{"model":"claude-mythos-preview","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"The best answer is ("}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.prefill_trailing_whitespace",
			"https://web.archive.org/web/20250529192506/https://docs.anthropic.com/en/docs/build-with-claude/prompt-engineering/prefill-claudes-response",
			"The prefill content cannot end with trailing whitespace. A prefill like `\"As an AI assistant, I \"` (with a space at the end) will result in an error.",
			anthropicMessagesEndpoints,
			anthropicCheckPrefillTrailingWhitespace,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"The best answer is ("}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"As an AI assistant, I "},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"As an AI assistant, I "}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"text","text":"The teapot is\n"}]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.prefill_with_thinking",
			anthropicDoc("build-with-claude/thinking"),
			"On earlier models, you can’t prefill the assistant response while thinking is on.",
			anthropicMessagesEndpoints,
			anthropicCheckPrefillWithThinking,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"The best answer is ("}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"The best answer is ("}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.prefill_with_json_output",
			anthropicDoc("build-with-claude/structured-outputs"),
			"**Message prefilling:** Prefilling is incompatible with JSON outputs.",
			anthropicMessagesEndpoints,
			anthropicCheckPrefillWithJSONOutput,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"The best answer is ("}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":"{"}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}}`,
			),
		),
	}
}

func anthropicToolRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.messages.tools_type",
			anthropicSpec("/components/schemas/CreateMessageParams/properties/tools"),
			"tools: type array",
			anthropicSharedEndpoints,
			anthropicCheckToolsType,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":["lookup_weather"]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_name_pattern",
			anthropicDoc("agents-and-tools/tool-use/define-tools"),
			"The name of the tool. Must match the regex `^[a-zA-Z0-9_-]{1,128}$`.",
			anthropicSharedEndpoints,
			anthropicCheckToolNamePattern,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"catalog-books_2","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20250305","name":"web_search"}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup.weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"wwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwwww","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"functions:lookup","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_required_fields",
			anthropicSpec("/components/schemas/Tool"),
			"Tool: required [\"name\", \"input_schema\"]",
			anthropicSharedEndpoints,
			anthropicCheckToolRequired,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","input_schema":{"type":"object"}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"input_schema":{"type":"object"}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_input_schema_object",
			anthropicSpec("/components/schemas/InputSchema"),
			"InputSchema: type object, required [\"type\"]\ntype: const object",
			anthropicSharedEndpoints,
			anthropicCheckToolInputSchema,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"list_books","input_schema":{"type":"object"}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"list_books","input_schema":{"properties":{}}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"list_books","input_schema":{"type":"string"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"list_books","input_schema":{"anyOf":[{"type":"object"},{"type":"null"}]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"list_books","input_schema":[]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_known_fields",
			anthropicSpec("/components/schemas/Tool"),
			"Tool: additionalProperties false, properties type, description, name, input_schema, cache_control, strict, eager_input_streaming, allowed_callers, defer_loading, input_examples\nBetaTool: additionalProperties false, properties type, description, name, input_schema, cache_control, strict, eager_input_streaming, allowed_callers, defer_loading, input_examples",
			anthropicSharedEndpoints,
			anthropicCheckToolKnownFields,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"strict":true,"cache_control":{"type":"ephemeral"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":2}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"parameters":{"type":"object"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"custom","name":"lookup_weather","input_schema":{"type":"object"},"function":{"name":"lookup_weather"}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_defer_loading_cache_control",
			anthropicDoc("agents-and-tools/tool-use/tool-reference"),
			"a tool with `defer_loading: true` can’t also carry `cache_control`",
			anthropicMessagesEndpoints,
			anthropicCheckToolDeferLoadingCacheControl,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"defer_loading":true},{"name":"catalog_books","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"cache_control":{"type":"ephemeral"}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"defer_loading":true,"cache_control":{"type":"ephemeral"}},{"name":"catalog_books","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tools_not_all_deferred",
			anthropicDoc("agents-and-tools/tool-use/troubleshooting-tool-use"),
			"| `All tools have defer_loading: true` | No tools visible to the model | At least one tool must be immediately loaded. The tool search tool itself must never have `defer_loading: true`. |",
			anthropicMessagesEndpoints,
			anthropicCheckToolsNotAllDeferred,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"defer_loading":true},{"type":"tool_search_tool_regex_20251119","name":"tool_search_tool_regex"}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"defer_loading":true},{"name":"catalog_books","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"defer_loading":true}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.strict_tools_limit",
			anthropicDoc("build-with-claude/structured-outputs"),
			"| Strict tools per request | 20 | Maximum number of tools with `strict: true`. Non-strict tools don’t count toward this limit. |",
			anthropicMessagesEndpoints,
			anthropicCheckStrictToolsLimit,
			[]Example{
				{Body: anthropicRepeated(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"List the books."}],"tools":[`, `{"name":"catalog_books","strict":true,"input_schema":{"type":"object","properties":{},"additionalProperties":false}}`, `]}`, 20)},
				{Body: `{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`},
			},
			[]Example{
				{Body: anthropicRepeated(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"List the books."}],"tools":[`, `{"name":"catalog_books","strict":true,"input_schema":{"type":"object","properties":{},"additionalProperties":false}}`, `]}`, 21)},
			},
		),
		anthropicRule(
			"anthropic.messages.web_search_domain_filters",
			anthropicDoc("agents-and-tools/tool-use/web-search-tool"),
			"Provide `allowed_domains` or `blocked_domains`, not both. If a request includes both, the API returns a 400 error.",
			anthropicMessagesEndpoints,
			anthropicCheckWebSearchDomainFilters,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20250305","name":"web_search","allowed_domains":["example.com"]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20260209","name":"web_search","blocked_domains":["example.org"],"allowed_domains":null}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20250305","name":"web_search","allowed_domains":["example.com"],"blocked_domains":["example.org"]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.web_search_max_uses",
			anthropicSpec("/components/schemas/WebSearchTool_20250305/properties/max_uses"),
			"max_uses: anyOf [{\"exclusiveMinimum\": 0, \"type\": \"integer\"}, {\"type\": \"null\"}]",
			anthropicMessagesEndpoints,
			anthropicCheckWebSearchMaxUses,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":3}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":null}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":0}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":1.5}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_choice_variants",
			anthropicSpec("/components/schemas/ToolChoice"),
			"ToolChoice: discriminator type, mapping any, auto, none, tool\nToolChoiceTool: required [\"name\", \"type\"]",
			anthropicSharedEndpoints,
			anthropicCheckToolChoiceVariants,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"auto"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"tool","name":"lookup_weather"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"none"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":"auto"}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"required"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"tool"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"function","function":{"name":"lookup_weather"}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"name":"lookup_weather"}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_choice_known_fields",
			anthropicSpec("/components/schemas/ToolChoice"),
			"ToolChoiceAuto: additionalProperties false, properties disable_parallel_tool_use, type\nToolChoiceAny: additionalProperties false, properties disable_parallel_tool_use, type\nToolChoiceTool: additionalProperties false, properties disable_parallel_tool_use, name, type\nToolChoiceNone: additionalProperties false, properties type\ndisable_parallel_tool_use: type boolean",
			anthropicSharedEndpoints,
			anthropicCheckToolChoiceKnownFields,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"auto","disable_parallel_tool_use":true}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"tool","name":"lookup_weather","disable_parallel_tool_use":false}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"none"}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"none","disable_parallel_tool_use":true}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"auto","name":"lookup_weather"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any","disable_parallel_tool_use":"yes"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"tool","name":"lookup_weather","function":{}}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_choice_with_extended_thinking",
			anthropicDoc("build-with-claude/thinking"),
			"tool use with manual extended thinking (`thinking: {type: \"enabled\"}`) only supports `tool_choice: {\"type\": \"auto\"}` (the default) or `tool_choice: {\"type\": \"none\"}`. Using `tool_choice: {\"type\": \"any\"}` or `tool_choice: {\"type\": \"tool\", \"name\": \"...\"}` results in an error because these options force tool use, which is incompatible with manual extended thinking.",
			anthropicMessagesEndpoints,
			anthropicCheckToolChoiceWithExtendedThinking,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"auto"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"none"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive"},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any"}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"tool","name":"lookup_weather"}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.forced_tool_choice_models",
			anthropicDoc("api/errors"),
			"Claude Fable 5.2, [Claude Mythos 5.2](https://platform.claude.com/docs/en/models/mythos-5-2/overview), Claude Opus 5.5, Claude Sonnet 5.5, Claude Fable 5.1, and [Claude Mythos 5.1](https://platform.claude.com/docs/en/models/mythos-5-1/overview) don’t support forced tool use. Sending `tool_choice: {\"type\": \"any\"}` or `tool_choice: {\"type\": \"tool\", \"name\": \"...\"}` to any of these models, including on the [token counting endpoint](https://platform.claude.com/docs/en/build-with-claude/token-counting), returns a 400 `invalid_request_error`:",
			anthropicSharedEndpoints,
			anthropicCheckForcedToolChoiceModels,
			anthropicBodies(
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"auto"}}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"tool","name":"lookup_weather"}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any"}}`,
				`{"model":"claude-fable-5-1","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"tool","name":"lookup_weather"}}`,
				`{"model":"claude-opus-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any"}}`,
			),
		),
	}
}

func anthropicToolBlockRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.messages.tool_use_id_pattern",
			anthropicSpec("/components/schemas/RequestToolUseBlock/properties/id"),
			"id: type string, pattern ^[a-zA-Z0-9_-]+$",
			anthropicSharedEndpoints,
			anthropicCheckToolUseIDPattern,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"call_lamp-1_A","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_lamp-1_A","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"call.lamp:1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call.lamp:1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"lamp|fc_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_result_id_pattern",
			anthropicSpec("/components/schemas/RequestToolResultBlock/properties/tool_use_id"),
			"tool_use_id: type string, pattern ^[a-zA-Z0-9_-]+$",
			anthropicSharedEndpoints,
			anthropicCheckToolResultIDPattern,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"call.lamp:1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_use_shape",
			anthropicSpec("/components/schemas/RequestToolUseBlock"),
			"RequestToolUseBlock: required [\"id\", \"input\", \"name\", \"type\"]\ninput: type object\nname: type string, minLength 1, maxLength 200",
			anthropicSharedEndpoints,
			anthropicCheckToolUseShape,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":"{\"city\":\"Meadow\"}"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":["Meadow"]}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"nnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnnn","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_result_shape",
			anthropicSpec("/components/schemas/RequestToolResultBlock"),
			"RequestToolResultBlock: required [\"tool_use_id\", \"type\"]\ncontent: anyOf string, array of text, image, search_result, document, tool_reference, browser_state\nis_error: type boolean",
			anthropicSharedEndpoints,
			anthropicCheckToolResultShape,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1"}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"text","text":"Sunny."},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}],"is_error":false}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","content":"Sunny."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":{"celsius":18}}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"json","value":{"celsius":18}}]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees.","is_error":"true"}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":["Sunny."]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.block_known_fields",
			anthropicSpec("/components/schemas/InputContentBlock"),
			"RequestTextBlock: additionalProperties false, properties cache_control, citations, text, type\nRequestImageBlock: additionalProperties false, properties cache_control, source, transformations, type\nRequestDocumentBlock: additionalProperties false, properties cache_control, citations, context, source, title, type\nRequestSearchResultBlock: additionalProperties false, properties cache_control, citations, content, source, title, type\nRequestThinkingBlock: additionalProperties false, properties signature, thinking, type\nRequestRedactedThinkingBlock: additionalProperties false, properties data, type\nRequestToolUseBlock: additionalProperties false, properties cache_control, caller, id, input, name, toolset_name, type\nRequestToolResultBlock: additionalProperties false, properties cache_control, content, is_error, tool_use_id, toolset_name, type",
			anthropicSharedEndpoints,
			anthropicCheckBlockKnownFields,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a lamp.","cache_control":{"type":"ephemeral"}}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a lamp.","annotations":[]}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"},"arguments":"{}"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees.","name":"lookup_weather"}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the lamps.","signature":"c2lnLXRlYXBvdA==","cache_control":{"type":"ephemeral"}},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_block_roles",
			anthropicDoc("agents-and-tools/tool-use/handle-tool-calls"),
			"`user` messages include client content and `tool_result`, whereas `assistant` messages contain AI-generated content and `tool_use`.",
			anthropicMessagesEndpoints,
			anthropicCheckToolBlockRoles,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"assistant","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Is it sunny?"},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_use_has_result",
			anthropicDoc("agents-and-tools/tool-use/server-tools"),
			"Each `tool_use` block must have a corresponding `tool_result` block in the next message.",
			anthropicMessagesEndpoints,
			anthropicCheckToolUseHasResult,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]},{"role":"assistant","content":"It is sunny."},{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}},{"type":"tool_use","id":"toolu_lamp_2","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"assistant","content":"Still checking."},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_result_follows_tool_use",
			anthropicDoc("agents-and-tools/tool-use/handle-tool-calls"),
			"Tool result blocks must immediately follow their corresponding tool use blocks in the message history. You cannot include any messages between the assistant’s tool use message and the user’s tool result message.",
			anthropicMessagesEndpoints,
			anthropicCheckToolResultFollowsToolUse,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":"It is sunny."},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_book_9","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_result_first",
			anthropicDoc("agents-and-tools/tool-use/handle-tool-calls"),
			"In the user message containing tool results, the `tool_result` blocks must come FIRST in the content array. Any text must come AFTER all tool results.",
			anthropicMessagesEndpoints,
			anthropicCheckToolResultFirst,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."},{"type":"text","text":"What should I wear?"}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"text","text":"Here are the results:"},{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.server_tool_use_id_pattern",
			anthropicSpec("/components/schemas/RequestServerToolUseBlock/properties/id"),
			"id: type string, pattern ^srvtoolu_[a-zA-Z0-9_]+$\nweb_search_tool_result.tool_use_id: pattern ^srvtoolu_[a-zA-Z0-9_]+$\nweb_fetch_tool_result.tool_use_id: pattern ^srvtoolu_[a-zA-Z0-9_]+$\ncode_execution_tool_result.tool_use_id: pattern ^srvtoolu_[a-zA-Z0-9_]+$\nbash_code_execution_tool_result.tool_use_id: pattern ^srvtoolu_[a-zA-Z0-9_]+$\ntext_editor_code_execution_tool_result.tool_use_id: pattern ^srvtoolu_[a-zA-Z0-9_]+$\ntool_search_tool_result.tool_use_id: pattern ^srvtoolu_[a-zA-Z0-9_]+$",
			anthropicSharedEndpoints,
			anthropicCheckServerToolUseIDPattern,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_lamp_1","name":"web_search","input":{"query":"brass desk lamp"}},{"type":"web_search_tool_result","tool_use_id":"srvtoolu_lamp_1","content":[]},{"type":"text","text":"Here is a brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"server_tool_use","id":"ws_lamp_1","name":"web_search","input":{"query":"brass desk lamp"}},{"type":"web_search_tool_result","tool_use_id":"ws_lamp_1","content":[]},{"type":"text","text":"Here is a brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_lamp_1","name":"web_search","input":{"query":"brass desk lamp"}},{"type":"web_search_tool_result","tool_use_id":"toolu_lamp_1","content":[]},{"type":"text","text":"Here is a brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
		),
	}
}

func anthropicMediaRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.messages.image_source",
			anthropicSpec("/components/schemas/RequestImageBlock/properties/source"),
			"source: oneOf Base64ImageSource, URLImageSource, FileImageSource\nBase64ImageSource: type const base64, required [\"data\", \"media_type\", \"type\"]\nURLImageSource: type const url, required [\"type\", \"url\"]\nFileImageSource: type const file, required [\"file_id\", \"type\"]",
			anthropicSharedEndpoints,
			anthropicCheckImageSource,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}},{"type":"text","text":"Describe this lamp."}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/lamp.png"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"file","file_id":"file_lamp_1"}}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"iVBORw0KGgo="}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"image_url","url":"https://example.com/lamp.png"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image"}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":"https://example.com/lamp.png"}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png"}}]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.image_media_type",
			anthropicSpec("/components/schemas/Base64ImageSource/properties/media_type"),
			"media_type: type string, enum [\"image/jpeg\", \"image/png\", \"image/gif\", \"image/webp\"]",
			anthropicSharedEndpoints,
			anthropicCheckImageMediaType,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/webp","data":"UklGRg=="}}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/svg+xml","data":"PHN2Zz4="}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/bmp","data":"Qk0="}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/*","data":"iVBORw0KGgo="}}]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.image_count_limit",
			anthropicDoc("build-with-claude/vision"),
			"Although the API supports up to 600 images for each request",
			anthropicMessagesEndpoints,
			anthropicCheckImageCountLimit,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}},{"type":"text","text":"Describe this lamp."}]}]}`,
			),
			[]Example{
				{Body: anthropicRepeated(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[`, `{"type":"image","source":{"type":"url","url":"https://example.com/lamp.png"}}`, `]}]}`, 601)},
			},
		),
		anthropicRule(
			"anthropic.messages.document_source",
			anthropicSpec("/components/schemas/RequestDocumentBlock/properties/source"),
			"source: oneOf Base64PDFSource, PlainTextSource, ContentBlockSource, URLPDFSource, FileDocumentSource\nBase64PDFSource: type const base64, media_type const application/pdf, required [\"data\", \"media_type\", \"type\"]\nPlainTextSource: type const text, media_type const text/plain, required [\"data\", \"media_type\", \"type\"]\nContentBlockSource: type const content, required [\"content\", \"type\"]\nURLPDFSource: type const url, required [\"type\", \"url\"]\nFileDocumentSource: type const file, required [\"file_id\", \"type\"]",
			anthropicSharedEndpoints,
			anthropicCheckDocumentSource,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}},{"type":"text","text":"Summarise this book."}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"text","media_type":"text/plain","data":"Chapter one."}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"content","content":[{"type":"text","text":"Chapter one."}]}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"url","url":"https://example.com/book.pdf"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"file","file_id":"file_book_1"}}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/msword","data":"0M8R4KGx"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"text/plain","data":"Q2hhcHRlcg=="}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"text","media_type":"text/markdown","data":"# Chapter"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","data":"JVBERi0xLjQK"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"file_data","file_uri":"gs://shelf/book.pdf"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document"}]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.search_result_shape",
			anthropicSpec("/components/schemas/RequestSearchResultBlock"),
			"RequestSearchResultBlock: required [\"content\", \"source\", \"title\", \"type\"]\ncontent: type array, items {\"$ref\": \"#/components/schemas/RequestTextBlock\"}",
			anthropicSharedEndpoints,
			anthropicCheckSearchResultShape,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}]},{"type":"text","text":"Which lamp is warmest?"}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","content":[{"type":"text","text":"Brass lamps."}]}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":"Brass lamps warm a desk."}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.search_result_user_only",
			anthropicDoc("build-with-claude/search-results"),
			"`search_result` blocks can only appear in user messages (including inside tool results). Assistant messages with search results are rejected.",
			anthropicMessagesEndpoints,
			anthropicCheckSearchResultUserOnly,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}]},{"type":"text","text":"Which lamp is warmest?"}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}]}]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}]}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.tool_result_search_results_exclusive",
			anthropicDoc("build-with-claude/search-results"),
			"if any block in a `tool_result` content array is a `search_result`, all of its blocks must be `search_result`.",
			anthropicMessagesEndpoints,
			anthropicCheckToolResultSearchResultsExclusive,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}]},{"type":"search_result","source":"https://example.com/lamps","title":"Lamp guide","content":[{"type":"text","text":"Brass lamps warm a desk."}]}]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}]},{"type":"text","text":"See the catalog above."}]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.search_result_citations_uniform",
			anthropicDoc("build-with-claude/search-results"),
			"Citations are all-or-nothing: either all search results in a request must have citations enabled, or all must have them disabled. Mixing search results with different citation settings results in an error.",
			anthropicMessagesEndpoints,
			anthropicCheckSearchResultCitationsUniform,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}],"citations":{"enabled":true}},{"type":"search_result","source":"https://example.com/lamps","title":"Lamp guide","content":[{"type":"text","text":"Brass lamps warm a desk."}],"citations":{"enabled":true}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}]},{"type":"search_result","source":"https://example.com/lamps","title":"Lamp guide","content":[{"type":"text","text":"Brass lamps warm a desk."}],"citations":{"enabled":false}}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}],"citations":{"enabled":true}},{"type":"search_result","source":"https://example.com/lamps","title":"Lamp guide","content":[{"type":"text","text":"Brass lamps warm a desk."}]}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}],"citations":{"enabled":true}},{"type":"search_result","source":"https://example.com/lamps","title":"Lamp guide","content":[{"type":"text","text":"Brass lamps warm a desk."}],"citations":{"enabled":false}}]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.citations_with_output_format",
			anthropicDoc("build-with-claude/citations"),
			"If you enable citations on any user-provided document (`document` blocks or `search_result` blocks) and also include the `output_config.format` parameter (or the deprecated `output_format` parameter), the API returns a 400 error.",
			anthropicMessagesEndpoints,
			anthropicCheckCitationsWithOutputFormat,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}},{"type":"text","text":"Summarise this book."}]}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"},"citations":{"enabled":true}},{"type":"text","text":"Summarise this book."}]}]}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"},"citations":{"enabled":true}}]}],"output_config":{"effort":"low"}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"},"citations":{"enabled":true}},{"type":"text","text":"Summarise this book."}]}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk."}],"citations":{"enabled":true}}]}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.assistant_document_2026_10_21",
			anthropicDoc("api/versioning"),
			"A request that places a `document` block directly in an `assistant` message returns a 400 error.",
			anthropicMessagesEndpoints,
			anthropicCheckAssistantDocument,
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}]}]}`, "anthropic-version", "2026-10-21"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}]},{"role":"user","content":"Describe a porcelain teapot."}]}`, "anthropic-version", "2023-06-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}]},{"role":"user","content":"Describe a porcelain teapot."}]}`, "anthropic-version", "2026-10-21"),
			},
		),
		anthropicRule(
			"anthropic.messages.user_text_citations_2026_10_21",
			anthropicDoc("api/versioning"),
			"Sending a `text` block with a non-empty `citations` array in a `user` message, directly or inside a `search_result` block, returns a 400 error.",
			anthropicMessagesEndpoints,
			anthropicCheckUserTextCitations,
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"text","text":"Brass lamps warm a desk.","citations":[{"type":"char_location","cited_text":"Brass lamps","document_index":0,"document_title":"Lamp catalog","start_char_index":0,"end_char_index":11}]}]},{"role":"user","content":"Describe a porcelain teapot."}]}`, "anthropic-version", "2026-10-21"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a lamp.","citations":[]}]}]}`, "anthropic-version", "2026-10-21"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Brass lamps warm a desk.","citations":[{"type":"char_location","cited_text":"Brass lamps","document_index":0,"document_title":"Lamp catalog","start_char_index":0,"end_char_index":11}]}]}]}`, "anthropic-version", "2023-06-01"),
			},
			[]Example{
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Brass lamps warm a desk.","citations":[{"type":"char_location","cited_text":"Brass lamps","document_index":0,"document_title":"Lamp catalog","start_char_index":0,"end_char_index":11}]}]}]}`, "anthropic-version", "2026-10-21"),
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"search_result","source":"https://example.com/lamps","title":"Lamp catalog","content":[{"type":"text","text":"Brass lamps warm a desk.","citations":[{"type":"char_location","cited_text":"Brass lamps","document_index":0,"document_title":"Lamp catalog","start_char_index":0,"end_char_index":11}]}]}]}]}`, "anthropic-version", "2026-10-21"),
			},
		),
	}
}

func anthropicCacheRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.messages.cache_control_shape",
			anthropicSpec("/components/schemas/CacheControlEphemeral"),
			"CacheControlEphemeral: additionalProperties false, required [\"type\"]\ntype: const ephemeral\nttl: enum [\"5m\", \"1h\"]",
			anthropicSharedEndpoints,
			anthropicCheckCacheControlShape,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"text","text":"Reference shelf catalog.","cache_control":{"type":"ephemeral"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"cache_control":{"type":"ephemeral","ttl":"1h"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"cache_control":{"type":"ephemeral","ttl":"5m"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a lamp.","cache_control":null}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"text","text":"Reference shelf catalog.","cache_control":{"type":"persistent"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"cache_control":{"type":"ephemeral","ttl":"24h"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"cache_control":{"ttl":"5m"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a lamp.","cache_control":{"type":"ephemeral","scope":"global"}}]}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a lamp.","cache_control":true}]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.cache_breakpoint_limit",
			anthropicDoc("build-with-claude/prompt-caching"),
			"You can define up to 4 cache breakpoints if you want to:",
			anthropicMessagesEndpoints,
			anthropicCheckCacheBreakpointLimit,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Shelf one.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf two.","cache_control":{"type":"ephemeral"}}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"cache_control":{"type":"ephemeral"}}],"system":[{"type":"text","text":"Reference shelf catalog.","cache_control":{"type":"ephemeral"}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Shelf 0.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 1.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 2.","cache_control":{"type":"ephemeral"}}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"cache_control":{"type":"ephemeral"}}],"system":[{"type":"text","text":"Reference shelf catalog.","cache_control":{"type":"ephemeral"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Shelf 0.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 1.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 2.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 3.","cache_control":{"type":"ephemeral"}}]},{"role":"assistant","content":"Noted."},{"role":"user","content":[{"type":"text","text":"And shelf five.","cache_control":{"type":"ephemeral"}}]}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.automatic_cache_breakpoint_slot",
			anthropicDoc("build-with-claude/prompt-caching"),
			"When used together, the automatic cache breakpoint uses one of the 4 available breakpoint slots.\nIf 4 explicit block-level breakpoints already exist, the API returns a 400 error (no slots left for automatic caching).",
			anthropicMessagesEndpoints,
			anthropicCheckAutomaticCacheSlot,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Shelf 0.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 1.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 2.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Which shelf holds Euclid?"}]}],"cache_control":{"type":"ephemeral"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Shelf 0.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 1.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 2.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 3.","cache_control":{"type":"ephemeral"}}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Shelf 0.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 1.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 2.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Shelf 3.","cache_control":{"type":"ephemeral"}},{"type":"text","text":"Which shelf holds Euclid?"}]}],"cache_control":{"type":"ephemeral"}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.cache_ttl_order",
			anthropicDoc("build-with-claude/prompt-caching"),
			"Cache entries with longer TTL must appear before shorter TTLs (that is, a 1-hour cache entry must appear before any 5-minute cache entries).",
			anthropicMessagesEndpoints,
			anthropicCheckCacheTTLOrder,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a lamp.","cache_control":{"type":"ephemeral"}}]}],"system":[{"type":"text","text":"Reference shelf catalog.","cache_control":{"type":"ephemeral","ttl":"1h"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"cache_control":{"type":"ephemeral","ttl":"1h"}}],"system":[{"type":"text","text":"Reference shelf catalog.","cache_control":{"type":"ephemeral","ttl":"1h"}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a lamp.","cache_control":{"type":"ephemeral","ttl":"1h"}}]}],"system":[{"type":"text","text":"Reference shelf catalog.","cache_control":{"type":"ephemeral"}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"cache_control":{"type":"ephemeral","ttl":"5m"}}],"system":[{"type":"text","text":"Reference shelf catalog.","cache_control":{"type":"ephemeral","ttl":"1h"}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_block_cache_control",
			anthropicDoc("build-with-claude/prompt-caching"),
			"Thinking blocks cannot be cached directly with `cache_control`.",
			anthropicMessagesEndpoints,
			anthropicCheckThinkingBlockCacheControl,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the two lamps.","signature":"c2lnLXRlYXBvdA=="},{"type":"text","text":"The brass lamp.","cache_control":{"type":"ephemeral"}}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the two lamps.","signature":"c2lnLXRlYXBvdA==","cache_control":{"type":"ephemeral"}},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"redacted_thinking","data":"ZW5jLWxhbXA=","cache_control":{"type":"ephemeral"}},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
		),
	}
}

func anthropicThinkingRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.messages.thinking_variants",
			anthropicSpec("/components/schemas/ThinkingConfigParam"),
			"ThinkingConfigParam: discriminator type, mapping adaptive, disabled, enabled\nThinkingConfigEnabled: required [\"budget_tokens\", \"type\"]\nThinkingDisplayMode: enum [\"summarized\", \"omitted\"]\nBetaThinkingDisplayMode: enum [\"summarized\", \"omitted\", \"updates\"]",
			anthropicSharedEndpoints,
			anthropicCheckThinkingVariants,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"}}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","display":"omitted"}}`,
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"auto"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":true}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"budget_tokens":2048}}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","display":"full"}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_known_fields",
			anthropicSpec("/components/schemas/ThinkingConfigParam"),
			"ThinkingConfigEnabled: additionalProperties false, properties budget_tokens, display, type\nThinkingConfigDisabled: additionalProperties false, properties type\nThinkingConfigAdaptive: additionalProperties false, properties display, type\nBetaThinkingConfigEnabled: additionalProperties false, properties block_binding, budget_tokens, display, type\nBetaThinkingConfigAdaptive: additionalProperties false, properties block_binding, display, type",
			anthropicSharedEndpoints,
			anthropicCheckThinkingKnownFields,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024,"display":"summarized"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"}}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","display":"omitted"}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled","budget_tokens":0}}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","budget_tokens":2048}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024,"effort":"high"}}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive","include_thoughts":true}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_budget_minimum",
			anthropicSpec("/components/schemas/ThinkingConfigEnabled/properties/budget_tokens"),
			"budget_tokens: type integer, minimum 1024",
			anthropicSharedEndpoints,
			anthropicCheckThinkingBudgetMinimum,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":20000,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":16000}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":512}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":0}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024.5}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_budget_below_max_tokens",
			anthropicDoc("build-with-claude/extended-thinking"),
			"**Less than `max_tokens`.** Thinking tokens count toward the `max_tokens` limit for the turn, so the budget must leave room for the final response. The one exception is [interleaved thinking in manual mode](https://platform.claude.com/docs/en/build-with-claude/extended-thinking#interleaved-thinking), where `budget_tokens` can exceed `max_tokens` because the budget spans all thinking blocks within one assistant turn.\nOn Claude Opus 4.5, Claude Sonnet 4.5 (deprecated), and earlier Claude 4 models, add the `interleaved-thinking-2025-05-14` [beta header](https://platform.claude.com/docs/en/api/beta-headers) to your API request.",
			anthropicMessagesEndpoints,
			anthropicCheckThinkingBudgetBelowMaxTokens,
			[]Example{
				{Body: `{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`},
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":2048,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":8000},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`, "anthropic-beta", "interleaved-thinking-2025-05-14"),
			},
			[]Example{
				{Body: `{"model":"claude-sonnet-4-5","max_tokens":1024,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`},
				{Body: `{"model":"claude-sonnet-4-5","max_tokens":512,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":2048}}`},
				anthropicHeaderExample(`{"model":"claude-sonnet-4-5","max_tokens":2048,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":8000}}`, "anthropic-version", "2023-06-01"),
			},
		),
		anthropicRule(
			"anthropic.messages.thinking_block_shape",
			anthropicSpec("/components/schemas/RequestThinkingBlock"),
			"RequestThinkingBlock: required [\"signature\", \"thinking\", \"type\"]\nsignature: type string\nthinking: type string\nRequestRedactedThinkingBlock: required [\"data\", \"type\"]\ndata: type string",
			anthropicSharedEndpoints,
			anthropicCheckThinkingBlockShape,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the two lamps.","signature":"c2lnLXRlYXBvdA=="},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"redacted_thinking","data":"ZW5jLWxhbXA="},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"c2lnLXRlYXBvdA=="},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the two lamps."},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the two lamps.","signature":null},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"redacted_thinking"},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"thinking","signature":"c2lnLXRlYXBvdA=="},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.extended_thinking_turn_starts_with_thinking",
			anthropicDoc("build-with-claude/extended-thinking"),
			"Manual mode adds one requirement: the final assistant turn of a thinking-enabled request must start with a thinking block",
			anthropicMessagesEndpoints,
			anthropicCheckExtendedThinkingTurnStart,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the two lamps.","signature":"c2lnLXRlYXBvdA=="},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the two lamps.","signature":"c2lnLXRlYXBvdA=="},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_2","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_2","content":"Sunny, 18 degrees."}]}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]},{"role":"assistant","content":"It is sunny."},{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"thinking":{"type":"adaptive"},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"redacted_thinking","data":"ZW5jLWxhbXA="},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the two lamps.","signature":"c2lnLXRlYXBvdA=="},{"type":"tool_use","id":"toolu_lamp_2","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_2","content":"Sunny, 18 degrees."}]}],"thinking":{"type":"enabled","budget_tokens":1024},"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_enabled_rejected_models",
			anthropicDoc("build-with-claude/thinking-troubleshooting"),
			"Claude 4.7 and later models do not support it and reject requests that use it, returning a 400 error.\n| Model | Thinking types | Default | Rejected with 400 |\n| Claude Opus 4.7 | Adaptive only | Off | `\"enabled\"` |",
			anthropicMessagesEndpoints,
			anthropicCheckThinkingEnabledModels,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
				`{"model":"claude-opus-4-6","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
				`{"model":"claude-opus-4-7","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive"}}`,
				`{"model":"claude-mythos-preview","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
			),
			anthropicBodies(
				`{"model":"claude-opus-4-7","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
				`{"model":"claude-sonnet-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
				`{"model":"claude-haiku-5-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_adaptive_rejected_models",
			anthropicDoc("api/errors"),
			"Models that support only extended thinking (Claude 4.5 and earlier models) reject `thinking: {\"type\": \"adaptive\"}` with a 400 `invalid_request_error`:",
			anthropicMessagesEndpoints,
			anthropicCheckThinkingAdaptiveModels,
			anthropicBodies(
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":4096,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"enabled","budget_tokens":1024}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive"}}`,
				`{"model":"claude-haiku-4-5-20251001","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive"}}`,
				`{"model":"claude-opus-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive"}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_disabled_rejected_models",
			anthropicDoc("build-with-claude/thinking"),
			"Claude Fable 5.2, Claude Mythos 5.2, Claude Fable 5.1, Claude Mythos 5.1, Claude Fable 5, Claude Mythos 5, Claude Opus 5.5, and Claude Mythos Preview reject `thinking: {type: \"disabled\"}`. Thinking can’t be turned off on these models.\nClaude Sonnet 5.5 also has thinking on by default, and it rejects `thinking: {type: \"disabled\"}` with a 400 error.",
			anthropicMessagesEndpoints,
			anthropicCheckThinkingDisabledModels,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"}}`,
				`{"model":"claude-sonnet-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"}}`,
				`{"model":"claude-opus-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive"}}`,
			),
			anthropicBodies(
				`{"model":"claude-opus-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"}}`,
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"}}`,
				`{"model":"claude-fable-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_disabled_effort_models",
			anthropicDoc("build-with-claude/thinking-troubleshooting"),
			"Claude Opus 5 and Claude Haiku 5.5 accept `\"disabled\"` at [effort](https://platform.claude.com/docs/en/build-with-claude/effort) `high` or below; combining it with effort `xhigh` or `max` returns a 400 error.",
			anthropicMessagesEndpoints,
			anthropicCheckThinkingDisabledEffortModels,
			anthropicBodies(
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"},"output_config":{"effort":"high"}}`,
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"adaptive"},"output_config":{"effort":"max"}}`,
				`{"model":"claude-sonnet-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"},"output_config":{"effort":"xhigh"}}`,
			),
			anthropicBodies(
				`{"model":"claude-opus-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"},"output_config":{"effort":"xhigh"}}`,
				`{"model":"claude-haiku-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"disabled"},"output_config":{"effort":"max"}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_between_tools",
			anthropicDoc("build-with-claude/thinking"),
			"`between_tools` is accepted only at [effort](https://platform.claude.com/docs/en/build-with-claude/effort) `high` or below. At `xhigh` or `max`, a request with it returns a 400 error. `between_tools` takes no other field: `display`, `budget_tokens`, or `block_binding` sent with it returns a 400 error.",
			anthropicMessagesEndpoints,
			anthropicCheckThinkingBetweenTools,
			anthropicBodies(
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools"},"output_config":{"effort":"high"}}`,
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools"}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools"},"output_config":{"effort":"max"}}`,
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools","display":"summarized"}}`,
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools","budget_tokens":2048}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.thinking_between_tools_models",
			anthropicDoc("api/errors"),
			"Sending `thinking: {\"type\": \"between_tools\"}` to any model other than Claude Sonnet 5.5 returns a 400 `invalid_request_error`:",
			anthropicMessagesEndpoints,
			anthropicCheckThinkingBetweenToolsModels,
			anthropicBodies(
				`{"model":"claude-sonnet-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools"}}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools"}}`,
			),
			anthropicBodies(
				`{"model":"claude-opus-5-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"thinking":{"type":"between_tools"}}`,
			),
		),
	}
}

func anthropicOutputRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.messages.output_config_shape",
			anthropicSpec("/components/schemas/OutputConfig"),
			"OutputConfig: additionalProperties false, properties effort, format\nBetaOutputConfig: additionalProperties false, properties effort, format, task_budget\nEffortLevel: enum [\"low\", \"medium\", \"high\", \"xhigh\", \"max\"]\nJsonOutputFormat: required [\"schema\", \"type\"]\ntype: const json_schema\nschema: type object",
			anthropicSharedEndpoints,
			anthropicCheckOutputConfigShape,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}}`,
				`{"model":"claude-opus-4-6","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"effort":"medium"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"effort":null,"format":null}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"effort":"minimal"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_object"}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema"}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":"{}"}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"verbosity":"low"}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":"json"}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","name":"reading_card","schema":{"type":"object","additionalProperties":false}}}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.strict_schema_additional_properties",
			anthropicDoc("build-with-claude/structured-outputs"),
			"Structured outputs support standard JSON Schema with some limitations. Both JSON outputs and strict tool use share these limitations.\n`required` and `additionalProperties` (must be set to `false` for objects)\n`additionalProperties` set to anything other than `false`",
			anthropicSharedEndpoints,
			anthropicCheckStrictSchemaAdditionalProperties,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false},"strict":true}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"shelf":{"type":"object","properties":{"row":{"type":"integer"}},"required":["row"],"additionalProperties":false}},"required":["shelf"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"strict":false}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},"strict":true}]}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"shelf":{"type":"object","properties":{"row":{"type":"integer"}}}},"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{},"additionalProperties":true}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"books":{"type":"array","items":{"type":"object","properties":{"title":{"type":"string"}}}}},"additionalProperties":false}}}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.strict_schema_numeric_constraints",
			anthropicDoc("build-with-claude/structured-outputs"),
			"Numerical constraints (such as `minimum`, `maximum`, `multipleOf`)\nIf you use an unsupported feature, you’ll receive a 400 error with details.",
			anthropicSharedEndpoints,
			anthropicCheckStrictSchemaNumericConstraints,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"pages":{"type":"integer"}},"required":["pages"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"minimum":{"type":"integer"}},"required":["minimum"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"count":{"type":"integer","minimum":1}}}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"pages":{"type":"integer","minimum":1}},"required":["pages"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"angle":{"type":"number","maximum":360}},"required":["angle"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"count":{"type":"integer","multipleOf":5}},"required":["count"],"additionalProperties":false},"strict":true}]}`,
			),
		),
		anthropicRule(
			"anthropic.messages.strict_schema_string_constraints",
			anthropicDoc("build-with-claude/structured-outputs"),
			"String constraints (`minLength`, `maxLength`)\nIf you use an unsupported feature, you’ll receive a 400 error with details.",
			anthropicSharedEndpoints,
			anthropicCheckStrictSchemaStringConstraints,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"title":{"type":"string"}},"required":["title"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string","minLength":1}}}}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"title":{"type":"string","minLength":1}},"required":["title"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"title":{"type":"string","maxLength":80}},"required":["title"],"additionalProperties":false}}}}`,
			),
		),
		anthropicRule(
			"anthropic.messages.strict_schema_min_items",
			anthropicDoc("build-with-claude/structured-outputs"),
			"Array `minItems` (only values 0 and 1 supported)\nArray constraints beyond `minItems` of 0 or 1",
			anthropicSharedEndpoints,
			anthropicCheckStrictSchemaMinItems,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"books":{"type":"array","items":{"type":"string"},"minItems":1}},"required":["books"],"additionalProperties":false}}}}`,
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"books":{"type":"array","items":{"type":"string"}}},"required":["books"],"additionalProperties":false}}}}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"books":{"type":"array","items":{"type":"string"},"minItems":2}},"required":["books"],"additionalProperties":false}}}}`,
			),
		),
	}
}

func anthropicCountTokensRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.count_tokens.media_source",
			anthropicDoc("build-with-claude/token-counting"),
			"This endpoint returns an `invalid_request_error` for a few inputs that the Messages API accepts:\n`image` or `document` blocks with a `url` or `file` source",
			anthropicCountEndpoints,
			anthropicCheckCountMediaSource,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}},{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}},{"type":"text","text":"Describe both."}]}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/lamp.png"}}]}]}`,
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"document","source":{"type":"file","file_id":"file_book_1"}}]}]}`,
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":[{"type":"document","source":{"type":"url","url":"https://example.com/book.pdf"}}]}]}`,
			),
		),
		anthropicRule(
			"anthropic.count_tokens.server_tools",
			anthropicDoc("build-with-claude/token-counting"),
			"This endpoint returns an `invalid_request_error` for a few inputs that the Messages API accepts:\n[Server tools](https://platform.claude.com/docs/en/agents-and-tools/tool-use/server-tools) such as web search, web fetch, code execution, and tool search (every server tool except the [advisor tool](https://platform.claude.com/docs/en/agents-and-tools/tool-use/advisor-tool))",
			anthropicCountEndpoints,
			anthropicCheckCountServerTools,
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"bash_20250124","name":"bash"}]}`,
			),
			anthropicBodies(
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_search_20250305","name":"web_search"}]}`,
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"code_execution_20250825","name":"code_execution"}]}`,
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"web_fetch_20250910","name":"web_fetch"}]}`,
				`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"type":"tool_search_tool_bm25_20251119","name":"tool_search_tool_bm25"}]}`,
			),
		),
	}
}

func anthropicXAIRules() []Rule {
	return []Rule{
		anthropicRule(
			"anthropic.xai_messages.message_shape",
			anthropicXAISpec("/components/schemas/MessageBody"),
			"MessageBody: required [\"role\", \"content\"]\nrole: The role that the message belongs to, `\"system\"` for system prompt, `\"user\"` for user prompt, and `\"assistant\"` for response from the model.",
			anthropicXAIEndpoints,
			anthropicCheckXAIMessageShape,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe a brass lamp."}]},{"role":"assistant","content":"It glows warmly."},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user"}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"tool","content":"18 degrees"}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"content":"Describe a teapot."}]}`,
			),
		),
		anthropicRule(
			"anthropic.xai_messages.temperature_range",
			anthropicXAISpec("/components/schemas/MessageRequest/properties/temperature"),
			"temperature: minimum 0, maximum 2",
			anthropicXAIEndpoints,
			anthropicCheckXAITemperatureRange,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":0}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":1.6}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":2.5}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"temperature":-0.5}`,
			),
		),
		anthropicRule(
			"anthropic.xai_messages.top_p_range",
			anthropicXAISpec("/components/schemas/MessageRequest/properties/top_p"),
			"top_p: exclusiveMinimum 0, maximum 1",
			anthropicXAIEndpoints,
			anthropicCheckXAITopPRange,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":0.9}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":1}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":0}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"top_p":1.2}`,
			),
		),
		anthropicRule(
			"anthropic.xai_messages.stop_sequences_limit",
			anthropicXAISpec("/components/schemas/MessageRequest/properties/stop_sequences"),
			"(Not supported by reasoning models) Up to 4 sequences where the API will stop generating further tokens.",
			anthropicXAIEndpoints,
			anthropicCheckXAIStopSequencesLimit,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stop_sequences":["END","STOP","DONE","FIN"]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"stop_sequences":["END","STOP","DONE","FIN","HALT"]}`,
			),
		),
		anthropicRule(
			"anthropic.xai_messages.tools_limit",
			anthropicXAISpec("/components/schemas/MessageRequest/properties/tools"),
			"A max of 1000 functions are supported.",
			anthropicXAIEndpoints,
			anthropicCheckXAIToolsLimit,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			[]Example{
				{Body: anthropicRepeated(`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"List the books."}],"tools":[`, `{"name":"catalog_books","description":"List the books on a shelf.","input_schema":{"type":"object","properties":{}}}`, `]}`, 1001)},
			},
		),
		anthropicRule(
			"anthropic.xai_messages.tool_shape",
			anthropicXAISpec("/components/schemas/MessageTools"),
			"MessageTools: required [\"name\", \"description\", \"input_schema\"]\nMessageToolInputSchema: required [\"type\", \"properties\"]\ntype: Type of the schema. This is always `\"object\"`.",
			anthropicXAIEndpoints,
			anthropicCheckXAIToolShape,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","input_schema":{"type":"object","properties":{}}}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather.","input_schema":{"type":"object"}}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather.","input_schema":{"type":"string","properties":{}}}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"description":"Look up the weather.","input_schema":{"type":"object","properties":{}}}]}`,
			),
		),
		anthropicRule(
			"anthropic.xai_messages.tool_choice_variants",
			anthropicXAISpec("/components/schemas/MessageToolChoice"),
			"MessageToolChoice: oneOf type enum [\"auto\"], type enum [\"any\"], type enum [\"tool\"] with required [\"name\", \"type\"]",
			anthropicXAIEndpoints,
			anthropicCheckXAIToolChoiceVariants,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"auto"}}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"any"}}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"tool","name":"lookup_weather"}}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"none"}}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"tool"}}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":"auto"}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}],"tool_choice":{"type":"required"}}`,
			),
		),
		anthropicRule(
			"anthropic.xai_messages.content_parts",
			anthropicXAISpec("/components/schemas/MessageContentPart"),
			"MessageContentPart: oneOf type enum [\"text\"] with required [\"text\", \"type\"]; type enum [\"image\"] with required [\"source\", \"type\"]; type enum [\"tool_use\"] with required [\"id\", \"name\", \"input\", \"type\"]; type enum [\"tool_result\"] with required [\"tool_use_id\", \"content\", \"type\"]; type enum [\"redacted_thinking\"] with required [\"data\", \"type\"]; type enum [\"thinking\"] with required [\"thinking\", \"type\"]",
			anthropicXAIEndpoints,
			anthropicCheckXAIContentParts,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"Describe this lamp."},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"thinking","thinking":"Compare the lamps."},{"type":"text","text":"The brass lamp."}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}},{"type":"text","text":"Summarise this book."}]}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1"}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather"}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text"}]}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."},{"role":"assistant","content":[{"type":"server_tool_use","id":"srvtoolu_lamp_1","name":"web_search","input":{}}]},{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
		),
		anthropicRule(
			"anthropic.xai_messages.image_source",
			anthropicXAISpec("/components/schemas/MessageImageContent"),
			"MessageImageContent: oneOf type enum [\"base64\"] with required [\"media_type\", \"data\", \"type\"]; type enum [\"url\"] with required [\"url\", \"type\"]\nmedia_type: Media type of the image source. Available options: `image/jpeg`, `image/png`, `image/webp`.",
			anthropicXAIEndpoints,
			anthropicCheckXAIImageSource,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/lamp.png"}}]}]}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/gif","data":"R0lGODlh"}}]}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"file","file_id":"file_lamp_1"}}]}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","data":"iVBORw0KGgo="}}]}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"image","source":{"type":"url"}}]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.xai_messages.tool_result_content",
			anthropicXAISpec("/components/schemas/ToolResultContent"),
			"ToolResultContent: oneOf type string; type array, items ToolResultContentBlock\nToolResultContentBlock: oneOf type enum [\"text\"] with required [\"text\", \"type\"]; type enum [\"image\"] with required [\"source\", \"type\"]",
			anthropicXAIEndpoints,
			anthropicCheckXAIToolResultContent,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":"Sunny, 18 degrees."}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"text","text":"Sunny."},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0xLjQK"}}]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":{"celsius":18}}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Is it sunny in the meadow?"},{"role":"assistant","content":[{"type":"text","text":"Checking the forecast."},{"type":"tool_use","id":"toolu_lamp_1","name":"lookup_weather","input":{"city":"Meadow"}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_lamp_1","content":[{"type":"text"}]}]}],"tools":[{"name":"lookup_weather","description":"Look up the weather for a city.","input_schema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]}`,
			),
		),
		anthropicRule(
			"anthropic.xai_messages.system_shape",
			anthropicXAISpec("/components/schemas/SystemMessageContent"),
			"SystemMessageContent: oneOf type string; type array, items SystemMessagePart\nSystemMessagePart: required [\"type\", \"text\"]\ntype: Type of the object. This is always `\"text\"`.",
			anthropicXAIEndpoints,
			anthropicCheckXAISystemShape,
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":"Answer briefly."}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"text","text":"Answer briefly."}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}]}`,
			),
			anthropicBodies(
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"text"}]}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":{"type":"text","text":"Answer briefly."}}`,
				`{"model":"grok-4","max_tokens":256,"messages":[{"role":"user","content":"Describe a porcelain teapot."}],"system":[{"type":"image","source":{"type":"url","url":"https://example.com/lamp.png"}}]}`,
			),
		),
	}
}

func anthropicCheckVersionHeader(req Request) error {
	if req.Header == nil || strings.TrimSpace(req.Header.Get("anthropic-version")) != "" {
		return nil
	}
	return errors.New("anthropic-version header is missing")
}

func anthropicUsesClearAt(body gjson.Result) bool {
	for _, m := range body.Get("messages").Array() {
		if anthropicSet(m.Get("clear_at")) {
			return true
		}
	}
	return false
}

func anthropicUsesMessageOutputConfig(body gjson.Result) bool {
	for _, m := range body.Get("messages").Array() {
		if anthropicSet(m.Get("output_config")) {
			return true
		}
	}
	return false
}

func anthropicUsesToolChanges(body gjson.Result) bool {
	for _, m := range anthropicMessageList(body) {
		for _, b := range m.blocks {
			if kind := b.Get("type").String(); kind == "tool_addition" || kind == "tool_removal" {
				return true
			}
		}
	}
	return false
}

func anthropicUsesBlockBinding(body gjson.Result) bool {
	return anthropicSet(body.Get("thinking.block_binding"))
}

func anthropicUsesDisplayUpdates(body gjson.Result) bool {
	return body.Get("thinking.display").String() == "updates"
}

func anthropicUsesOutputFormat(body gjson.Result) bool {
	return anthropicSet(body.Get("output_format"))
}

func anthropicUsesContextManagement(body gjson.Result) bool {
	return anthropicSet(body.Get("context_management"))
}

func anthropicCheckMessagesRequired(req Request) error {
	if f := anthropicMissingField(req.Body, "model", "messages", "max_tokens"); f != "" {
		return fmt.Errorf("%s is required", f)
	}
	return nil
}

func anthropicCheckCountRequired(req Request) error {
	if f := anthropicMissingField(req.Body, "messages", "model"); f != "" {
		return fmt.Errorf("%s is required", f)
	}
	return nil
}

func anthropicCheckMessagesKnownFields(req Request) error {
	if f := anthropicUnknownField(req.Body, anthropicMessagesFields); f != "" {
		return fmt.Errorf("%s is not a request field of the Messages API", f)
	}
	return nil
}

func anthropicCheckCountKnownFields(req Request) error {
	if f := anthropicUnknownField(req.Body, anthropicCountFields); f != "" {
		return fmt.Errorf("%s is not a request field of count_tokens", f)
	}
	return nil
}

func anthropicCheckMaxTokensMinimum(req Request) error {
	v := req.Body.Get("max_tokens")
	if !anthropicSet(v) {
		return nil
	}
	if !anthropicIsInteger(v) || v.Num < 0 {
		return fmt.Errorf("max_tokens %s is not an integer of at least 0", v.Raw)
	}
	return nil
}

func anthropicCheckMaxTokensZero(req Request) error {
	body := req.Body
	if v := body.Get("max_tokens"); v.Type != gjson.Number || v.Num != 0 {
		return nil
	}
	switch {
	case body.Get("stream").Type == gjson.True:
		return errors.New("max_tokens is 0 with stream true")
	case body.Get("thinking.type").String() == "enabled":
		return errors.New("max_tokens is 0 with thinking.type enabled")
	case anthropicSet(body.Get("output_config.format")):
		return errors.New("max_tokens is 0 with output_config.format")
	case anthropicForcedToolChoice(body):
		return errors.New("max_tokens is 0 with a tool_choice that forces tool use")
	}
	return nil
}

func anthropicCheckTemperatureRange(req Request) error {
	return anthropicCheckRange(req.Body, "temperature", 0, 1)
}

func anthropicCheckTopPRange(req Request) error {
	return anthropicCheckRange(req.Body, "top_p", 0, 1)
}

func anthropicCheckTopKMinimum(req Request) error {
	v := req.Body.Get("top_k")
	if !anthropicSet(v) {
		return nil
	}
	if !anthropicIsInteger(v) || v.Num < 0 {
		return fmt.Errorf("top_k %s is not an integer of at least 0", v.Raw)
	}
	return nil
}

func anthropicCheckSamplingRemoved(req Request) error {
	if req.Header.Get("anthropic-version") != "2026-10-21" {
		return nil
	}
	for _, f := range anthropicSamplingFields {
		if anthropicSet(req.Body.Get(f)) {
			return fmt.Errorf("%s is sent with anthropic-version 2026-10-21", f)
		}
	}
	return nil
}

func anthropicCheckSamplingLockedModels(req Request) error {
	body := req.Body
	model := body.Get("model").String()
	if !anthropicModelIs(model, anthropicSamplingLockedModels) {
		return nil
	}
	temperature, topP := body.Get("temperature"), body.Get("top_p")
	switch {
	case anthropicSet(body.Get("top_k")):
		return fmt.Errorf("top_k is sent to %s", model)
	case anthropicSet(temperature) && temperature.Num != 1:
		return fmt.Errorf("temperature %s is not the default 1.0 on %s", temperature.Raw, model)
	case anthropicSet(topP) && topP.Num < 0.99:
		return fmt.Errorf("top_p %s is below the default 0.99 on %s", topP.Raw, model)
	case anthropicSet(temperature) && anthropicSet(topP):
		return fmt.Errorf("temperature and top_p are both sent to %s", model)
	}
	return nil
}

func anthropicCheckSamplingWithThinking(req Request) error {
	body := req.Body
	if !anthropicThinkingOn(body) {
		return nil
	}
	temperature, topP := body.Get("temperature"), body.Get("top_p")
	switch {
	case anthropicSet(body.Get("top_k")):
		return errors.New("top_k is sent while thinking is on")
	case anthropicSet(temperature) && temperature.Num != 1:
		return fmt.Errorf("temperature %s is sent while thinking is on", temperature.Raw)
	case anthropicSet(topP) && (topP.Num < 0.95 || topP.Num > 1):
		return fmt.Errorf("top_p %s is outside [0.95, 1] while thinking is on", topP.Raw)
	}
	return nil
}

func anthropicCheckStopSequences(req Request) error {
	v := req.Body.Get("stop_sequences")
	if !anthropicSet(v) {
		return nil
	}
	if !v.IsArray() {
		return errors.New("stop_sequences is not an array")
	}
	for i, s := range v.Array() {
		if s.Type != gjson.String {
			return fmt.Errorf("stop_sequences.%d is not a string", i)
		}
	}
	return nil
}

func anthropicCheckStreamType(req Request) error {
	if v := req.Body.Get("stream"); anthropicSet(v) && !v.IsBool() {
		return fmt.Errorf("stream %s is not a boolean", v.Raw)
	}
	return nil
}

func anthropicCheckServiceTier(req Request) error {
	v := req.Body.Get("service_tier")
	if !anthropicSet(v) {
		return nil
	}
	if v.Type != gjson.String || (v.Str != "auto" && v.Str != "standard_only") {
		return fmt.Errorf("service_tier %s is not auto or standard_only", v.Raw)
	}
	return nil
}

func anthropicCheckMetadataUserID(req Request) error {
	v := req.Body.Get("metadata.user_id")
	if !anthropicSet(v) {
		return nil
	}
	if v.Type != gjson.String {
		return fmt.Errorf("metadata.user_id %s is not a string", v.Raw)
	}
	if n := utf8.RuneCountInString(v.Str); n > 512 {
		return fmt.Errorf("metadata.user_id has %d characters, more than 512", n)
	}
	return nil
}

func anthropicCheckMetadataKnownFields(req Request) error {
	v := req.Body.Get("metadata")
	if !anthropicSet(v) {
		return nil
	}
	if !v.IsObject() {
		return errors.New("metadata is not an object")
	}
	if f := anthropicUnknownField(v, anthropicMetadataFields); f != "" {
		return fmt.Errorf("metadata.%s is not a metadata field", f)
	}
	return nil
}

func anthropicCheckSystemShape(req Request) error {
	v := req.Body.Get("system")
	if !anthropicSet(v) || v.Type == gjson.String {
		return nil
	}
	if !v.IsArray() {
		return errors.New("system is neither a string nor an array of text blocks")
	}
	for i, b := range v.Array() {
		if b.Get("type").String() != "text" || b.Get("text").Type != gjson.String {
			return fmt.Errorf("system.%d is not a text block", i)
		}
	}
	return nil
}

func anthropicCheckTextNonEmpty(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if text := b.value.Get("text"); b.kind() == "text" && text.Type == gjson.String && text.Str == "" {
			return fmt.Errorf("%s: text is empty", b.path)
		}
		return nil
	})
}

func anthropicCheckMessagesLimit(req Request) error {
	if n := len(anthropicMessageList(req.Body)); n > 100000 {
		return fmt.Errorf("messages has %d entries, more than 100,000", n)
	}
	return nil
}

func anthropicCheckMessageShape(req Request) error {
	raw := req.Body.Get("messages")
	if !anthropicSet(raw) {
		return nil
	}
	if !raw.IsArray() {
		return errors.New("messages is not an array")
	}
	for i, m := range raw.Array() {
		role, content := m.Get("role"), m.Get("content")
		switch {
		case !m.IsObject():
			return fmt.Errorf("messages.%d is not an object", i)
		case role.Type != gjson.String || !slices.Contains(anthropicRoles, role.Str):
			return fmt.Errorf("messages.%d.role %s is not user, assistant or system", i, role.Raw)
		case content.Type != gjson.String && !content.IsArray():
			return fmt.Errorf("messages.%d.content is neither a string nor an array of content blocks", i)
		}
	}
	return nil
}

func anthropicCheckBlockTypes(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.nested || b.role == "system" {
			return nil
		}
		if kind := b.value.Get("type"); kind.Type != gjson.String || !slices.Contains(anthropicBlockTypes, kind.Str) {
			return fmt.Errorf("%s: type %s is not a content block type", b.path, kind.Raw)
		}
		return nil
	})
}

type anthropicSystemGroup struct {
	start   int
	end     int
	carries bool
}

func anthropicSystemGroups(msgs []anthropicMessage) []anthropicSystemGroup {
	var out []anthropicSystemGroup
	for i := 0; i < len(msgs); i++ {
		if msgs[i].role != "system" {
			continue
		}
		g := anthropicSystemGroup{start: i, end: i}
		for g.end < len(msgs) && msgs[g.end].role == "system" {
			g.carries = g.carries || msgs[g.end].carriesContent()
			g.end++
		}
		out = append(out, g)
		i = g.end - 1
	}
	return out
}

func anthropicCheckSystemMessageNotFirst(req Request) error {
	for _, g := range anthropicSystemGroups(anthropicMessageList(req.Body)) {
		if g.carries && g.start == 0 {
			return errors.New("messages.0: a system message that carries content is the first entry")
		}
	}
	return nil
}

func anthropicCheckSystemMessagePlacement(req Request) error {
	msgs := anthropicMessageList(req.Body)
	if msgs == nil {
		return nil
	}
	for _, g := range anthropicSystemGroups(msgs) {
		if !g.carries || g.start == 0 {
			continue
		}
		prev := msgs[g.start-1]
		afterServerToolResult := prev.role == "assistant" && strings.HasSuffix(prev.lastBlockType(), "_tool_result")
		switch {
		case prev.role != "user" && !afterServerToolResult:
			return fmt.Errorf("messages.%d: a system message that carries content follows an %s turn", g.start, prev.role)
		case g.end < len(msgs) && msgs[g.end].role != "assistant":
			return fmt.Errorf("messages.%d: a system message that carries content is followed by a %s turn", g.start, msgs[g.end].role)
		}
	}
	return nil
}

func anthropicCheckSystemMessageModels(req Request) error {
	model := req.Body.Get("model").String()
	if !anthropicModelIs(model, anthropicNoSystemMessageModels) {
		return nil
	}
	for _, m := range anthropicMessageList(req.Body) {
		if m.role == "system" {
			return fmt.Errorf("messages.%d uses the system role on %s", m.index, model)
		}
	}
	return nil
}

func anthropicCheckPrefillModels(req Request) error {
	model := req.Body.Get("model").String()
	if _, ok := anthropicPrefill(req.Body); ok && anthropicModelIs(model, anthropicNoPrefillModels) {
		return fmt.Errorf("the last message is an assistant prefill on %s", model)
	}
	return nil
}

func anthropicCheckPrefillTrailingWhitespace(req Request) error {
	if text, ok := anthropicPrefill(req.Body); ok && text != strings.TrimRightFunc(text, unicode.IsSpace) {
		return errors.New("the assistant prefill ends with whitespace")
	}
	return nil
}

func anthropicCheckPrefillWithThinking(req Request) error {
	if _, ok := anthropicPrefill(req.Body); ok && anthropicThinkingOn(req.Body) {
		return errors.New("the last message is an assistant prefill while thinking is on")
	}
	return nil
}

func anthropicCheckPrefillWithJSONOutput(req Request) error {
	if _, ok := anthropicPrefill(req.Body); ok && anthropicSet(req.Body.Get("output_config.format")) {
		return errors.New("the last message is an assistant prefill with output_config.format")
	}
	return nil
}

func anthropicCheckToolsType(req Request) error {
	tools := req.Body.Get("tools")
	if !anthropicSet(tools) {
		return nil
	}
	if !tools.IsArray() {
		return errors.New("tools is not an array")
	}
	for i, t := range tools.Array() {
		if !t.IsObject() {
			return fmt.Errorf("tools.%d is not an object", i)
		}
	}
	return nil
}

func anthropicCheckToolNamePattern(req Request) error {
	return anthropicEachCustomTool(req.Body, func(i int, tool gjson.Result) error {
		name := tool.Get("name")
		if !anthropicSet(name) {
			return nil
		}
		if name.Type != gjson.String || !anthropicToolNamePattern.MatchString(name.Str) {
			return fmt.Errorf("tools.%d.name %s does not match %s", i, name.Raw, anthropicToolNamePattern)
		}
		return nil
	})
}

func anthropicCheckToolRequired(req Request) error {
	return anthropicEachCustomTool(req.Body, func(i int, tool gjson.Result) error {
		if f := anthropicMissingField(tool, "name", "input_schema"); f != "" {
			return fmt.Errorf("tools.%d.%s is required", i, f)
		}
		return nil
	})
}

func anthropicCheckToolInputSchema(req Request) error {
	return anthropicEachCustomTool(req.Body, func(i int, tool gjson.Result) error {
		schema := tool.Get("input_schema")
		if !anthropicSet(schema) {
			return nil
		}
		if kind := schema.Get("type"); !schema.IsObject() || kind.Type != gjson.String || kind.Str != "object" {
			return fmt.Errorf("tools.%d.input_schema.type %s is not \"object\"", i, kind.Raw)
		}
		return nil
	})
}

func anthropicCheckToolKnownFields(req Request) error {
	return anthropicEachCustomTool(req.Body, func(i int, tool gjson.Result) error {
		if f := anthropicUnknownField(tool, anthropicToolFields); f != "" {
			return fmt.Errorf("tools.%d.%s is not a field of a custom tool", i, f)
		}
		return nil
	})
}

func anthropicCheckToolDeferLoadingCacheControl(req Request) error {
	for i, t := range req.Body.Get("tools").Array() {
		if t.Get("defer_loading").Type == gjson.True && anthropicSet(t.Get("cache_control")) {
			return fmt.Errorf("tools.%d has defer_loading true and cache_control", i)
		}
	}
	return nil
}

func anthropicCheckToolsNotAllDeferred(req Request) error {
	tools := req.Body.Get("tools")
	if !tools.IsArray() || len(tools.Array()) == 0 {
		return nil
	}
	for _, t := range tools.Array() {
		if t.Get("defer_loading").Type != gjson.True {
			return nil
		}
	}
	return errors.New("every tool has defer_loading true")
}

func anthropicCheckStrictToolsLimit(req Request) error {
	strict := 0
	for _, t := range req.Body.Get("tools").Array() {
		if t.Get("strict").Type == gjson.True {
			strict++
		}
	}
	if strict > 20 {
		return fmt.Errorf("%d tools have strict true, more than 20", strict)
	}
	return nil
}

func anthropicEachWebSearchTool(body gjson.Result, visit func(i int, tool gjson.Result) error) error {
	for i, t := range body.Get("tools").Array() {
		if !strings.HasPrefix(t.Get("type").String(), "web_search_") {
			continue
		}
		if err := visit(i, t); err != nil {
			return err
		}
	}
	return nil
}

func anthropicCheckWebSearchDomainFilters(req Request) error {
	return anthropicEachWebSearchTool(req.Body, func(i int, tool gjson.Result) error {
		if anthropicSet(tool.Get("allowed_domains")) && anthropicSet(tool.Get("blocked_domains")) {
			return fmt.Errorf("tools.%d has both allowed_domains and blocked_domains", i)
		}
		return nil
	})
}

func anthropicCheckWebSearchMaxUses(req Request) error {
	return anthropicEachWebSearchTool(req.Body, func(i int, tool gjson.Result) error {
		if v := tool.Get("max_uses"); anthropicSet(v) && (!anthropicIsInteger(v) || v.Num <= 0) {
			return fmt.Errorf("tools.%d.max_uses %s is not an integer above 0", i, v.Raw)
		}
		return nil
	})
}

func anthropicCheckToolChoiceVariants(req Request) error {
	choice := req.Body.Get("tool_choice")
	if !anthropicSet(choice) {
		return nil
	}
	kind := choice.Get("type")
	switch {
	case !choice.IsObject():
		return errors.New("tool_choice is not an object")
	case kind.Type != gjson.String || !slices.Contains(anthropicToolChoiceTypes, kind.Str):
		return fmt.Errorf("tool_choice.type %s is not auto, any, tool or none", kind.Raw)
	case kind.Str == "tool" && choice.Get("name").Type != gjson.String:
		return errors.New("tool_choice.name is required when tool_choice.type is tool")
	}
	return nil
}

func anthropicCheckToolChoiceKnownFields(req Request) error {
	choice := req.Body.Get("tool_choice")
	if !choice.IsObject() {
		return nil
	}
	allowed := []string{"type", "disable_parallel_tool_use"}
	switch choice.Get("type").String() {
	case "auto", "any":
	case "tool":
		allowed = append(allowed, "name")
	case "none":
		allowed = allowed[:1]
	default:
		return nil
	}
	if f := anthropicUnknownField(choice, allowed); f != "" {
		return fmt.Errorf("tool_choice.%s is not a field of this tool choice", f)
	}
	if v := choice.Get("disable_parallel_tool_use"); anthropicSet(v) && !v.IsBool() {
		return fmt.Errorf("tool_choice.disable_parallel_tool_use %s is not a boolean", v.Raw)
	}
	return nil
}

func anthropicCheckToolChoiceWithExtendedThinking(req Request) error {
	if req.Body.Get("thinking.type").String() == "enabled" && anthropicForcedToolChoice(req.Body) {
		return fmt.Errorf("tool_choice.type %s forces tool use while thinking.type is enabled", req.Body.Get("tool_choice.type").Str)
	}
	return nil
}

func anthropicCheckForcedToolChoiceModels(req Request) error {
	model := req.Body.Get("model").String()
	if anthropicForcedToolChoice(req.Body) && anthropicModelIs(model, anthropicNoForcedToolModels) {
		return fmt.Errorf("tool_choice.type %s forces tool use on %s", req.Body.Get("tool_choice.type").Str, model)
	}
	return nil
}

func anthropicCheckBlockID(body gjson.Result, kinds []string, field string, pattern *regexp.Regexp) error {
	return anthropicEachBlock(body, func(b anthropicBlock) error {
		if b.nested || !slices.Contains(kinds, b.kind()) {
			return nil
		}
		id := b.value.Get(field)
		if !anthropicSet(id) {
			return nil
		}
		if id.Type != gjson.String || !pattern.MatchString(id.Str) {
			return fmt.Errorf("%s: %s %s does not match %s", b.path, field, id.Raw, pattern)
		}
		return nil
	})
}

func anthropicCheckToolUseIDPattern(req Request) error {
	return anthropicCheckBlockID(req.Body, []string{"tool_use"}, "id", anthropicToolUseIDPattern)
}

func anthropicCheckToolResultIDPattern(req Request) error {
	return anthropicCheckBlockID(req.Body, []string{"tool_result"}, "tool_use_id", anthropicToolUseIDPattern)
}

func anthropicCheckServerToolUseIDPattern(req Request) error {
	if err := anthropicCheckBlockID(req.Body, []string{"server_tool_use"}, "id", anthropicServerToolUseIDPattern); err != nil {
		return err
	}
	return anthropicCheckBlockID(req.Body, anthropicServerToolResultTypes, "tool_use_id", anthropicServerToolUseIDPattern)
}

func anthropicCheckToolUseShape(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.nested || b.kind() != "tool_use" {
			return nil
		}
		name := b.value.Get("name")
		switch {
		case anthropicMissingField(b.value, "id", "input", "name") != "":
			return fmt.Errorf("%s: %s is required", b.path, anthropicMissingField(b.value, "id", "input", "name"))
		case !b.value.Get("input").IsObject():
			return fmt.Errorf("%s: input is not an object", b.path)
		case name.Type != gjson.String || name.Str == "" || utf8.RuneCountInString(name.Str) > 200:
			return fmt.Errorf("%s: name is not a string of 1 to 200 characters", b.path)
		}
		return nil
	})
}

func anthropicCheckToolResultShape(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.nested || b.kind() != "tool_result" {
			return nil
		}
		content, isError := b.value.Get("content"), b.value.Get("is_error")
		switch {
		case !anthropicSet(b.value.Get("tool_use_id")):
			return fmt.Errorf("%s: tool_use_id is required", b.path)
		case anthropicSet(isError) && !isError.IsBool():
			return fmt.Errorf("%s: is_error %s is not a boolean", b.path, isError.Raw)
		case !anthropicSet(content) || content.Type == gjson.String:
			return nil
		case !content.IsArray():
			return fmt.Errorf("%s: content is neither a string nor an array of content blocks", b.path)
		}
		for i, c := range content.Array() {
			if kind := c.Get("type"); kind.Type != gjson.String || !slices.Contains(anthropicToolResultContentTypes, kind.Str) {
				return fmt.Errorf("%s.content.%d: type %s is not a tool_result content block type", b.path, i, kind.Raw)
			}
		}
		return nil
	})
}

func anthropicCheckBlockKnownFields(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		allowed := anthropicBlockFields(b.kind())
		if allowed == nil {
			return nil
		}
		if f := anthropicUnknownField(b.value, allowed); f != "" {
			return fmt.Errorf("%s: %s is not a field of a %s block", b.path, f, b.kind())
		}
		return nil
	})
}

func anthropicCheckToolBlockRoles(req Request) error {
	for _, m := range anthropicMessageList(req.Body) {
		for i, b := range m.blocks {
			kind := b.Get("type").String()
			if (kind == "tool_result" && m.role != "user") || (kind == "tool_use" && m.role != "assistant") {
				return fmt.Errorf("messages.%d.content.%d: %s block in a %s message", m.index, i, kind, m.role)
			}
		}
	}
	return nil
}

func anthropicCheckToolUseHasResult(req Request) error {
	msgs := anthropicMessageList(req.Body)
	for i, m := range msgs {
		if m.role != "assistant" {
			continue
		}
		var results []string
		if i+1 < len(msgs) && msgs[i+1].role == "user" {
			results = msgs[i+1].blockValues("tool_result", "tool_use_id")
		}
		for _, id := range m.blockValues("tool_use", "id") {
			if !slices.Contains(results, id) {
				return fmt.Errorf("messages.%d: tool_use %q has no tool_result in the next message", i, id)
			}
		}
	}
	return nil
}

func anthropicCheckToolResultFollowsToolUse(req Request) error {
	msgs := anthropicMessageList(req.Body)
	for i, m := range msgs {
		if m.role != "user" {
			continue
		}
		var calls []string
		if i > 0 && msgs[i-1].role == "assistant" {
			calls = msgs[i-1].blockValues("tool_use", "id")
		}
		for _, id := range m.blockValues("tool_result", "tool_use_id") {
			if !slices.Contains(calls, id) {
				return fmt.Errorf("messages.%d: tool_result %q does not follow a tool_use with that id in the previous message", i, id)
			}
		}
	}
	return nil
}

func anthropicCheckToolResultFirst(req Request) error {
	for _, m := range anthropicMessageList(req.Body) {
		if m.role != "user" {
			continue
		}
		other := false
		for i, b := range m.blocks {
			switch {
			case b.Get("type").String() != "tool_result":
				other = true
			case other:
				return fmt.Errorf("messages.%d.content.%d: tool_result comes after other content", m.index, i)
			}
		}
	}
	return nil
}

func anthropicCheckImageSource(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.kind() != "image" {
			return nil
		}
		source := b.value.Get("source")
		var missing string
		switch source.Get("type").String() {
		case "base64":
			missing = anthropicMissingField(source, "data", "media_type")
		case "url":
			missing = anthropicMissingField(source, "url")
		case "file":
			missing = anthropicMissingField(source, "file_id")
		default:
			return fmt.Errorf("%s: source.type %s is not base64, url or file", b.path, source.Get("type").Raw)
		}
		if missing != "" {
			return fmt.Errorf("%s: source.%s is required", b.path, missing)
		}
		return nil
	})
}

func anthropicCheckImageMediaType(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		source := b.value.Get("source")
		if b.kind() != "image" || source.Get("type").String() != "base64" {
			return nil
		}
		if mediaType := source.Get("media_type"); anthropicSet(mediaType) && !slices.Contains(anthropicImageMediaTypes, mediaType.String()) {
			return fmt.Errorf("%s: source.media_type %s is not image/jpeg, image/png, image/gif or image/webp", b.path, mediaType.Raw)
		}
		return nil
	})
}

func anthropicCheckImageCountLimit(req Request) error {
	images := 0
	_ = anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.kind() == "image" {
			images++
		}
		return nil
	})
	if images > 600 {
		return fmt.Errorf("the request has %d image blocks, more than 600", images)
	}
	return nil
}

func anthropicCheckDocumentSource(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.kind() != "document" {
			return nil
		}
		source := b.value.Get("source")
		var missing, mediaType string
		switch source.Get("type").String() {
		case "base64":
			missing, mediaType = anthropicMissingField(source, "data", "media_type"), "application/pdf"
		case "text":
			missing, mediaType = anthropicMissingField(source, "data", "media_type"), "text/plain"
		case "content":
			missing = anthropicMissingField(source, "content")
		case "url":
			missing = anthropicMissingField(source, "url")
		case "file":
			missing = anthropicMissingField(source, "file_id")
		default:
			return fmt.Errorf("%s: source.type %s is not base64, text, content, url or file", b.path, source.Get("type").Raw)
		}
		switch {
		case missing != "":
			return fmt.Errorf("%s: source.%s is required", b.path, missing)
		case mediaType != "" && source.Get("media_type").String() != mediaType:
			return fmt.Errorf("%s: source.media_type %s is not %s", b.path, source.Get("media_type").Raw, mediaType)
		}
		return nil
	})
}

func anthropicCheckSearchResultShape(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.kind() != "search_result" {
			return nil
		}
		if f := anthropicMissingField(b.value, "content", "source", "title"); f != "" {
			return fmt.Errorf("%s: %s is required", b.path, f)
		}
		content := b.value.Get("content")
		if !content.IsArray() {
			return fmt.Errorf("%s: content is not an array of text blocks", b.path)
		}
		for i, c := range content.Array() {
			if c.Get("type").String() != "text" {
				return fmt.Errorf("%s.content.%d is not a text block", b.path, i)
			}
		}
		return nil
	})
}

func anthropicCheckSearchResultUserOnly(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.kind() == "search_result" && b.role != "user" {
			return fmt.Errorf("%s: search_result block in a %s message", b.path, b.role)
		}
		return nil
	})
}

func anthropicCheckToolResultSearchResultsExclusive(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		content := b.value.Get("content")
		if b.kind() != "tool_result" || !content.IsArray() {
			return nil
		}
		searchResults, others := 0, 0
		for _, c := range content.Array() {
			if c.Get("type").String() == "search_result" {
				searchResults++
			} else {
				others++
			}
		}
		if searchResults > 0 && others > 0 {
			return fmt.Errorf("%s: content mixes search_result blocks with other blocks", b.path)
		}
		return nil
	})
}

func anthropicCheckSearchResultCitationsUniform(req Request) error {
	enabled, disabled := 0, 0
	_ = anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.kind() != "search_result" {
			return nil
		}
		if b.value.Get("citations.enabled").Type == gjson.True {
			enabled++
		} else {
			disabled++
		}
		return nil
	})
	if enabled > 0 && disabled > 0 {
		return fmt.Errorf("%d search_result blocks enable citations and %d do not", enabled, disabled)
	}
	return nil
}

func anthropicCheckCitationsWithOutputFormat(req Request) error {
	if !anthropicSet(req.Body.Get("output_config.format")) && !anthropicSet(req.Body.Get("output_format")) {
		return nil
	}
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if kind := b.kind(); (kind == "document" || kind == "search_result") && b.value.Get("citations.enabled").Type == gjson.True {
			return fmt.Errorf("%s: citations are enabled together with a JSON output format", b.path)
		}
		return nil
	})
}

func anthropicCheckAssistantDocument(req Request) error {
	if req.Header.Get("anthropic-version") != "2026-10-21" {
		return nil
	}
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.kind() == "document" && b.role == "assistant" && !b.nested {
			return fmt.Errorf("%s: document block directly in an assistant message", b.path)
		}
		return nil
	})
}

func anthropicCheckUserTextCitations(req Request) error {
	if req.Header.Get("anthropic-version") != "2026-10-21" {
		return nil
	}
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		citations := b.value.Get("citations")
		if b.kind() == "text" && b.role == "user" && citations.IsArray() && len(citations.Array()) > 0 {
			return fmt.Errorf("%s: text block with citations in a user message", b.path)
		}
		return nil
	})
}

// ---- cache_control ----

type anthropicCacheBreakpoint struct {
	path  string
	value gjson.Result
}

func anthropicCacheBreakpoints(body gjson.Result) []anthropicCacheBreakpoint {
	var out []anthropicCacheBreakpoint
	for i, t := range body.Get("tools").Array() {
		if cc := t.Get("cache_control"); anthropicSet(cc) {
			out = append(out, anthropicCacheBreakpoint{path: fmt.Sprintf("tools.%d.cache_control", i), value: cc})
		}
	}
	_ = anthropicEachBlock(body, func(b anthropicBlock) error {
		if cc := b.value.Get("cache_control"); anthropicSet(cc) {
			out = append(out, anthropicCacheBreakpoint{path: b.path + ".cache_control", value: cc})
		}
		return nil
	})
	return out
}

func anthropicCheckCacheControlShape(req Request) error {
	points := anthropicCacheBreakpoints(req.Body)
	if cc := req.Body.Get("cache_control"); anthropicSet(cc) {
		points = append(points, anthropicCacheBreakpoint{path: "cache_control", value: cc})
	}
	for _, p := range points {
		ttl := p.value.Get("ttl")
		switch {
		case !p.value.IsObject() || p.value.Get("type").String() != "ephemeral":
			return fmt.Errorf("%s: type is not ephemeral", p.path)
		case anthropicSet(ttl) && ttl.String() != "5m" && ttl.String() != "1h":
			return fmt.Errorf("%s: ttl %s is not 5m or 1h", p.path, ttl.Raw)
		case anthropicUnknownField(p.value, anthropicCacheControlFields) != "":
			return fmt.Errorf("%s: %s is not a cache_control field", p.path, anthropicUnknownField(p.value, anthropicCacheControlFields))
		}
	}
	return nil
}

func anthropicCheckCacheBreakpointLimit(req Request) error {
	if n := len(anthropicCacheBreakpoints(req.Body)); n > 4 {
		return fmt.Errorf("the request has %d cache breakpoints, more than 4", n)
	}
	return nil
}

func anthropicCheckAutomaticCacheSlot(req Request) error {
	if anthropicSet(req.Body.Get("cache_control")) && len(anthropicCacheBreakpoints(req.Body)) >= 4 {
		return errors.New("top-level cache_control is sent with 4 block-level cache breakpoints")
	}
	return nil
}

func anthropicCheckCacheTTLOrder(req Request) error {
	shorter := ""
	for _, p := range anthropicCacheBreakpoints(req.Body) {
		switch {
		case p.value.Get("ttl").String() != "1h":
			shorter = p.path
		case shorter != "":
			return fmt.Errorf("%s: a 1h cache breakpoint comes after the 5m breakpoint at %s", p.path, shorter)
		}
	}
	return nil
}

func anthropicCheckThinkingBlockCacheControl(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if kind := b.kind(); (kind == "thinking" || kind == "redacted_thinking") && anthropicSet(b.value.Get("cache_control")) {
			return fmt.Errorf("%s: %s block carries cache_control", b.path, kind)
		}
		return nil
	})
}

// ---- thinking ----

func anthropicCheckThinkingVariants(req Request) error {
	thinking := req.Body.Get("thinking")
	if !anthropicSet(thinking) {
		return nil
	}
	kind, display := thinking.Get("type"), thinking.Get("display")
	switch {
	case !thinking.IsObject():
		return errors.New("thinking is not an object")
	case kind.Type != gjson.String || !slices.Contains(anthropicThinkingTypes, kind.Str):
		return fmt.Errorf("thinking.type %s is not enabled, disabled, adaptive or between_tools", kind.Raw)
	case kind.Str == "enabled" && !anthropicSet(thinking.Get("budget_tokens")):
		return errors.New("thinking.budget_tokens is required when thinking.type is enabled")
	case anthropicSet(display) && !slices.Contains(anthropicThinkingDisplays, display.String()):
		return fmt.Errorf("thinking.display %s is not summarized, omitted or updates", display.Raw)
	}
	return nil
}

func anthropicCheckThinkingKnownFields(req Request) error {
	thinking := req.Body.Get("thinking")
	var allowed []string
	switch thinking.Get("type").String() {
	case "enabled":
		allowed = anthropicThinkingEnabledFields
	case "adaptive":
		allowed = anthropicThinkingAdaptiveFields
	case "disabled":
		allowed = anthropicThinkingDisabledFields
	default:
		return nil
	}
	if f := anthropicUnknownField(thinking, allowed); f != "" {
		return fmt.Errorf("thinking.%s is not a field of %s thinking", f, thinking.Get("type").Str)
	}
	return nil
}

func anthropicCheckThinkingBudgetMinimum(req Request) error {
	budget := req.Body.Get("thinking.budget_tokens")
	if req.Body.Get("thinking.type").String() != "enabled" || !anthropicSet(budget) {
		return nil
	}
	if !anthropicIsInteger(budget) || budget.Num < 1024 {
		return fmt.Errorf("thinking.budget_tokens %s is not an integer of at least 1024", budget.Raw)
	}
	return nil
}

func anthropicCheckThinkingBudgetBelowMaxTokens(req Request) error {
	budget, maxTokens := req.Body.Get("thinking.budget_tokens"), req.Body.Get("max_tokens")
	if req.Body.Get("thinking.type").String() != "enabled" || budget.Type != gjson.Number || maxTokens.Type != gjson.Number {
		return nil
	}
	if budget.Num < maxTokens.Num || anthropicHasBeta(req.Header, "interleaved-thinking-2025-05-14") {
		return nil
	}
	return fmt.Errorf("thinking.budget_tokens %s is not less than max_tokens %s", budget.Raw, maxTokens.Raw)
}

func anthropicCheckThinkingBlockShape(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		var fields []string
		switch b.kind() {
		case "thinking":
			fields = []string{"signature", "thinking"}
		case "redacted_thinking":
			fields = []string{"data"}
		}
		for _, f := range fields {
			if b.value.Get(f).Type != gjson.String {
				return fmt.Errorf("%s: %s is not a string", b.path, f)
			}
		}
		return nil
	})
}

func anthropicOpenTurnStart(msgs []anthropicMessage) (start int, ok bool) {
	if msgs == nil {
		return 0, false
	}
	i := len(msgs) - 1
	for i >= 1 && msgs[i].role == "user" && len(msgs[i].blockValues("tool_result", "tool_use_id")) > 0 && msgs[i-1].role == "assistant" {
		start, ok = i-1, true
		i -= 2
	}
	return start, ok
}

func anthropicCheckExtendedThinkingTurnStart(req Request) error {
	if req.Body.Get("thinking.type").String() != "enabled" {
		return nil
	}
	msgs := anthropicMessageList(req.Body)
	if msgs == nil {
		return nil
	}
	start, ok := anthropicOpenTurnStart(msgs)
	if !ok || msgs[start].blocks == nil || len(msgs[start].blocks) == 0 {
		return nil
	}
	if first := msgs[start].blocks[0].Get("type").String(); first != "thinking" && first != "redacted_thinking" {
		return fmt.Errorf("messages.%d: the assistant turn being continued starts with a %s block, not a thinking block", start, first)
	}
	return nil
}

func anthropicCheckThinkingEnabledModels(req Request) error {
	model := req.Body.Get("model").String()
	if req.Body.Get("thinking.type").String() == "enabled" && anthropicModelIs(model, anthropicNoExtendedThinkingModels) {
		return fmt.Errorf("thinking.type enabled is sent to %s", model)
	}
	return nil
}

func anthropicCheckThinkingAdaptiveModels(req Request) error {
	model := req.Body.Get("model").String()
	if req.Body.Get("thinking.type").String() == "adaptive" && anthropicModelIs(model, anthropicExtendedThinkingOnlyModels) {
		return fmt.Errorf("thinking.type adaptive is sent to %s", model)
	}
	return nil
}

func anthropicCheckThinkingDisabledModels(req Request) error {
	model := req.Body.Get("model").String()
	if req.Body.Get("thinking.type").String() == "disabled" && anthropicModelIs(model, anthropicThinkingAlwaysOnModels) {
		return fmt.Errorf("thinking.type disabled is sent to %s", model)
	}
	return nil
}

func anthropicEffortAboveHigh(body gjson.Result) bool {
	effort := body.Get("output_config.effort").String()
	return effort == "xhigh" || effort == "max"
}

func anthropicCheckThinkingDisabledEffortModels(req Request) error {
	model := req.Body.Get("model").String()
	if req.Body.Get("thinking.type").String() != "disabled" || !anthropicModelIs(model, anthropicThinkingOffBelowXhighModels) {
		return nil
	}
	if anthropicEffortAboveHigh(req.Body) {
		return fmt.Errorf("thinking.type disabled is sent to %s with effort %s", model, req.Body.Get("output_config.effort").Str)
	}
	return nil
}

func anthropicCheckThinkingBetweenTools(req Request) error {
	thinking := req.Body.Get("thinking")
	if thinking.Get("type").String() != "between_tools" {
		return nil
	}
	if anthropicEffortAboveHigh(req.Body) {
		return fmt.Errorf("thinking.type between_tools is sent with effort %s", req.Body.Get("output_config.effort").Str)
	}
	if f := anthropicUnknownField(thinking, anthropicThinkingDisabledFields); f != "" {
		return fmt.Errorf("thinking.%s is sent with thinking.type between_tools", f)
	}
	return nil
}

func anthropicCheckThinkingBetweenToolsModels(req Request) error {
	model := req.Body.Get("model").String()
	if req.Body.Get("thinking.type").String() != "between_tools" || !anthropicModelIs(model, anthropicDocumentedModels) {
		return nil
	}
	if !anthropicModelIs(model, anthropicBetweenToolsModels) {
		return fmt.Errorf("thinking.type between_tools is sent to %s", model)
	}
	return nil
}

func anthropicCheckOutputConfigShape(req Request) error {
	config := req.Body.Get("output_config")
	if !anthropicSet(config) {
		return nil
	}
	effort, format := config.Get("effort"), config.Get("format")
	switch {
	case !config.IsObject():
		return errors.New("output_config is not an object")
	case anthropicUnknownField(config, anthropicOutputConfigFields) != "":
		return fmt.Errorf("output_config.%s is not an output_config field", anthropicUnknownField(config, anthropicOutputConfigFields))
	case anthropicSet(effort) && !slices.Contains(anthropicEffortLevels, effort.String()):
		return fmt.Errorf("output_config.effort %s is not low, medium, high, xhigh or max", effort.Raw)
	case !anthropicSet(format):
		return nil
	case format.Get("type").String() != "json_schema":
		return fmt.Errorf("output_config.format.type %s is not json_schema", format.Get("type").Raw)
	case !format.Get("schema").IsObject():
		return errors.New("output_config.format.schema is not an object")
	case anthropicUnknownField(format, anthropicOutputFormatFields) != "":
		return fmt.Errorf("output_config.format.%s is not a field of the JSON output format", anthropicUnknownField(format, anthropicOutputFormatFields))
	}
	return nil
}

func anthropicSchemaIsObject(schema gjson.Result) bool {
	kind := schema.Get("type")
	if kind.IsArray() {
		for _, t := range kind.Array() {
			if t.String() == "object" {
				return true
			}
		}
		return false
	}
	return kind.String() == "object" || schema.Get("properties").IsObject()
}

func anthropicCheckStrictSchemaAdditionalProperties(req Request) error {
	return anthropicCheckStrictSchemas(req.Body, func(path string, schema gjson.Result) error {
		if anthropicSchemaIsObject(schema) && schema.Get("additionalProperties").Type != gjson.False {
			return fmt.Errorf("%s: additionalProperties is not false", path)
		}
		return nil
	})
}

func anthropicCheckStrictSchemaKeywords(body gjson.Result, keywords []string) error {
	return anthropicCheckStrictSchemas(body, func(path string, schema gjson.Result) error {
		fields := schema.Map()
		for _, k := range keywords {
			if _, used := fields[k]; used {
				return fmt.Errorf("%s: %s is not supported", path, k)
			}
		}
		return nil
	})
}

func anthropicCheckStrictSchemaNumericConstraints(req Request) error {
	return anthropicCheckStrictSchemaKeywords(req.Body, []string{"minimum", "maximum", "multipleOf"})
}

func anthropicCheckStrictSchemaStringConstraints(req Request) error {
	return anthropicCheckStrictSchemaKeywords(req.Body, []string{"minLength", "maxLength"})
}

func anthropicCheckStrictSchemaMinItems(req Request) error {
	return anthropicCheckStrictSchemas(req.Body, func(path string, schema gjson.Result) error {
		if v := schema.Map()["minItems"]; v.Type == gjson.Number && v.Num != 0 && v.Num != 1 {
			return fmt.Errorf("%s: minItems %s is not 0 or 1", path, v.Raw)
		}
		return nil
	})
}

// ---- count_tokens ----

func anthropicCheckCountMediaSource(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		kind, source := b.kind(), b.value.Get("source.type").String()
		if (kind == "image" || kind == "document") && (source == "url" || source == "file") {
			return fmt.Errorf("%s: %s block with a %s source", b.path, kind, source)
		}
		return nil
	})
}

func anthropicCheckCountServerTools(req Request) error {
	for i, t := range req.Body.Get("tools").Array() {
		kind := t.Get("type").String()
		for _, prefix := range anthropicCountRejectedToolPrefixes {
			if strings.HasPrefix(kind, prefix) {
				return fmt.Errorf("tools.%d is the server tool %s", i, kind)
			}
		}
	}
	return nil
}

// ---- xAI /v1/messages ----

func anthropicCheckXAIMessageShape(req Request) error {
	raw := req.Body.Get("messages")
	if !raw.IsArray() {
		return nil
	}
	for i, m := range raw.Array() {
		role := m.Get("role")
		switch {
		case anthropicMissingField(m, "role", "content") != "":
			return fmt.Errorf("messages.%d.%s is required", i, anthropicMissingField(m, "role", "content"))
		case role.Type != gjson.String || !slices.Contains(anthropicRoles, role.Str):
			return fmt.Errorf("messages.%d.role %s is not system, user or assistant", i, role.Raw)
		}
	}
	return nil
}

func anthropicCheckXAITemperatureRange(req Request) error {
	return anthropicCheckRange(req.Body, "temperature", 0, 2)
}

func anthropicCheckXAITopPRange(req Request) error {
	v := req.Body.Get("top_p")
	if !anthropicSet(v) {
		return nil
	}
	if v.Type != gjson.Number || v.Num <= 0 || v.Num > 1 {
		return fmt.Errorf("top_p %s is outside (0, 1]", v.Raw)
	}
	return nil
}

func anthropicCheckXAIStopSequencesLimit(req Request) error {
	if v := req.Body.Get("stop_sequences"); v.IsArray() && len(v.Array()) > 4 {
		return fmt.Errorf("stop_sequences has %d entries, more than 4", len(v.Array()))
	}
	return nil
}

func anthropicCheckXAIToolsLimit(req Request) error {
	if v := req.Body.Get("tools"); v.IsArray() && len(v.Array()) > 1000 {
		return fmt.Errorf("tools has %d entries, more than 1000", len(v.Array()))
	}
	return nil
}

func anthropicCheckXAIToolShape(req Request) error {
	tools := req.Body.Get("tools")
	if !tools.IsArray() {
		return nil
	}
	for i, t := range tools.Array() {
		schema := t.Get("input_schema")
		switch {
		case anthropicMissingField(t, "name", "description", "input_schema") != "":
			return fmt.Errorf("tools.%d.%s is required", i, anthropicMissingField(t, "name", "description", "input_schema"))
		case anthropicMissingField(schema, "type", "properties") != "":
			return fmt.Errorf("tools.%d.input_schema.%s is required", i, anthropicMissingField(schema, "type", "properties"))
		case schema.Get("type").String() != "object":
			return fmt.Errorf("tools.%d.input_schema.type %s is not \"object\"", i, schema.Get("type").Raw)
		}
	}
	return nil
}

func anthropicCheckXAIToolChoiceVariants(req Request) error {
	choice := req.Body.Get("tool_choice")
	if !anthropicSet(choice) {
		return nil
	}
	switch choice.Get("type").String() {
	case "auto", "any":
		return nil
	case "tool":
		if choice.Get("name").Type != gjson.String {
			return errors.New("tool_choice.name is required when tool_choice.type is tool")
		}
		return nil
	}
	return fmt.Errorf("tool_choice %s is not an auto, any or tool choice", choice.Raw)
}

func anthropicXAIPartFields(kind string) (fields []string, ok bool) {
	switch kind {
	case "text":
		return []string{"text"}, true
	case "image":
		return []string{"source"}, true
	case "tool_use":
		return []string{"id", "name", "input"}, true
	case "tool_result":
		return []string{"tool_use_id", "content"}, true
	case "redacted_thinking":
		return []string{"data"}, true
	case "thinking":
		return []string{"thinking"}, true
	}
	return nil, false
}

func anthropicCheckXAIContentParts(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.nested || b.role == "system" {
			return nil
		}
		fields, ok := anthropicXAIPartFields(b.kind())
		if !ok {
			return fmt.Errorf("%s: type %s is not a content part type of xAI /v1/messages", b.path, b.value.Get("type").Raw)
		}
		if f := anthropicMissingField(b.value, fields...); f != "" {
			return fmt.Errorf("%s: %s is required", b.path, f)
		}
		return nil
	})
}

func anthropicCheckXAIImageSource(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		if b.kind() != "image" {
			return nil
		}
		source := b.value.Get("source")
		switch source.Get("type").String() {
		case "base64":
			if f := anthropicMissingField(source, "media_type", "data"); f != "" {
				return fmt.Errorf("%s: source.%s is required", b.path, f)
			}
			if mediaType := source.Get("media_type").String(); !slices.Contains(anthropicXAIImageMediaTypes, mediaType) {
				return fmt.Errorf("%s: source.media_type %s is not image/jpeg, image/png or image/webp", b.path, mediaType)
			}
		case "url":
			if !anthropicSet(source.Get("url")) {
				return fmt.Errorf("%s: source.url is required", b.path)
			}
		default:
			return fmt.Errorf("%s: source.type %s is not base64 or url", b.path, source.Get("type").Raw)
		}
		return nil
	})
}

func anthropicCheckXAIToolResultContent(req Request) error {
	return anthropicEachBlock(req.Body, func(b anthropicBlock) error {
		content := b.value.Get("content")
		if b.nested || b.kind() != "tool_result" || !anthropicSet(content) || content.Type == gjson.String {
			return nil
		}
		if !content.IsArray() {
			return fmt.Errorf("%s: content is neither a string nor an array of content blocks", b.path)
		}
		for i, c := range content.Array() {
			var missing string
			switch c.Get("type").String() {
			case "text":
				missing = anthropicMissingField(c, "text")
			case "image":
				missing = anthropicMissingField(c, "source")
			default:
				return fmt.Errorf("%s.content.%d: type %s is not text or image", b.path, i, c.Get("type").Raw)
			}
			if missing != "" {
				return fmt.Errorf("%s.content.%d: %s is required", b.path, i, missing)
			}
		}
		return nil
	})
}

func anthropicCheckXAISystemShape(req Request) error {
	v := req.Body.Get("system")
	if !anthropicSet(v) || v.Type == gjson.String {
		return nil
	}
	if !v.IsArray() {
		return errors.New("system is neither a string nor an array of system prompt parts")
	}
	for i, p := range v.Array() {
		if p.Get("type").String() != "text" || !anthropicSet(p.Get("text")) {
			return fmt.Errorf("system.%d is not a text part", i)
		}
	}
	return nil
}
