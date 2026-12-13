// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure_test

import (
	"encoding/json"
	"testing"
	"unicode/utf8"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestRuneAndByteOffsetEmojiCJK(t *testing.T) {

	text := "前缀🌍：纽约今天晴🚀18°C，完毕。"
	if got := structure.ByteOffset(text, 4); got != 13 {
		t.Fatalf("ByteOffset(4) = %d, want 13", got)
	}
	if got := structure.ByteOffset(text, 14); got != 37 {
		t.Fatalf("ByteOffset(14) = %d, want 37", got)
	}
	if got := text[13:37]; got != "纽约今天晴🚀18°C" {
		t.Fatalf("byte slice = %q", got)
	}
	if got := structure.RuneIndex(text, 13); got != 4 {
		t.Fatalf("RuneIndex(13) = %d, want 4", got)
	}
	if got := structure.RuneIndex(text, 37); got != 14 {
		t.Fatalf("RuneIndex(37) = %d, want 14", got)
	}

	if got := structure.ClampByteOffset(text, 8); got != 6 {
		t.Fatalf("ClampByteOffset(8) = %d, want 6", got)
	}
	if got := structure.RuneIndex(text, 8); got != 2 {
		t.Fatalf("RuneIndex(8) = %d, want 2", got)
	}

	if got := structure.ClampByteOffset(text, -5); got != 0 {
		t.Fatalf("ClampByteOffset(-5) = %d, want 0", got)
	}
	if got := structure.ClampByteOffset(text, 999); got != len(text) {
		t.Fatalf("ClampByteOffset(999) = %d, want %d", got, len(text))
	}
	if got := structure.ByteOffset(text, 999); got != len(text) {
		t.Fatalf("ByteOffset(999) = %d, want %d", got, len(text))
	}
}

func TestCitationSpanAndStreamParity(t *testing.T) {
	prefix := "导语🌤️。"   // 5 runes, 13 UTF-8 bytes
	block := "纽约晴🚀18°C" // 8 runes, 18 UTF-8 bytes
	full := prefix + block
	prefixRunes := utf8.RuneCountInString(prefix)
	fullRunes := utf8.RuneCountInString(full)

	gs := ext.Citation{
		URL:      structure.Ptr("https://example.com/w"),
		Location: &ext.CitationLocation{Type: ext.CitationLocationTypeGroundingSupport, StartIndex: structure.Ptr(int64(6)), EndIndex: structure.Ptr(int64(18))},
	}
	rs, re := structure.CitationSpan(gs, block)
	if rs != 2 || re != 8 || string([]rune(block)[rs:re]) != "晴🚀18°C" {
		t.Fatalf("CitationSpan(grounding_support) = [%d,%d), want [2,8)", rs, re)
	}
	srs, sre := structure.StreamCitationSpan(gs, block, prefixRunes, fullRunes)
	if srs != prefixRunes+rs || sre != prefixRunes+re {
		t.Fatalf("StreamCitationSpan(grounding_support) = [%d,%d), want [%d,%d)", srs, sre, prefixRunes+rs, prefixRunes+re)
	}
	bs, be := structure.CitationByteSpan(gs, block)
	sbs, sbe := structure.StreamCitationByteSpan(gs, full, block, len(prefix), len(full))
	if bs != 6 || be != 18 || sbs != len(prefix)+6 || sbe != len(prefix)+18 || full[sbs:sbe] != "晴🚀18°C" {
		t.Fatalf("byte spans = [%d,%d) / [%d,%d)", bs, be, sbs, sbe)
	}

	uc := ext.Citation{
		URL:      structure.Ptr("https://example.com/w"),
		Location: &ext.CitationLocation{Type: ext.CitationLocationTypeURLCitation, StartIndex: structure.Ptr(int64(2)), EndIndex: structure.Ptr(int64(8))},
	}
	bs, be = structure.CitationByteSpan(uc, block)
	sbs, sbe = structure.StreamCitationByteSpan(uc, full, block, len(prefix), len(full))
	if bs != 6 || be != 18 || sbs != len(prefix)+6 || sbe != len(prefix)+18 {
		t.Fatalf("url_citation byte spans = [%d,%d) / [%d,%d), want [6,18) / [%d,%d)", bs, be, sbs, sbe, len(prefix)+6, len(prefix)+18)
	}

	blkCit := ext.Citation{
		URL:      structure.Ptr("https://example.com/w"),
		Location: &ext.CitationLocation{Type: ext.CitationLocationTypeWebSearchResultLocation},
	}
	rs, re = structure.CitationSpan(blkCit, block)
	srs, sre = structure.StreamCitationSpan(blkCit, block, prefixRunes, fullRunes)
	if rs != 0 || re != 8 || srs != prefixRunes || sre != fullRunes {
		t.Fatalf("block citation spans = [%d,%d) / [%d,%d), want [0,8) / [%d,%d)", rs, re, srs, sre, prefixRunes, fullRunes)
	}
	sbs, sbe = structure.StreamCitationByteSpan(blkCit, full, block, len(prefix), len(full))
	if sbs != len(prefix) || sbe != len(full) || full[sbs:sbe] != block {
		t.Fatalf("block citation stream byte span = [%d,%d) (%q), want %q", sbs, sbe, full[sbs:sbe], block)
	}

	srcOnly := ext.Citation{URL: structure.Ptr("https://example.com/unreferenced")}
	rs, re = structure.CitationSpan(srcOnly, block)
	srs, sre = structure.StreamCitationSpan(srcOnly, block, prefixRunes, fullRunes)
	if rs != 8 || re != 8 || srs != fullRunes || sre != fullRunes {
		t.Fatalf("source-only spans = [%d,%d) / [%d,%d), want [8,8) / [%d,%d)", rs, re, srs, sre, fullRunes, fullRunes)
	}
}

func TestNativeCitationValidators(t *testing.T) {
	if !structure.IsAnthropicCitation(json.RawMessage(`{"type":"web_search_result_location","url":"https://a.example","title":"A","cited_text":"x","encrypted_index":"EqQB"}`)) {
		t.Fatal("expected valid Anthropic web_search_result_location")
	}
	if structure.IsAnthropicCitation(json.RawMessage(`{"type":"web_search_result_location","url":"https://a.example","title":"A","cited_text":"x","encrypted_index":""}`)) {
		t.Fatal("empty encrypted_index must not be accepted as replayable Anthropic citation")
	}
	if !structure.IsAnthropicCitation(json.RawMessage(`{"type":"char_location","cited_text":"abc","document_index":0,"document_title":"Doc","start_char_index":0,"end_char_index":3}`)) {
		t.Fatal("expected valid Anthropic char_location")
	}
	fileCit := json.RawMessage(`{"type":"file_citation","file_id":"file_1","filename":"a.pdf","index":3}`)
	if !structure.IsResponsesAnnotation(fileCit, false) {
		t.Fatal("expected OpenAI Responses to accept file_citation")
	}
	if structure.IsResponsesAnnotation(fileCit, true) {
		t.Fatal("xAI Responses must reject file_citation")
	}
	chatCit := json.RawMessage(`{"type":"url_citation","url_citation":{"url":"https://a.example","title":"A","start_index":0,"end_index":1}}`)
	if structure.IsResponsesAnnotation(chatCit, false) {
		t.Fatal("Chat nested url_citation must not be mistaken for Responses flat url_citation")
	}
}
