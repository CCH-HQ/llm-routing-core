// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package hunyuanchat provides hunyuanchat primitives.
package hunyuanchat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/hunyuan_chat."
	namespace = "hunyuan"
	maxSeed   = 10000
	maxMsgs   = 40
)

// EncodeRequest encodes request into wire format.
func EncodeRequest(x *structure.Exchange) error {
	model := x.Call.Model
	if model == "" {
		model = x.Canonical.Get("model").String()
	}
	if model != "" {
		if err := x.Wire.Set("Model", model); err != nil {
			return err
		}
	}
	if x.Call.Streaming {
		if err := x.Wire.Set("Stream", true); err != nil {
			return err
		}
	}

	msgs, err := encodeTC3Messages(x)
	if err != nil {
		return err
	}
	if err := x.Wire.Set("Messages", msgs); err != nil {
		return err
	}

	if v := x.Canonical.Get("temperature"); v.Type == gjson.Number {
		t := v.Float()
		if t < 0 {
			t = 0
			x.AuditTransformed("$.Temperature", "clamped Temperature < 0 to 0")
		} else if t > 2 {
			t = 2
			x.AuditTransformed("$.Temperature", "clamped Temperature > 2 to 2")
		}
		if err := x.Wire.Set("Temperature", t); err != nil {
			return err
		}
	}
	if v := x.Canonical.Get("topP"); v.Type == gjson.Number {
		p := v.Float()
		if p < 0 {
			p = 0
			x.AuditTransformed("$.TopP", "clamped TopP < 0 to 0")
		} else if p > 1 {
			p = 1
			x.AuditTransformed("$.TopP", "clamped TopP > 1 to 1")
		}
		if err := x.Wire.Set("TopP", p); err != nil {
			return err
		}
	}
	if v := x.Canonical.Get("seed"); v.Type == gjson.Number {
		s := v.Int()
		if s < 1 || s > maxSeed {
			u := uint64(s)
			if s < 0 {
				u = uint64(-s)
			}
			s = int64(u%maxSeed) + 1
			x.AuditTransformed("$.Seed", "folded Seed into [1, 10000] (non-zero positive integer)")
		}
		if err := x.Wire.Set("Seed", s); err != nil {
			return err
		}
	}
	if stops := x.Canonical.Get("stopSequences"); stops.IsArray() && len(stops.Array()) > 0 {
		arr := make([]string, 0, len(stops.Array()))
		for _, s := range stops.Array() {
			arr = append(arr, s.String())
		}
		if err := x.Wire.Set("Stop", arr); err != nil {
			return err
		}
	}

	for _, omitted := range []struct{ canon, wire string }{
		{"maxOutputTokens", "$.MaxTokens"},
		{"frequencyPenalty", "$.FrequencyPenalty"},
		{"presencePenalty", "$.PresencePenalty"},
	} {
		if x.Canonical.Get(omitted.canon).Exists() {
			x.AuditLossy(omitted.wire, "Hunyuan API 3.0 ChatCompletionsRequest does not define "+omitted.wire+" (UnknownParameter on extra keys)")
		}
	}
	if rf := x.Canonical.Get("responseFormat"); rf.IsObject() && rf.Get("type").String() == "json" {
		x.AuditLossy("$.ResponseFormat", "Hunyuan API 3.0 ChatCompletionsRequest does not define ResponseFormat")
	}

	lowerModel := strings.ToLower(strings.TrimSpace(model))
	if strings.HasPrefix(lowerModel, "hunyuan-a13b") {
		cfg := x.Canonical.Get("ext.ReasoningConfig")
		r := x.Canonical.Get("reasoning").String()
		mode := strings.ToLower(cfg.Get("mode").String())
		if mode == "disabled" || r == "none" {
			_ = x.Wire.Set("EnableThinking", false)
		} else if mode == "enabled" || mode == "adaptive" || (r != "" && r != "provider-default") || cfg.Get("budgetTokens").Int() > 0 {
			_ = x.Wire.Set("EnableThinking", true)
		}
	}

	if err := encodeTC3Tools(x); err != nil {
		return err
	}

	for _, key := range []string{"StreamModeration", "EnableEnhancement", "SearchInfo", "Citation", "EnableSpeedSearch", "EnableMultimedia", "ForceSearchEnhancement", "EnableRecommendedQuestions", "TopicChoice"} {
		if opt := x.Canonical.Get("providerOptions." + namespace + "." + key); opt.Exists() && opt.Type != gjson.Null {
			if err := x.Wire.SetRaw(key, []byte(opt.Raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

func sanitizeFuncName(name string) string {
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
		return "tool_fn"
	}
	return b.String()
}

func encodeTC3Tools(x *structure.Exchange) error {
	raw := x.Canonical.Get("tools")
	if !raw.IsArray() || len(raw.Array()) == 0 {
		return nil
	}
	var tools []map[string]any
	toolByName := map[string]map[string]any{}
	for _, t := range raw.Array() {
		if t.Get("type").String() != "function" {
			if id := t.Get("id").String(); strings.Contains(id, "web_search") || strings.Contains(id, "google_search") {
				_ = x.Wire.Set("EnableEnhancement", true)
				_ = x.Wire.Set("SearchInfo", true)
				continue
			}
			x.Warn(structure.Warning{Type: "unsupported", Feature: "tool." + t.Get("type").String(), Details: "Hunyuan TC3 supports function tools only"})
			continue
		}
		name := sanitizeFuncName(t.Get("name").String())
		paramsStr := `{"type":"object","properties":{}}`
		if schema := t.Get("inputSchema"); schema.IsObject() {
			paramsStr = schema.Raw
		}
		fn := map[string]any{
			"Name":       name,
			"Parameters": paramsStr,
		}
		if desc := t.Get("description").String(); desc != "" {
			fn["Description"] = desc
		}
		toolObj := map[string]any{"Type": "function", "Function": fn}
		tools = append(tools, toolObj)
		toolByName[t.Get("name").String()] = toolObj
		toolByName[name] = toolObj
	}
	if len(tools) == 0 {
		return nil
	}
	if err := x.Wire.Set("Tools", tools); err != nil {
		return err
	}

	if tc := x.Canonical.Get("toolChoice"); tc.IsObject() {
		switch tc.Get("type").String() {
		case "none":
			return x.Wire.Set("ToolChoice", "none")
		case "auto":
			return x.Wire.Set("ToolChoice", "auto")
		case "required":
			if len(tools) == 1 {
				if err := x.Wire.Set("ToolChoice", "custom"); err != nil {
					return err
				}
				return x.Wire.Set("CustomTool", tools[0])
			}
			x.AuditLossy("$.ToolChoice", "Hunyuan TC3 ToolChoice supports none/auto/custom; downgraded multi-tool required to auto")
			return x.Wire.Set("ToolChoice", "auto")
		case "tool":
			target := tc.Get("toolName").String()
			if chosen, ok := toolByName[target]; ok {
				if err := x.Wire.Set("ToolChoice", "custom"); err != nil {
					return err
				}
				return x.Wire.Set("CustomTool", chosen)
			}
			return x.Wire.Set("ToolChoice", "auto")
		}
	}
	return nil
}

func encodeTC3Messages(x *structure.Exchange) ([]map[string]any, error) {
	prompt := x.Canonical.Get("prompt")
	if !prompt.IsArray() {
		return nil, fmt.Errorf("hunyuan_chat: canonical prompt is missing")
	}
	var sysParts []string
	var rawTurns []map[string]any

	for _, m := range prompt.Array() {
		role := m.Get("role").String()
		switch role {
		case "system":
			if s := strings.TrimSpace(m.Get("content").String()); s != "" {
				sysParts = append(sysParts, s)
			}
		case "user":
			msg, err := buildTC3UserMessage(m.Get("content"))
			if err != nil {
				return nil, err
			}
			rawTurns = append(rawTurns, msg)
		case "assistant":

			msg, ok := buildTC3AssistantMessage(x, m.Get("content"))
			if ok {
				rawTurns = append(rawTurns, msg)
			}
		case "tool":
			for _, part := range m.Get("content").Array() {
				if part.Get("type").String() != "tool-result" {
					continue
				}
				txt := stringifyTC3ToolOutput(part.Get("output"))
				if txt == "" {
					txt = "{}"
				}
				rawTurns = append(rawTurns, map[string]any{
					"Role":       "tool",
					"ToolCallId": part.Get("toolCallId").String(),
					"Content":    txt,
				})
			}
		}
	}

	var normalized []map[string]any
	for _, msg := range rawTurns {
		r, _ := msg["Role"].(string)
		if len(normalized) == 0 && r == "assistant" {
			normalized = append(normalized, map[string]any{"Role": "user", "Content": "..."})
		}
		if len(normalized) > 0 {
			prevRole, _ := normalized[len(normalized)-1]["Role"].(string)
			if prevRole == "user" && r == "user" {
				mergeTC3User(normalized[len(normalized)-1], msg)
				continue
			}
			if prevRole == "assistant" && r == "assistant" {
				mergeTC3Assistant(normalized[len(normalized)-1], msg)
				continue
			}
		}
		normalized = append(normalized, msg)
	}
	if len(normalized) == 0 {
		normalized = append(normalized, map[string]any{"Role": "user", "Content": " "})
	} else if lastRole, _ := normalized[len(normalized)-1]["Role"].(string); lastRole == "assistant" {
		normalized = append(normalized, map[string]any{"Role": "user", "Content": "..."})
	}

	var final []map[string]any
	if len(sysParts) > 0 {
		final = append(final, map[string]any{"Role": "system", "Content": strings.Join(sysParts, "\n\n")})
	}
	final = append(final, normalized...)

	if len(final) > maxMsgs {
		x.AuditLossy("$.Messages", "truncated oldest messages to fit Hunyuan 40-message limit")
		hasSys := final[0]["Role"] == "system"
		budget := maxMsgs
		if hasSys {
			budget--
		}
		tail := final[len(final)-budget:]
		for len(tail) > 1 && tail[0]["Role"] != "user" {
			tail = tail[1:]
		}
		if hasSys {
			final = append([]map[string]any{final[0]}, tail...)
		} else {
			final = tail
		}
	}
	return final, nil
}

func buildTC3UserMessage(content gjson.Result) (map[string]any, error) {
	parts := content.Array()
	hasImage := false
	for _, p := range parts {
		if p.Get("type").String() == "file" {
			hasImage = true
			break
		}
	}
	if !hasImage {
		var sb strings.Builder
		for _, p := range parts {
			if p.Get("type").String() == "text" {
				sb.WriteString(p.Get("text").String())
			}
		}
		txt := sb.String()
		if txt == "" {
			txt = " "
		}
		return map[string]any{"Role": "user", "Content": txt}, nil
	}

	var contents []map[string]any
	hasText := false
	for _, p := range parts {
		switch p.Get("type").String() {
		case "text":
			txt := p.Get("text").String()
			if txt == "" {
				txt = " "
			}
			contents = append(contents, map[string]any{"Type": "text", "Text": txt})
			hasText = true
		case "file":
			mt := strings.ToLower(p.Get("mediaType").String())
			if !strings.HasPrefix(mt, "image/") {
				return nil, &structure.UnsupportedError{
					Field:  "Messages[].Contents",
					Reason: fmt.Sprintf("Hunyuan TC3 ChatCompletions does not support media type %q", mt),
				}
			}
			uri, err := tc3ImageURI(p, mt)
			if err != nil {
				return nil, err
			}
			contents = append(contents, map[string]any{
				"Type":     "image_url",
				"ImageUrl": map[string]any{"Url": uri},
			})
		}
	}

	if !hasText {
		contents = append([]map[string]any{{"Type": "text", "Text": " "}}, contents...)
	}
	return map[string]any{"Role": "user", "Content": " ", "Contents": contents}, nil
}

func tc3ImageURI(part gjson.Result, mediaType string) (string, error) {
	d := part.Get("data")
	if d.IsObject() {
		if u := d.Get("url").String(); u != "" {
			return u, nil
		}
		if b64 := d.Get("data").String(); b64 != "" {
			if strings.HasPrefix(b64, "data:") || strings.HasPrefix(b64, "http://") || strings.HasPrefix(b64, "https://") {
				return b64, nil
			}
			if mediaType == "" || mediaType == "image/*" {
				mediaType = "image/jpeg"
			}
			return "data:" + mediaType + ";base64," + b64, nil
		}
	}
	return "", &structure.UnsupportedError{Field: "Messages[].Contents.ImageUrl", Reason: "missing image URL or base64 data"}
}

func buildTC3AssistantMessage(x *structure.Exchange, content gjson.Result) (map[string]any, bool) {
	var textBuf strings.Builder
	var toolCalls []map[string]any
	sawReasoning := false
	for _, p := range content.Array() {
		switch p.Get("type").String() {
		case "text":
			textBuf.WriteString(p.Get("text").String())
		case "reasoning":
			sawReasoning = true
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
			toolCalls = append(toolCalls, map[string]any{
				"Id":   p.Get("toolCallId").String(),
				"Type": "function",
				"Function": map[string]any{
					"Name":      sanitizeFuncName(p.Get("toolName").String()),
					"Arguments": args,
				},
			})
		}
	}
	if sawReasoning {
		x.AuditLossy("$.Messages[].ReasoningContent", "omitted assistant ReasoningContent in Hunyuan TC3 request (sending ReasoningContent causes API error)")
	}
	if textBuf.Len() == 0 && len(toolCalls) == 0 {
		return nil, false
	}
	txt := textBuf.String()
	if txt == "" {
		txt = " "
	}
	msg := map[string]any{"Role": "assistant", "Content": txt}
	if len(toolCalls) > 0 {
		msg["ToolCalls"] = toolCalls
	}
	return msg, true
}

func mergeTC3User(dst, src map[string]any) {
	c1, _ := dst["Content"].(string)
	c2, _ := src["Content"].(string)
	dst["Content"] = strings.TrimSpace(c1 + "\n" + c2)
	if dst["Content"] == "" {
		dst["Content"] = " "
	}
	sContents, okS := src["Contents"].([]map[string]any)
	if okS {
		dContents, _ := dst["Contents"].([]map[string]any)
		dst["Contents"] = append(dContents, sContents...)
	}
}

func mergeTC3Assistant(dst, src map[string]any) {
	c1, _ := dst["Content"].(string)
	c2, _ := src["Content"].(string)
	dst["Content"] = strings.TrimSpace(c1 + "\n" + c2)
	if dst["Content"] == "" {
		dst["Content"] = " "
	}
	if sTC, ok := src["ToolCalls"].([]map[string]any); ok {
		dTC, _ := dst["ToolCalls"].([]map[string]any)
		dst["ToolCalls"] = append(dTC, sTC...)
	}
}

func stringifyTC3ToolOutput(out gjson.Result) string {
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
	for _, m := range x.Wire.Get("Messages").Array() {
		switch m.Get("Role").String() {
		case "system":
			prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: m.Get("Content").String()})
		case "user":
			var uParts []composite.UserPart
			if cs := m.Get("Contents"); cs.IsArray() && len(cs.Array()) > 0 {
				for _, item := range cs.Array() {
					if item.Get("Type").String() == "text" {
						uParts = append(uParts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(item.Get("Text").String())}})
					} else if u := item.Get("ImageUrl.Url").String(); u != "" {
						if mt, b64, ok := structure.SplitNativeDataURI(u); ok {
							uParts = append(uParts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr(mt), Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: b64}}})
						} else {
							uParts = append(uParts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr("image/jpeg"), Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr(u)}}})
						}
					}
				}
			} else {
				uParts = append(uParts, composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{Type: v4.LanguageModelMessageUserContentTypeText, Text: structure.Ptr(m.Get("Content").String())}})
			}
			prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: uParts})
		case "assistant":
			var aParts []composite.AssistantPart
			if txt := m.Get("Content").String(); txt != "" {
				aParts = append(aParts, composite.AssistantPart{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{Type: v4.LanguageModelMessageAssistantContentTypeText, Text: structure.Ptr(txt)}})
			}
			for i, tc := range m.Get("ToolCalls").Array() {
				id := tc.Get("Id").String()
				if id == "" {
					id = fmt.Sprintf("call_hy_%d", i)
				}
				name := tc.Get("Function.Name").String()
				if id != "" && name != "" {
					toolNames[id] = name
				}
				argsStr := tc.Get("Function.Arguments").String()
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
			callID := m.Get("ToolCallId").String()
			toolName := toolNames[callID]
			if toolName == "" {
				toolName = "tool"
			}
			valRaw, _ := json.Marshal(m.Get("Content").String())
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
	return x.Canonical.SetRaw("prompt", rawPrompt)
}

// MapFinishReason handles map finish reason.
func MapFinishReason(raw string, hasTools bool) v4.LanguageModelFinishReasonUnified {
	switch raw {
	case "stop":
		if hasTools {
			return v4.LanguageModelFinishReasonUnifiedToolCalls
		}
		return v4.LanguageModelFinishReasonUnifiedStop
	case "tool_calls":
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	case "sensitive", "content_filter":
		return v4.LanguageModelFinishReasonUnifiedContentFilter
	case "length":
		return v4.LanguageModelFinishReasonUnifiedLength
	default:
		if hasTools {
			return v4.LanguageModelFinishReasonUnifiedToolCalls
		}
		return v4.LanguageModelFinishReasonUnifiedOther
	}
}

// DecodeResponse decodes response from wire format.
func DecodeResponse(x *structure.Exchange) error {
	doc := gjson.ParseBytes(x.Wire.Body)
	resp := doc.Get("Response")
	if !resp.IsObject() {
		resp = doc
	}
	if e := resp.Get("Error"); e.IsObject() {
		return fmt.Errorf("hunyuan tc3 error %s: %s", e.Get("Code").String(), e.Get("Message").String())
	}
	if em := resp.Get("ErrorMsg"); em.IsObject() && em.Get("Code").Int() != 0 {
		return fmt.Errorf("hunyuan tc3 error %s: %s", em.Get("Code").Raw, em.Get("Msg").String())
	}
	if id := resp.Get("Id").String(); id != "" {
		_ = x.Canonical.Set("response.id", id)
	} else if reqID := resp.Get("RequestId").String(); reqID != "" {
		_ = x.Canonical.Set("response.id", reqID)
	}

	var contents []v4.LanguageModelContent
	rawFinish := ""
	hasTools := false
	choices := resp.Get("Choices")
	if choices.IsArray() && len(choices.Array()) > 0 {
		ch := choices.Array()[0]
		rawFinish = ch.Get("FinishReason").String()
		msg := ch.Get("Message")
		if rc := msg.Get("ReasoningContent").String(); rc != "" {
			contents = append(contents, v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeReasoning,
				Text: structure.Ptr(rc),
			})
		}
		if txt := msg.Get("Content").String(); txt != "" {
			contents = append(contents, v4.LanguageModelContent{
				Type: v4.LanguageModelContentTypeText,
				Text: structure.Ptr(txt),
			})
		}
		seenToolIDs := map[string]bool{}
		for i, tc := range msg.Get("ToolCalls").Array() {
			hasTools = true
			id := tc.Get("Id").String()
			if id == "" || seenToolIDs[id] {
				id = fmt.Sprintf("call_hy_%d_%s", i, structure.GenerateID())
			}
			seenToolIDs[id] = true
			args := normalizeHunyuanToolArgs(tc.Get("Function.Arguments").String(), false)
			contents = append(contents, v4.LanguageModelContent{
				Type:       v4.LanguageModelContentTypeToolCall,
				ToolCallID: structure.Ptr(id),
				ToolName:   structure.Ptr(tc.Get("Function.Name").String()),
				Input:      structure.Ptr(args),
			})
		}
	}
	for i, sr := range resp.Get("SearchInfo.SearchResults").Array() {
		u := sr.Get("Url").String()
		if u == "" {
			continue
		}
		src := v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeSource,
			SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL),
			ID:         structure.Ptr(fmt.Sprintf("hy_src_%d", i)),
			URL:        structure.Ptr(u),
		}
		if title := sr.Get("Title").String(); title != "" {
			src.Title = structure.Ptr(title)
		}
		contents = append(contents, src)
	}

	rawC, err := structure.MarshalRaw(contents)
	if err != nil {
		return err
	}
	if err := x.Canonical.SetRaw("content", rawC); err != nil {
		return err
	}
	if err := x.Canonical.Set("finishReason.unified", MapFinishReason(rawFinish, hasTools)); err != nil {
		return err
	}
	if rawFinish != "" {
		_ = x.Canonical.Set("finishReason.raw", rawFinish)
	}
	return x.Canonical.Set("usage", decodeTC3Usage(resp.Get("Usage")))
}

func decodeTC3Usage(u gjson.Result) v4.LanguageModelUsage {
	inTotal := u.Get("PromptTokens").Int()
	outTotal := u.Get("CompletionTokens").Int()

	cached := u.Get("PromptTokensDetails.CachedTokens").Int()
	noCache := inTotal - cached
	if noCache < 0 {
		noCache = 0
	}
	return v4.LanguageModelUsage{
		InputTokens: v4.LanguageModelUsageInputTokens{
			Total:      structure.Ptr(inTotal),
			NoCache:    structure.Ptr(noCache),
			CacheRead:  structure.Ptr(cached),
			CacheWrite: structure.Ptr(int64(0)),
		},
		OutputTokens: v4.LanguageModelUsageOutputTokens{
			Total:     structure.Ptr(outTotal),
			Text:      structure.Ptr(outTotal),
			Reasoning: structure.Ptr(int64(0)),
		},
	}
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
				"Id":   c.Get("toolCallId").String(),
				"Type": "function",
				"Function": map[string]any{
					"Name":      c.Get("toolName").String(),
					"Arguments": inp,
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
		finish = "sensitive"
	}
	if len(toolCalls) > 0 && finish == "stop" {
		finish = "tool_calls"
	}
	msg := map[string]any{
		"Role":    "assistant",
		"Content": textBuf.String(),
	}
	if reasoningBuf.Len() > 0 {
		msg["ReasoningContent"] = reasoningBuf.String()
	}
	if len(toolCalls) > 0 {
		msg["ToolCalls"] = toolCalls
	}
	id := x.Canonical.Get("response.id").String()
	if id == "" {
		id = structure.GenerateID()
	}
	inTok := x.Canonical.Get("usage.inputTokens.total").Int()
	outTok := x.Canonical.Get("usage.outputTokens.total").Int()
	cachedTok := x.Canonical.Get("usage.inputTokens.cacheRead").Int()
	usageMap := map[string]any{
		"PromptTokens":     inTok,
		"CompletionTokens": outTok,
		"TotalTokens":      inTok + outTok,
	}
	if cachedTok > 0 {
		usageMap["PromptTokensDetails"] = map[string]any{"CachedTokens": strconv.FormatInt(cachedTok, 10)}
	}
	raw, err := structure.MarshalRaw(map[string]any{
		"Response": map[string]any{
			"Id":        id,
			"RequestId": id,
			"Choices": []map[string]any{{
				"Index":        0,
				"FinishReason": finish,
				"Message":      msg,
			}},
			"Usage": usageMap,
		},
	})
	if err != nil {
		return err
	}
	x.Wire.Body = raw
	return nil
}

type tc3ToolAcc struct {
	id   string
	name string
	args strings.Builder
	open bool
}

type streamDecoder struct {
	sentMeta      bool
	reasoningOpen bool
	textOpen      bool
	toolsByID     map[string]*tc3ToolAcc
	toolOrder     []string
	lastUsage     gjson.Result
	rawFinish     string
	hasError      bool
	emittedFinish bool
}

func newStreamDecoder(_ structure.Call) structure.StreamDecoder {
	return &streamDecoder{toolsByID: map[string]*tc3ToolAcc{}}
}

func normalizeHunyuanToolArgs(raw string, interrupted bool) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "null" {
		return "{}"
	}
	if !interrupted && !gjson.Valid(trimmed) {
		if b, err := json.Marshal(raw); err == nil {
			return string(b)
		}
	}
	return trimmed
}

func (d *streamDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	trimmed := bytes.TrimSpace(f.Data)
	if len(trimmed) == 0 || string(trimmed) == "[DONE]" || !gjson.ValidBytes(trimmed) {
		return nil
	}
	root := gjson.ParseBytes(trimmed)
	if resp := root.Get("Response"); resp.IsObject() {
		root = resp
	}
	if e := root.Get("Error"); e.IsObject() {
		d.hasError = true
		d.closeOpenBlocksOnError(out)
		errRaw, _ := json.Marshal(map[string]any{"code": e.Get("Code").String(), "message": e.Get("Message").String()})
		out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeError, Error: errRaw}})
		d.emittedFinish = true
		return nil
	}
	if em := root.Get("ErrorMsg"); em.IsObject() && em.Get("Code").Int() != 0 {
		d.hasError = true
		d.closeOpenBlocksOnError(out)
		errRaw, _ := json.Marshal(map[string]any{"code": em.Get("Code").Raw, "message": em.Get("Msg").String()})
		out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeError, Error: errRaw}})
		d.emittedFinish = true
		return nil
	}

	if !d.sentMeta {
		if id := root.Get("Id").String(); id != "" {
			d.sentMeta = true
			out.Events = append(out.Events, &composite.StreamEvent{
				LanguageModelStreamPart: v4.LanguageModelStreamPart{
					Type: v4.LanguageModelStreamPartTypeResponseMetadata,
					ID:   structure.Ptr(id),
				},
			})
		}
	}
	if u := root.Get("Usage"); u.IsObject() {
		d.lastUsage = u
	}

	choices := root.Get("Choices")
	if !choices.IsArray() || len(choices.Array()) == 0 {
		return nil
	}
	ch := choices.Array()[0]
	delta := ch.Get("Delta")
	finish := ch.Get("FinishReason").String()

	if rc := delta.Get("ReasoningContent").String(); rc != "" {
		if !d.reasoningOpen {
			d.reasoningOpen = true
			out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningStart, ID: structure.Ptr("reasoning_0")}})
		}
		out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningDelta, ID: structure.Ptr("reasoning_0"), Delta: structure.Ptr(rc)}})
	}

	if txt := delta.Get("Content").String(); txt != "" {
		d.closeReasoning(out)
		if !d.textOpen {
			d.textOpen = true
			out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextStart, ID: structure.Ptr("text_0")}})
		}
		out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("text_0"), Delta: structure.Ptr(txt)}})
	}

	if tcs := delta.Get("ToolCalls"); tcs.IsArray() && len(tcs.Array()) > 0 {
		d.closeReasoning(out)
		d.closeText(out)
		for pos, tc := range tcs.Array() {
			id := tc.Get("Id").String()
			if id == "" {
				if len(d.toolOrder) > pos {
					id = d.toolOrder[pos]
				} else {
					id = fmt.Sprintf("call_hy_%d", pos)
				}
			}
			acc, ok := d.toolsByID[id]
			if !ok {
				acc = &tc3ToolAcc{id: id}
				d.toolsByID[id] = acc
				d.toolOrder = append(d.toolOrder, id)
			}
			if name := tc.Get("Function.Name").String(); name != "" && acc.name == "" {
				acc.name = name
			}
			if !acc.open && acc.name != "" {
				acc.open = true
				out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{
					Type:     v4.LanguageModelStreamPartTypeToolInputStart,
					ID:       structure.Ptr(acc.id),
					ToolName: structure.Ptr(acc.name),
				}})
			}
			if arg := tc.Get("Function.Arguments").String(); arg != "" {
				acc.args.WriteString(arg)
				if acc.open {
					out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{
						Type:  v4.LanguageModelStreamPartTypeToolInputDelta,
						ID:    structure.Ptr(acc.id),
						Delta: structure.Ptr(arg),
					}})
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
		out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningEnd, ID: structure.Ptr("reasoning_0")}})
	}
}

func (d *streamDecoder) closeText(out *structure.StreamDecodeOutput) {
	if d.textOpen {
		d.textOpen = false
		out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextEnd, ID: structure.Ptr("text_0")}})
	}
}

func (d *streamDecoder) closeOpenBlocksOnError(out *structure.StreamDecodeOutput) {
	d.closeReasoning(out)
	d.closeText(out)
	for _, id := range d.toolOrder {
		acc := d.toolsByID[id]
		if acc == nil || !acc.open {
			continue
		}
		acc.open = false
		rawArgs := acc.args.String()
		out.Events = append(out.Events,
			&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr(acc.id)}},
			&composite.StreamEvent{
				LanguageModelStreamPart: v4.LanguageModelStreamPart{
					Type:       v4.LanguageModelStreamPartTypeToolCall,
					ToolCallID: structure.Ptr(acc.id),
					ToolName:   structure.Ptr(acc.name),
					Input:      structure.Ptr(normalizeHunyuanToolArgs(rawArgs, true)),
				},
				Interrupted: true,
			},
		)
	}
}

func (d *streamDecoder) emitFinish(out *structure.StreamDecodeOutput) {
	if d.emittedFinish {
		return
	}
	d.emittedFinish = true
	interrupted := d.rawFinish == "" || d.hasError
	d.closeReasoning(out)
	d.closeText(out)
	hasTools := false
	for _, id := range d.toolOrder {
		acc := d.toolsByID[id]
		if acc == nil || !acc.open {
			continue
		}
		acc.open = false
		rawArgs := acc.args.String()
		callInterrupted := interrupted && !structure.CompleteArguments(rawArgs)
		args := normalizeHunyuanToolArgs(rawArgs, callInterrupted)
		out.Events = append(out.Events, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: structure.Ptr(acc.id)}})
		if !callInterrupted {
			hasTools = true
		}
		out.Events = append(out.Events, &composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:       v4.LanguageModelStreamPartTypeToolCall,
				ToolCallID: structure.Ptr(acc.id),
				ToolName:   structure.Ptr(acc.name),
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
	usage := decodeTC3Usage(d.lastUsage)
	out.Events = append(out.Events, &composite.StreamEvent{
		LanguageModelStreamPart: v4.LanguageModelStreamPart{
			Type:         v4.LanguageModelStreamPartTypeFinish,
			FinishReason: &fr,
			Usage:        &usage,
		},
		Interrupted: interrupted,
	})
}

func (d *streamDecoder) Close(out *structure.StreamDecodeOutput) error {
	if !d.emittedFinish {
		d.emitFinish(out)
	}
	return nil
}

type streamEncoder struct {
	id             string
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
		id:          id,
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
		"Response": map[string]any{
			"Error": map[string]any{
				"Code":    code,
				"Message": msg,
			},
		},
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
			e.id = *evt.ID
		}
	case v4.LanguageModelStreamPartTypeTextDelta:
		if evt.Delta != nil && *evt.Delta != "" {
			raw, err := structure.MarshalRaw(map[string]any{
				"Id": e.id,
				"Choices": []map[string]any{{
					"FinishReason": "",
					"Delta":        map[string]any{"Role": "assistant", "Content": *evt.Delta},
				}},
			})
			if err != nil {
				return err
			}
			out.Frames = append(out.Frames, structure.Frame{Data: raw})
		}
	case v4.LanguageModelStreamPartTypeReasoningDelta:
		if evt.Delta != nil && *evt.Delta != "" {
			raw, err := structure.MarshalRaw(map[string]any{
				"Id": e.id,
				"Choices": []map[string]any{{
					"FinishReason": "",
					"Delta":        map[string]any{"Role": "assistant", "Content": "", "ReasoningContent": *evt.Delta},
				}},
			})
			if err != nil {
				return err
			}
			out.Frames = append(out.Frames, structure.Frame{Data: raw})
		}
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if structure.ProviderExecuted(evt) || structure.StreamGatewayCall(evt.Ext) != nil {
			return nil
		}
		id := structure.Deref(evt.ID)
		if id == "" {
			id = "call_hy_" + structure.GenerateID()
		}
		idx := e.nextToolIdx
		e.nextToolIdx++
		e.toolIdxByID[id] = idx
		e.openTools[idx] = true
		raw, err := structure.MarshalRaw(map[string]any{
			"Id": e.id,
			"Choices": []map[string]any{{
				"FinishReason": "",
				"Delta": map[string]any{
					"Role":    "assistant",
					"Content": "",
					"ToolCalls": []map[string]any{{
						"Id":    id,
						"Index": idx,
						"Type":  "function",
						"Function": map[string]any{
							"Name":      structure.Deref(evt.ToolName),
							"Arguments": "",
						},
					}},
				},
			}},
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
			"Id": e.id,
			"Choices": []map[string]any{{
				"FinishReason": "",
				"Delta": map[string]any{
					"Role":    "assistant",
					"Content": "",
					"ToolCalls": []map[string]any{{
						"Id":    id,
						"Index": idx,
						"Type":  "function",
						"Function": map[string]any{
							"Arguments": delta,
						},
					}},
				},
			}},
		})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: raw})
	case v4.LanguageModelStreamPartTypeToolCall:
		id := structure.Deref(evt.ToolCallID)
		if evt.Interrupted {
			if idx, streamed := e.toolIdxByID[id]; streamed {
				delete(e.openTools, idx)
			}
			return nil
		}
		if structure.ProviderExecuted(evt) || structure.StreamGatewayCall(evt.Ext) != nil {
			return nil
		}
		e.completedTools++
		if idx, streamed := e.toolIdxByID[id]; streamed {
			delete(e.openTools, idx)
			return nil
		}
		if id == "" {
			id = "call_hy_" + structure.GenerateID()
		}
		idx := e.nextToolIdx
		e.nextToolIdx++
		e.toolIdxByID[id] = idx
		args := structure.Deref(evt.Input)
		if args == "" {
			args = "{}"
		}
		raw, err := structure.MarshalRaw(map[string]any{
			"Id": e.id,
			"Choices": []map[string]any{{
				"FinishReason": "",
				"Delta": map[string]any{
					"Role":    "assistant",
					"Content": "",
					"ToolCalls": []map[string]any{{
						"Id":    id,
						"Index": idx,
						"Type":  "function",
						"Function": map[string]any{
							"Name":      structure.Deref(evt.ToolName),
							"Arguments": args,
						},
					}},
				},
			}},
		})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: raw})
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
				finish = "sensitive"
			}
		}
		if e.completedTools > 0 && finish == "stop" {
			finish = "tool_calls"
		} else if e.completedTools == 0 && finish == "tool_calls" {
			finish = "stop"
		}
		var inTok, outTok, cachedTok int64
		if u := evt.LanguageModelStreamPart.Usage; u != nil {
			if u.InputTokens.Total != nil {
				inTok = *u.InputTokens.Total
			}
			if u.OutputTokens.Total != nil {
				outTok = *u.OutputTokens.Total
			}
			if u.InputTokens.CacheRead != nil {
				cachedTok = *u.InputTokens.CacheRead
			}
		}
		usageMap := map[string]any{
			"PromptTokens":     inTok,
			"CompletionTokens": outTok,
			"TotalTokens":      inTok + outTok,
		}
		if cachedTok > 0 {
			usageMap["PromptTokensDetails"] = map[string]any{"CachedTokens": strconv.FormatInt(cachedTok, 10)}
		}
		raw, err := structure.MarshalRaw(map[string]any{
			"Id": e.id,
			"Choices": []map[string]any{{
				"FinishReason": finish,
				"Delta":        map[string]any{"Role": "assistant", "Content": ""},
			}},
			"Usage": usageMap,
		})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: raw})
		out.FinishCarrier = len(out.Frames) - 1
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
	if resp := root.Get("Response"); resp.IsObject() {
		root = resp
	}
	var out []structure.OutputFragment
	choices := root.Get("Choices")
	if choices.IsArray() && len(choices.Array()) > 0 {
		delta := choices.Array()[0].Get("Delta")
		if rc := delta.Get("ReasoningContent").String(); rc != "" {
			out = append(out, structure.OutputFragment{Key: "reasoning", Kind: structure.OutputReasoning, Text: rc})
		}
		if txt := delta.Get("Content").String(); txt != "" {
			out = append(out, structure.OutputFragment{Key: "text", Kind: structure.OutputText, Text: txt})
		}
		for i, tc := range delta.Get("ToolCalls").Array() {
			id := tc.Get("Id").String()
			if id == "" {
				id = fmt.Sprintf("tool_%d", i)
			}
			out = append(out, structure.OutputFragment{
				Key:  id,
				Kind: structure.OutputToolCall,
				Name: tc.Get("Function.Name").String(),
				Text: tc.Get("Function.Arguments").String(),
			})
		}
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
			code = "AuthFailure.SignatureFailure"
		case 403:
			code = "AuthFailure.UnauthorizedOperation"
		case 429:
			code = "RequestLimitExceeded"
		default:
			code = "InternalError"
		}
	}
	return structure.MarshalRaw(map[string]any{
		"Response": map[string]any{
			"Error": map[string]string{"Code": code, "Message": message},
		},
	})
}

func finalizeTC3Request(x *structure.Exchange) error {
	if x.Call.WriteModel && x.Call.Model != "" {
		if err := x.Wire.Set("Model", x.Call.Model); err != nil {
			return err
		}
		_ = x.Wire.Delete("model")
	}
	return nil
}

// Register handles register.
func Register(r *structure.Registry) {
	r.OutputReader("hunyuan_chat", ReadStreamOutput)
	r.RequestFinalizer("hunyuan_chat", finalizeTC3Request)
	r.Func(pkgPath+"EncodeRequest", EncodeRequest)
	r.Func(pkgPath+"DecodeRequest", DecodeRequest)
	r.Func(pkgPath+"DecodeResponse", DecodeResponse)
	r.Func(pkgPath+"EncodeResponse", EncodeResponse)
	r.Decoder(pkgPath+"DecodeStreamEvent", newStreamDecoder)
	r.Encoder(pkgPath+"EncodeStreamEvent", newStreamEncoder)
}
