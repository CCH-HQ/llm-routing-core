// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package derive implements deterministic derived-value calculators used by
// client templates (such as Claude Code's system-prompt billing fingerprint).
package derive

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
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
	probes := [3]rune{'0', '0', '0'}
	unitIdx := 0
	for _, r := range text {
		if r <= 0xFFFF {
			switch unitIdx {
			case 4:
				probes[0] = rune(uint16(r))
			case 7:
				probes[1] = rune(uint16(r))
			case 20:
				probes[2] = rune(uint16(r))
			}
			unitIdx++
		} else {
			r1, r2 := utf16.EncodeRune(r)
			switch unitIdx {
			case 4:
				probes[0] = r1
			case 7:
				probes[1] = r1
			case 20:
				probes[2] = r1
			}
			switch unitIdx + 1 {
			case 4:
				probes[0] = r2
			case 7:
				probes[1] = r2
			case 20:
				probes[2] = r2
			}
			unitIdx += 2
		}
		if unitIdx > 20 {
			break
		}
	}

	var stackBuf [128]byte
	buf := append(stackBuf[:0], claudeCodeBillingSalt...)
	buf = utf8.AppendRune(buf, probes[0])
	buf = utf8.AppendRune(buf, probes[1])
	buf = utf8.AppendRune(buf, probes[2])
	buf = append(buf, version...)
	digest := sha256.Sum256(buf)
	var hexBuf [4]byte
	hex.Encode(hexBuf[:], digest[:2])
	return string(hexBuf[:3])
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
	dec := jsontext.NewDecoder(bytes.NewReader(body), jsontext.AllowDuplicateNames(true), jsontext.AllowInvalidUTF8(true))
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() != '{' {
		return ""
	}
	for dec.PeekKind() != '}' {
		keyTok, err := dec.ReadToken()
		if err != nil {
			return ""
		}
		key := keyTok.String()
		if key != "messages" && !strings.EqualFold(key, "messages") {
			if err := dec.SkipValue(); err != nil {
				return ""
			}
			continue
		}
		if dec.PeekKind() != '[' {
			return ""
		}
		if _, err := dec.ReadToken(); err != nil {
			return ""
		}
		for dec.PeekKind() != ']' {
			switch dec.PeekKind() {
			case 'n':
				if err := dec.SkipValue(); err != nil {
					return ""
				}
				continue
			case '{':
			default:
				return ""
			}
			if _, err := dec.ReadToken(); err != nil {
				return ""
			}
			var (
				role        string
				isMeta      bool
				contentText string
			)
			for dec.PeekKind() != '}' {
				fTok, err := dec.ReadToken()
				if err != nil {
					return ""
				}
				fk := fTok.String()
				switch {
				case fk == "role" || strings.EqualFold(fk, "role"):
					switch dec.PeekKind() {
					case '"':
						vTok, err := dec.ReadToken()
						if err != nil {
							return ""
						}
						role = vTok.String()
					case 'n':
						if err := dec.SkipValue(); err != nil {
							return ""
						}
					default:
						return ""
					}
				case fk == "isMeta" || fk == "is_meta" || strings.EqualFold(fk, "isMeta") || strings.EqualFold(fk, "is_meta"):
					switch dec.PeekKind() {
					case 't', 'f':
						vTok, err := dec.ReadToken()
						if err != nil {
							return ""
						}
						if vTok.Bool() {
							isMeta = true
						}
					case 'n':
						if err := dec.SkipValue(); err != nil {
							return ""
						}
					default:
						return ""
					}
				case fk == "content" || strings.EqualFold(fk, "content"):
					if isMeta || (role != "" && role != "user") {
						if err := dec.SkipValue(); err != nil {
							return ""
						}
						continue
					}
					switch dec.PeekKind() {
					case '"':
						vTok, err := dec.ReadToken()
						if err != nil {
							return ""
						}
						contentText = vTok.String()
					case '[':
						text, ok := readFirstTextBlock(dec)
						if !ok {
							return ""
						}
						contentText = text
					default:
						if err := dec.SkipValue(); err != nil {
							return ""
						}
						contentText = ""
					}
				default:
					if err := dec.SkipValue(); err != nil {
						return ""
					}
				}
			}
			// Consume closing '}' of message object.
			if _, err := dec.ReadToken(); err != nil {
				return ""
			}
			if role == "user" && !isMeta {
				return contentText
			}
		}
		return ""
	}
	return ""
}

func readFirstTextBlock(dec *jsontext.Decoder) (string, bool) {
	if _, err := dec.ReadToken(); err != nil {
		return "", false
	}
	var (
		foundText bool
		firstText string
	)
	for dec.PeekKind() != ']' {
		if foundText {
			if err := dec.SkipValue(); err != nil {
				return "", false
			}
			continue
		}
		switch dec.PeekKind() {
		case 'n':
			if err := dec.SkipValue(); err != nil {
				return "", false
			}
			continue
		case '{':
		default:
			if err := dec.SkipValue(); err != nil {
				return "", false
			}
			// Non-object element makes json.Unmarshal into []block fail -> "".
			for dec.PeekKind() != ']' {
				if err := dec.SkipValue(); err != nil {
					return "", false
				}
			}
			_, _ = dec.ReadToken()
			return "", true
		}
		if _, err := dec.ReadToken(); err != nil {
			return "", false
		}
		var (
			blockType string
			blockText string
		)
		for dec.PeekKind() != '}' {
			kTok, err := dec.ReadToken()
			if err != nil {
				return "", false
			}
			k := kTok.String()
			switch {
			case k == "type" || strings.EqualFold(k, "type"):
				switch dec.PeekKind() {
				case '"':
					vTok, err := dec.ReadToken()
					if err != nil {
						return "", false
					}
					blockType = vTok.String()
				case 'n':
					if err := dec.SkipValue(); err != nil {
						return "", false
					}
				default:
					if err := dec.SkipValue(); err != nil {
						return "", false
					}
				}
			case k == "text" || strings.EqualFold(k, "text"):
				if blockType != "" && blockType != "text" {
					if err := dec.SkipValue(); err != nil {
						return "", false
					}
					continue
				}
				switch dec.PeekKind() {
				case '"':
					vTok, err := dec.ReadToken()
					if err != nil {
						return "", false
					}
					blockText = vTok.String()
				case 'n':
					if err := dec.SkipValue(); err != nil {
						return "", false
					}
				default:
					if err := dec.SkipValue(); err != nil {
						return "", false
					}
				}
			default:
				if err := dec.SkipValue(); err != nil {
					return "", false
				}
			}
		}
		if _, err := dec.ReadToken(); err != nil {
			return "", false
		}
		if blockType == "text" {
			foundText = true
			firstText = blockText
		}
	}
	if _, err := dec.ReadToken(); err != nil {
		return "", false
	}
	return firstText, true
}
