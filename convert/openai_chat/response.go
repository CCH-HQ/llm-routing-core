// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func urlCitation(c ext.Citation, start, end int) map[string]any {
	return map[string]any{"type": "url_citation", "url_citation": map[string]any{
		"url": structure.Deref(c.URL), "title": structure.Deref(c.Title), "start_index": start, "end_index": end,
	}}
}

func chatAnnotationCitation(a gjson.Result) ext.Citation {
	uc := a.Get("url_citation")
	c := ext.Citation{
		Native: json.RawMessage(a.Raw),
		URL:    structure.Ptr(uc.Get("url").String()),
		Title:  optString(uc.Get("title")),
	}
	if s, e := uc.Get("start_index"), uc.Get("end_index"); s.Type == gjson.Number && e.Type == gjson.Number {
		c.Location = &ext.CitationLocation{Type: ext.CitationLocationTypeURLCitation, StartIndex: structure.Ptr(s.Int()), EndIndex: structure.Ptr(e.Int())}
	} else {
		c.Location = &ext.CitationLocation{Type: ext.CitationLocationTypeURLCitation}
	}
	return c
}

// DecodeResponseContent decodes response content from wire format.
func DecodeResponseContent(x *structure.Exchange) error {
	if err := checkWireError(x.Wire); err != nil {
		return err
	}
	choice := x.Wire.Get("choices.0")
	if !choice.Exists() {
		return fmt.Errorf("response did not contain any choices")
	}
	msg := choice.Get("message")
	var content []v4.LanguageModelContent
	hasReasoning := false
	if text, ok := reasoningText(msg); ok {
		hasReasoning = true
		content = append(content, v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(text)})
	} else if text, ok := reasoningDetailsText(msg); ok {
		hasReasoning = true
		content = append(content, v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(text)})
	}
	text := ""
	if c := msg.Get("content"); c.IsArray() {
		typedContent(c, func(s string, thinking bool) {
			typ := v4.LanguageModelContentTypeText
			if thinking {
				hasReasoning = true
				typ = v4.LanguageModelContentTypeReasoning
			}
			content = append(content, v4.LanguageModelContent{Type: typ, Text: structure.Ptr(s)})
		})
	} else if text = c.String(); text == "" {
		text = msg.Get("audio.transcript").String()
	}
	if !hasReasoning && text != "" {
		if think, rest, ok := splitLeadingThinkTag(text); ok {
			if think != "" {
				content = append(content, v4.LanguageModelContent{Type: v4.LanguageModelContentTypeReasoning, Text: structure.Ptr(think)})
			}
			text = rest
		}
	}
	if text != "" {
		content = append(content, v4.LanguageModelContent{Type: v4.LanguageModelContentTypeText, Text: structure.Ptr(text)})
	}
	seenToolIDs := map[string]bool{}
	for _, tc := range msg.Get("tool_calls").Array() {
		id := tc.Get("id").String()
		if id == "" || seenToolIDs[id] {
			id = structure.GenerateID()
		}
		seenToolIDs[id] = true
		content = append(content, v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeToolCall,
			ToolCallID: structure.Ptr(id),
			ToolName:   structure.Ptr(tc.Get("function.name").String()),
			Input:      structure.Ptr(tc.Get("function.arguments").String()),
		})
	}

	for _, img := range msg.Get("images").Array() {
		if file, ok := generatedImageContent(img.Get("image_url.url").String()); ok {
			content = append(content, file)
		}
	}
	out := structure.V4Content(content)
	lastText := -1
	for i := range out {
		if out[i].Type == v4.LanguageModelContentTypeText {
			lastText = i
		}
	}
	for _, a := range msg.Get("annotations").Array() {
		if a.Get("type").String() != "url_citation" {
			continue
		}
		if lastText >= 0 {
			if out[lastText].Ext == nil {
				out[lastText].Ext = &composite.PartExt{}
			}
			out[lastText].Ext.Citation = append(out[lastText].Ext.Citation, chatAnnotationCitation(a))
		}
		out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeSource,
			SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL),
			ID:         structure.Ptr(structure.GenerateID()),
			URL:        structure.Ptr(a.Get("url_citation.url").String()),
			Title:      optString(a.Get("url_citation.title")),
		}})
	}
	out = appendTopLevelCitations(gjson.ParseBytes(x.Wire.Bytes()), out, lastText, nil)
	return x.Canonical.SetContent(out)
}

func sortedSearchResults(sr gjson.Result) []gjson.Result {
	if !sr.IsArray() {
		return nil
	}
	items := append([]gjson.Result(nil), sr.Array()...)
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].Get("index").Int() < items[j].Get("index").Int()
	})
	return items
}

func generatedImageContent(url string) (v4.LanguageModelContent, bool) {
	if url == "" {
		return v4.LanguageModelContent{}, false
	}
	if mt, data, ok := structure.ParseDataURL(url); ok {
		return v4.LanguageModelContent{Type: v4.LanguageModelContentTypeFile, MediaType: structure.Ptr(mt), Data: &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeData, Data: data}}, true
	}
	mt := structure.ExtensionToMediaType(strings.SplitN(url, "?", 2)[0])
	if structure.TopLevelMediaType(mt) != "image" {
		mt = "image/*"
	}
	return v4.LanguageModelContent{Type: v4.LanguageModelContentTypeFile, MediaType: structure.Ptr(mt), Data: &v4.LanguageModelContentData{Type: v4.LanguageModelContentDataTypeURL, URL: structure.Ptr(url)}}, true
}

type chatImage struct {
	Type     string            `json:"type"`
	ImageURL map[string]string `json:"image_url"`
}

func chatImageOf(g structure.GeneratedImage) chatImage {
	return chatImage{Type: "image_url", ImageURL: map[string]string{"url": g.URL}}
}

func optString(v gjson.Result) *string {
	if !v.Exists() || v.Type == gjson.Null {
		return nil
	}
	return structure.Ptr(v.String())
}

// EncodeResponseContent encodes response content into wire format.
func EncodeResponseContent(x *structure.Exchange) error {
	content, _, err := x.Canonical.Content()
	if err != nil {
		return err
	}
	var text, reasoning structure.TextJoin
	var calls []chatToolCall
	var annotations []map[string]any
	runes := 0
	var citedURLs map[string]bool
	hadDocCit := false
	var images []chatImage
	for _, c := range content {
		if c.Type != v4.LanguageModelContentTypeSource {
			citedURLs = nil
			hadDocCit = false
		}
		switch c.Type {
		case v4.LanguageModelContentTypeText:
			t := structure.Deref(c.Text)
			text.WriteString(t)
			var extCits []ext.Citation
			if c.Ext != nil {
				extCits = c.Ext.Citation
			}
			cits := structure.EffectiveCitations(extCits, c.ProviderMetadata)
			if len(cits) > 0 {
				citedURLs = make(map[string]bool, len(cits))
				for _, cit := range cits {
					if structure.Deref(cit.URL) == "" {
						hadDocCit = true
						x.AuditLossy("choices[].message.annotations", "chat completions annotations require a URL (url_citation)")
						continue
					}
					start, end := structure.CitationSpan(cit, t)
					annotations = append(annotations, urlCitation(cit, runes+start, runes+end))
					citedURLs[*cit.URL] = true
				}
			}
			runes += utf8.RuneCountInString(t)
		case v4.LanguageModelContentTypeFile:

			g, ok := structure.GeneratedImageOf(structure.Deref(c.MediaType), c.Data)
			if !ok {
				continue
			}
			md := g.Markdown()
			if text.Len() > 0 {
				md = "\n\n" + md
			}
			text.WriteString(md)
			runes += utf8.RuneCountInString(md)
			images = append(images, chatImageOf(g))
		case v4.LanguageModelContentTypeReasoning:
			reasoning.WriteString(structure.Deref(c.Text))
		case v4.LanguageModelContentTypeToolCall:
			if structure.Deref(c.ProviderExecuted) {
				continue
			}
			calls = append(calls, chatToolCall{
				ID:       structure.Deref(c.ToolCallID),
				Type:     "function",
				Function: chatToolFunction{Name: structure.Deref(c.ToolName), Arguments: argumentsString(c.Input)},
			})
		case v4.LanguageModelContentTypeSource:
			if c.URL == nil || *c.URL == "" {
				if !hadDocCit {
					x.AuditLossy("choices[].message.annotations", "chat completions annotations require a URL (url_citation)")
				}
				continue
			}
			if citedURLs[*c.URL] {
				continue
			}
			if citedURLs == nil {
				citedURLs = map[string]bool{}
			}
			citedURLs[*c.URL] = true
			annotations = append(annotations, urlCitation(ext.Citation{URL: c.URL, Title: c.Title}, runes, runes))
		}
	}
	msg := map[string]any{"role": "assistant", "content": text.String()}
	if len(calls) > 0 {
		msg["tool_calls"] = calls
		if text.Len() == 0 {
			msg["content"] = nil
		}
	}
	if reasoning.Len() > 0 {
		msg["reasoning_content"] = reasoning.String()
	}
	if len(annotations) > 0 {
		msg["annotations"] = annotations
	}
	if audio := responseAudio(x.Canonical.Get("ext.AudioOutput")); audio != nil {

		msg["audio"] = audio
		if text.Len() == 0 {
			msg["content"] = nil
		}
	}
	if len(images) > 0 {
		msg["images"] = images
	}
	if err := x.Wire.Set("object", "chat.completion"); err != nil {
		return err
	}
	if err := x.Wire.Set("choices.0.index", 0); err != nil {
		return err
	}

	if !x.Wire.Get("choices.0.logprobs").Exists() {
		if err := x.Wire.SetRaw("choices.0.logprobs", []byte("null")); err != nil {
			return err
		}
	}

	if !x.Wire.Get("id").Exists() {
		if err := x.Wire.Set("id", "chatcmpl-"+structure.GenerateID()); err != nil {
			return err
		}
	}
	if err := encodeTotalTokens(x); err != nil {
		return err
	}
	if strings.HasPrefix(x.Call.Endpoint, xaiEndpointPrefix) {
		if err := writeXAIUsageDefaults(x.Wire, "usage"); err != nil {
			return err
		}
		if !x.Wire.Get("service_tier").Exists() {
			if err := x.Wire.Set("service_tier", "default"); err != nil {
				return err
			}
		}
	}
	return x.Wire.SetContent("choices.0.message", msg, x.Canonical.PromptBytes())
}

const xaiEndpointPrefix = "xai."

func writeXAIUsageDefaults(w *structure.Wire, usage string) error {
	for _, field := range []string{
		"cost_in_usd_ticks", "num_sources_used",
		"prompt_tokens_details.audio_tokens", "prompt_tokens_details.cached_tokens", "prompt_tokens_details.image_tokens",
		"completion_tokens_details.accepted_prediction_tokens", "completion_tokens_details.audio_tokens",
		"completion_tokens_details.reasoning_tokens", "completion_tokens_details.rejected_prediction_tokens",
	} {
		if w.Get(usage + "." + field).Exists() {
			continue
		}
		if err := w.Set(usage+"."+field, 0); err != nil {
			return err
		}
	}
	if w.Get(usage + ".prompt_tokens_details.text_tokens").Exists() {
		return nil
	}
	text := w.Get(usage+".prompt_tokens").Int() - w.Get(usage+".prompt_tokens_details.image_tokens").Int() - w.Get(usage+".prompt_tokens_details.audio_tokens").Int()
	return w.Set(usage+".prompt_tokens_details.text_tokens", max(0, text))
}

// ClientTotalTokens handles client total tokens.
func ClientTotalTokens(u *v4.LanguageModelUsage) int64 {
	if u == nil {
		return 0
	}
	return structure.Deref(u.InputTokens.Total) + structure.Deref(u.OutputTokens.Total)
}

func encodeTotalTokens(x *structure.Exchange) error {
	var u *v4.LanguageModelUsage
	if raw := x.Canonical.Get("usage"); raw.IsObject() {
		u = &v4.LanguageModelUsage{}
		if err := json.Unmarshal([]byte(raw.Raw), u); err != nil {
			return fmt.Errorf("canonical usage: %w", err)
		}
	}
	return x.Wire.Set("usage.total_tokens", ClientTotalTokens(u))
}

// DecodeResponseTimestamp decodes response timestamp from wire format.
func DecodeResponseTimestamp(x *structure.Exchange) error {
	created := x.Wire.Get("created")
	ts, ok := structure.UnixTimestamp(created)
	if !ok || created.Int() == 0 {
		return nil
	}
	return x.Canonical.Set("response.timestamp", ts)
}

// EncodeResponseTimestamp encodes response timestamp into wire format.
func EncodeResponseTimestamp(x *structure.Exchange) error {
	created := time.Now().Unix()
	if ts := x.Canonical.Get("response.timestamp"); ts.Exists() {
		t, err := time.Parse(time.RFC3339Nano, ts.String())
		if err != nil {
			return fmt.Errorf("canonical response.timestamp: %w", err)
		}
		created = t.Unix()
	}
	return x.Wire.Set("created", created)
}

func providerMetadata(usage, choice gjson.Result, into map[string]json.RawMessage) {
	for _, p := range [][2]string{
		{"completion_tokens_details.accepted_prediction_tokens", "acceptedPredictionTokens"},
		{"completion_tokens_details.rejected_prediction_tokens", "rejectedPredictionTokens"},
	} {
		if v := usage.Get(p[0]); v.Exists() && v.Type != gjson.Null {
			into[p[1]] = json.RawMessage(v.Raw)
		}
	}
	if v := choice.Get("logprobs.content"); v.Exists() && v.Type != gjson.Null {
		into["logprobs"] = json.RawMessage(v.Raw)
	}
}

const (
	azureNamespace      = "azure"
	azureEndpointPrefix = "azure."
)

func azureWireMetadata(pfr, pa, choice gjson.Result, into map[string]json.RawMessage) {
	switch {
	case pfr.IsArray():
		into["promptFilterResults"] = json.RawMessage(pfr.Raw)
	case pa.IsArray():
		into["promptFilterResults"] = json.RawMessage(pa.Raw)
	}
	if cfr := choice.Get("content_filter_results"); cfr.IsObject() {
		into["contentFilterResults"] = json.RawMessage(cfr.Raw)
	}
}

// DecodeProviderMetadata decodes provider metadata from wire format.
func DecodeProviderMetadata(x *structure.Exchange) error {
	md := map[string]json.RawMessage{}
	doc := gjson.ParseBytes(x.Wire.Bytes())
	usage := x.Wire.Get("usage")
	providerMetadata(usage, x.Wire.Get("choices.0"), md)
	enrichCompatMetadata(doc, usage, x.Wire.Get("choices.0.message"), md)
	raw, err := structure.MarshalRaw(md)
	if err != nil {
		return err
	}

	if flag := x.Wire.Get("choices.0.flag"); flag.Type == gjson.Number && flag.Int() >= 3 {
		if err := x.Canonical.Set("finishReason.unified", string(v4.LanguageModelFinishReasonUnifiedContentFilter)); err != nil {
			return err
		}
	}
	if err := x.Canonical.SetRaw("providerMetadata."+namespace, raw); err != nil {
		return err
	}
	az := map[string]json.RawMessage{}
	azureWireMetadata(x.Wire.Get("prompt_filter_results"), x.Wire.Get("prompt_annotations"), x.Wire.Get("choices.0"), az)
	if len(az) > 0 {
		azRaw, err := structure.MarshalRaw(az)
		if err != nil {
			return err
		}
		if err := x.Canonical.SetRaw("providerMetadata."+azureNamespace, azRaw); err != nil {
			return err
		}
	}
	return nil
}

// EncodeProviderMetadata encodes provider metadata into wire format.
func EncodeProviderMetadata(x *structure.Exchange) error {
	if v := x.Canonical.Get("providerMetadata." + namespace + ".logprobs"); v.IsArray() {
		if err := x.Wire.SetRaw("choices.0.logprobs.content", []byte(v.Raw)); err != nil {
			return err
		}
	}
	if strings.HasPrefix(x.Call.Endpoint, azureEndpointPrefix) {
		if v := x.Canonical.Get("providerMetadata." + azureNamespace + ".promptFilterResults"); v.IsArray() {
			if err := x.Wire.SetRaw("prompt_filter_results", []byte(v.Raw)); err != nil {
				return err
			}
		}
		if v := x.Canonical.Get("providerMetadata." + azureNamespace + ".contentFilterResults"); v.IsObject() {
			if err := x.Wire.SetRaw("choices.0.content_filter_results", []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

func responseAudio(a gjson.Result) map[string]any {
	if !a.IsObject() {
		return nil
	}
	audio := map[string]any{"data": a.Get("data").String(), "transcript": a.Get("transcript").String()}
	if id := a.Get("id"); id.Exists() {
		audio["id"] = id.String()
	}
	if exp := a.Get("expiresAt"); exp.Exists() {
		audio["expires_at"] = exp.Int()
	}
	return audio
}

func argumentsString(input *string) string {
	if input == nil || strings.TrimSpace(*input) == "" {
		return "{}"
	}
	return *input
}
