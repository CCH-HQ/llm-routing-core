// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropic

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

const (
	operationTokenCountCreate = "token_count.create"
	tokenCountTotalField      = "token_count.total_tokens"

	tokenCountCachedField        = "token_count.cached_tokens"
	tokenCountPromptDetailsField = "token_count.prompt_tokens_details"
	tokenCountCacheDetailsField  = "token_count.cache_tokens_details"
)

var (
	_ protocol.OperationRequestContent  = (*Adapter)(nil)
	_ protocol.OperationResponseDecoder = (*Adapter)(nil)
)

type anthropicCountTokensBody struct {
	AnthropicVersion string                 `json:"anthropic_version,omitempty"`
	Model            string                 `json:"model"`
	System           json.RawMessage        `json:"system,omitempty"`
	Messages         []anthropicMessage     `json:"messages"`
	Tools            []anthropicTool        `json:"tools,omitempty"`
	ToolChoice       json.RawMessage        `json:"tool_choice,omitempty"`
	Thinking         *anthropicThinking     `json:"thinking,omitempty"`
	OutputConfig     *anthropicOutputConfig `json:"output_config,omitempty"`
}

// DecodeOperationRequestContent decodes operation request content from wire format.
func (a *Adapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if operationID != operationTokenCountCreate {
		return false, nil
	}
	decoded, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		return true, err
	}
	if req.Model == "" && decoded.Model != "" {
		req.Model = decoded.Model
	}
	req.Operation = canonical.OperationCountTokens
	if req.OperationID == "" {
		req.OperationID = operationID
	}
	req.SystemPrompt = decoded.SystemPrompt
	req.SystemBlocks = decoded.SystemBlocks
	req.SystemInstruction = decoded.SystemInstruction
	req.Messages = decoded.Messages
	req.Tools = decoded.Tools
	req.ToolChoice = decoded.ToolChoice
	req.Reasoning = decoded.Reasoning
	req.FieldAudit = append(req.FieldAudit, decoded.FieldAudit...)
	req.UnsafeReplayReasons = append(req.UnsafeReplayReasons, decoded.UnsafeReplayReasons...)
	return true, nil
}

func encodeAnthropicCountTokensRequest(req *canonical.Request, vertex bool) ([]byte, error) {
	ver := ""
	if vertex {
		ver = anthropicmessages.DefaultVertexAnthropicVersion
	}
	if req.TokenCount != nil {
		model := req.Model
		if strings.TrimSpace(req.TokenCount.Model) != "" {
			model = req.TokenCount.Model
		}
		if vertex {
			model = anthropicmessages.NormalizeVertexClaudeModelID(model, true)
		}
		var parts []string
		for _, b := range req.TokenCount.Texts {
			if b.Type == canonical.ContentTypeText && b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		if len(parts) == 0 {
			return nil, fmt.Errorf("anthropic count_tokens encode: no text content to count")
		}
		content, err := jsonfacts.Encode.Marshal([]anthropicContentBlock{{
			Type: "text",
			Text: strings.Join(parts, "\n\n"),
		}})
		if err != nil {
			return nil, err
		}
		return jsonfacts.Encode.Marshal(anthropicCountTokensBody{
			AnthropicVersion: ver,
			Model:            model,
			Messages:         []anthropicMessage{{Role: "user", Content: content}},
		})
	}

	system, messages, err := buildAnthropicSystemAndMessages(req)
	if err != nil {
		return nil, err
	}
	if err := countTokensUnsupportedSource(messages); err != nil {
		return nil, err
	}
	tools := countTokensTools(req, encodeAnthropicTools(req))
	if len(messages) == 0 {
		if len(system) == 0 && len(tools) == 0 {
			return nil, fmt.Errorf("anthropic count_tokens encode: no text content to count")
		}
		return nil, fmt.Errorf("anthropic count_tokens encode: messages is required")
	}

	for i := range tools {
		if tools[i].Type != "" {
			continue
		}
		if tools[i].InputSchema == nil {
			tools[i].InputSchema = map[string]any{"type": "object"}
		} else if _, typed := tools[i].InputSchema["type"]; !typed {
			tools[i].InputSchema["type"] = "object"
		}
	}
	model := req.Model
	if vertex {
		model = anthropicmessages.NormalizeVertexClaudeModelID(model, true)
	}
	out := anthropicCountTokensBody{
		AnthropicVersion: ver,
		Model:            model,
		System:           system,
		Messages:         messages,
		Tools:            tools,
		ToolChoice:       encodeAnthropicCountToolChoice(req.ToolChoice),
	}
	if req.Reasoning != nil {
		thinking, effort := encodeAnthropicThinking(req.Reasoning, req.Model, req.ModelReasoningEfforts)

		if thinking != nil && thinking.Type == "enabled" && thinking.BudgetTokens < anthropicLegacyMinBudgetTokens {
			if req.Reasoning.BudgetTokens != nil && *req.Reasoning.BudgetTokens == 0 {
				thinking = &anthropicThinking{Type: "disabled"}
			} else {
				thinking = nil
				req.AddFieldAudit(canonical.FieldAuditEntry{
					Direction:  "request",
					Kind:       canonical.FieldAuditKindLossy,
					WirePath:   "$.thinking",
					Reason:     "reasoning config has no thinking budget of at least 1024 tokens",
					FieldClass: canonical.FieldClassObserved,
				})
			}
		}
		out.Thinking = thinking
		if effort != "" {
			out.OutputConfig = &anthropicOutputConfig{Effort: effort}
		}
	}
	return jsonfacts.Encode.Marshal(out)
}

var countTokensRejectedToolPrefixes = [...]string{"web_search", "web_fetch", "code_execution", "tool_search_tool"}

func countTokensTools(req *canonical.Request, tools []anthropicTool) []anthropicTool {
	kept := tools[:0]
	for _, tool := range tools {
		rejected := false
		for _, prefix := range countTokensRejectedToolPrefixes {
			rejected = rejected || strings.HasPrefix(tool.Type, prefix)
		}
		if !rejected {
			kept = append(kept, tool)
			continue
		}
		req.AddFieldAudit(canonical.FieldAuditEntry{
			Direction:  "request",
			Kind:       canonical.FieldAuditKindLossy,
			WirePath:   "$.tools",
			WireName:   tool.Type,
			Reason:     "count_tokens rejects server tools: the " + tool.Type + " tool is left out and its definition is not counted",
			FieldClass: canonical.FieldClassObserved,
		})
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

func countTokensUnsupportedSource(messages []anthropicMessage) error {
	var walk func(content gjson.Result) error
	walk = func(content gjson.Result) error {
		for _, block := range content.Array() {
			blockType, source := block.Get("type").Str, block.Get("source.type").Str
			if (blockType == "image" || blockType == "document") && (source == "url" || source == "file") {
				return &structure.UnsupportedError{
					Field:  "messages[].content[].source",
					Reason: "Anthropic count_tokens counts " + blockType + " blocks sent as base64 only, and the block has a " + source + " source",
				}
			}
			if err := walk(block.Get("content")); err != nil {
				return err
			}
		}
		return nil
	}
	for _, message := range messages {
		if err := walk(gjson.ParseBytes(message.Content)); err != nil {
			return err
		}
	}
	return nil
}

func encodeAnthropicCountToolChoice(choice *canonical.ToolChoice) json.RawMessage {
	if choice == nil {
		return nil
	}
	out := canonical.ToolChoice{}
	switch strings.ToLower(strings.TrimSpace(choice.Type)) {
	case "auto", "validated":
		out.Type = "auto"
	case "any", "required":
		out.Type = "any"
	case "tool", "function":
		out.Type, out.Name = "tool", strings.TrimSpace(choice.Name)
		if out.Name == "" {
			out.Type = "any"
		}
	case "none":
		out.Type = "none"
	default:
		return nil
	}
	return encodeToolChoice(&out)
}

func encodeAnthropicCountTokensResponse(resp *canonical.Response) ([]byte, error) {
	inputTokens := resp.Usage.InputTokens
	if inputTokens == 0 {
		if v, ok := resp.ProviderScopedFields[tokenCountTotalField].(int64); ok {
			inputTokens = v
		}
	}
	cached, _ := resp.ProviderScopedFields[tokenCountCachedField].(int64)
	if cached > 0 || resp.Usage.CachedInputTokens > 0 {
		auditCountTokensResponseDropped(resp, tokenCountCachedField)
	}
	for _, name := range [...]string{tokenCountPromptDetailsField, tokenCountCacheDetailsField} {
		if details, _ := resp.ProviderScopedFields[name].(string); details != "" {
			auditCountTokensResponseDropped(resp, name)
		}
	}
	return sonic.Marshal(struct {
		InputTokens int64 `json:"input_tokens"`
	}{InputTokens: inputTokens})
}

func auditCountTokensResponseDropped(resp *canonical.Response, mappingName string) {
	resp.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:   "response",
		Kind:        canonical.FieldAuditKindLossy,
		MappingName: mappingName,
		WirePath:    "$.input_tokens",
		Reason:      "count_tokens response carries only input_tokens",
		FieldClass:  canonical.FieldClassObserved,
	})
}
