// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var (
	validToolIDRe   = regexp.MustCompile(`^[a-zA-Z0-9_.:-]{1,64}$`)
	validToolNameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)
)

type wireMessage struct {
	Role    string           `json:"role"`
	Content []map[string]any `json:"content"`
}

func sanitizeToolID(id string) string {
	id = strings.TrimSpace(id)
	if validToolIDRe.MatchString(id) {
		return id
	}
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '.' || r == ':' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	cleaned := b.String()
	if cleaned == "" {
		sum := sha256.Sum256([]byte(id))
		return "tooluse_" + hex.EncodeToString(sum[:8])
	}
	if len(cleaned) > 64 {
		sum := sha256.Sum256([]byte(id))
		return cleaned[:47] + "_" + hex.EncodeToString(sum[:8])
	}
	return cleaned
}

// SanitizeToolName handles sanitize tool name.
func SanitizeToolName(name string) string {
	name = strings.TrimSpace(name)
	if validToolNameRe.MatchString(name) {
		return name
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	cleaned := b.String()
	if cleaned == "" {
		sum := sha256.Sum256([]byte(name))
		return "tool_" + hex.EncodeToString(sum[:6])
	}
	if len(cleaned) > 64 {
		sum := sha256.Sum256([]byte(name))
		return cleaned[:51] + "_" + hex.EncodeToString(sum[:6])
	}
	return cleaned
}

func sanitizeToolName(name string) string { return SanitizeToolName(name) }

func supportsConverseToolResultStatus(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(m, "claude") || strings.Contains(m, "nova")
}

func restoredToolNamesFromCall(call structure.Call) map[string]string {
	var rawTools []gjson.Result
	if len(call.CanonicalRequest) > 0 {
		rawTools = gjson.GetBytes(call.CanonicalRequest, "tools").Array()
	}
	if len(rawTools) == 0 {
		return nil
	}
	exact := map[string]bool{}
	out := map[string]string{}
	ambiguous := map[string]bool{}
	for _, t := range rawTools {
		orig := t.Get("name").String()
		if orig == "" {
			continue
		}
		exact[orig] = true
		san := SanitizeToolName(orig)
		if san == orig {
			continue
		}
		if prev, seen := out[san]; seen && prev != orig {
			ambiguous[san] = true
		}
		out[san] = orig
	}
	for san := range out {
		if exact[san] || ambiguous[san] {
			delete(out, san)
		}
	}
	return out
}

type docNameTracker struct {
	used map[string]int
}

func newDocNameTracker() *docNameTracker {
	return &docNameTracker{used: map[string]int{}}
}

func (t *docNameTracker) uniqueName(raw string) string {
	name := raw
	if idx := strings.LastIndexByte(name, '.'); idx > 0 {
		extPart := strings.ToLower(name[idx+1:])
		switch extPart {
		case "pdf", "csv", "doc", "docx", "xls", "xlsx", "html", "htm", "txt", "md", "markdown":
			name = name[:idx]
		}
	}
	var b strings.Builder
	prevSpace := false
	for _, r := range name {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') ||
			r == '-' || r == '(' || r == ')' || r == '[' || r == ']':
			b.WriteRune(r)
			prevSpace = false
		case unicode.IsSpace(r):
			if !prevSpace && b.Len() > 0 {
				b.WriteByte(' ')
				prevSpace = true
			}
		default:
			if !prevSpace && b.Len() > 0 {
				b.WriteByte('-')
				prevSpace = false
			}
		}
	}
	base := strings.TrimSpace(b.String())
	if base == "" {
		base = "document"
	}
	runes := []rune(base)
	if len(runes) > 190 {
		base = strings.TrimSpace(string(runes[:190]))
	}
	t.used[base]++
	count := t.used[base]
	if count == 1 {
		return base
	}
	candidate := fmt.Sprintf("%s-%d", base, count)
	for t.used[candidate] > 0 {
		count++
		candidate = fmt.Sprintf("%s-%d", base, count)
	}
	t.used[candidate] = 1
	return candidate
}

func isClaudeModel(model string) bool {
	m := strings.ToLower(model)
	return strings.Contains(m, "claude") || strings.Contains(m, "anthropic")
}

func cachePointFromOptions(opts map[string]json.RawMessage, model string) map[string]any {
	cp := structure.ProviderOption(opts, "cachePoint", namespace, "bedrock")
	if cp.IsObject() {
		inner := map[string]any{"type": "default"}
		if ttl := cp.Get("ttl").String(); (ttl == "5m" || ttl == "1h") && (isClaudeModel(model) || model == "") {
			inner["ttl"] = ttl
		}
		return map[string]any{"cachePoint": inner}
	}
	cc := structure.ProviderOption(opts, "cacheControl", "anthropic", namespace)
	if cc.IsObject() && (cc.Get("type").String() == "ephemeral" || cc.Get("type").String() == "default" || cc.Get("type").String() == "") {
		inner := map[string]any{"type": "default"}
		if ttl := cc.Get("ttl").String(); (ttl == "5m" || ttl == "1h") && isClaudeModel(model) {
			inner["ttl"] = ttl
		}
		return map[string]any{"cachePoint": inner}
	}
	return nil
}

func attachCachePointOptions(existing map[string]json.RawMessage, cp gjson.Result) map[string]json.RawMessage {
	if !cp.IsObject() {
		return existing
	}
	if existing == nil {
		existing = map[string]json.RawMessage{}
	}
	cpMap := map[string]any{"type": "default"}
	anthCC := map[string]any{"type": "ephemeral"}
	if ttl := cp.Get("ttl").String(); ttl == "5m" || ttl == "1h" {
		cpMap["ttl"] = ttl
		anthCC["ttl"] = ttl
	}
	mergeProviderOption(existing, namespace, "cachePoint", cpMap)
	mergeProviderOption(existing, "anthropic", "cacheControl", anthCC)
	return existing
}

func mergeProviderOption(dst map[string]json.RawMessage, ns, key string, val any) {
	obj := map[string]any{}
	if raw, ok := dst[ns]; ok && len(raw) > 0 {
		_ = json.Unmarshal(raw, &obj)
	}
	obj[key] = val
	if b, err := json.Marshal(obj); err == nil {
		dst[ns] = b
	}
}

func canonicalPrompt(x *structure.Exchange) ([]composite.Message, error) {
	raw := x.Canonical.Get("prompt")
	if !raw.Exists() || raw.Type == gjson.Null {
		return nil, nil
	}
	var prompt []composite.Message
	if err := json.Unmarshal([]byte(raw.Raw), &prompt); err != nil {
		return nil, fmt.Errorf("canonical prompt: %w", err)
	}
	return prompt, nil
}

// ConvertPrompt handles convert prompt.
func ConvertPrompt(x *structure.Exchange) error {
	prompt, err := canonicalPrompt(x)
	if err != nil {
		return err
	}
	docs := newDocNameTracker()
	var system []map[string]any
	var messages []wireMessage
	var pending []map[string]any
	pendingRole := ""

	flush := func() {
		if len(pending) == 0 {
			pendingRole = ""
			return
		}

		if pendingRole == "user" && x.Call.ClientCodec != codecID {
			hasDoc, hasText := false, false
			for _, b := range pending {
				if _, ok := b["document"]; ok {
					hasDoc = true
				}
				if _, ok := b["text"]; ok {
					hasText = true
				}
			}
			if hasDoc && !hasText {
				pending = append(pending, map[string]any{"text": "See attached document."})
			}
		}
		if len(messages) > 0 && messages[len(messages)-1].Role == pendingRole {
			messages[len(messages)-1].Content = append(messages[len(messages)-1].Content, pending...)
		} else {
			messages = append(messages, wireMessage{Role: pendingRole, Content: pending})
		}
		pending = nil
		pendingRole = ""
	}

	for _, m := range prompt {
		switch m.Role {
		case v4.LanguageModelMessageRoleSystem:
			if gc := structure.ProviderOption(m.ProviderOptions, "guardContent", namespace, "bedrock"); gc.IsObject() {
				var raw map[string]any
				if err := json.Unmarshal([]byte(gc.Raw), &raw); err == nil {
					system = append(system, map[string]any{"guardContent": raw})
				}
			} else if m.System != "" {
				system = append(system, map[string]any{"text": m.System})
			}
			if cp := cachePointFromOptions(m.ProviderOptions, x.Call.Model); cp != nil && len(system) > 0 {
				system = append(system, cp)
			}
		case v4.LanguageModelMessageRoleUser:
			blocks, err := encodeUserParts(x, m.User, docs)
			if err != nil {
				return err
			}
			if len(blocks) == 0 {
				continue
			}
			if cp := cachePointFromOptions(m.ProviderOptions, x.Call.Model); cp != nil {
				blocks = append(blocks, cp)
			}
			if pendingRole != "" && pendingRole != "user" {
				flush()
			}
			pendingRole = "user"
			pending = append(pending, blocks...)
		case v4.LanguageModelMessageRoleTool:
			blocks, err := encodeToolParts(x, m.Tool, docs)
			if err != nil {
				return err
			}
			if len(blocks) == 0 {
				continue
			}
			if cp := cachePointFromOptions(m.ProviderOptions, x.Call.Model); cp != nil {
				blocks = append(blocks, cp)
			}
			if pendingRole != "" && pendingRole != "user" {
				flush()
			}
			pendingRole = "user"
			pending = append(pending, blocks...)
		case v4.LanguageModelMessageRoleAssistant:
			blocks, err := encodeAssistantParts(x, m.Assistant)
			if err != nil {
				return err
			}
			if len(blocks) == 0 {
				continue
			}
			if cp := cachePointFromOptions(m.ProviderOptions, x.Call.Model); cp != nil {
				if _, isToolUse := blocks[len(blocks)-1]["toolUse"]; !isToolUse {
					blocks = append(blocks, cp)
				}
			}
			if pendingRole != "" && pendingRole != "assistant" {
				flush()
			}
			pendingRole = "assistant"
			pending = append(pending, blocks...)
		default:
			return fmt.Errorf("bedrock_converse: unsupported message role %q", m.Role)
		}
	}
	flush()

	if len(system) > 0 {
		rawSys, err := structure.MarshalRaw(system)
		if err != nil {
			return err
		}
		if err := x.Wire.SetRaw("system", rawSys); err != nil {
			return err
		}
	}
	if messages == nil {
		messages = []wireMessage{}
	}
	rawMsgs, err := structure.MarshalRaw(messages)
	if err != nil {
		return err
	}
	return x.Wire.SetRaw("messages", rawMsgs)
}

func encodeUserParts(x *structure.Exchange, parts []composite.UserPart, docs *docNameTracker) ([]map[string]any, error) {
	var out []map[string]any
	for _, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageUserContentTypeText:
			if gc := structure.ProviderOption(p.ProviderOptions, "guardContent", namespace, "bedrock"); gc.IsObject() {
				var raw map[string]any
				if err := json.Unmarshal([]byte(gc.Raw), &raw); err == nil {
					out = append(out, map[string]any{"guardContent": raw})
				}
			} else if txt := structure.Deref(p.Text); txt != "" {
				out = append(out, map[string]any{"text": txt})
			} else {
				continue
			}
		case v4.LanguageModelMessageUserContentTypeFile:
			blk, err := encodeMediaFileBlock(p.MediaType, p.Filename, p.Data, p.ProviderOptions, docs)
			if err != nil {
				return nil, err
			}
			out = append(out, blk)
		default:
			continue
		}
		if cp := cachePointFromOptions(p.ProviderOptions, x.Call.Model); cp != nil && len(out) > 0 {
			out = append(out, cp)
		}
	}
	return out, nil
}

func encodeMediaFileBlock(mediaTypePtr, filenamePtr *string, data *v4.SharedFileData, opts map[string]json.RawMessage, docs *docNameTracker) (map[string]any, error) {
	mt := strings.ToLower(strings.TrimSpace(structure.Deref(mediaTypePtr)))
	if idx := strings.IndexByte(mt, ';'); idx >= 0 {
		mt = strings.TrimSpace(mt[:idx])
	}
	filename := structure.Deref(filenamePtr)
	if (mt == "" || mt == "application/octet-stream") && filename != "" {
		mt = structure.ExtensionToMediaType(filename)
	}

	var b64, uri string
	if data != nil {
		switch data.Type {
		case v4.SharedFileDataTypeData:
			b64 = data.Data
			if dmt, payload, ok := structure.ParseDataURL(b64); ok {
				if mt == "" || mt == "application/octet-stream" {
					mt = strings.ToLower(dmt)
				}
				b64 = payload
			}
		case v4.SharedFileDataTypeURL:
			u := strings.TrimSpace(structure.Deref(data.URL))
			if dmt, payload, ok := structure.ParseDataURL(u); ok {
				if mt == "" || mt == "application/octet-stream" {
					mt = strings.ToLower(dmt)
				}
				b64 = payload
			} else {
				uri = u
			}
		case v4.SharedFileDataTypeText:
			if txt := structure.Deref(data.Text); txt != "" {
				return map[string]any{
					"document": map[string]any{
						"format": "txt",
						"name":   docs.uniqueName(filename),
						"source": map[string]any{"text": txt},
					},
				}, nil
			}
		}
	}

	sourceOf := func(field string) (map[string]any, error) {
		if b64 != "" {
			return map[string]any{"bytes": b64}, nil
		}
		if strings.HasPrefix(uri, "s3://") {
			s3 := map[string]any{"uri": uri}
			if owner := structure.ProviderOption(opts, "bucketOwner", namespace, "bedrock").String(); owner != "" {
				s3["bucketOwner"] = owner
			}
			return map[string]any{"s3Location": s3}, nil
		}
		return nil, &structure.UnsupportedError{
			Field:  field,
			Reason: "Amazon Bedrock Converse requires inline base64 media bytes (or an s3:// URI on supported models); external URLs cannot be fetched by Converse",
		}
	}

	// Guardrail image block round-trip
	if gc := structure.ProviderOption(opts, "guardImage", namespace, "bedrock"); gc.Bool() && b64 != "" {
		imgFmt := imageFormat(mt)
		if imgFmt != "png" && imgFmt != "jpeg" {
			imgFmt = "png"
		}
		return map[string]any{
			"guardContent": map[string]any{
				"image": map[string]any{
					"format": imgFmt,
					"source": map[string]any{"bytes": b64},
				},
			},
		}, nil
	}

	switch structure.TopLevelMediaType(mt) {
	case "image":
		imgFmt := imageFormat(mt)
		if imgFmt == "" {
			return nil, &structure.UnsupportedError{
				Field:  "image.format",
				Reason: fmt.Sprintf("Amazon Bedrock Converse supports png, jpeg, gif, and webp images; got %q", mt),
			}
		}
		src, err := sourceOf("image.source")
		if err != nil {
			return nil, err
		}
		return map[string]any{"image": map[string]any{"format": imgFmt, "source": src}}, nil

	case "video":
		vidFmt := videoFormat(mt, filename)
		if vidFmt == "" {
			return nil, &structure.UnsupportedError{
				Field:  "video.format",
				Reason: fmt.Sprintf("Amazon Bedrock Converse does not support video media type %q", mt),
			}
		}
		src, err := sourceOf("video.source")
		if err != nil {
			return nil, err
		}
		return map[string]any{"video": map[string]any{"format": vidFmt, "source": src}}, nil

	case "audio":
		audFmt := audioFormat(mt, filename)
		if audFmt == "" {
			return nil, &structure.UnsupportedError{
				Field:  "audio.format",
				Reason: fmt.Sprintf("Amazon Bedrock Converse does not support audio media type %q", mt),
			}
		}
		src, err := sourceOf("audio.source")
		if err != nil {
			return nil, err
		}
		return map[string]any{"audio": map[string]any{"format": audFmt, "source": src}}, nil
	}

	docFmt := documentFormat(mt, filename)
	if docFmt == "" {
		return nil, &structure.UnsupportedError{
			Field:  "document.format",
			Reason: fmt.Sprintf("Amazon Bedrock Converse does not support file media type %q", mt),
		}
	}
	src, err := sourceOf("document.source")
	if err != nil {
		return nil, err
	}
	docObj := map[string]any{
		"format": docFmt,
		"name":   docs.uniqueName(filename),
		"source": src,
	}
	if ctxStr := structure.ProviderOption(opts, "documentContext", namespace, "bedrock").String(); ctxStr != "" {
		docObj["context"] = ctxStr
	}
	if cit := structure.ProviderOption(opts, "citationsEnabled", namespace, "bedrock"); cit.IsBool() && cit.Bool() && (docFmt == "pdf" || docFmt == "txt") && b64 != "" {
		docObj["citations"] = map[string]any{"enabled": true}
	}
	return map[string]any{"document": docObj}, nil
}

func encodeAssistantParts(x *structure.Exchange, parts []composite.AssistantPart) ([]map[string]any, error) {
	var out []map[string]any
	for _, p := range parts {
		switch p.Type {
		case v4.LanguageModelMessageAssistantContentTypeText:
			txt := structure.Deref(p.Text)
			if txt == "" {
				continue
			}
			out = append(out, map[string]any{"text": txt})
			if cp := cachePointFromOptions(p.ProviderOptions, x.Call.Model); cp != nil {
				out = append(out, cp)
			}

		case v4.LanguageModelMessageAssistantContentTypeReasoning:
			redacted := structure.BedrockThinkingOption(p.ProviderOptions, "redactedData", x.Call.Model)
			sig := structure.BedrockThinkingOption(p.ProviderOptions, "signature", x.Call.Model)
			txt := structure.Deref(p.Text)
			switch {
			case redacted.Exists() && redacted.String() != "":
				out = append(out, map[string]any{
					"reasoningContent": map[string]any{"redactedContent": redacted.String()},
				})
			case sig.Exists() && sig.String() != "":
				rt := map[string]any{"text": txt, "signature": sig.String()}
				out = append(out, map[string]any{"reasoningContent": map[string]any{"reasoningText": rt}})
			case x.Call.ClientCodec == codecID && txt != "" && !structure.BedrockRejectsUnsignedReasoning(x.Call.Model):
				out = append(out, map[string]any{"reasoningContent": map[string]any{"reasoningText": map[string]any{"text": txt}}})
			default:

				continue
			}
			if cp := cachePointFromOptions(p.ProviderOptions, x.Call.Model); cp != nil {
				out = append(out, cp)
			}

		case v4.LanguageModelMessageAssistantContentTypeToolCall:
			if structure.Deref(p.ProviderExecuted) && structure.ProviderOption(p.ProviderOptions, "type", namespace, "bedrock").String() != "server_tool_use" {
				continue
			}
			input, wrapped := structure.ToolInputObject(p.Input)
			if structure.IsFreeformToolCall(p.ProviderOptions) {
				input = structure.FreeformToolArguments(p.Input)
			} else if wrapped {
				x.Warn(structure.Warning{Type: "compatibility", Feature: structure.FeatureToolArgumentsWrapped, Details: structure.Deref(p.ToolCallID)})
			}
			tu := map[string]any{
				"toolUseId": sanitizeToolID(structure.Deref(p.ToolCallID)),
				"name":      sanitizeToolName(structure.Deref(p.ToolName)),
				"input":     input,
			}
			if structure.Deref(p.ProviderExecuted) {
				tu["type"] = "server_tool_use"
			}

			out = append(out, map[string]any{"toolUse": tu})
		}
	}
	return out, nil
}

func encodeToolParts(x *structure.Exchange, parts []composite.ToolPart, docs *docNameTracker) ([]map[string]any, error) {
	var out []map[string]any
	for _, p := range parts {
		if p.Type != v4.LanguageModelMessageToolContentTypeToolResult {
			continue
		}
		items, isErr, err := encodeToolResultContent(p.Output, docs)
		if err != nil {
			return nil, err
		}
		if len(items) == 0 {
			items = []map[string]any{{"text": ""}}
		}
		tr := map[string]any{
			"toolUseId": sanitizeToolID(structure.Deref(p.ToolCallID)),
			"content":   items,
		}
		if supportsConverseToolResultStatus(x.Call.Model) {
			if isErr {
				tr["status"] = "error"
			} else if st := structure.ProviderOption(p.ProviderOptions, "status", namespace, "bedrock").String(); st == "success" || st == "error" {
				tr["status"] = st
			}
		}
		out = append(out, map[string]any{"toolResult": tr})

		if cp := cachePointFromOptions(p.ProviderOptions, x.Call.Model); cp != nil {
			out = append(out, cp)
		}
	}
	return out, nil
}

func encodeToolResultContent(o *v4.LanguageModelToolResultOutput, docs *docNameTracker) ([]map[string]any, bool, error) {
	if o == nil {
		return []map[string]any{{"text": ""}}, false, nil
	}
	jsonItem := func(raw json.RawMessage) map[string]any {
		parsed := gjson.ParseBytes(raw)

		if parsed.IsObject() {
			return map[string]any{"json": json.RawMessage(parsed.Raw)}
		}
		return map[string]any{"text": strings.TrimSpace(string(raw))}
	}
	switch o.Type {
	case v4.LanguageModelToolResultOutputTypeText:
		var s string
		_ = json.Unmarshal(o.Value, &s)
		return []map[string]any{{"text": s}}, false, nil
	case v4.LanguageModelToolResultOutputTypeErrorText:
		var s string
		_ = json.Unmarshal(o.Value, &s)
		return []map[string]any{{"text": s}}, true, nil
	case v4.LanguageModelToolResultOutputTypeJSON:
		return []map[string]any{jsonItem(o.Value)}, false, nil
	case v4.LanguageModelToolResultOutputTypeErrorJSON:
		return []map[string]any{jsonItem(o.Value)}, true, nil
	case v4.LanguageModelToolResultOutputTypeExecutionDenied:
		reason := "Tool call execution denied."
		if o.Reason != nil && *o.Reason != "" {
			reason = *o.Reason
		}
		return []map[string]any{{"text": reason}}, true, nil
	case v4.LanguageModelToolResultOutputTypeContent:
		vals, err := composite.ToolResultContent(o)
		if err != nil {
			return nil, false, err
		}
		var out []map[string]any
		for _, it := range vals {
			switch it.Type {
			case v4.LanguageModelToolResultOutputContentValueTypeText:
				out = append(out, map[string]any{"text": structure.Deref(it.Text)})
			case v4.LanguageModelToolResultOutputContentValueTypeFile:
				blk, err := encodeMediaFileBlock(it.MediaType, it.Filename, it.Data, it.ProviderOptions, docs)
				if err != nil {
					return nil, false, err
				}
				out = append(out, blk)
			}
		}
		return out, false, nil
	default:
		return []map[string]any{{"text": string(o.Value)}}, false, nil
	}
}

// DecodePrompt decodes prompt from wire format.
func DecodePrompt(x *structure.Exchange) error {
	var prompt []composite.Message

	if sys := x.Wire.Get("system"); sys.IsArray() {
		for _, item := range sys.Array() {
			switch {
			case item.Get("text").Exists():
				prompt = append(prompt, composite.Message{
					Role:   v4.LanguageModelMessageRoleSystem,
					System: item.Get("text").String(),
				})
			case item.Get("guardContent").IsObject():
				gc := item.Get("guardContent")
				txt := gc.Get("text.text").String()
				opts := map[string]json.RawMessage{}
				mergeProviderOption(opts, namespace, "guardContent", json.RawMessage(gc.Raw))
				prompt = append(prompt, composite.Message{
					Role:            v4.LanguageModelMessageRoleSystem,
					System:          txt,
					ProviderOptions: opts,
				})
			case item.Get("cachePoint").IsObject():
				if len(prompt) > 0 && prompt[len(prompt)-1].Role == v4.LanguageModelMessageRoleSystem {
					prompt[len(prompt)-1].ProviderOptions = attachCachePointOptions(prompt[len(prompt)-1].ProviderOptions, item.Get("cachePoint"))
				}
			}
		}
	}

	toolNames := map[string]string{}
	rawMsgs := x.Wire.Get("messages")
	if !rawMsgs.IsArray() && rawMsgs.Exists() && rawMsgs.Type != gjson.Null {
		x.Tolerate("messages", structure.TolerateDropped)
	}
	for i, m := range rawMsgs.Array() {
		if !m.IsObject() {
			x.Tolerate(fmt.Sprintf("messages[%d]", i), structure.TolerateDropped)
			continue
		}
		role := m.Get("role").String()
		blocks := m.Get("content").Array()
		switch role {
		case "system":
			for _, b := range blocks {
				if b.Get("text").Exists() {
					prompt = append(prompt, composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: b.Get("text").String()})
				} else if b.Get("cachePoint").IsObject() && len(prompt) > 0 && prompt[len(prompt)-1].Role == v4.LanguageModelMessageRoleSystem {
					prompt[len(prompt)-1].ProviderOptions = attachCachePointOptions(prompt[len(prompt)-1].ProviderOptions, b.Get("cachePoint"))
				}
			}
		case "assistant":
			parts := decodeConverseAssistantBlocks(x, blocks, toolNames)
			if len(parts) > 0 {
				prompt = append(prompt, composite.Message{
					Role:      v4.LanguageModelMessageRoleAssistant,
					Assistant: parts,
				})
			}
		default:
			if role != "user" {
				x.Tolerate(fmt.Sprintf("messages[%d].role", i), structure.TolerateRoleAsUser)
			}
			msgs := decodeConverseUserBlocks(x, blocks, toolNames)
			prompt = append(prompt, msgs...)
		}
	}
	return x.Canonical.SetPrompt(prompt)
}

func decodeConverseUserBlocks(x *structure.Exchange, blocks []gjson.Result, toolNames map[string]string) []composite.Message {
	var toolParts []composite.ToolPart
	var userParts []composite.UserPart
	lastWasTool := false

	for _, b := range blocks {
		switch {
		case b.Get("cachePoint").IsObject():
			cp := b.Get("cachePoint")
			if lastWasTool && len(toolParts) > 0 {
				idx := len(toolParts) - 1
				toolParts[idx].ProviderOptions = attachCachePointOptions(toolParts[idx].ProviderOptions, cp)
			} else if len(userParts) > 0 {
				idx := len(userParts) - 1
				userParts[idx].ProviderOptions = attachCachePointOptions(userParts[idx].ProviderOptions, cp)
			}
		case b.Get("toolResult").IsObject():
			tr := b.Get("toolResult")
			id := tr.Get("toolUseId").String()
			name := toolNames[id]
			if name == "" {
				name = "tool"
			}
			out := decodeConverseToolResultOutput(tr)
			opts := map[string]json.RawMessage{}
			if st := tr.Get("status").String(); st != "" {
				mergeProviderOption(opts, namespace, "status", st)
			}
			tp := composite.ToolPart{
				LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
					Type:       v4.LanguageModelMessageToolContentTypeToolResult,
					ToolCallID: structure.Ptr(id),
					ToolName:   structure.Ptr(name),
					Output:     out,
				},
			}
			if len(opts) > 0 {
				tp.ProviderOptions = opts
			}
			toolParts = append(toolParts, tp)
			lastWasTool = true

		case b.Get("text").Exists():
			userParts = append(userParts, composite.UserPart{
				LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
					Type: v4.LanguageModelMessageUserContentTypeText,
					Text: structure.Ptr(b.Get("text").String()),
				},
			})
			lastWasTool = false

		case b.Get("image").IsObject():
			if up, ok := decodeConverseMediaPart("image", b.Get("image")); ok {
				userParts = append(userParts, up)
				lastWasTool = false
			}

		case b.Get("document").IsObject():
			if up, ok := decodeConverseDocumentPart(b.Get("document")); ok {
				userParts = append(userParts, up)
				lastWasTool = false
			}

		case b.Get("video").IsObject():
			if up, ok := decodeConverseMediaPart("video", b.Get("video")); ok {
				userParts = append(userParts, up)
				lastWasTool = false
			}

		case b.Get("audio").IsObject():
			if up, ok := decodeConverseMediaPart("audio", b.Get("audio")); ok {
				userParts = append(userParts, up)
				lastWasTool = false
			}

		case b.Get("guardContent").IsObject():
			gc := b.Get("guardContent")
			if gc.Get("text").IsObject() {
				opts := map[string]json.RawMessage{}
				mergeProviderOption(opts, namespace, "guardContent", json.RawMessage(gc.Raw))
				userParts = append(userParts, composite.UserPart{
					LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
						Type:            v4.LanguageModelMessageUserContentTypeText,
						Text:            structure.Ptr(gc.Get("text.text").String()),
						ProviderOptions: opts,
					},
				})
				lastWasTool = false
			} else if gc.Get("image").IsObject() {
				img := gc.Get("image")
				mt := mediaTypeFromImageFormat(img.Get("format").String())
				b64 := img.Get("source.bytes").String()
				if b64 != "" {
					opts := map[string]json.RawMessage{}
					mergeProviderOption(opts, namespace, "guardImage", true)
					userParts = append(userParts, composite.UserPart{
						LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
							Type:      v4.LanguageModelMessageUserContentTypeFile,
							MediaType: structure.Ptr(mt),
							Data: &v4.SharedFileData{
								Type: v4.SharedFileDataTypeData,
								Data: b64,
							},
							ProviderOptions: opts,
						},
					})
					lastWasTool = false
				}
			}

		case b.Get("citationsContent").IsObject():
			txt := joinCitationsText(b.Get("citationsContent"))
			if txt != "" {
				userParts = append(userParts, composite.UserPart{
					LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
						Type: v4.LanguageModelMessageUserContentTypeText,
						Text: structure.Ptr(txt),
					},
				})
				lastWasTool = false
			}
		default:
			x.Tolerate("messages[].content[]", structure.TolerateDropped)
		}
	}

	var msgs []composite.Message
	if len(toolParts) > 0 {
		msgs = append(msgs, composite.Message{Role: v4.LanguageModelMessageRoleTool, Tool: toolParts})
	}
	if len(userParts) > 0 {
		msgs = append(msgs, composite.Message{Role: v4.LanguageModelMessageRoleUser, User: userParts})
	}
	return msgs
}

func decodeConverseMediaPart(kind string, m gjson.Result) (composite.UserPart, bool) {
	format := m.Get("format").String()
	var mt string
	switch kind {
	case "image":
		mt = mediaTypeFromImageFormat(format)
	case "video":
		mt = mediaTypeFromVideoFormat(format)
	case "audio":
		mt = mediaTypeFromAudioFormat(format)
	}
	src := m.Get("source")
	var data *v4.SharedFileData
	var opts map[string]json.RawMessage
	switch {
	case src.Get("bytes").String() != "":
		data = &v4.SharedFileData{
			Type: v4.SharedFileDataTypeData,
			Data: src.Get("bytes").String(),
		}
	case src.Get("s3Location.uri").String() != "":
		uri := src.Get("s3Location.uri").String()
		data = &v4.SharedFileData{
			Type: v4.SharedFileDataTypeURL,
			URL:  structure.Ptr(uri),
		}
		if owner := src.Get("s3Location.bucketOwner").String(); owner != "" {
			opts = map[string]json.RawMessage{}
			mergeProviderOption(opts, namespace, "bucketOwner", owner)
		}
	default:
		return composite.UserPart{}, false
	}
	return composite.UserPart{
		LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
			Type:            v4.LanguageModelMessageUserContentTypeFile,
			MediaType:       structure.Ptr(mt),
			Data:            data,
			ProviderOptions: opts,
		},
	}, true
}

func decodeConverseDocumentPart(doc gjson.Result) (composite.UserPart, bool) {
	format := doc.Get("format").String()
	if format == "" {
		format = "txt"
	}
	mt := mediaTypeFromDocumentFormat(format)
	name := doc.Get("name").String()
	src := doc.Get("source")
	var data *v4.SharedFileData
	opts := map[string]json.RawMessage{}
	switch {
	case src.Get("bytes").String() != "":
		data = &v4.SharedFileData{
			Type: v4.SharedFileDataTypeData,
			Data: src.Get("bytes").String(),
		}
	case src.Get("text").Exists():
		return composite.UserPart{
			LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type: v4.LanguageModelMessageUserContentTypeText,
				Text: structure.Ptr(src.Get("text").String()),
			},
		}, true
	case src.Get("content").IsArray():
		var sb strings.Builder
		src.Get("content").ForEach(func(_, c gjson.Result) bool {
			sb.WriteString(c.Get("text").String())
			return true
		})
		return composite.UserPart{
			LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type: v4.LanguageModelMessageUserContentTypeText,
				Text: structure.Ptr(sb.String()),
			},
		}, true
	case src.Get("s3Location.uri").String() != "":
		uri := src.Get("s3Location.uri").String()
		data = &v4.SharedFileData{
			Type: v4.SharedFileDataTypeURL,
			URL:  structure.Ptr(uri),
		}
		if owner := src.Get("s3Location.bucketOwner").String(); owner != "" {
			mergeProviderOption(opts, namespace, "bucketOwner", owner)
		}
	default:
		return composite.UserPart{}, false
	}
	if ctxStr := doc.Get("context").String(); ctxStr != "" {
		mergeProviderOption(opts, namespace, "documentContext", ctxStr)
	}
	if doc.Get("citations.enabled").Bool() {
		mergeProviderOption(opts, namespace, "citationsEnabled", true)
	}
	var fn *string
	if name != "" {
		fn = structure.Ptr(name + "." + format)
	}
	if len(opts) == 0 {
		opts = nil
	}
	return composite.UserPart{
		LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
			Type:            v4.LanguageModelMessageUserContentTypeFile,
			MediaType:       structure.Ptr(mt),
			Filename:        fn,
			Data:            data,
			ProviderOptions: opts,
		},
	}, true
}

func decodeConverseToolResultOutput(tr gjson.Result) *v4.LanguageModelToolResultOutput {
	isErr := tr.Get("status").String() == "error"
	arr := tr.Get("content").Array()
	if len(arr) == 1 {
		first := arr[0]
		if first.Get("text").Exists() {
			raw, _ := json.Marshal(first.Get("text").String())
			typ := v4.LanguageModelToolResultOutputTypeText
			if isErr {
				typ = v4.LanguageModelToolResultOutputTypeErrorText
			}
			return &v4.LanguageModelToolResultOutput{Type: typ, Value: raw}
		}
		if first.Get("json").Exists() {
			typ := v4.LanguageModelToolResultOutputTypeJSON
			if isErr {
				typ = v4.LanguageModelToolResultOutputTypeErrorJSON
			}
			return &v4.LanguageModelToolResultOutput{Type: typ, Value: json.RawMessage(first.Get("json").Raw)}
		}
	}
	var contentItems []map[string]any
	for _, c := range arr {
		switch {
		case c.Get("text").Exists():
			contentItems = append(contentItems, map[string]any{"type": "text", "text": c.Get("text").String()})
		case c.Get("json").Exists():
			contentItems = append(contentItems, map[string]any{"type": "text", "text": c.Get("json").Raw})
		case c.Get("image").IsObject():
			img := c.Get("image")
			if b64 := img.Get("source.bytes").String(); b64 != "" {
				contentItems = append(contentItems, map[string]any{
					"type":      "file-data",
					"mediaType": mediaTypeFromImageFormat(img.Get("format").String()),
					"data":      b64,
				})
			}
		case c.Get("document").IsObject():
			doc := c.Get("document")
			if b64 := doc.Get("source.bytes").String(); b64 != "" {
				contentItems = append(contentItems, map[string]any{
					"type":      "file-data",
					"mediaType": mediaTypeFromDocumentFormat(doc.Get("format").String()),
					"filename":  doc.Get("name").String(),
					"data":      b64,
				})
			}
		}
	}
	if len(contentItems) == 0 {
		raw, _ := json.Marshal("")
		typ := v4.LanguageModelToolResultOutputTypeText
		if isErr {
			typ = v4.LanguageModelToolResultOutputTypeErrorText
		}
		return &v4.LanguageModelToolResultOutput{Type: typ, Value: raw}
	}
	raw, _ := json.Marshal(contentItems)
	return &v4.LanguageModelToolResultOutput{Type: v4.LanguageModelToolResultOutputTypeContent, Value: raw}
}

func decodeConverseAssistantBlocks(x *structure.Exchange, blocks []gjson.Result, toolNames map[string]string) []composite.AssistantPart {
	var parts []composite.AssistantPart
	for _, b := range blocks {
		switch {
		case b.Get("cachePoint").IsObject():
			if len(parts) > 0 {
				idx := len(parts) - 1
				parts[idx].ProviderOptions = attachCachePointOptions(parts[idx].ProviderOptions, b.Get("cachePoint"))
			}
		case b.Get("text").Exists():
			txt := b.Get("text").String()
			parts = append(parts, composite.AssistantPart{
				LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type: v4.LanguageModelMessageAssistantContentTypeText,
					Text: structure.Ptr(txt),
				},
			})
		case b.Get("reasoningContent").IsObject():
			rc := b.Get("reasoningContent")
			opts := map[string]json.RawMessage{}
			var txt string
			if red := rc.Get("redactedContent"); red.Exists() && red.String() != "" {
				mergeProviderOption(opts, structure.BedrockThinkingNamespace(x.Call.Model), "redactedData", red.String())
			} else if rt := rc.Get("reasoningText"); rt.IsObject() {
				txt = rt.Get("text").String()
				if sig := rt.Get("signature").String(); sig != "" {
					mergeProviderOption(opts, structure.BedrockThinkingNamespace(x.Call.Model), "signature", sig)
				}
			}
			ap := composite.AssistantPart{
				LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type: v4.LanguageModelMessageAssistantContentTypeReasoning,
					Text: structure.Ptr(txt),
				},
			}
			if len(opts) > 0 {
				ap.ProviderOptions = opts
			}
			parts = append(parts, ap)

		case b.Get("toolUse").IsObject():
			tu := b.Get("toolUse")
			id := tu.Get("toolUseId").String()
			name := tu.Get("name").String()
			toolNames[id] = name
			inputRaw := json.RawMessage("{}")
			if inp := tu.Get("input"); inp.Exists() && inp.Type != gjson.Null {
				if inp.IsObject() {
					inputRaw = json.RawMessage(inp.Raw)
				} else {
					rawStr, _ := json.Marshal(inp.Raw)
					inputRaw = rawStr
					x.Warn(structure.Warning{Type: "compatibility", Feature: structure.FeatureToolArgumentsVerbatim, Details: id})
				}
			}
			ap := composite.AssistantPart{
				LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type:       v4.LanguageModelMessageAssistantContentTypeToolCall,
					ToolCallID: structure.Ptr(id),
					ToolName:   structure.Ptr(name),
					Input:      inputRaw,
				},
			}
			if tu.Get("type").String() == "server_tool_use" {
				ap.ProviderExecuted = structure.Ptr(true)
				opts := map[string]json.RawMessage{}
				mergeProviderOption(opts, namespace, "type", "server_tool_use")
				ap.ProviderOptions = opts
			}
			parts = append(parts, ap)

		case b.Get("citationsContent").IsObject():
			cc := b.Get("citationsContent")
			txt := joinCitationsText(cc)
			cits := extractConverseCitations(cc.Get("citations"), len(txt))
			ap := composite.AssistantPart{
				LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
					Type: v4.LanguageModelMessageAssistantContentTypeText,
					Text: structure.Ptr(txt),
				},
			}
			if len(cits) > 0 {
				ap.Ext = &composite.PartExt{Citation: cits}
			}
			parts = append(parts, ap)
		default:
			x.Tolerate("messages[].content[]", structure.TolerateDropped)
		}
	}
	return parts
}

func joinCitationsText(cc gjson.Result) string {
	var sb strings.Builder
	cc.Get("content").ForEach(func(_, item gjson.Result) bool {
		sb.WriteString(item.Get("text").String())
		return true
	})
	return sb.String()
}

func extractConverseCitations(citations gjson.Result, textByteLen int) []ext.Citation {
	if !citations.IsArray() {
		return nil
	}
	var out []ext.Citation
	citations.ForEach(func(_, c gjson.Result) bool {
		cit := ext.Citation{
			Anchor: &ext.CitationAnchor{Start: 0, End: int64(textByteLen)},
		}
		if title := c.Get("title").String(); title != "" {
			cit.Title = structure.Ptr(title)
		}
		if u := c.Get("location.web.url").String(); u != "" {
			cit.URL = structure.Ptr(u)
		} else if src := c.Get("source").String(); strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
			cit.URL = structure.Ptr(src)
		}
		var snippet strings.Builder
		c.Get("sourceContent").ForEach(func(_, sc gjson.Result) bool {
			snippet.WriteString(sc.Get("text").String())
			return true
		})
		if snippet.Len() > 0 {
			cit.CitedText = structure.Ptr(snippet.String())
		}
		if cit.URL != nil || cit.Title != nil || cit.CitedText != nil {
			out = append(out, cit)
		}
		return true
	})
	return out
}

func imageFormat(mt string) string {
	switch mt {
	case "image/png":
		return "png"
	case "image/jpeg", "image/jpg":
		return "jpeg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	}
	return ""
}

func mediaTypeFromImageFormat(f string) string {
	switch strings.ToLower(f) {
	case "jpeg", "jpg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	default:
		return "image/png"
	}
}

func documentFormat(mt, filename string) string {
	switch mt {
	case "application/pdf":
		return "pdf"
	case "text/csv":
		return "csv"
	case "application/msword":
		return "doc"
	case "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		return "docx"
	case "application/vnd.ms-excel":
		return "xls"
	case "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":
		return "xlsx"
	case "text/html":
		return "html"
	case "text/plain":
		return "txt"
	case "text/markdown", "text/x-markdown":
		return "md"
	}
	if idx := strings.LastIndexByte(filename, '.'); idx >= 0 {
		switch strings.ToLower(filename[idx+1:]) {
		case "pdf", "csv", "doc", "docx", "xls", "xlsx", "html", "txt", "md":
			return strings.ToLower(filename[idx+1:])
		case "htm":
			return "html"
		case "markdown":
			return "md"
		}
	}
	return ""
}

func mediaTypeFromDocumentFormat(f string) string {
	switch strings.ToLower(f) {
	case "pdf":
		return "application/pdf"
	case "csv":
		return "text/csv"
	case "doc":
		return "application/msword"
	case "docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case "xls":
		return "application/vnd.ms-excel"
	case "xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case "html":
		return "text/html"
	case "md":
		return "text/markdown"
	default:
		return "text/plain"
	}
}

func videoFormat(mt, filename string) string {
	switch mt {
	case "video/mp4":
		return "mp4"
	case "video/webm":
		return "webm"
	case "video/quicktime", "video/mov":
		return "mov"
	case "video/x-matroska", "video/mkv":
		return "mkv"
	case "video/x-flv", "video/flv":
		return "flv"
	case "video/mpeg", "video/mpg":
		return "mpeg"
	case "video/x-ms-wmv", "video/wmv":
		return "wmv"
	case "video/3gpp", "video/three_gp":
		return "three_gp"
	}
	if idx := strings.LastIndexByte(filename, '.'); idx >= 0 {
		switch strings.ToLower(filename[idx+1:]) {
		case "mkv", "mov", "mp4", "webm", "flv", "mpeg", "mpg", "wmv":
			return strings.ToLower(filename[idx+1:])
		case "3gp":
			return "three_gp"
		}
	}
	return ""
}

func mediaTypeFromVideoFormat(f string) string {
	switch strings.ToLower(f) {
	case "webm":
		return "video/webm"
	case "mov":
		return "video/quicktime"
	case "mkv":
		return "video/x-matroska"
	case "flv":
		return "video/x-flv"
	case "mpeg", "mpg":
		return "video/mpeg"
	case "wmv":
		return "video/x-ms-wmv"
	case "three_gp":
		return "video/3gpp"
	default:
		return "video/mp4"
	}
}

func audioFormat(mt, filename string) string {
	switch mt {
	case "audio/mpeg", "audio/mp3":
		return "mp3"
	case "audio/opus":
		return "opus"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return "wav"
	case "audio/aac":
		return "aac"
	case "audio/x-aac":
		return "x-aac"
	case "audio/flac", "audio/x-flac":
		return "flac"
	case "audio/mp4":
		return "mp4"
	case "audio/x-m4a", "audio/m4a":
		return "m4a"
	case "audio/ogg", "audio/vorbis":
		return "ogg"
	case "audio/webm":
		return "webm"
	case "audio/pcm", "audio/l16":
		return "pcm"
	}
	if idx := strings.LastIndexByte(filename, '.'); idx >= 0 {
		switch strings.ToLower(filename[idx+1:]) {
		case "mp3", "opus", "wav", "aac", "flac", "mp4", "ogg", "mkv", "mka", "m4a", "mpeg", "mpga", "pcm", "webm":
			return strings.ToLower(filename[idx+1:])
		}
	}
	return ""
}

func mediaTypeFromAudioFormat(f string) string {
	switch strings.ToLower(f) {
	case "mp3", "mpeg", "mpga":
		return "audio/mpeg"
	case "opus":
		return "audio/opus"
	case "aac", "x-aac":
		return "audio/aac"
	case "flac":
		return "audio/flac"
	case "mp4", "m4a":
		return "audio/mp4"
	case "ogg":
		return "audio/ogg"
	case "webm":
		return "audio/webm"
	case "pcm":
		return "audio/pcm"
	default:
		return "audio/wav"
	}
}
