// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package coherechat

import (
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

// MapFinishReason handles map finish reason.
func MapFinishReason(raw string) v4.LanguageModelFinishReasonUnified {
	switch raw {
	case "COMPLETE", "STOP_SEQUENCE":
		return v4.LanguageModelFinishReasonUnifiedStop
	case "MAX_TOKENS":
		return v4.LanguageModelFinishReasonUnifiedLength
	case "TOOL_CALL":
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	case "ERROR":
		return v4.LanguageModelFinishReasonUnifiedError
	case "TIMEOUT":
		return v4.LanguageModelFinishReasonUnifiedOther
	}
	return v4.LanguageModelFinishReasonUnifiedOther
}

func wireFinishReason(u v4.LanguageModelFinishReasonUnified) string {
	switch u {
	case v4.LanguageModelFinishReasonUnifiedLength:
		return "MAX_TOKENS"
	case v4.LanguageModelFinishReasonUnifiedToolCalls:
		return "TOOL_CALL"
	case v4.LanguageModelFinishReasonUnifiedError:
		return "ERROR"
	default:
		return "COMPLETE"
	}
}

func numAsInt64(v gjson.Result) int64 {
	if v.Type != gjson.Number {
		return 0
	}
	f := v.Float()
	if !(f > 0) {
		return 0
	}
	if f >= float64(math.MaxInt64) {
		return math.MaxInt64
	}
	if !strings.ContainsAny(v.Raw, ".eE") {
		return max(v.Int(), 0)
	}
	return int64(f)
}

// ParseUsage parses usage from its wire or text representation.
func ParseUsage(u gjson.Result) v4.LanguageModelUsage {
	inTok := numAsInt64(u.Get("tokens.input_tokens"))
	if inTok == 0 {
		inTok = numAsInt64(u.Get("billed_units.input_tokens"))
	}
	outTok := numAsInt64(u.Get("tokens.output_tokens"))
	if outTok == 0 {
		outTok = numAsInt64(u.Get("billed_units.output_tokens"))
	}
	cached := numAsInt64(u.Get("cached_tokens"))
	var res v4.LanguageModelUsage
	res.InputTokens.Total = structure.Ptr(inTok)
	res.InputTokens.NoCache = structure.Ptr(max(inTok-cached, 0))
	res.InputTokens.CacheRead = structure.Ptr(cached)
	res.OutputTokens.Total = structure.Ptr(outTok)
	res.OutputTokens.Text = structure.Ptr(outTok)
	res.Raw = json.RawMessage(u.Raw)
	return res
}

func buildWireUsage(u *v4.LanguageModelUsage) map[string]any {
	var inTok, outTok, cached int64
	if u != nil {
		inTok = structure.Deref(u.InputTokens.Total)
		outTok = structure.Deref(u.OutputTokens.Total)
		cached = structure.Deref(u.InputTokens.CacheRead)
	}
	billedIn := max(inTok-cached, 0)
	out := map[string]any{
		"billed_units": map[string]any{
			"input_tokens":  billedIn,
			"output_tokens": outTok,
		},
		"tokens": map[string]any{
			"input_tokens":  inTok,
			"output_tokens": outTok,
		},
	}
	if cached > 0 {
		out["cached_tokens"] = cached
	}
	return out
}

// DecodeResponseContent decodes response content from wire format.
func DecodeResponseContent(x *structure.Exchange) error {
	doc := gjson.ParseBytes(x.Wire.Bytes())
	msg := doc.Get("message")
	if !msg.IsObject() {
		if errMsg := doc.Get("message"); errMsg.Type == gjson.String && errMsg.Str != "" {
			return fmt.Errorf("cohere upstream error: %s", errMsg.Str)
		}
		return fmt.Errorf("cohere response missing message object")
	}

	var out []composite.Content
	textIndexByContentIdx := map[int]int{}
	lastText := -1
	hasReasoning := false

	for idx, b := range msg.Get("content").Array() {
		switch b.Get("type").String() {
		case "thinking":
			if th := b.Get("thinking").String(); th != "" {
				hasReasoning = true
				out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
					Type: v4.LanguageModelContentTypeReasoning,
					Text: structure.Ptr(th),
				}})
			}
		case "text", "":
			if t := b.Get("text").String(); t != "" {
				lastText = len(out)
				textIndexByContentIdx[idx] = lastText
				out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
					Type: v4.LanguageModelContentTypeText,
					Text: structure.Ptr(t),
				}})
			}
		}
	}

	tp := msg.Get("tool_plan").String()
	calls := msg.Get("tool_calls").Array()
	if tp != "" && !hasReasoning {
		out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeReasoning,
			Text: structure.Ptr(tp),
		}})
	}

	seenIDs := map[string]bool{}
	for i, tc := range calls {
		id := tc.Get("id").String()
		if id == "" || seenIDs[id] {
			id = "call_" + structure.GenerateID()
		}
		seenIDs[id] = true
		argStr := normalizeCohereArguments(tc.Get("function.arguments"))
		item := composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeToolCall,
			ToolCallID: structure.Ptr(id),
			ToolName:   structure.Ptr(tc.Get("function.name").String()),
			Input:      structure.Ptr(argStr),
		}}
		if i == 0 && tp != "" {
			if raw, err := structure.MarshalRaw(map[string]string{"toolPlan": tp}); err == nil {
				item.ProviderMetadata = map[string]json.RawMessage{namespace: raw}
			}
		}
		out = append(out, item)
	}

	seenSources := map[string]bool{}
	for _, cit := range msg.Get("citations").Array() {
		ec, srcs := decodeCohereCitation(cit)
		target := lastText
		if ci := cit.Get("content_index"); ci.Type == gjson.Number {
			if pos, ok := textIndexByContentIdx[int(ci.Int())]; ok {
				target = pos
			}
		}
		if target >= 0 && out != nil && target < len(out) {
			if out[target].Ext == nil {
				out[target].Ext = &composite.PartExt{}
			}
			out[target].Ext.Citation = append(out[target].Ext.Citation, ec)
		}
		for _, src := range srcs {
			key := structure.Deref(src.ID) + "|" + structure.Deref(src.URL) + "|" + structure.Deref(src.Title)
			if seenSources[key] {
				continue
			}
			seenSources[key] = true
			out = append(out, composite.Content{LanguageModelContent: src})
		}
	}

	if out == nil {
		out = []composite.Content{}
	}
	return x.Canonical.SetContent(out)
}

func decodeCohereCitation(cit gjson.Result) (ext.Citation, []v4.LanguageModelContent) {
	ec := ext.Citation{Native: json.RawMessage(cit.Raw)}
	if t := cit.Get("text"); t.Type == gjson.String && t.Str != "" {
		ec.CitedText = structure.Ptr(t.Str)
	}
	if s, e := cit.Get("start"), cit.Get("end"); s.Type == gjson.Number && e.Type == gjson.Number {
		ec.Location = &ext.CitationLocation{
			Type:       ext.CitationLocationTypeCharLocation,
			StartIndex: structure.Ptr(s.Int()),
			EndIndex:   structure.Ptr(e.Int()),
		}
	}
	var srcs []v4.LanguageModelContent
	for _, src := range cit.Get("sources").Array() {
		id := src.Get("id").String()
		if id == "" {
			id = structure.GenerateID()
		}
		urlStr := src.Get("url").String()
		title := src.Get("document.title").String()
		if title == "" {
			title = src.Get("id").String()
		}
		if urlStr != "" && ec.URL == nil {
			ec.URL = structure.Ptr(urlStr)
		}
		if title != "" && ec.Title == nil {
			ec.Title = structure.Ptr(title)
		}
		if urlStr != "" {
			srcs = append(srcs, v4.LanguageModelContent{
				Type:       v4.LanguageModelContentTypeSource,
				SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL),
				ID:         structure.Ptr(id),
				URL:        structure.Ptr(urlStr),
				Title:      optNonEmpty(title),
			})
		} else {
			srcs = append(srcs, v4.LanguageModelContent{
				Type:       v4.LanguageModelContentTypeSource,
				SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeDocument),
				ID:         structure.Ptr(id),
				MediaType:  structure.Ptr("text/plain"),
				Title:      optNonEmpty(title),
			})
		}
	}
	return ec, srcs
}

func optNonEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// EncodeResponseContent encodes response content into wire format.
func EncodeResponseContent(x *structure.Exchange) error {
	content, _, err := x.Canonical.Content()
	if err != nil {
		return err
	}
	var blocks []map[string]any
	var textBlocks []string
	var calls []outToolCall
	var citations []json.RawMessage
	var toolPlan string

	for _, c := range content {
		switch c.Type {
		case v4.LanguageModelContentTypeReasoning:
			if t := structure.Deref(c.Text); t != "" {
				blocks = append(blocks, map[string]any{"type": "thinking", "thinking": t})
			}
		case v4.LanguageModelContentTypeFile:
			if c.Data != nil {
				switch {
				case c.Data.URL != nil && *c.Data.URL != "":
					textBlocks = append(textBlocks, "![]("+*c.Data.URL+")")
				case c.Data.Data != "":
					mt := structure.Deref(c.MediaType)
					if mt == "" {
						mt = "image/png"
					}
					textBlocks = append(textBlocks, "![](data:"+mt+";base64,"+c.Data.Data+")")
				}
			}
		case v4.LanguageModelContentTypeText:
			if t := structure.Deref(c.Text); t != "" {
				textBlocks = append(textBlocks, t)
			}
			if c.Ext != nil {
				for _, cit := range c.Ext.Citation {
					citations = append(citations, encodeCohereCitation(cit))
				}
			}
		case v4.LanguageModelContentTypeToolCall:
			if structure.Deref(c.ProviderExecuted) {
				continue
			}
			if tp := structure.ProviderOption(c.ProviderMetadata, "toolPlan", namespace); tp.Type == gjson.String && tp.Str != "" && toolPlan == "" {
				toolPlan = tp.Str
			}
			inp := structure.Deref(c.Input)
			if inp == "" || inp == "null" {
				inp = "{}"
			}
			id := structure.Deref(c.ToolCallID)
			if id == "" {
				id = "call_" + structure.GenerateID()
			}
			calls = append(calls, outToolCall{
				ID:   id,
				Type: "function",
				Function: outFunction{
					Name:      structure.Deref(c.ToolName),
					Arguments: inp,
				},
			})
		}
	}

	msg := map[string]any{"role": "assistant"}
	if len(calls) > 0 {
		if len(textBlocks) > 0 && toolPlan == "" {
			toolPlan = strings.Join(textBlocks, "\n")
		}
		if toolPlan != "" {
			msg["tool_plan"] = toolPlan
		}
		if len(blocks) > 0 {
			msg["content"] = blocks
		}
		msg["tool_calls"] = calls
	} else {
		for _, t := range textBlocks {
			blocks = append(blocks, map[string]any{"type": "text", "text": t})
		}
		if len(blocks) == 0 {
			blocks = []map[string]any{{"type": "text", "text": ""}}
		}
		msg["content"] = blocks
	}
	if len(citations) > 0 {
		msg["citations"] = citations
	}
	if !x.Wire.Get("id").Exists() {
		_ = x.Wire.Set("id", structure.GenerateID())
	}
	return x.Wire.Set("message", msg)
}

func encodeCohereCitation(cit ext.Citation) json.RawMessage {
	if len(cit.Native) > 0 && gjson.GetBytes(cit.Native, "sources").IsArray() {
		return cit.Native
	}
	out := map[string]any{"type": "TEXT_CONTENT"}
	if cit.Location != nil {
		if cit.Location.StartIndex != nil {
			out["start"] = *cit.Location.StartIndex
		}
		if cit.Location.EndIndex != nil {
			out["end"] = *cit.Location.EndIndex
		}
	}
	if cit.CitedText != nil {
		out["text"] = *cit.CitedText
	}
	src := map[string]any{"type": "document", "id": structure.GenerateID()}
	if cit.URL != nil {
		src["url"] = *cit.URL
	}
	if cit.Title != nil {
		src["document"] = map[string]any{"title": *cit.Title}
	}
	out["sources"] = []any{src}
	b, _ := json.Marshal(out)
	return b
}

// DecodeUsage decodes usage from wire format.
func DecodeUsage(x *structure.Exchange) error {
	u := x.Wire.Get("usage")
	if !u.IsObject() {
		return nil
	}
	return x.Canonical.Set("usage", ParseUsage(u))
}

// EncodeUsage encodes usage into wire format.
func EncodeUsage(x *structure.Exchange) error {
	var u v4.LanguageModelUsage
	if raw := x.Canonical.Get("usage"); raw.IsObject() {
		_ = json.Unmarshal([]byte(raw.Raw), &u)
	}
	return x.Wire.Set("usage", buildWireUsage(&u))
}

// DecodeFinishReason decodes finish reason from wire format.
func DecodeFinishReason(x *structure.Exchange) error {
	raw := x.Wire.Get("finish_reason").String()
	fr := v4.LanguageModelFinishReason{Unified: MapFinishReason(raw)}
	if raw != "" {
		fr.Raw = structure.Ptr(raw)
	}
	return x.Canonical.Set("finishReason", fr)
}

// EncodeFinishReason encodes finish reason into wire format.
func EncodeFinishReason(x *structure.Exchange) error {
	var fr v4.LanguageModelFinishReason
	if raw := x.Canonical.Get("finishReason"); raw.IsObject() {
		_ = json.Unmarshal([]byte(raw.Raw), &fr)
	}
	return x.Wire.Set("finish_reason", wireFinishReason(fr.Unified))
}

// DecodeProviderMetadata decodes provider metadata from wire format.
func DecodeProviderMetadata(x *structure.Exchange) error {
	md := map[string]any{}
	if bu := x.Wire.Get("usage.billed_units"); bu.IsObject() {
		md["billedUnits"] = json.RawMessage(bu.Raw)
	}
	if tp := x.Wire.Get("message.tool_plan"); tp.Type == gjson.String && tp.Str != "" {
		md["toolPlan"] = tp.Str
	}
	if len(md) == 0 {
		return nil
	}
	return x.Canonical.Set("providerMetadata."+namespace, md)
}

// EncodeProviderMetadata encodes provider metadata into wire format.
func EncodeProviderMetadata(*structure.Exchange) error { return nil }
