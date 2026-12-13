// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package dashscopegeneration provides dashscopegeneration primitives.
package dashscopegeneration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/dashscope_generation."
	namespace = "alibaba"

	nativeTextEndpoint       = "dashscope.conversation.chat_completions.create~native"
	nativeMultimodalEndpoint = "dashscope.conversation.chat_completions.create~native_multimodal"

	maxInt32              = 1<<31 - 1
	maxThinkingTokens     = 32768
	smallestExclusiveTopP = 1e-6
	almostTwo             = 1.999999
)

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	if x.Call.Model != "" {
		if err := x.Wire.Set("model", x.Call.Model); err != nil {
			return err
		}
	} else if m := x.Canonical.Get("model").String(); m != "" {
		if err := x.Wire.Set("model", m); err != nil {
			return err
		}
	}

	multimodal := x.Call.Endpoint == nativeMultimodalEndpoint
	messages, err := encodeMessages(x, multimodal)
	if err != nil {
		return err
	}
	if err := x.Wire.Set("input.messages", messages); err != nil {
		return err
	}

	params := map[string]any{
		"result_format": "message",
	}
	if x.Call.Streaming {
		params["incremental_output"] = true
		if x.Wire.Header != nil {
			x.Wire.Header.Set("X-DashScope-SSE", "enable")
		}
	}

	thinkingEnabled, hasThinkingBudget := applyNativeThinking(x, params)

	if v := x.Canonical.Get("maxOutputTokens"); v.Exists() && v.Type == gjson.Number {
		maxTok := v.Int()
		if maxTok < 1 {
			x.AuditTransformed("$.parameters.max_tokens", "raised max_tokens below 1 to 1")
			maxTok = 1
		}
		if thinkingEnabled && maxTok > maxThinkingTokens {
			// QC/developer-guides__text-generation__thinking.md:259:
			// "When thinking mode is enabled (enable_thinking is true), the valid range for the max_tokens parameter is [1, 32768]."
			x.AuditTransformed("$.parameters.max_tokens", "clamped max_tokens to 32768 when enable_thinking is true (docs.qwencloud.com/developer-guides/text-generation/thinking)")
			maxTok = maxThinkingTokens
		}
		params["max_tokens"] = maxTok
	}

	if v := x.Canonical.Get("temperature"); v.Exists() && v.Type == gjson.Number {
		t := v.Float()
		if t < 0 {
			x.AuditTransformed("$.parameters.temperature", "clamped temperature below 0 to 0")
			t = 0
		} else if t >= 2 {
			// QC/api-reference__chat__dashscope.md:88: "Range: [0, 2)"
			x.AuditTransformed("$.parameters.temperature", "clamped temperature >= 2 into [0, 2)")
			t = almostTwo
		}
		params["temperature"] = t
	}
	if v := x.Canonical.Get("topP"); v.Exists() && v.Type == gjson.Number {
		p := v.Float()
		if p <= 0 {
			// QC/api-reference__chat__dashscope.md:94: "Range: (0, 1.0]"
			x.AuditTransformed("$.parameters.top_p", "raised top_p <= 0 into (0, 1.0]")
			p = smallestExclusiveTopP
		} else if p > 1 {
			x.AuditTransformed("$.parameters.top_p", "clamped top_p > 1 to 1.0")
			p = 1
		}
		params["top_p"] = p
	}
	if v := x.Canonical.Get("topK"); v.Exists() && v.Type == gjson.Number {
		k := v.Int()
		if k < 0 {
			x.AuditTransformed("$.parameters.top_k", "clamped top_k < 0 to 0")
			k = 0
		}
		params["top_k"] = k
	}
	if v := x.Canonical.Get("presencePenalty"); v.Exists() && v.Type == gjson.Number {
		pp := v.Float()
		if pp < -2 {
			x.AuditTransformed("$.parameters.presence_penalty", "clamped presence_penalty < -2 to -2")
			pp = -2
		} else if pp > 2 {
			x.AuditTransformed("$.parameters.presence_penalty", "clamped presence_penalty > 2 to 2")
			pp = 2
		}
		params["presence_penalty"] = pp
	}
	if v := x.Canonical.Get("frequencyPenalty"); v.Exists() && v.Type == gjson.Number {
		x.AuditLossy("$.frequency_penalty", "DashScope native generation does not support frequency_penalty (@ai-sdk/alibaba alibaba-chat-language-model.ts:117)")
	}
	if v := x.Canonical.Get("seed"); v.Exists() && v.Type == gjson.Number {
		s := v.Int()
		if s < 0 || s > maxInt32 {
			s = int64(int32(uint32(s)^uint32(s>>32))) & maxInt32
			x.AuditTransformed("$.parameters.seed", "folded seed into [0, 2^31-1]")
		}
		params["seed"] = s
	}
	if stops := x.Canonical.Get("stopSequences"); stops.IsArray() && len(stops.Array()) > 0 {
		arr := make([]string, 0, len(stops.Array()))
		for _, s := range stops.Array() {
			arr = append(arr, s.String())
		}
		params["stop"] = arr
	}

	hasTools, err := applyNativeTools(x, params, thinkingEnabled)
	if err != nil {
		return err
	}
	_ = hasTools
	_ = hasThinkingBudget

	if rf := x.Canonical.Get("responseFormat"); rf.IsObject() {
		switch rf.Get("type").String() {
		case "json":
			if schema := rf.Get("schema"); schema.IsObject() {
				name := rf.Get("name").String()
				if name == "" {
					name = "response"
				}
				js := map[string]any{
					"name":   sanitizeToolOrSchemaName(name),
					"schema": json.RawMessage(schema.Raw),
				}
				if desc := rf.Get("description").String(); desc != "" {
					js["description"] = desc
				}
				if st := dashScopeCallOption(x, "strictJsonSchema"); st.IsBool() {
					js["strict"] = st.Bool()
				}
				params["response_format"] = map[string]any{"type": "json_schema", "json_schema": js}
			} else {
				params["response_format"] = map[string]any{"type": "json_object"}
			}
		}
	}

	for _, key := range []string{"preserve_thinking", "clear_thinking", "tool_stream", "enable_code_interpreter", "enable_search", "search_options", "repetition_penalty", "vl_high_resolution_images"} {
		if opt := x.Canonical.Get("providerOptions." + namespace + "." + key); opt.Exists() && opt.Type != gjson.Null {
			params[key] = json.RawMessage(opt.Raw)
		}
	}

	return x.Wire.Set("parameters", params)
}

func dashScopeCallOption(x *structure.Exchange, key string) gjson.Result {
	if v := x.Canonical.Get("providerOptions." + namespace + "." + key); v.Exists() {
		return v
	}
	return x.Canonical.Get("providerOptions.openai." + key)
}

func applyNativeThinking(x *structure.Exchange, params map[string]any) (thinkingEnabled bool, hasBudget bool) {
	cfg := x.Canonical.Get("ext.ReasoningConfig")
	effort := x.Canonical.Get("providerOptions." + namespace + ".reasoningEffort").String()
	if effort == "" {
		if r := x.Canonical.Get("reasoning").String(); r != "" && r != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
			effort = r
		}
	}
	if effort == "" {
		effort = cfg.Get("effort").String()
	}

	if en := x.Canonical.Get("providerOptions." + namespace + ".enable_thinking"); en.IsBool() {
		v := en.Bool()
		params["enable_thinking"] = v
		thinkingEnabled = v
	}
	if b := x.Canonical.Get("providerOptions." + namespace + ".thinking_budget"); b.Type == gjson.Number && b.Int() > 0 {
		params["thinking_budget"] = b.Int()
		params["enable_thinking"] = true
		return true, true
	}
	if b := cfg.Get("budgetTokens"); b.Type == gjson.Number && b.Int() > 0 {
		params["enable_thinking"] = true
		params["thinking_budget"] = b.Int()
		if effort != "" {
			// QC/api-reference__chat__openai-chat.md:265:
			// "Cannot be set together with thinking_budget — setting both will cause an error."
			x.AuditLossy("$.parameters.reasoning_effort", "omitted reasoning_effort because thinking_budget is set (mutually exclusive on DashScope)")
		}
		return true, true
	}
	if mode := strings.ToLower(strings.TrimSpace(cfg.Get("mode").String())); mode == "disabled" || effort == "none" {
		params["enable_thinking"] = false
		return false, false
	}
	if effort != "" {
		params["enable_thinking"] = true
		budget := effortToDashScopeBudget(effort)
		params["thinking_budget"] = budget
		return true, true
	}
	if mode := strings.ToLower(strings.TrimSpace(cfg.Get("mode").String())); mode == "enabled" || mode == "adaptive" {
		params["enable_thinking"] = true
		return true, false
	}
	return thinkingEnabled, false
}

func effortToDashScopeBudget(effort string) int64 {
	// @ai-sdk/alibaba alibaba-chat-language-model.ts:477-521 & QC/api-reference__chat__openai-chat.md:266
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "minimal", "low":
		return 4096
	case "medium":
		return 8192
	default:
		return 16384
	}
}

func sanitizeToolOrSchemaName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name) && b.Len() < 64; i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "tool"
	}
	return b.String()
}

func applyNativeTools(x *structure.Exchange, params map[string]any, thinkingEnabled bool) (bool, error) {
	raw := x.Canonical.Get("tools")
	if !raw.IsArray() || len(raw.Array()) == 0 {
		return false, nil
	}
	var tools []map[string]any
	for _, t := range raw.Array() {
		if t.Get("type").String() != "function" {

			if id := t.Get("id").String(); strings.Contains(id, "web_search") || strings.Contains(id, "google_search") {
				params["enable_search"] = true
				continue
			}
			x.Warn(structure.Warning{Type: "unsupported", Feature: "tool." + t.Get("type").String(), Details: "DashScope native generation supports function tools only"})
			continue
		}
		fn := map[string]any{
			"name":        sanitizeToolOrSchemaName(t.Get("name").String()),
			"description": t.Get("description").String(),
		}
		if schema := t.Get("inputSchema"); schema.IsObject() {
			fn["parameters"] = json.RawMessage(schema.Raw)
		} else {
			fn["parameters"] = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, map[string]any{"type": "function", "function": fn})
	}
	if len(tools) == 0 {
		return false, nil
	}
	params["tools"] = tools

	if tc := x.Canonical.Get("toolChoice"); tc.IsObject() {
		switch tc.Get("type").String() {
		case "auto":
			params["tool_choice"] = "auto"
		case "none":
			params["tool_choice"] = "none"
		case "required":
			// QC/api-reference__chat__openai-chat.md:368: "the Qwen series models do not support required"
			if !thinkingEnabled && len(tools) == 1 {
				fnName, _ := tools[0]["function"].(map[string]any)["name"].(string)
				params["tool_choice"] = map[string]any{"type": "function", "function": map[string]any{"name": fnName}}
				x.AuditTransformed("$.parameters.tool_choice", "rewrote tool_choice required with single tool to specific function")
			} else {
				params["tool_choice"] = "auto"
				x.AuditLossy("$.parameters.tool_choice", "DashScope Qwen models do not support tool_choice required; downgraded to auto")
			}
		case "tool":
			if thinkingEnabled {
				// QC/developer-guides__tool-calling__function-calling.md:608:
				// "Thinking mode only supports tool_choice set to \"auto\" or \"none\"."
				params["tool_choice"] = "auto"
				x.AuditLossy("$.parameters.tool_choice", "DashScope thinking mode only supports tool_choice auto or none; downgraded forced tool to auto")
			} else {
				params["tool_choice"] = map[string]any{
					"type":     "function",
					"function": map[string]any{"name": sanitizeToolOrSchemaName(tc.Get("toolName").String())},
				}
			}
		}
	}
	return true, nil
}

func encodeMessages(x *structure.Exchange, multimodal bool) ([]map[string]any, error) {
	prompt := x.Canonical.Get("prompt")
	if !prompt.IsArray() {
		return nil, fmt.Errorf("dashscope_generation: canonical prompt is missing")
	}
	out := make([]map[string]any, 0, len(prompt.Array()))
	for _, m := range prompt.Array() {
		role := m.Get("role").String()
		switch role {
		case "system":
			out = append(out, map[string]any{"role": "system", "content": m.Get("content").String()})
		case "user":
			msg, err := encodeUserMessage(x, m.Get("content"), multimodal)
			if err != nil {
				return nil, err
			}
			out = append(out, msg)
		case "assistant":
			msg, ok := encodeAssistantMessage(m.Get("content"))
			if ok {
				out = append(out, msg)
			}
		case "tool":
			for _, part := range m.Get("content").Array() {
				if part.Get("type").String() != "tool-result" {
					continue
				}
				out = append(out, map[string]any{
					"role":         "tool",
					"tool_call_id": part.Get("toolCallId").String(),
					"content":      stringifyToolOutput(part.Get("output")),
				})
			}
		}
	}
	return out, nil
}

func encodeUserMessage(x *structure.Exchange, content gjson.Result, multimodal bool) (map[string]any, error) {
	parts := content.Array()
	hasMedia := false
	for _, p := range parts {
		if p.Get("type").String() == "file" {
			hasMedia = true
			break
		}
	}
	if !hasMedia {
		var sb strings.Builder
		for _, p := range parts {
			if p.Get("type").String() == "text" {
				sb.WriteString(p.Get("text").String())
			}
		}
		return map[string]any{"role": "user", "content": sb.String()}, nil
	}
	if !multimodal {
		return nil, &structure.UnsupportedError{
			Field:  "messages[].content",
			Reason: "text-generation/generation accepts text only; use dashscope.conversation.chat_completions.create~native_multimodal for image/audio inputs",
		}
	}
	items := make([]map[string]any, 0, len(parts))
	for _, p := range parts {
		switch p.Get("type").String() {
		case "text":
			items = append(items, map[string]any{"text": p.Get("text").String()})
		case "file":
			mt := strings.ToLower(p.Get("mediaType").String())
			uri, err := fileURI(p, mt)
			if err != nil {
				return nil, err
			}
			switch {
			case strings.HasPrefix(mt, "image/"):
				items = append(items, map[string]any{"image": uri})
			case strings.HasPrefix(mt, "audio/"):
				items = append(items, map[string]any{"audio": uri})
			default:
				return nil, &structure.UnsupportedError{
					Field:  "messages[].content",
					Reason: fmt.Sprintf("unsupported media type %q for DashScope native multimodal generation", mt),
				}
			}
		}
	}
	return map[string]any{"role": "user", "content": items}, nil
}

func fileURI(part gjson.Result, mediaType string) (string, error) {
	dataObj := part.Get("data")
	if dataObj.IsObject() {
		if u := dataObj.Get("url").String(); u != "" {
			return u, nil
		}
		if b64 := dataObj.Get("data").String(); b64 != "" {
			if strings.HasPrefix(b64, "data:") || strings.HasPrefix(b64, "http://") || strings.HasPrefix(b64, "https://") {
				return b64, nil
			}
			if mediaType == "" {
				mediaType = "image/png"
			}
			return "data:" + mediaType + ";base64," + b64, nil
		}
	}
	if s := dataObj.String(); s != "" {
		if strings.HasPrefix(s, "data:") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
			return s, nil
		}
		if mediaType == "" {
			mediaType = "image/png"
		}
		return "data:" + mediaType + ";base64," + s, nil
	}
	return "", &structure.UnsupportedError{Field: "messages[].content.data", Reason: "missing media data or URL"}
}

func encodeAssistantMessage(content gjson.Result) (map[string]any, bool) {
	var textBuf, reasoningBuf strings.Builder
	var toolCalls []map[string]any
	for _, p := range content.Array() {
		switch p.Get("type").String() {
		case "text":
			textBuf.WriteString(p.Get("text").String())
		case "reasoning":
			reasoningBuf.WriteString(p.Get("text").String())
		case "tool-call":
			if p.Get("providerExecuted").Bool() {
				continue
			}
			args := "{}"
			if in := p.Get("input"); in.Exists() {
				if in.Type == gjson.String {
					args = in.String()
				} else {
					args = in.Raw
				}
			}
			idx := len(toolCalls)
			toolCalls = append(toolCalls, map[string]any{
				"index": idx,
				"id":    p.Get("toolCallId").String(),
				"type":  "function",
				"function": map[string]any{
					"name":      sanitizeToolOrSchemaName(p.Get("toolName").String()),
					"arguments": args,
				},
			})
		}
	}
	if textBuf.Len() == 0 && reasoningBuf.Len() == 0 && len(toolCalls) == 0 {
		return nil, false
	}
	msg := map[string]any{
		"role":    "assistant",
		"content": textBuf.String(),
	}
	if reasoningBuf.Len() > 0 {
		msg["reasoning_content"] = reasoningBuf.String()
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}
	return msg, true
}

func stringifyToolOutput(out gjson.Result) string {
	if !out.IsObject() {
		return out.String()
	}
	switch out.Get("type").String() {
	case "text", "error-text":
		return out.Get("value").String()
	case "json", "error-json":
		v := out.Get("value")
		if v.Type == gjson.String {
			return v.String()
		}
		return v.Raw
	case "content":
		var parts []string
		for _, item := range out.Get("value").Array() {
			if item.Get("type").String() == "text" {
				parts = append(parts, item.Get("text").String())
			}
		}
		return strings.Join(parts, "\n")
	}
	return out.Raw
}

// DecodeRequest decodes request from wire format.
func DecodeRequest(x *structure.Exchange) error {
	var prompt []composite.Message
	toolNames := map[string]string{}
	for _, m := range x.Wire.Get("input.messages").Array() {
		role := m.Get("role").String()
		switch role {
		case "system":
			prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: m.Get("content").String()})
		case "user":
			var uParts []composite.UserPart
			c := m.Get("content")
			if c.IsArray() {
				for _, item := range c.Array() {
					if t := item.Get("text"); t.Exists() {
						uParts = append(uParts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(t.String())}})
					} else if img := item.Get("image").String(); img != "" {
						uParts = append(uParts, mediaUserPart(img, "image/png"))
					} else if aud := item.Get("audio").String(); aud != "" {
						uParts = append(uParts, mediaUserPart(aud, "audio/wav"))
					}
				}
			} else {
				uParts = append(uParts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(c.String())}})
			}
			prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: uParts})
		case "assistant":
			var aParts []composite.AssistantPart
			if rc := m.Get("reasoning_content").String(); rc != "" {
				aParts = append(aParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeReasoning, Text: structure.Ptr(rc)}})
			}
			if txt := extractNativeContentText(m.Get("content")); txt != "" {
				aParts = append(aParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr(txt)}})
			}
			for i, tc := range m.Get("tool_calls").Array() {
				id := tc.Get("id").String()
				if id == "" {
					id = fmt.Sprintf("call_ds_%d", i)
				}
				name := tc.Get("function.name").String()
				if id != "" && name != "" {
					toolNames[id] = name
				}
				argsStr := tc.Get("function.arguments").String()
				argsRaw := json.RawMessage(`{}`)
				if gjson.Valid(argsStr) {
					argsRaw = json.RawMessage(argsStr)
				}
				aParts = append(aParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type:       v4.LanguageModelMessageAssistantContentTypeToolCall,
					ToolCallID: structure.Ptr(id),
					ToolName:   structure.Ptr(name),
					Input:      argsRaw,
				}})
			}
			if len(aParts) > 0 {
				prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleAssistant, Assistant: aParts})
			}
		case "tool":
			callID := m.Get("tool_call_id").String()
			toolName := m.Get("name").String()
			if toolName == "" {
				toolName = toolNames[callID]
			}
			if toolName == "" {
				toolName = "tool"
			}
			valRaw, _ := json.Marshal(m.Get("content").String())
			out := v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeText, Value: valRaw}
			prompt = append(prompt, composite.Message{
				Role: v4.LanguageModelMessageRoleTool,
				Tool: []composite.ToolPart{{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
					Type:       v4.LanguageModelMessageToolContentTypeToolResult,
					ToolCallID: structure.Ptr(callID),
					ToolName:   structure.Ptr(toolName),
					Output:     &out,
				}}},
			})
		}
	}
	rawPrompt, err := structure.MarshalRaw(prompt)
	if err != nil {
		return err
	}
	if err := x.Canonical.SetRaw("prompt", rawPrompt); err != nil {
		return err
	}

	params := x.Wire.Get("parameters")
	if !params.IsObject() {
		return nil
	}
	if v := params.Get("max_tokens"); v.Type == gjson.Number {
		if err := x.Canonical.Set("maxOutputTokens", v.Int()); err != nil {
			return err
		}
	} else if v := params.Get("max_completion_tokens"); v.Type == gjson.Number {
		if err := x.Canonical.Set("maxOutputTokens", v.Int()); err != nil {
			return err
		}
	}
	if v := params.Get("temperature"); v.Type == gjson.Number {
		if err := x.Canonical.Set("temperature", v.Float()); err != nil {
			return err
		}
	}
	if v := params.Get("top_p"); v.Type == gjson.Number {
		if err := x.Canonical.Set("topP", v.Float()); err != nil {
			return err
		}
	}
	if v := params.Get("top_k"); v.Type == gjson.Number {
		if err := x.Canonical.Set("topK", v.Int()); err != nil {
			return err
		}
	}
	if v := params.Get("presence_penalty"); v.Type == gjson.Number {
		if err := x.Canonical.Set("presencePenalty", v.Float()); err != nil {
			return err
		}
	}
	if v := params.Get("seed"); v.Type == gjson.Number {
		if err := x.Canonical.Set("seed", v.Int()); err != nil {
			return err
		}
	}
	if stop := params.Get("stop"); stop.Exists() {
		if stop.IsArray() {
			var arr []string
			for _, s := range stop.Array() {
				arr = append(arr, s.String())
			}
			if err := x.Canonical.Set("stopSequences", arr); err != nil {
				return err
			}
		} else if stop.Type == gjson.String {
			if err := x.Canonical.Set("stopSequences", []string{stop.String()}); err != nil {
				return err
			}
		}
	}
	return nil
}

func mediaUserPart(uri, fallbackMIME string) composite.UserPart {
	if strings.HasPrefix(uri, "data:") {
		rest := strings.TrimPrefix(uri, "data:")
		meta, b64, ok := strings.Cut(rest, ",")
		if ok {
			mime, _, _ := strings.Cut(meta, ";")
			if mime == "" {
				mime = fallbackMIME
			}
			return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type:      v4.LanguageModelMessageUserContentTypeFile,
				MediaType: structure.Ptr(mime),
				Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: b64},
			}}
		}
	}
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
		Type:      v4.LanguageModelMessageUserContentTypeFile,
		MediaType: structure.Ptr(fallbackMIME),
		Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(uri)},
	}}
}

func extractNativeContentText(c gjson.Result) string {
	if c.Type == gjson.String {
		return c.String()
	}
	if c.IsArray() {
		var sb strings.Builder
		for _, item := range c.Array() {
			if t := item.Get("text"); t.Type == gjson.String {
				sb.WriteString(t.String())
			}
		}
		return sb.String()
	}
	return ""
}

// MapFinishReason handles map finish reason.
func MapFinishReason(raw string, hasToolCalls bool) v4.LanguageModelFinishReasonUnified {
	switch raw {
	case "stop":
		if hasToolCalls {
			return v4.LanguageModelFinishReasonUnifiedToolCalls
		}
		return v4.LanguageModelFinishReasonUnifiedStop
	case "length":
		return v4.LanguageModelFinishReasonUnifiedLength
	case "tool_calls":
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	case "content_filter":
		return v4.LanguageModelFinishReasonUnifiedContentFilter
	default:
		if hasToolCalls {
			return v4.LanguageModelFinishReasonUnifiedToolCalls
		}
		if raw == "" || raw == "null" || raw == "generating" {
			return v4.LanguageModelFinishReasonUnifiedOther
		}
		return v4.LanguageModelFinishReasonUnifiedOther
	}
}

func normalizeDashScopeToolArgs(raw gjson.Result) string {
	var s string
	switch {
	case raw.Type == gjson.String:
		s = raw.Str
	case raw.IsObject():
		return raw.Raw
	default:
		s = raw.String()
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || trimmed == "null" {
		return "{}"
	}
	if !gjson.Valid(trimmed) {
		if b, err := json.Marshal(s); err == nil {
			return string(b)
		}
	}
	return trimmed
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	root := gjson.ParseBytes(x.Wire.Body)
	if code := root.Get("code").String(); code != "" {
		return fmt.Errorf("dashscope upstream error %s: %s", code, root.Get("message").String())
	}
	if status := root.Get("status_code"); status.Type == gjson.Number && status.Int() >= 400 && !root.Get("output.choices").Exists() && !root.Get("output.text").Exists() {
		return fmt.Errorf("dashscope upstream error %d: %s", status.Int(), root.Get("message").String())
	}
	if reqID := root.Get("request_id").String(); reqID != "" {
		_ = x.Canonical.Set("response.id", reqID)
	}

	var contents []v4.LanguageModelContent
	rawFinish := ""
	hasToolCalls := false

	choices := root.Get("output.choices")
	if choices.IsArray() && len(choices.Array()) > 0 {
		ch := choices.Array()[0]
		if fr := ch.Get("finish_reason"); fr.Exists() && fr.Type != gjson.Null {
			rawFinish = fr.String()
		}
		msg := ch.Get("message")
		if rc := msg.Get("reasoning_content"); rc.Type == gjson.String && rc.String() != "" {
			contents = append(contents, v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeReasoning,
				Text: structure.Ptr(rc.String()),
			})
		}
		if txt := extractNativeContentText(msg.Get("content")); txt != "" {
			contents = append(contents, v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeText,
				Text: structure.Ptr(txt),
			})
		}
		seenToolIDs := map[string]bool{}
		for i, tc := range msg.Get("tool_calls").Array() {
			hasToolCalls = true
			id := tc.Get("id").String()
			if id == "" || seenToolIDs[id] {
				id = fmt.Sprintf("call_ds_%d_%s", i, structure.GenerateID())
			}
			seenToolIDs[id] = true
			name := tc.Get("function.name").String()
			args := normalizeDashScopeToolArgs(tc.Get("function.arguments"))
			contents = append(contents, v4.LanguageModelContent{
				Type:       v4.LanguageModelContentTypeToolCall,
				ToolCallID: structure.Ptr(id),
				ToolName:   structure.Ptr(name),
				Input:      structure.Ptr(args),
			})
		}
	} else {
		if outText := root.Get("output.text"); outText.Type == gjson.String && outText.String() != "" {
			contents = append(contents, v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeText,
				Text: structure.Ptr(outText.String()),
			})
		}
		if fr := root.Get("output.finish_reason"); fr.Type == gjson.String && fr.String() != "null" {
			rawFinish = fr.String()
		}
	}

	for i, sr := range root.Get("output.search_info.search_results").Array() {
		u := sr.Get("url").String()
		if u == "" {
			continue
		}
		src := v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeSource,
			SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL),
			ID:         structure.Ptr(fmt.Sprintf("ds_src_%d", i)),
			URL:        structure.Ptr(u),
		}
		if title := sr.Get("title").String(); title != "" {
			src.Title = structure.Ptr(title)
		}
		contents = append(contents, src)
	}

	rawContents, err := structure.MarshalRaw(contents)
	if err != nil {
		return err
	}
	if err := x.Canonical.SetRaw("content", rawContents); err != nil {
		return err
	}

	unified := MapFinishReason(rawFinish, hasToolCalls)
	if err := x.Canonical.Set("finishReason.unified", unified); err != nil {
		return err
	}
	if rawFinish != "" {
		if err := x.Canonical.Set("finishReason.raw", rawFinish); err != nil {
			return err
		}
	}

	usage, extUsage := decodeNativeUsage(root.Get("usage"))
	if err := x.Canonical.Set("usage", usage); err != nil {
		return err
	}
	if extUsage != nil {
		if err := x.Canonical.Set("ext.UsageExtension", extUsage); err != nil {
			return err
		}
	}
	return nil
}

func decodeNativeUsage(u gjson.Result) (v4.LanguageModelUsage, *ext.UsageExtension) {
	inTotal := u.Get("input_tokens").Int()
	outTotal := u.Get("output_tokens").Int()
	cacheRead := u.Get("prompt_tokens_details.cached_tokens").Int()
	cacheWrite := u.Get("prompt_tokens_details.cache_creation.ephemeral_5m_input_tokens").Int()
	if cacheWrite == 0 {
		cacheWrite = u.Get("prompt_tokens_details.cache_creation_input_tokens").Int()
	}
	noCache := inTotal - cacheRead - cacheWrite
	if noCache < 0 {
		noCache = 0
	}
	reasoning := u.Get("output_tokens_details.reasoning_tokens").Int()
	textOut := outTotal - reasoning
	if textOut < 0 {
		textOut = 0
	}
	v4u := v4.LanguageModelUsage{
		InputTokens: v4.LanguageModelUsageInputTokens{
			Total:      structure.Ptr(inTotal),
			NoCache:    structure.Ptr(noCache),
			CacheRead:  structure.Ptr(cacheRead),
			CacheWrite: structure.Ptr(cacheWrite),
		},
		OutputTokens: v4.LanguageModelUsageOutputTokens{
			Total:     structure.Ptr(outTotal),
			Text:      structure.Ptr(textOut),
			Reasoning: structure.Ptr(reasoning),
		},
	}
	var extU *ext.UsageExtension
	imgTok := u.Get("input_tokens_details.image_tokens").Int()
	if imgTok == 0 {
		imgTok = u.Get("image_tokens").Int()
	}
	audTok := u.Get("audio_tokens").Int()
	vidTok := u.Get("input_tokens_details.video_tokens").Int()
	if vidTok == 0 {
		vidTok = u.Get("video_tokens").Int()
	}
	if imgTok > 0 || audTok > 0 || vidTok > 0 {
		extU = &ext.UsageExtension{}
		if imgTok > 0 {
			extU.ImageInputTokens = structure.Ptr(imgTok)
		}
		if audTok > 0 {
			extU.AudioInputTokens = structure.Ptr(audTok)
		}
		if vidTok > 0 {
			extU.VideoInputTokens = structure.Ptr(vidTok)
		}
	}
	return v4u, extU
}

// EncodeResponse encodes response into wire format.
func EncodeResponse(x *structure.Exchange) error {
	var textBuf, reasoningBuf strings.Builder
	var toolCalls []map[string]any
	for _, c := range x.Canonical.Get("content").Array() {
		switch c.Get("type").String() {
		case "text":
			textBuf.WriteString(c.Get("text").String())
		case "reasoning":
			reasoningBuf.WriteString(c.Get("text").String())
		case "tool-call":
			if c.Get("providerExecuted").Bool() {
				continue
			}
			inp := strings.TrimSpace(c.Get("input").String())
			if inp == "" || inp == "null" {
				inp = "{}"
			}
			toolCalls = append(toolCalls, map[string]any{
				"index": len(toolCalls),
				"id":    c.Get("toolCallId").String(),
				"type":  "function",
				"function": map[string]any{
					"name":      c.Get("toolName").String(),
					"arguments": inp,
				},
			})
		}
	}
	finish := "stop"
	switch x.Canonical.Get("finishReason.unified").String() {
	case "length":
		finish = "length"
	case "tool-calls":
		finish = "tool_calls"
	case "content-filter":
		finish = "content_filter"
	}
	if len(toolCalls) > 0 && finish == "stop" {
		finish = "tool_calls"
	}
	msg := map[string]any{
		"role":    "assistant",
		"content": textBuf.String(),
	}
	if reasoningBuf.Len() > 0 {
		msg["reasoning_content"] = reasoningBuf.String()
	}
	if len(toolCalls) > 0 {
		msg["tool_calls"] = toolCalls
	}
	reqID := x.Canonical.Get("response.id").String()
	if reqID == "" {
		reqID = structure.GenerateID()
	}
	inTok := x.Canonical.Get("usage.inputTokens.total").Int()
	outTok := x.Canonical.Get("usage.outputTokens.total").Int()
	body := map[string]any{
		"status_code": 200,
		"request_id":  reqID,
		"code":        "",
		"message":     "",
		"output": map[string]any{
			"text":          nil,
			"finish_reason": nil,
			"choices": []map[string]any{{
				"finish_reason": finish,
				"message":       msg,
			}},
		},
		"usage": map[string]any{
			"input_tokens":  inTok,
			"output_tokens": outTok,
			"total_tokens":  inTok + outTok,
		},
	}
	raw, err := structure.MarshalRaw(body)
	if err != nil {
		return err
	}
	x.Wire.Body = raw
	return nil
}

type partialToolCall struct {
	id   string
	name string
	args strings.Builder
	open bool
}

type streamDecoder struct {
	call          structure.Call
	sentMeta      bool
	reasoningOpen bool
	textOpen      bool
	prevReasoning string
	tools         map[int]*partialToolCall
	toolOrder     []int
	lastUsage     gjson.Result
	rawFinish     string
	emittedFinish bool
}

func newStreamDecoder(call structure.Call) structure.StreamDecoder {
	return &streamDecoder{call: call, tools: map[int]*partialToolCall{}}
}

func (d *streamDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	trimmed := bytes.TrimSpace(f.Data)
	if len(trimmed) == 0 || string(trimmed) == "[DONE]" || !gjson.ValidBytes(trimmed) {
		return nil
	}
	root := gjson.ParseBytes(trimmed)
	if !root.IsObject() {
		return nil
	}
	if code := root.Get("code").String(); code != "" {
		errRaw, _ := json.Marshal(map[string]any{"code": code, "message": root.Get("message").String()})
		out.Events = append(out.Events, &composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:  v4.LanguageModelStreamPartTypeError,
				Error: errRaw,
			},
		})
		d.emittedFinish = true
		return nil
	}

	if !d.sentMeta {
		if reqID := root.Get("request_id").String(); reqID != "" {
			d.sentMeta = true
			out.Events = append(out.Events, &composite.StreamEvent{
				LanguageModelStreamPart: v4.LanguageModelStreamPart{
					Type: v4.LanguageModelStreamPartTypeResponseMetadata,
					ID:   structure.Ptr(reqID),
				},
			})
		}
	}

	if u := root.Get("usage"); u.IsObject() {
		d.lastUsage = u
	}

	var msg gjson.Result
	finish := ""
	choices := root.Get("output.choices")
	if choices.IsArray() && len(choices.Array()) > 0 {
		ch := choices.Array()[0]
		msg = ch.Get("message")
		if fr := ch.Get("finish_reason"); fr.Type == gjson.String && fr.String() != "" && fr.String() != "null" && fr.String() != "generating" {
			finish = fr.String()
		}
	} else {
		if fr := root.Get("output.finish_reason"); fr.Type == gjson.String && fr.String() != "" && fr.String() != "null" && fr.String() != "generating" {
			finish = fr.String()
		}
	}

	rc := msg.Get("reasoning_content").String()
	if rc != "" {
		delta := rc
		if !d.call.Streaming && strings.HasPrefix(rc, d.prevReasoning) {
			delta = rc[len(d.prevReasoning):]
		}
		d.prevReasoning += delta
		if delta != "" {
			if !d.reasoningOpen {
				d.reasoningOpen = true
				out.Events = append(out.Events, &composite.StreamEvent{
					LanguageModelStreamPart: v4.LanguageModelStreamPart{
						Type: v4.LanguageModelStreamPartTypeReasoningStart,
						ID:   structure.Ptr("reasoning_0"),
					},
				})
			}
			out.Events = append(out.Events, &composite.StreamEvent{
				LanguageModelStreamPart: v4.LanguageModelStreamPart{
					Type:  v4.LanguageModelStreamPartTypeReasoningDelta,
					ID:    structure.Ptr("reasoning_0"),
					Delta: structure.Ptr(delta),
				},
			})
		}
	}

	txt := extractNativeContentText(msg.Get("content"))
	if txt == "" && !choices.Exists() {
		txt = root.Get("output.text").String()
	}
	if txt != "" {
		d.closeReasoning(out)
		if !d.textOpen {
			d.textOpen = true
			out.Events = append(out.Events, &composite.StreamEvent{
				LanguageModelStreamPart: v4.LanguageModelStreamPart{
					Type: v4.LanguageModelStreamPartTypeTextStart,
					ID:   structure.Ptr("text_0"),
				},
			})
		}
		out.Events = append(out.Events, &composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:  v4.LanguageModelStreamPartTypeTextDelta,
				ID:    structure.Ptr("text_0"),
				Delta: structure.Ptr(txt),
			},
		})
	}

	tcs := msg.Get("tool_calls")
	if tcs.IsArray() && len(tcs.Array()) > 0 {
		d.closeReasoning(out)
		d.closeText(out)
		for pos, tc := range tcs.Array() {
			idx := pos
			if idxField := tc.Get("index"); idxField.Type == gjson.Number {
				idx = int(idxField.Int())
			}
			state, exists := d.tools[idx]
			if !exists {
				state = &partialToolCall{}
				d.tools[idx] = state
				d.toolOrder = append(d.toolOrder, idx)
			}
			if id := tc.Get("id").String(); id != "" {
				state.id = id
			}
			if state.id == "" {
				state.id = fmt.Sprintf("call_ds_%d", idx)
			}
			if name := tc.Get("function.name").String(); name != "" {
				state.name += name
			}
			argDelta := tc.Get("function.arguments").String()
			if !state.open && state.name != "" {
				state.open = true
				out.Events = append(out.Events, &composite.StreamEvent{
					LanguageModelStreamPart: v4.LanguageModelStreamPart{
						Type:     v4.LanguageModelStreamPartTypeToolInputStart,
						ID:       structure.Ptr(state.id),
						ToolName: structure.Ptr(state.name),
					},
				})
			}
			if argDelta != "" {
				state.args.WriteString(argDelta)
				if state.open {
					out.Events = append(out.Events, &composite.StreamEvent{
						LanguageModelStreamPart: v4.LanguageModelStreamPart{
							Type:  v4.LanguageModelStreamPartTypeToolInputDelta,
							ID:    structure.Ptr(state.id),
							Delta: structure.Ptr(argDelta),
						},
					})
				}
			}
		}
	}

	if finish != "" {
		d.rawFinish = finish
		d.emitFinish(out)
	}
	return nil
}

func (d *streamDecoder) closeReasoning(out *structure.StreamDecodeOutput) {
	if d.reasoningOpen {
		d.reasoningOpen = false
		out.Events = append(out.Events, &composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type: v4.LanguageModelStreamPartTypeReasoningEnd,
				ID:   structure.Ptr("reasoning_0"),
			},
		})
	}
}

func (d *streamDecoder) closeText(out *structure.StreamDecodeOutput) {
	if d.textOpen {
		d.textOpen = false
		out.Events = append(out.Events, &composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type: v4.LanguageModelStreamPartTypeTextEnd,
				ID:   structure.Ptr("text_0"),
			},
		})
	}
}

func (d *streamDecoder) emitFinish(out *structure.StreamDecodeOutput) {
	if d.emittedFinish {
		return
	}
	d.emittedFinish = true
	interrupted := d.rawFinish == ""
	d.closeReasoning(out)
	d.closeText(out)

	hasTools := false
	for _, idx := range d.toolOrder {
		st := d.tools[idx]
		if st == nil {
			continue
		}
		rawArgs := st.args.String()
		args := rawArgs
		if args == "" {
			args = "{}"
		}
		if st.open {
			out.Events = append(out.Events, &composite.StreamEvent{
				LanguageModelStreamPart: v4.LanguageModelStreamPart{
					Type: v4.LanguageModelStreamPartTypeToolInputEnd,
					ID:   structure.Ptr(st.id),
				},
			})
		}
		callInterrupted := interrupted && !structure.CompleteArguments(rawArgs)
		if !callInterrupted {
			hasTools = true
		}
		out.Events = append(out.Events, &composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:       v4.LanguageModelStreamPartTypeToolCall,
				ToolCallID: structure.Ptr(st.id),
				ToolName:   structure.Ptr(st.name),
				Input:      structure.Ptr(args),
			},
			Interrupted: callInterrupted,
		})
	}

	unified := v4.LanguageModelFinishReasonUnifiedOther
	if !interrupted {
		unified = MapFinishReason(d.rawFinish, hasTools)
	}
	fr := v4.LanguageModelFinishReason{Unified: unified}
	if d.rawFinish != "" {
		fr.Raw = structure.Ptr(d.rawFinish)
	}
	usage, extU := decodeNativeUsage(d.lastUsage)
	fin := &composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &fr,
			Usage:        &usage,
		},
		Interrupted: interrupted,
	}
	if extU != nil {
		if rawExt, err := structure.MarshalRaw(extU); err == nil {
			out.SetFinish("ext.UsageExtension", rawExt)
		}
	}
	out.Events = append(out.Events, fin)
}

func (d *streamDecoder) Close(out *structure.StreamDecodeOutput) error {
	if !d.emittedFinish {
		d.emitFinish(out)
	}
	return nil
}

type streamEncoder struct {
	reqID          string
	nextToolIdx    int
	toolIdxByID    map[string]int
	openTools      map[int]bool
	completedTools int
}

func newStreamEncoder(call structure.Call) structure.StreamEncoder {
	id := call.ResponseID
	if id == "" {
		id = structure.GenerateID()
	}
	return &streamEncoder{
		reqID:       id,
		toolIdxByID: map[string]int{},
		openTools:   map[int]bool{},
	}
}

func (e *streamEncoder) emitStreamError(out *structure.StreamEncodeOutput, code, msg string) error {
	if code == "" {
		code = "InternalError"
	}
	if msg == "" {
		msg = "stream error"
	}
	raw, err := structure.MarshalRaw(map[string]any{
		"request_id": e.reqID,
		"code":       code,
		"message":    msg,
	})
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Data: raw})
	return nil
}

func (e *streamEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		if evt.ID != nil && *evt.ID != "" {
			e.reqID = *evt.ID
		}
	case v4.LanguageModelStreamPartTypeTextDelta:
		if evt.Delta != nil && *evt.Delta != "" {
			raw, err := structure.MarshalRaw(map[string]any{
				"request_id": e.reqID,
				"output": map[string]any{
					"choices": []map[string]any{{
						"finish_reason": nil,
						"message":       map[string]any{"role": "assistant", "content": *evt.Delta},
					}},
				},
			})
			if err != nil {
				return err
			}
			out.Frames = append(out.Frames, structure.Frame{Data: raw})
		}
	case v4.LanguageModelStreamPartTypeReasoningDelta:
		if evt.Delta != nil && *evt.Delta != "" {
			raw, err := structure.MarshalRaw(map[string]any{
				"request_id": e.reqID,
				"output": map[string]any{
					"choices": []map[string]any{{
						"finish_reason": nil,
						"message":       map[string]any{"role": "assistant", "content": "", "reasoning_content": *evt.Delta},
					}},
				},
			})
			if err != nil {
				return err
			}
			out.Frames = append(out.Frames, structure.Frame{Data: raw})
		}
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if structure.ProviderExecuted(evt) {
			return nil
		}
		id := structure.Deref(evt.ID)
		if id == "" {
			id = "call_ds_" + structure.GenerateID()
		}
		idx := e.nextToolIdx
		e.nextToolIdx++
		e.toolIdxByID[id] = idx
		e.openTools[idx] = true
		raw, err := structure.MarshalRaw(map[string]any{
			"request_id": e.reqID,
			"output": map[string]any{
				"choices": []map[string]any{{
					"finish_reason": nil,
					"message": map[string]any{
						"role":    "assistant",
						"content": "",
						"tool_calls": []map[string]any{{
							"index": idx,
							"id":    id,
							"type":  "function",
							"function": map[string]any{
								"name":      structure.Deref(evt.ToolName),
								"arguments": "",
							},
						}},
					},
				}},
			},
		})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: raw})
	case v4.LanguageModelStreamPartTypeToolInputDelta:
		delta := structure.Deref(evt.Delta)
		if delta == "" {
			return nil
		}
		id := structure.Deref(evt.ID)
		idx, ok := e.toolIdxByID[id]
		if !ok {
			return nil
		}
		raw, err := structure.MarshalRaw(map[string]any{
			"request_id": e.reqID,
			"output": map[string]any{
				"choices": []map[string]any{{
					"finish_reason": nil,
					"message": map[string]any{
						"role":    "assistant",
						"content": "",
						"tool_calls": []map[string]any{{
							"index": idx,
							"function": map[string]any{
								"arguments": delta,
							},
						}},
					},
				}},
			},
		})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: raw})
	case v4.LanguageModelStreamPartTypeToolCall:
		if evt.Interrupted {
			if evt.ToolCallID != nil {
				if idx, ok := e.toolIdxByID[*evt.ToolCallID]; ok {
					delete(e.openTools, idx)
				}
			}
			return nil
		}
		if structure.ProviderExecuted(evt) {
			return nil
		}
		if evt.ToolCallID != nil && evt.ToolName != nil {
			id := *evt.ToolCallID
			e.completedTools++
			if idx, streamed := e.toolIdxByID[id]; streamed {
				delete(e.openTools, idx)
				return nil
			}
			idx := e.nextToolIdx
			e.nextToolIdx++
			e.toolIdxByID[id] = idx
			args := "{}"
			if evt.Input != nil && *evt.Input != "" {
				args = *evt.Input
			}
			raw, err := structure.MarshalRaw(map[string]any{
				"request_id": e.reqID,
				"output": map[string]any{
					"choices": []map[string]any{{
						"finish_reason": nil,
						"message": map[string]any{
							"role":    "assistant",
							"content": "",
							"tool_calls": []map[string]any{{
								"index": idx,
								"id":    id,
								"type":  "function",
								"function": map[string]any{
									"name":      *evt.ToolName,
									"arguments": args,
								},
							}},
						},
					}},
				},
			})
			if err != nil {
				return err
			}
			out.Frames = append(out.Frames, structure.Frame{Data: raw})
		}
	case v4.LanguageModelStreamPartTypeError:
		se := structure.ReadStreamError(evt.Error)
		return e.emitStreamError(out, se.Code, se.Message)
	case v4.LanguageModelStreamPartTypeFinish:
		if evt.Interrupted {
			return e.emitStreamError(out, "InterruptedStream", "upstream stream ended before completion")
		}
		isTruncated := evt.FinishReason != nil && (evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedLength || evt.FinishReason.Unified == v4.LanguageModelFinishReasonUnifiedContentFilter)
		if !isTruncated && len(e.openTools) > 0 {
			e.completedTools += len(e.openTools)
			clear(e.openTools)
		}
		finish := "stop"
		if evt.FinishReason != nil {
			switch evt.FinishReason.Unified {
			case v4.LanguageModelFinishReasonUnifiedLength:
				finish = "length"
			case v4.LanguageModelFinishReasonUnifiedToolCalls:
				finish = "tool_calls"
			case v4.LanguageModelFinishReasonUnifiedContentFilter:
				finish = "content_filter"
			}
		}
		if e.completedTools > 0 && finish == "stop" {
			finish = "tool_calls"
		} else if e.completedTools == 0 && finish == "tool_calls" {
			finish = "stop"
		}
		var inTok, outTok int64
		if u := evt.LanguageModelStreamPart.Usage; u != nil {
			if u.InputTokens.Total != nil {
				inTok = *u.InputTokens.Total
			}
			if u.OutputTokens.Total != nil {
				outTok = *u.OutputTokens.Total
			}
		}
		raw, err := structure.MarshalRaw(map[string]any{
			"request_id": e.reqID,
			"output": map[string]any{
				"choices": []map[string]any{{
					"finish_reason": finish,
					"message":       map[string]any{"role": "assistant", "content": ""},
				}},
			},
			"usage": map[string]any{
				"input_tokens":  inTok,
				"output_tokens": outTok,
				"total_tokens":  inTok + outTok,
			},
		})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: raw})
	}
	return nil
}

func (e *streamEncoder) Close(_ *structure.StreamEncodeOutput) error { return nil }

// ReadStreamOutput handles read stream output.
func ReadStreamOutput(_ string, data []byte) []structure.OutputFragment {
	if !gjson.ValidBytes(data) {
		return nil
	}
	root := gjson.ParseBytes(data)
	var out []structure.OutputFragment
	choices := root.Get("output.choices")
	if choices.IsArray() && len(choices.Array()) > 0 {
		msg := choices.Array()[0].Get("message")
		if rc := msg.Get("reasoning_content").String(); rc != "" {
			out = append(out, structure.OutputFragment{Key: "reasoning", Kind: structure.OutputReasoning, Text: rc})
		}
		if txt := extractNativeContentText(msg.Get("content")); txt != "" {
			out = append(out, structure.OutputFragment{Key: "text", Kind: structure.OutputText, Text: txt})
		}
		for i, tc := range msg.Get("tool_calls").Array() {
			idx := i
			if tc.Get("index").Type == gjson.Number {
				idx = int(tc.Get("index").Int())
			}
			out = append(out, structure.OutputFragment{
				Key:  fmt.Sprintf("tool_%d", idx),
				Kind: structure.OutputToolCall,
				Name: tc.Get("function.name").String(),
				Text: tc.Get("function.arguments").String(),
			})
		}
	} else if txt := root.Get("output.text").String(); txt != "" {
		out = append(out, structure.OutputFragment{Key: "text", Kind: structure.OutputText, Text: txt})
	}
	return out
}

// EncodeError encodes error into wire format.
func EncodeError(statusCode int, code, message string) ([]byte, error) {
	if code == "" {
		switch statusCode {
		case 400:
			code = "InvalidParameter"
		case 401:
			code = "InvalidApiKey"
		case 403:
			code = "AccessDenied"
		case 404:
			code = "ModelNotFound"
		case 429:
			code = "Throttling.RateQuota"
		default:
			code = "InternalError"
		}
	}
	_ = math.MaxInt32
	return structure.MarshalRaw(map[string]string{
		"code":    code,
		"message": message,
	})
}

// Register handles register.
func Register(r *structure.Registry) {
	r.OutputReader("dashscope_generation", ReadStreamOutput)
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
	r.Decoder(pkgPath+"DecodeStreamEvent", newStreamDecoder)
	r.Encoder(pkgPath+"EncodeStreamEvent", newStreamEncoder)
}
