// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse

import (
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var validConverseStopReasons = map[string]bool{
	"end_turn":                      true,
	"tool_use":                      true,
	"max_tokens":                    true,
	"stop_sequence":                 true,
	"guardrail_intervened":          true,
	"content_filtered":              true,
	"malformed_model_output":        true,
	"malformed_tool_use":            true,
	"model_context_window_exceeded": true,
}

// MapFinishReason handles map finish reason.
func MapFinishReason(stopReason string, hasToolUse bool) v4.LanguageModelFinishReasonUnified {
	if hasToolUse {
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	}
	switch stopReason {
	case "end_turn", "stop_sequence":
		return v4.LanguageModelFinishReasonUnifiedStop
	case "tool_use":
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	case "max_tokens", "model_context_window_exceeded":
		return v4.LanguageModelFinishReasonUnifiedLength
	case "content_filtered", "guardrail_intervened":
		return v4.LanguageModelFinishReasonUnifiedContentFilter
	case "malformed_model_output", "malformed_tool_use", "service_unavailable", "invalid_query":
		return v4.LanguageModelFinishReasonUnifiedError
	default:
		return v4.LanguageModelFinishReasonUnifiedOther
	}
}

// WireStopReason handles wire stop reason.
func WireStopReason(fr *v4.LanguageModelFinishReason, hasToolUse bool) string {
	if hasToolUse {
		return "tool_use"
	}
	if fr == nil {
		return "end_turn"
	}
	if fr.Raw != nil && validConverseStopReasons[*fr.Raw] {
		if *fr.Raw == "tool_use" && fr.Unified != v4.LanguageModelFinishReasonUnifiedToolCalls {

		} else {
			return *fr.Raw
		}
	}
	switch fr.Unified {
	case v4.LanguageModelFinishReasonUnifiedToolCalls:
		return "tool_use"
	case v4.LanguageModelFinishReasonUnifiedLength:
		return "max_tokens"
	case v4.LanguageModelFinishReasonUnifiedContentFilter:
		return "content_filtered"
	case v4.LanguageModelFinishReasonUnifiedError:
		return "malformed_model_output"
	default:
		return "end_turn"
	}
}

func HasClientToolUse(blocks gjson.Result) bool {
	found := false
	blocks.ForEach(func(_, b gjson.Result) bool {
		if tu := b.Get("toolUse"); tu.IsObject() && tu.Get("type").String() != "server_tool_use" {
			found = true
			return false
		}
		return true
	})
	return found
}

// DecodeContent decodes content from wire format.
func DecodeContent(x *structure.Exchange) error {
	blocks := x.Wire.Get("output.message.content")
	var content []composite.Content
	var imageCount int64
	seenSources := map[string]bool{}

	blocks.ForEach(func(_, b gjson.Result) bool {
		switch {
		case b.Get("text").Exists():
			content = append(content, composite.Content{
				LanguageModelContent: v4.LanguageModelContent{
					Type: v4.LanguageModelContentTypeText,
					Text: structure.Ptr(b.Get("text").String()),
				},
			})

		case b.Get("reasoningContent").IsObject():
			rc := b.Get("reasoningContent")
			md := map[string]json.RawMessage{}
			var txt string
			if red := rc.Get("redactedContent"); red.Exists() && red.String() != "" {
				mergeProviderOption(md, structure.BedrockThinkingNamespace(x.Call.Model), "redactedData", red.String())
			} else if rt := rc.Get("reasoningText"); rt.IsObject() {
				txt = rt.Get("text").String()
				if sig := rt.Get("signature").String(); sig != "" {
					mergeProviderOption(md, structure.BedrockThinkingNamespace(x.Call.Model), "signature", sig)
				}
			}
			c := composite.Content{
				LanguageModelContent: v4.LanguageModelContent{
					Type: v4.LanguageModelContentTypeReasoning,
					Text: structure.Ptr(txt),
				},
			}
			if len(md) > 0 {
				c.ProviderMetadata = md
			}
			content = append(content, c)

		case b.Get("toolUse").IsObject():
			tu := b.Get("toolUse")
			id := tu.Get("toolUseId").String()
			name := tu.Get("name").String()
			if restored := restoredToolNamesFromCall(x.Call)[name]; restored != "" {
				name = restored
			}
			inpStr := "{}"
			if inp := tu.Get("input"); inp.Exists() && inp.Type != gjson.Null {
				if inp.IsObject() {
					inpStr = inp.Raw
				} else {
					bRaw, _ := json.Marshal(map[string]any{"input": inp.Raw})
					inpStr = string(bRaw)
				}
			}
			c := composite.Content{
				LanguageModelContent: v4.LanguageModelContent{
					Type:       v4.LanguageModelContentTypeToolCall,
					ToolCallID: structure.Ptr(id),
					ToolName:   structure.Ptr(name),
					Input:      structure.Ptr(inpStr),
				},
			}
			if tu.Get("type").String() == "server_tool_use" {
				c.ProviderExecuted = structure.Ptr(true)
				c.Ext = &composite.PartExt{
					ServerToolCall: &ext.ServerToolCall{Native: []byte(b.Raw)},
				}
			}
			content = append(content, c)

		case b.Get("citationsContent").IsObject():
			cc := b.Get("citationsContent")
			txt := joinCitationsText(cc)
			cits := extractConverseCitations(cc.Get("citations"), len(txt))
			c := composite.Content{
				LanguageModelContent: v4.LanguageModelContent{
					Type: v4.LanguageModelContentTypeText,
					Text: structure.Ptr(txt),
				},
			}
			if len(cits) > 0 {
				c.Ext = &composite.PartExt{Citation: cits}
			}
			content = append(content, c)
			cc.Get("citations").ForEach(func(_, cit gjson.Result) bool {
				if src, ok := citationToSourceContent(cit, seenSources); ok {
					content = append(content, composite.Content{LanguageModelContent: src})
				}
				return true
			})

		case b.Get("image").IsObject():
			img := b.Get("image")
			mt := mediaTypeFromImageFormat(img.Get("format").String())
			switch {
			case img.Get("source.bytes").String() != "":
				imageCount++
				content = append(content, composite.Content{
					LanguageModelContent: v4.LanguageModelContent{
						Type:      v4.LanguageModelContentTypeFile,
						MediaType: structure.Ptr(mt),
						Data: &v4.LanguageModelContentData{
							Type: v4.LanguageModelContentDataTypeData,
							Data: img.Get("source.bytes").String(),
						},
					},
				})
			case img.Get("source.s3Location.uri").String() != "":
				imageCount++
				content = append(content, composite.Content{
					LanguageModelContent: v4.LanguageModelContent{
						Type:      v4.LanguageModelContentTypeFile,
						MediaType: structure.Ptr(mt),
						Data: &v4.LanguageModelContentData{
							Type: v4.LanguageModelContentDataTypeURL,
							URL:  structure.Ptr(img.Get("source.s3Location.uri").String()),
						},
					},
				})
			}
		}
		return true
	})

	if content == nil {
		content = []composite.Content{}
	}
	if imageCount > 0 {
		if err := x.Canonical.Set("ext.UsageExtension.imageOutputCount", imageCount); err != nil {
			return err
		}
	}
	return x.Canonical.SetContent(content)
}

func citationToSourceContent(cit gjson.Result, seen map[string]bool) (v4.LanguageModelContent, bool) {
	url := cit.Get("location.web.url").String()
	if url == "" {
		if s := cit.Get("source").String(); strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
			url = s
		}
	}
	title := cit.Get("title").String()
	if url != "" {
		if seen[url] {
			return v4.LanguageModelContent{}, false
		}
		seen[url] = true
		c := v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeSource,
			SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL),
			ID:         structure.Ptr(structure.GenerateID()),
			URL:        structure.Ptr(url),
		}
		if title != "" {
			c.Title = structure.Ptr(title)
		}
		return c, true
	}
	if title != "" || cit.Get("location.documentPage").IsObject() || cit.Get("location.documentChar").IsObject() || cit.Get("location.documentChunk").IsObject() {
		key := "doc:" + title + ":" + cit.Get("location").Raw
		if seen[key] {
			return v4.LanguageModelContent{}, false
		}
		seen[key] = true
		if title == "" {
			title = "document"
		}
		return v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeSource,
			SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeDocument),
			ID:         structure.Ptr(structure.GenerateID()),
			MediaType:  structure.Ptr("text/plain"),
			Title:      structure.Ptr(title),
		}, true
	}
	return v4.LanguageModelContent{}, false
}

// EncodeContent encodes content into wire format.
func EncodeContent(x *structure.Exchange) error {
	var items []composite.Content
	if raw := x.Canonical.Get("content"); raw.Exists() && raw.Type != gjson.Null {
		if err := json.Unmarshal([]byte(raw.Raw), &items); err != nil {
			return err
		}
	}
	blocks := make([]map[string]any, 0, len(items))
	for _, c := range items {
		switch c.Type {
		case v4.LanguageModelContentTypeText:
			txt := structure.Deref(c.Text)
			if c.Ext != nil && len(c.Ext.Citation) > 0 {
				cits := make([]map[string]any, 0, len(c.Ext.Citation))
				for _, ci := range c.Ext.Citation {
					entry := map[string]any{}
					if ci.Title != nil && *ci.Title != "" {
						entry["title"] = *ci.Title
					}
					if ci.URL != nil && *ci.URL != "" {
						entry["source"] = *ci.URL
						entry["location"] = map[string]any{"web": map[string]any{"url": *ci.URL}}
					}
					if ci.CitedText != nil && *ci.CitedText != "" {
						entry["sourceContent"] = []map[string]any{{"text": *ci.CitedText}}
					}
					if len(entry) > 0 {
						cits = append(cits, entry)
					}
				}
				blocks = append(blocks, map[string]any{
					"citationsContent": map[string]any{
						"content":   []map[string]any{{"text": txt}},
						"citations": cits,
					},
				})
			} else if txt != "" {
				blocks = append(blocks, map[string]any{"text": txt})
			}

		case v4.LanguageModelContentTypeReasoning:
			redacted := structure.BedrockThinkingOption(c.ProviderMetadata, "redactedData", x.Call.Model)
			sig := structure.BedrockThinkingOption(c.ProviderMetadata, "signature", x.Call.Model)
			txt := structure.Deref(c.Text)
			switch {
			case redacted.Exists() && redacted.String() != "":
				blocks = append(blocks, map[string]any{
					"reasoningContent": map[string]any{"redactedContent": redacted.String()},
				})
			case txt != "" || (sig.Exists() && sig.String() != ""):
				rt := map[string]any{"text": txt}
				if sig.Exists() && sig.String() != "" {
					rt["signature"] = sig.String()
				}
				blocks = append(blocks, map[string]any{
					"reasoningContent": map[string]any{"reasoningText": rt},
				})
			}

		case v4.LanguageModelContentTypeToolCall:
			if structure.Deref(c.ProviderExecuted) {
				if c.Ext != nil && c.Ext.ServerToolCall != nil && gjson.ParseBytes(c.Ext.ServerToolCall.Native).Get("toolUse").IsObject() {
					var native map[string]any
					if err := json.Unmarshal(c.Ext.ServerToolCall.Native, &native); err == nil {
						blocks = append(blocks, native)
					}
				}
				continue
			}
			inpRaw := json.RawMessage(structure.Deref(c.Input))
			if !gjson.ValidBytes(inpRaw) || !gjson.ParseBytes(inpRaw).IsObject() {
				inpRaw = json.RawMessage("{}")
			}
			blocks = append(blocks, map[string]any{
				"toolUse": map[string]any{
					"toolUseId": sanitizeToolID(structure.Deref(c.ToolCallID)),
					"name":      sanitizeToolName(structure.Deref(c.ToolName)),
					"input":     inpRaw,
				},
			})

		case v4.LanguageModelContentTypeFile:
			if g, ok := structure.GeneratedImageOf(structure.Deref(c.MediaType), c.Data); ok {
				if g.Base64 != "" && imageFormat(g.MediaType) != "" {
					blocks = append(blocks, map[string]any{
						"image": map[string]any{
							"format": imageFormat(g.MediaType),
							"source": map[string]any{"bytes": g.Base64},
						},
					})
				} else if g.URL != "" {
					blocks = append(blocks, map[string]any{"text": g.Markdown()})
				}
			}
		}
	}
	msg := map[string]any{
		"role":    "assistant",
		"content": blocks,
	}
	raw, err := structure.MarshalRaw(msg)
	if err != nil {
		return err
	}
	return x.Wire.SetRaw("output.message", raw)
}

// DecodeFinishReason decodes finish reason from wire format.
func DecodeFinishReason(x *structure.Exchange) error {
	stop := x.Wire.Get("stopReason").String()
	hasTool := HasClientToolUse(x.Wire.Get("output.message.content"))
	fr := v4.LanguageModelFinishReason{
		Unified: MapFinishReason(stop, hasTool),
	}
	if stop != "" {
		fr.Raw = structure.Ptr(stop)
	}
	return x.Canonical.Set("finishReason", fr)
}

// EncodeFinishReason encodes finish reason into wire format.
func EncodeFinishReason(x *structure.Exchange) error {
	var fr *v4.LanguageModelFinishReason
	if raw := x.Canonical.Get("finishReason"); raw.IsObject() {
		fr = &v4.LanguageModelFinishReason{}
		if err := json.Unmarshal([]byte(raw.Raw), fr); err != nil {
			return err
		}
	}
	hasTool := false
	x.Canonical.Get("content").ForEach(func(_, c gjson.Result) bool {
		if c.Get("type").String() == "tool-call" && !c.Get("providerExecuted").Bool() {
			hasTool = true
			return false
		}
		return true
	})
	return x.Wire.Set("stopReason", WireStopReason(fr, hasTool))
}

// DecodeResponseMetadata decodes response metadata from wire format.
func DecodeResponseMetadata(x *structure.Exchange) error {
	if x.Wire.Header != nil {
		if reqID := strings.TrimSpace(x.Wire.Header.Get("X-Amzn-Requestid")); reqID != "" {
			if err := x.Canonical.Set("response.id", reqID); err != nil {
				return err
			}
		}
	}
	modelID := x.Wire.Get("trace.promptRouter.invokedModelId").String()
	if modelID == "" {
		modelID = x.Call.Model
	}
	if modelID != "" {
		if err := x.Canonical.Set("response.modelId", modelID); err != nil {
			return err
		}
	}
	return nil
}

// EncodeResponseMetadata encodes response metadata into wire format.
func EncodeResponseMetadata(x *structure.Exchange) error {
	if id := x.Canonical.Get("response.id").String(); id != "" {
		if x.Wire.Header != nil {
			x.Wire.Header.Set("X-Amzn-Requestid", id)
		}
	}
	return nil
}

// DecodeProviderMetadata decodes provider metadata from wire format.
func DecodeProviderMetadata(x *structure.Exchange) error {
	md := map[string]any{}
	if lat := x.Wire.Get("metrics.latencyMs"); lat.Exists() && lat.Type != gjson.Null {
		md["latencyMs"] = lat.Int()
	}
	if st := x.Wire.Get("serviceTier.type").String(); st != "" {
		md["serviceTier"] = st
	}
	if pc := x.Wire.Get("performanceConfig"); pc.IsObject() {
		md["performanceConfig"] = json.RawMessage(pc.Raw)
	}
	if tr := x.Wire.Get("trace"); tr.IsObject() {
		md["trace"] = json.RawMessage(tr.Raw)
	}
	if amrf := x.Wire.Get("additionalModelResponseFields"); amrf.Exists() && amrf.Type != gjson.Null {
		md["additionalModelResponseFields"] = json.RawMessage(amrf.Raw)
	}
	if len(md) == 0 {
		return nil
	}
	return x.Canonical.Set("providerMetadata."+namespace, md)
}

// EncodeProviderMetadata encodes provider metadata into wire format.
func EncodeProviderMetadata(x *structure.Exchange) error {
	md := x.Canonical.Get("providerMetadata." + namespace)
	if !md.IsObject() {
		md = x.Canonical.Get("providerMetadata.bedrock")
	}
	if !md.IsObject() {
		return nil
	}
	if lat := md.Get("latencyMs"); lat.Exists() && lat.Type != gjson.Null {
		if err := x.Wire.Set("metrics.latencyMs", lat.Int()); err != nil {
			return err
		}
	}
	if st := normalizeServiceTier(md.Get("serviceTier").String()); st != "" {
		if err := x.Wire.Set("serviceTier.type", st); err != nil {
			return err
		}
	}
	if pc := md.Get("performanceConfig"); pc.IsObject() {
		if err := x.Wire.SetRaw("performanceConfig", []byte(pc.Raw)); err != nil {
			return err
		}
	}
	if tr := md.Get("trace"); tr.IsObject() {
		if err := x.Wire.SetRaw("trace", []byte(tr.Raw)); err != nil {
			return err
		}
	}
	if amrf := md.Get("additionalModelResponseFields"); amrf.Exists() && amrf.Type != gjson.Null {
		if err := x.Wire.SetRaw("additionalModelResponseFields", []byte(amrf.Raw)); err != nil {
			return err
		}
	}
	return nil
}
