// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package derive implements deterministic derived-value calculators used by
// client templates (such as Claude Code's system-prompt billing fingerprint).
package derive

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf16"
)

const claudeCodeBillingSalt = "59cf53e54c78"

// claudeCodeBillingPattern locates the cc_version=<version>.<3hex> segment
// inside a Claude Code x-anthropic-billing-header system prompt string.
var claudeCodeBillingPattern = regexp.MustCompile(`cc_version=([0-9][0-9A-Za-z._-]*)\.([0-9a-f]{3})(?:[;\s,]|$)`)

// BillingMatch describes a located Claude Code billing fingerprint inside a
// text string, with byte offsets of the 3-character hex fingerprint itself.
type BillingMatch struct {
	Version     string
	Fingerprint string
	Start       int // byte offset of the 3-hex fingerprint in the decoded string
	End         int // end byte offset (Start + 3)
}

// ClaudeCodeBillingFingerprint returns the three-character hex suffix Claude
// Code derives from the first user text and client version. Probe indexes
// (4, 7, 20) are UTF-16 code-unit indexes, matching JavaScript's text[i]
// behavior (including non-BMP characters).
func ClaudeCodeBillingFingerprint(text, version string) string {
	units := utf16.Encode([]rune(text))
	var probe strings.Builder
	for _, index := range []int{4, 7, 20} {
		r := rune('0')
		if index < len(units) {
			r = rune(units[index])
		}
		probe.WriteRune(r)
	}
	digest := sha256.Sum256([]byte(claudeCodeBillingSalt + probe.String() + version))
	return hex.EncodeToString(digest[:])[:3]
}

// FindClaudeCodeBillingFingerprint finds the billing version and 3-character
// hex fingerprint inside a Claude Code billing header string.
func FindClaudeCodeBillingFingerprint(s string) (BillingMatch, bool) {
	if !strings.Contains(s, "x-anthropic-billing-header:") {
		return BillingMatch{}, false
	}
	loc := claudeCodeBillingPattern.FindStringSubmatchIndex(s)
	if len(loc) < 6 {
		return BillingMatch{}, false
	}
	return BillingMatch{
		Version:     s[loc[2]:loc[3]],
		Fingerprint: s[loc[4]:loc[5]],
		Start:       loc[4],
		End:         loc[5],
	}, true
}

// FirstUserTextAnthropic reads the first non-meta user message from an
// Anthropic Messages JSON body. For block content it returns the first text
// block, matching Claude Code's billing-fingerprint input.
func FirstUserTextAnthropic(body []byte) string {
	var payload struct {
		Messages []struct {
			Role        string          `json:"role"`
			IsMeta      bool            `json:"isMeta"`
			IsMetaSnake bool            `json:"is_meta"`
			Content     json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	for _, message := range payload.Messages {
		if message.Role != "user" || message.IsMeta || message.IsMetaSnake {
			continue
		}
		var text string
		if json.Unmarshal(message.Content, &text) == nil {
			return text
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(message.Content, &blocks) != nil {
			return ""
		}
		for _, block := range blocks {
			if block.Type == "text" {
				return block.Text
			}
		}
		return ""
	}
	return ""
}
