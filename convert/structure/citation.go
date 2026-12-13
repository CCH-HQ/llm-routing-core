// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"encoding/json"
	"unicode/utf8"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func IsGatewayCitation(c ext.Citation) bool {
	return len(c.Native) == 0 && c.Location == nil && (c.Anchor != nil || c.EncryptedIndex != nil)
}

// URLCitations handles URL citations.
func URLCitations(cits []ext.Citation) []ext.Citation {
	var out []ext.Citation
	for _, c := range cits {
		if Deref(c.URL) != "" {
			out = append(out, c)
		}
	}
	return out
}

func IsAnthropicCitation(raw json.RawMessage) bool {
	if len(raw) == 0 || !gjson.ValidBytes(raw) {
		return false
	}
	v := gjson.ParseBytes(raw)
	if !v.IsObject() {
		return false
	}
	switch v.Get("type").String() {
	case "char_location", "page_location", "content_block_location", "search_result_location":
		return true
	case "web_search_result_location":
		idx := v.Get("encrypted_index")
		return idx.Type == gjson.String && idx.Str != ""
	}
	return false
}

func IsResponsesAnnotation(raw json.RawMessage, xai bool) bool {
	if len(raw) == 0 || !gjson.ValidBytes(raw) {
		return false
	}
	v := gjson.ParseBytes(raw)
	if !v.IsObject() {
		return false
	}
	switch v.Get("type").String() {
	case "url_citation":
		return v.Get("url").Type == gjson.String && !v.Get("url_citation").Exists() &&
			v.Get("start_index").Type == gjson.Number && v.Get("end_index").Type == gjson.Number &&
			v.Get("title").Type == gjson.String
	case "file_citation":
		return !xai && v.Get("file_id").Type == gjson.String && v.Get("filename").Type == gjson.String && v.Get("index").Type == gjson.Number
	case "container_file_citation":
		return !xai && v.Get("container_id").Type == gjson.String && v.Get("file_id").Type == gjson.String &&
			v.Get("filename").Type == gjson.String && v.Get("start_index").Type == gjson.Number && v.Get("end_index").Type == gjson.Number
	case "file_path":
		return !xai && v.Get("file_id").Type == gjson.String && v.Get("index").Type == gjson.Number
	}
	return false
}

// MetadataCitations handles metadata citations.
func MetadataCitations(md map[string]json.RawMessage) []ext.Citation {
	if len(md) == 0 {
		return nil
	}
	var out []ext.Citation
	for _, ns := range []string{"openai", "xai"} {
		for _, a := range gjson.GetBytes(md[ns], "annotations").Array() {
			if !a.IsObject() {
				continue
			}
			typ := ext.CitationLocationType(a.Get("type").String())
			c := ext.Citation{Native: json.RawMessage(a.Raw)}
			if u := a.Get("url"); u.Type == gjson.String && u.Str != "" {
				c.URL = Ptr(u.Str)
			}
			if t := a.Get("title"); t.Type == gjson.String {
				c.Title = Ptr(t.Str)
			} else if fn := a.Get("filename"); fn.Type == gjson.String && fn.Str != "" {
				c.Title = Ptr(fn.Str)
			}
			if s, e := a.Get("start_index"), a.Get("end_index"); s.Type == gjson.Number && e.Type == gjson.Number {
				if !typ.Valid() {
					typ = ext.CitationLocationTypeURLCitation
				}
				c.Location = &ext.CitationLocation{Type: typ, StartIndex: Ptr(s.Int()), EndIndex: Ptr(e.Int())}
			} else if typ.Valid() {
				c.Location = &ext.CitationLocation{Type: typ}
			}
			out = append(out, c)
		}
	}
	for _, a := range gjson.GetBytes(md["anthropic"], "citations").Array() {
		if !a.IsObject() {
			continue
		}
		typ := ext.CitationLocationType(a.Get("type").String())
		c := ext.Citation{Native: json.RawMessage(a.Raw)}
		if u := a.Get("url"); u.Type == gjson.String && u.Str != "" {
			c.URL = Ptr(u.Str)
		}
		if t := a.Get("title"); t.Type == gjson.String {
			c.Title = Ptr(t.Str)
		}
		if ct := a.Get("cited_text"); ct.Type == gjson.String && ct.Str != "" {
			c.CitedText = Ptr(ct.Str)
		}
		if typ.Valid() {
			c.Location = &ext.CitationLocation{Type: typ}
		}
		out = append(out, c)
	}
	return out
}

// EffectiveCitations handles effective citations.
func EffectiveCitations(extCits []ext.Citation, md map[string]json.RawMessage) []ext.Citation {
	if len(extCits) > 0 {
		return extCits
	}
	return MetadataCitations(md)
}

// ClampByteOffset handles clamp byte offset.
func ClampByteOffset(text string, offset int) int {
	if offset <= 0 {
		return 0
	}
	if offset >= len(text) {
		return len(text)
	}
	for offset > 0 && !utf8.RuneStart(text[offset]) {
		offset--
	}
	return offset
}

// RuneIndex handles rune index.
func RuneIndex(text string, byteOffset int) int {
	return utf8.RuneCountInString(text[:ClampByteOffset(text, byteOffset)])
}

// ByteOffset handles byte offset.
func ByteOffset(text string, runeOffset int) int {
	if runeOffset <= 0 {
		return 0
	}
	i := 0
	for ; runeOffset > 0 && i < len(text); runeOffset-- {
		_, size := utf8.DecodeRuneInString(text[i:])
		i += size
	}
	return i
}

// TrailingBytes handles trailing bytes.
func TrailingBytes(text string, runes int) int {
	n := 0
	for i := len(text); i > 0 && runes > 0; runes-- {
		_, size := utf8.DecodeLastRuneInString(text[:i])
		i -= size
		n += size
	}
	return n
}

func locatedSpan(c ext.Citation) (start, end int, ok bool) {
	l := c.Location
	if l == nil || l.StartIndex == nil || l.EndIndex == nil {
		return 0, 0, false
	}
	return int(*l.StartIndex), int(*l.EndIndex), true
}

// CitationSpan handles citation span.
func CitationSpan(c ext.Citation, text string) (int, int) {
	if c.Anchor != nil {
		return AnchorSpan(c, text)
	}
	length := utf8.RuneCountInString(text)
	if c.Location == nil {
		return length, length
	}
	start, end, ok := locatedSpan(c)
	if !ok {
		return 0, length
	}
	if c.Location.Type == ext.CitationLocationTypeGroundingSupport {
		start, end = RuneIndex(text, start), RuneIndex(text, end)
	}
	start = min(max(start, 0), length)
	end = min(max(end, start), length)
	return start, end
}

// CitationByteSpan handles citation byte span.
func CitationByteSpan(c ext.Citation, text string) (int, int) {
	if c.Anchor == nil && c.Location != nil && c.Location.Type == ext.CitationLocationTypeGroundingSupport {
		if start, end, ok := locatedSpan(c); ok {
			s := ClampByteOffset(text, start)
			e := max(ClampByteOffset(text, end), s)
			return s, e
		}
	}
	rs, re := CitationSpan(c, text)
	return ByteOffset(text, rs), ByteOffset(text, re)
}

// StreamCitationSpan handles stream citation span.
func StreamCitationSpan(c ext.Citation, partText string, partStart, written int) (int, int) {
	partStart = min(max(partStart, 0), written)
	if c.Anchor != nil {
		return max(written-AnchorLength(c), 0), written
	}
	if c.Location == nil {
		return written, written
	}
	start, end, ok := locatedSpan(c)
	if !ok {
		return partStart, written
	}
	if c.Location.Type == ext.CitationLocationTypeGroundingSupport {
		start, end = RuneIndex(partText, start), RuneIndex(partText, end)
	}
	start = min(max(partStart+start, partStart), written)
	end = min(max(partStart+end, start), written)
	return start, end
}

// StreamCitationByteSpan handles stream citation byte span.
func StreamCitationByteSpan(c ext.Citation, fullText, partText string, partStartBytes, writtenBytes int) (int, int) {
	partStartBytes = min(max(partStartBytes, 0), writtenBytes)
	if c.Anchor != nil {
		return max(writtenBytes-TrailingBytes(fullText, AnchorLength(c)), 0), writtenBytes
	}
	if c.Location == nil {
		return writtenBytes, writtenBytes
	}
	start, end, ok := locatedSpan(c)
	if !ok {
		return partStartBytes, writtenBytes
	}
	if c.Location.Type == ext.CitationLocationTypeGroundingSupport {
		s := ClampByteOffset(partText, start)
		e := max(ClampByteOffset(partText, end), s)
		s = min(partStartBytes+s, writtenBytes)
		e = min(max(partStartBytes+e, s), writtenBytes)
		return s, e
	}
	partRunes := utf8.RuneCountInString(partText)
	rs := min(max(start, 0), partRunes)
	re := min(max(end, rs), partRunes)
	s := min(partStartBytes+ByteOffset(partText, rs), writtenBytes)
	e := min(max(partStartBytes+ByteOffset(partText, re), s), writtenBytes)
	return s, e
}
