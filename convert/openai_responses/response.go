// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func optString(v gjson.Result) *string {
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	return structure.Ptr(v.String())
}

func reasoningTexts(item gjson.Result) []string {
	var out []string
	for _, s := range item.Get("summary").Array() {
		out = append(out, s.Get("text").String())
	}
	if len(out) == 0 {
		for _, c := range item.Get("content").Array() {
			if c.Get("type").String() == "reasoning_text" {
				out = append(out, c.Get("text").String())
			}
		}
	}
	if len(out) == 0 {
		out = []string{""}
	}
	return out
}

// DecodeOutput decodes output from wire format.
func (d Dialect) DecodeOutput(x *structure.Exchange) error {
	content, err := d.decodeOutput(x.Wire.Get("output"))
	if err != nil {
		return err
	}
	if content == nil {
		content = []composite.Content{}
	}
	return x.Canonical.SetContent(content)
}

type outputBuilder struct {
	d     Dialect
	x     *structure.Exchange
	items []map[string]any

	message, reasoning int

	citedURLs map[string]bool
	hadDocCit bool
}

func (d Dialect) newOutputBuilder(x *structure.Exchange) *outputBuilder {
	return &outputBuilder{d: d, x: x, message: -1, reasoning: -1}
}

func newItemID(prefix string) string {
	return prefix + "_" + structure.GenerateID()
}

func (b *outputBuilder) add(c composite.Content) error {
	md := gjson.ParseBytes(c.ProviderMetadata[b.d.Namespace])
	itemID := md.Get("itemId").String()
	if c.Type != v4.LanguageModelContentTypeSource {
		b.citedURLs = nil
		b.hadDocCit = false
	}
	xai := b.d.Namespace == "xai"
	switch c.Type {
	case v4.LanguageModelContentTypeText:
		text := structure.Deref(c.Text)
		var part map[string]any
		native := false
		if b.message >= 0 && (itemID == "" || b.items[b.message]["id"] == itemID) {
			part = b.items[b.message]["content"].([]map[string]any)[0]
			b.reasoning = -1
		} else {
			if itemID == "" {
				itemID = newItemID("msg")
			}
			part = outputTextPart("", nil)
			if a := md.Get("annotations"); !xai && a.IsArray() {
				part["annotations"] = json.RawMessage(a.Raw)
				native = true
				b.citedURLs = map[string]bool{}
				for _, item := range a.Array() {
					if u := item.Get("url").String(); u != "" {
						b.citedURLs[u] = true
					}
				}
			}
			item := map[string]any{"type": "message", "id": itemID, "status": "completed", "role": "assistant", "content": []map[string]any{part}}
			if ph := md.Get("phase"); ph.Exists() {
				item["phase"] = ph.String()
			}
			b.items = append(b.items, item)
			b.message, b.reasoning = len(b.items)-1, -1
		}
		offset := len([]rune(part["text"].(string)))
		part["text"] = part["text"].(string) + text
		var extCits []ext.Citation
		if c.Ext != nil {
			extCits = c.Ext.Citation
		}
		cits := structure.EffectiveCitations(extCits, c.ProviderMetadata)
		if len(cits) == 0 {
			return nil
		}
		if b.citedURLs == nil {
			b.citedURLs = make(map[string]bool, len(cits))
		}
		var anns []any
		for _, cit := range cits {
			if u := structure.Deref(cit.URL); u != "" {
				b.citedURLs[u] = true
			}
			isByteSpan := cit.Location != nil && cit.Location.Type == ext.CitationLocationTypeGroundingSupport
			if native && !isByteSpan && structure.IsResponsesAnnotation(cit.Native, false) {
				if structure.Deref(cit.URL) == "" {
					b.hadDocCit = true
				}
				continue
			}
			if !native && !isByteSpan && offset == 0 && structure.IsResponsesAnnotation(cit.Native, xai) {
				if structure.Deref(cit.URL) == "" {
					b.hadDocCit = true
				}
				anns = append(anns, json.RawMessage(cit.Native))
				continue
			}
			if structure.Deref(cit.URL) == "" {
				b.hadDocCit = true
				if b.x != nil {
					if xai {
						b.x.AuditLossy("output[].content[].annotations", "xai responses annotations only support url_citation")
					} else {
						b.x.AuditLossy("output[].content[].annotations", "responses annotations cannot carry foreign non-URL citation")
					}
				}
				continue
			}
			start, end := structure.CitationSpan(cit, text)
			anns = append(anns, urlCitation(cit, offset+start, offset+end))
		}
		return appendAnnotations(part, anns...)
	case v4.LanguageModelContentTypeReasoning:
		if b.reasoning >= 0 && (itemID == "" || b.items[b.reasoning]["id"] == itemID) {
			item := b.items[b.reasoning]
			if t := structure.Deref(c.Text); t != "" {
				item["summary"] = append(item["summary"].([]map[string]any), map[string]any{"type": "summary_text", "text": t})
			}
			if ec := md.Get("reasoningEncryptedContent"); ec.Type == gjson.String && ec.Str != "" {
				if existing, _ := item["encrypted_content"].(string); existing == "" {
					item["encrypted_content"] = ec.Str
				}
			}
			return nil
		}
		if itemID == "" {
			itemID = newItemID("rs")
		}
		summary := []map[string]any{}
		if t := structure.Deref(c.Text); t != "" {
			summary = append(summary, map[string]any{"type": "summary_text", "text": t})
		}
		item := map[string]any{"type": "reasoning", "id": itemID, "summary": summary}
		if ec := md.Get("reasoningEncryptedContent"); ec.Type == gjson.String {
			item["encrypted_content"] = ec.Str
		}
		b.items = append(b.items, item)
		b.reasoning, b.message = len(b.items)-1, -1
	case v4.LanguageModelContentTypeToolCall:
		b.message, b.reasoning = -1, -1
		if call := structure.GatewayCall(c.Ext); call != nil && structure.Deref(c.ProviderExecuted) {

			b.items = append(b.items, b.d.gatewayCallItems(call, c.ProviderMetadata)...)
			return nil
		}
		if structure.Deref(c.ProviderExecuted) {

			if c.Ext != nil && c.Ext.ServerToolCall != nil && gjson.ParseBytes(c.Ext.ServerToolCall.Native).IsObject() {
				var item map[string]any
				if err := json.Unmarshal(c.Ext.ServerToolCall.Native, &item); err != nil {
					return err
				}
				b.items = append(b.items, item)
			}
			return nil
		}
		var ident *ext.ItemIdentity
		if c.Ext != nil {
			ident = c.Ext.ItemIdentity
		}
		if b.d.freeformCall(ident, c.ProviderMetadata) {
			if itemID == "" && ident != nil {
				itemID = ident.ItemID
			}
			if itemID == "" {
				itemID = newItemID(customToolCallIDPrefix)
			}
			input := gjson.Parse(structure.Deref(c.Input))
			item := map[string]any{"type": customToolCallType, "id": itemID, "status": "completed", "call_id": structure.Deref(c.ToolCallID), "name": structure.Deref(c.ToolName), "input": input.String()}

			if ns := md.Get("namespace"); ns.Type == gjson.String && ns.Str != "" {
				item["namespace"] = ns.Str
			}
			b.items = append(b.items, item)
			return nil
		}
		if itemID == "" {
			itemID = newItemID("fc")
		}
		args := structure.Deref(c.Input)
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		item := map[string]any{"type": "function_call", "id": itemID, "status": "completed", "call_id": structure.Deref(c.ToolCallID), "name": structure.Deref(c.ToolName), "arguments": args}

		if ns := md.Get("namespace"); ns.Type == gjson.String && ns.Str != "" {
			item["namespace"] = ns.Str
		}
		b.items = append(b.items, item)
	case v4.LanguageModelContentTypeFile:
		g, ok := structure.GeneratedImageOf(structure.Deref(c.MediaType), c.Data)
		if !ok {
			return nil
		}
		if g.Base64 == "" {

			return b.add(composite.Content{LanguageModelContent: v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr(g.Markdown())}})
		}
		b.message, b.reasoning = -1, -1
		b.items = append(b.items, imageGenerationCallItem(itemID, g, "completed"))
	case v4.LanguageModelContentTypeCustom:
		if cmpMD, ok := customCompactionMeta(b.d.Namespace, structure.Deref(c.Kind), c.ProviderMetadata); ok {
			b.message, b.reasoning = -1, -1
			_, item := compactionWireItem(cmpMD)
			b.items = append(b.items, item)
		}
	case v4.LanguageModelContentTypeSource:
		if c.URL == nil || *c.URL == "" {
			if !b.hadDocCit && b.x != nil {
				if xai {
					b.x.AuditLossy("output[].content[].annotations", "xai responses annotations only support url_citation")
				} else {
					b.x.AuditLossy("output[].content[].annotations", "responses annotations cannot carry foreign non-URL citation")
				}
			}
			return nil
		}
		if b.message < 0 || b.citedURLs[*c.URL] {
			return nil
		}
		if b.citedURLs == nil {
			b.citedURLs = map[string]bool{}
		}
		b.citedURLs[*c.URL] = true
		parts := b.items[b.message]["content"].([]map[string]any)
		pos := len([]rune(parts[0]["text"].(string)))
		ann := urlCitation(ext.Citation{URL: c.URL, Title: c.Title}, pos, pos)
		return appendAnnotations(parts[0], ann)
	}
	return nil
}

func appendAnnotations(part map[string]any, anns ...any) error {
	if len(anns) == 0 {
		return nil
	}
	switch existing := part["annotations"].(type) {
	case []any:
		part["annotations"] = append(existing, anns...)
	case json.RawMessage:
		var list []any
		if err := json.Unmarshal(existing, &list); err != nil {
			return err
		}
		part["annotations"] = append(list, anns...)
	}
	return nil
}

func imageGenerationCallItem(itemID string, g structure.GeneratedImage, status string) map[string]any {
	if itemID == "" {
		itemID = newItemID("ig")
	}
	item := map[string]any{"type": "image_generation_call", "id": itemID, "status": status, "result": g.Base64}
	if ext := structure.MediaTypeToExtension(g.MediaType); ext != "" && ext != "*" {
		item["output_format"] = ext
	}
	return item
}

// ClientUsage handles client usage.
func ClientUsage(u *v4.LanguageModelUsage) map[string]any {
	var in, cacheRead, cacheWrite, out, reasoning int64
	if u != nil {
		in = structure.Deref(u.InputTokens.Total)
		cacheRead = structure.Deref(u.InputTokens.CacheRead)
		cacheWrite = structure.Deref(u.InputTokens.CacheWrite)
		out = structure.Deref(u.OutputTokens.Total)
		reasoning = structure.Deref(u.OutputTokens.Reasoning)
	}
	return map[string]any{
		"input_tokens":          in,
		"input_tokens_details":  map[string]int64{"cached_tokens": cacheRead, "cache_write_tokens": cacheWrite},
		"output_tokens":         out,
		"output_tokens_details": map[string]int64{"reasoning_tokens": reasoning},
		"total_tokens":          in + out,
	}
}

func encodeUsage(x *structure.Exchange) error {
	var u *v4.LanguageModelUsage
	if raw := x.Canonical.Get("usage"); raw.IsObject() {
		u = &v4.LanguageModelUsage{}
		if err := json.Unmarshal([]byte(raw.Raw), u); err != nil {
			return fmt.Errorf("canonical usage: %w", err)
		}
	}
	return x.Wire.Set("usage", ClientUsage(u))
}

var clientResponseDefaults = []struct {
	path string
	raw  string
}{
	{"access_programs", "null"},
	{"error", "null"},
	{"incomplete_details", "null"},
	{"instructions", "null"},
	{"metadata", "null"},
	{"parallel_tool_calls", "true"},
	{"temperature", "null"},
	{"tool_choice", `"auto"`},
	{"tools", "[]"},
	{"top_p", "null"},
}

func withClientResponseDefaults(resp map[string]any) map[string]any {
	for _, d := range clientResponseDefaults {
		if _, ok := resp[d.path]; !ok {
			resp[d.path] = json.RawMessage(d.raw)
		}
	}
	return resp
}

func writeClientResponseDefaults(w *structure.Wire) error {
	for _, d := range clientResponseDefaults {
		if w.Get(d.path).Exists() {
			continue
		}
		if err := w.SetRaw(d.path, []byte(d.raw)); err != nil {
			return err
		}
	}
	return nil
}

func outputTextPart(text string, annotations any) map[string]any {
	if annotations == nil {
		annotations = []any{}
	}
	return map[string]any{"type": "output_text", "text": text, "annotations": annotations, "logprobs": []any{}}
}

func responseStatus(unified string) string {
	switch v4.LanguageModelFinishReasonUnified(unified) {
	case v4.LanguageModelFinishReasonUnifiedLength, v4.LanguageModelFinishReasonUnifiedContentFilter:
		return "incomplete"
	}
	return "completed"
}

// EncodeOutput encodes output into wire format.
func (d Dialect) EncodeOutput(x *structure.Exchange) error {
	content, _, err := x.Canonical.Content()
	if err != nil {
		return err
	}
	b := d.newOutputBuilder(x)
	for _, c := range content {
		if err := b.add(c); err != nil {
			return err
		}
	}
	output := b.items
	if output == nil {
		output = []map[string]any{}
	}
	if a := x.Canonical.Get("ext.AudioOutput"); a.IsObject() {

		id := a.Get("id").String()
		if id == "" {
			id = newItemID("msg")
		}
		output = append(output, map[string]any{
			"id": id, "type": "message", "status": "completed", "role": "assistant",
			"content": []map[string]any{{"type": "output_audio", "data": a.Get("data").String(), "transcript": a.Get("transcript").String()}},
		})
	}
	if err := x.Wire.SetContent("output", output, x.Canonical.PromptBytes()); err != nil {
		return err
	}
	if err := x.Wire.Set("object", "response"); err != nil {
		return err
	}
	if err := x.Wire.Set("status", responseStatus(x.Canonical.Get("finishReason.unified").String())); err != nil {
		return err
	}
	if err := encodeUsage(x); err != nil {
		return err
	}
	if d.Namespace == "xai" {
		_ = x.Wire.Delete("usage.input_tokens_details.cache_write_tokens")
		if err := x.Wire.Set("usage.num_sources_used", int64(0)); err != nil {
			return err
		}
		if err := x.Wire.Set("usage.num_server_side_tools_used", int64(0)); err != nil {
			return err
		}
	}
	created := time.Now().Unix()
	if ts := x.Canonical.Get("response.timestamp"); ts.Exists() {
		if t, err := time.Parse(time.RFC3339Nano, ts.String()); err == nil {
			created = t.Unix()
		}
	}
	if err := x.Wire.Set("created_at", created); err != nil {
		return err
	}
	if err := writeClientResponseDefaults(x.Wire); err != nil {
		return err
	}
	if !x.Wire.Get("model").Exists() {
		if err := x.Wire.Set("model", x.Call.Model); err != nil {
			return err
		}
	}
	if x.Call.ResponseID != "" {
		return x.Wire.Set("id", x.Call.ResponseID)
	}
	if !x.Wire.Get("id").Exists() {
		return x.Wire.Set("id", newItemID("resp"))
	}
	return nil
}

// DecodeProviderMetadata decodes provider metadata from wire format.
func (d Dialect) DecodeProviderMetadata(x *structure.Exchange) error {
	md := map[string]any{"responseId": x.Wire.Get("id").String()}
	if st := x.Wire.Get("service_tier"); st.Type == gjson.String {
		md["serviceTier"] = st.Str
	}
	if rc := x.Wire.Get("reasoning.context"); rc.Exists() && rc.Type != gjson.Null {
		md["reasoningContext"] = json.RawMessage(rc.Raw)
	}
	if err := x.Canonical.Set("providerMetadata."+d.Namespace, md); err != nil {
		return err
	}
	if cf := x.Wire.Get("content_filters"); cf.IsArray() {
		if err := x.Canonical.Set("providerMetadata.azure", map[string]any{"contentFilters": json.RawMessage(cf.Raw)}); err != nil {
			return err
		}
	}
	return nil
}

// EncodeProviderMetadata encodes provider metadata into wire format.
func (d Dialect) EncodeProviderMetadata(x *structure.Exchange) error {
	if st := x.Canonical.Get("providerMetadata." + d.Namespace + ".serviceTier"); st.Exists() {
		if err := x.Wire.Set("service_tier", st.String()); err != nil {
			return err
		}
	}
	if rc := x.Canonical.Get("providerMetadata." + d.Namespace + ".reasoningContext"); rc.Exists() && rc.Type != gjson.Null {
		if r := x.Wire.Get("reasoning"); !r.Exists() || r.IsObject() {
			if err := x.Wire.SetRaw("reasoning.context", []byte(rc.Raw)); err != nil {
				return err
			}
		}
	}
	if strings.HasPrefix(x.Call.Endpoint, "azure.") {
		if cf := x.Canonical.Get("providerMetadata.azure.contentFilters"); cf.IsArray() {
			if err := x.Wire.SetRaw("content_filters", []byte(cf.Raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

// DecodeResponseTimestamp decodes response timestamp from wire format.
func DecodeResponseTimestamp(x *structure.Exchange) error {
	v := x.Wire.Get("created")
	if !v.Exists() || v.Type == gjson.Null {
		v = x.Wire.Get("created_at")
	}
	ts, ok := structure.UnixTimestamp(v)
	if !ok {
		return nil
	}
	return x.Canonical.Set("response.timestamp", ts)
}

// MapFinishReason handles map finish reason.
func MapFinishReason(reason string, hasFunctionCall bool) v4.LanguageModelFinishReasonUnified {
	switch reason {
	case "":
		if hasFunctionCall {
			return v4.LanguageModelFinishReasonUnifiedToolCalls
		}
		return v4.LanguageModelFinishReasonUnifiedStop
	case "max_output_tokens":
		return v4.LanguageModelFinishReasonUnifiedLength
	case "content_filter":
		return v4.LanguageModelFinishReasonUnifiedContentFilter
	}
	if hasFunctionCall {
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	}
	return v4.LanguageModelFinishReasonUnifiedOther
}
