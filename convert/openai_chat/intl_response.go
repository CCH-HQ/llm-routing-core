// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func checkWireError(wire *structure.Wire) error {
	if e := wire.Get("error"); e.Exists() && e.Type != gjson.Null {
		if msg := e.Get("message").String(); msg != "" {
			return fmt.Errorf("upstream error in chat response: %s", msg)
		}
		if e.Type == gjson.String && e.Str != "" {
			return fmt.Errorf("upstream error in chat response: %s", e.Str)
		}
		return fmt.Errorf("upstream error in chat response: %s", e.Raw)
	}
	if ce := wire.Get("choices.0.error"); ce.Exists() && ce.Type != gjson.Null {
		if msg := ce.Get("message").String(); msg != "" {
			return fmt.Errorf("upstream choice error: %s", msg)
		}
		return fmt.Errorf("upstream choice error: %s", ce.Raw)
	}
	if et, em := wire.Get("error_type"), wire.Get("error_message"); et.Type == gjson.String && et.Str != "" || em.Type == gjson.String && em.Str != "" {
		return fmt.Errorf("upstream error (%s): %s", et.String(), em.String())
	}
	return nil
}

func streamWireError(v gjson.Result) (json.RawMessage, bool) {
	if ce := v.Get("choices.0.error"); ce.Exists() && ce.Type != gjson.Null {
		return json.RawMessage(ce.Raw), true
	}
	if ge := v.Get("x_groq.error"); ge.Type == gjson.String && ge.Str != "" {
		b, _ := json.Marshal(map[string]string{"message": ge.Str, "type": "server_error"})
		return b, true
	}
	if et, em := v.Get("error_type"), v.Get("error_message"); (et.Type == gjson.String && et.Str != "") || (em.Type == gjson.String && em.Str != "") {
		b, _ := json.Marshal(map[string]string{"message": em.String(), "type": et.String()})
		return b, true
	}
	return nil, false
}

func reasoningDetailsText(v gjson.Result) (string, bool) {
	if details := v.Get("reasoning_details"); details.IsArray() {
		var parts []string
		for _, item := range details.Array() {
			switch item.Get("type").String() {
			case "reasoning.text":
				if t := item.Get("text").String(); t != "" {
					parts = append(parts, t)
				}
			case "reasoning.summary":
				if s := item.Get("summary").String(); s != "" {
					parts = append(parts, s)
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n"), true
		}
	}
	if steps := v.Get("reasoning_steps"); steps.IsArray() {
		var parts []string
		for _, step := range steps.Array() {
			if t := step.Get("thought").String(); t != "" {
				parts = append(parts, t)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n"), true
		}
	}
	return "", false
}

func splitLeadingThinkTag(text string) (think, rest string, ok bool) {
	trimmed := strings.TrimLeft(text, " \t\r\n")
	if !strings.HasPrefix(trimmed, "<think>") {
		return "", text, false
	}
	after := trimmed[len("<think>"):]
	end := strings.Index(after, "</think>")
	if end < 0 {
		return "", text, false
	}
	think = strings.TrimSpace(after[:end])
	rest = strings.TrimLeft(after[end+len("</think>"):], "\r\n ")
	return think, rest, true
}

func appendTopLevelCitations(doc gjson.Result, out []composite.Content, lastText int, seen map[string]bool) []composite.Content {
	if seen == nil {
		seen = map[string]bool{}
	}

	for i := range out {
		if out[i].Type == v4.LanguageModelContentTypeSource && out[i].URL != nil {
			seen[*out[i].URL] = true
		}
	}
	add := func(urlStr string, title *string, native json.RawMessage) {
		if urlStr == "" || seen[urlStr] {
			return
		}
		seen[urlStr] = true
		cit := ext.Citation{
			Native:   native,
			URL:      structure.Ptr(urlStr),
			Title:    title,
			Location: &ext.CitationLocation{Type: ext.CitationLocationTypeURLCitation},
		}
		if lastText >= 0 {
			if out[lastText].Ext == nil {
				out[lastText].Ext = &composite.PartExt{}
			}
			out[lastText].Ext.Citation = append(out[lastText].Ext.Citation, cit)
		}
		out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeSource,
			SourceType: structure.Ptr(v4.LanguageModelContentSourceTypeURL),
			ID:         structure.Ptr(structure.GenerateID()),
			URL:        structure.Ptr(urlStr),
			Title:      title,
		}})
	}
	for _, sr := range sortedSearchResults(doc.Get("search_results")) {
		add(sr.Get("url").String(), optString(sr.Get("title")), json.RawMessage(sr.Raw))
	}
	for _, c := range doc.Get("citations").Array() {
		if c.Type == gjson.String {
			add(c.Str, nil, json.RawMessage(c.Raw))
		} else if c.IsObject() {
			add(c.Get("url").String(), optString(c.Get("title")), json.RawMessage(c.Raw))
		}
	}
	return out
}

func (d *chunkDecoder) emitStreamTopLevelCitations(doc gjson.Result, out *structure.StreamDecodeOutput) {
	emit := func(urlStr string, title *string, native json.RawMessage) {
		if urlStr == "" {
			return
		}
		if d.seenSourceURLs == nil {
			d.seenSourceURLs = map[string]bool{}
		}
		if d.seenSourceURLs[urlStr] {
			return
		}
		d.seenSourceURLs[urlStr] = true
		ev := event(v4.LanguageModelStreamPartTypeSource)
		ev.SourceType = structure.Ptr(v4.LanguageModelStreamPartSourceTypeURL)
		ev.ID = structure.Ptr(structure.GenerateID())
		ev.URL = structure.Ptr(urlStr)
		ev.Title = title
		ev.Ext = &composite.StreamExt{Citation: []ext.Citation{{
			Native:   native,
			URL:      structure.Ptr(urlStr),
			Title:    title,
			Location: &ext.CitationLocation{Type: ext.CitationLocationTypeURLCitation},
		}}}
		out.Events = append(out.Events, ev)
	}
	for _, sr := range sortedSearchResults(doc.Get("search_results")) {
		emit(sr.Get("url").String(), optString(sr.Get("title")), json.RawMessage(sr.Raw))
	}
	for _, c := range doc.Get("citations").Array() {
		if c.Type == gjson.String {
			emit(c.Str, nil, json.RawMessage(c.Raw))
		} else if c.IsObject() {
			emit(c.Get("url").String(), optString(c.Get("title")), json.RawMessage(c.Raw))
		}
	}
}

func enrichCompatMetadata(doc, usage, msgOrDelta gjson.Result, into map[string]json.RawMessage) {
	for _, kv := range [][2]string{
		{"cost", "cost"},
		{"is_byok", "isByok"},
		{"cost_details", "costDetails"},
		{"estimated_cost", "estimatedCost"},
		{"citation_tokens", "citationTokens"},
		{"search_context_size", "searchContextSize"},
	} {
		if v := usage.Get(kv[0]); v.Exists() && v.Type != gjson.Null {
			into[kv[1]] = json.RawMessage(v.Raw)
		}
	}
	if rd := msgOrDelta.Get("reasoning_details"); rd.IsArray() && len(rd.Array()) > 0 {

		if prev, ok := into["reasoningDetails"]; ok && len(prev) > 2 {
			var merged []json.RawMessage
			if json.Unmarshal(prev, &merged) == nil {
				for _, item := range rd.Array() {
					merged = append(merged, json.RawMessage(item.Raw))
				}
				if b, err := json.Marshal(merged); err == nil {
					into["reasoningDetails"] = b
				}
			}
		} else {
			into["reasoningDetails"] = json.RawMessage(rd.Raw)
		}
	}
	if ti := doc.Get("time_info"); ti.IsObject() {
		into["timeInfo"] = json.RawMessage(ti.Raw)
	}
	if xg := doc.Get("x_groq"); xg.IsObject() {
		into["xGroq"] = json.RawMessage(xg.Raw)
	}
}
