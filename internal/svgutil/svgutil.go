// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package svgutil provides lightweight, bounded SVG MIME sniffing and root dimension parsing.
package svgutil

import (
	"bytes"
	"encoding/xml"
	"io"
	"math"
	"strconv"
	"strings"
)

const (
	maxPrologSteps = 64
	// MaxScanBytes bounds how many leading bytes IsSVG and ParseDimensions inspect
	// so multi-megabyte non-SVG or adversarial XML payloads cannot cause unbounded scans.
	MaxScanBytes = 64 * 1024
	maxSVGDim    = float64(math.MaxInt32)
)

// IsSVG reports whether raw starts with an SVG document root element (<svg or <svg:svg),
// tolerating an optional UTF-8 BOM, leading ASCII whitespace, XML declarations / processing
// instructions, XML comments, and a DOCTYPE declaration.
func IsSVG(raw []byte) bool {
	s := trimLeadingSVGProlog(raw)
	if len(s) < 4 || s[0] != '<' {
		return false
	}
	return hasSVGStartTag(s)
}

func hasSVGStartTag(s []byte) bool {
	// Match "<svg" followed by tag delimiter, or "<svg:svg" followed by tag delimiter.
	if bytes.HasPrefix(s, []byte("<svg")) {
		if len(s) == 4 {
			return false
		}
		if isTagDelimiter(s[4]) {
			return true
		}
		if bytes.HasPrefix(s, []byte("<svg:svg")) && len(s) > 8 && isTagDelimiter(s[8]) {
			return true
		}
	}
	return false
}

func isTagDelimiter(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n' || b == '>' || b == '/'
}

func trimLeadingSVGProlog(raw []byte) []byte {
	if len(raw) > MaxScanBytes {
		raw = raw[:MaxScanBytes]
	}
	s := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	for range maxPrologSteps {
		s = trimASCIIWhitespace(s)
		switch {
		case bytes.HasPrefix(s, []byte("<?")):
			idx := bytes.Index(s[2:], []byte("?>"))
			if idx < 0 {
				return nil
			}
			s = s[2+idx+2:]
		case bytes.HasPrefix(s, []byte("<!--")):
			idx := bytes.Index(s[4:], []byte("-->"))
			if idx < 0 {
				return nil
			}
			s = s[4+idx+3:]
		case hasASCIIPrefixFold(s, "<!DOCTYPE"):
			next, ok := skipDOCTYPE(s)
			if !ok {
				return nil
			}
			s = next
		default:
			return s
		}
	}
	return nil
}

func trimASCIIWhitespace(s []byte) []byte {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\r' || s[i] == '\n') {
		i++
	}
	return s[i:]
}

func hasASCIIPrefixFold(s []byte, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	for i := range len(prefix) {
		a := s[i]
		b := prefix[i]
		if a >= 'a' && a <= 'z' {
			a -= 'a' - 'A'
		}
		if b >= 'a' && b <= 'z' {
			b -= 'a' - 'A'
		}
		if a != b {
			return false
		}
	}
	return true
}

// skipDOCTYPE skips a single <!DOCTYPE ...> declaration including quoted strings,
// XML comments inside an optional [...] internal subset, and nested brackets.
func skipDOCTYPE(s []byte) ([]byte, bool) {
	depth := 0
	var quote byte
	for i := len("<!DOCTYPE"); i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if depth > 0 && bytes.HasPrefix(s[i:], []byte("<!--")) {
			end := bytes.Index(s[i+4:], []byte("-->"))
			if end < 0 {
				return nil, false
			}
			i += 4 + end + 2
			continue
		}
		switch c {
		case '"', '\'':
			quote = c
		case '[':
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
		case '>':
			if depth == 0 {
				return s[i+1:], true
			}
		}
	}
	return nil, false
}

// ParseDimensions extracts positive integer width and height from the root <svg>
// element's width, height, and/or viewBox attributes. Returns (0, 0, false) if raw
// is not an SVG or has no valid positive dimensions.
func ParseDimensions(raw []byte) (width, height int64, ok bool) {
	if len(raw) > MaxScanBytes {
		raw = raw[:MaxScanBytes]
	}
	if !IsSVG(raw) {
		return 0, 0, false
	}
	trimmed := bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	dec := xml.NewDecoder(bytes.NewReader(trimmed))
	dec.Entity = map[string]string{}

	var root xml.StartElement
	found := false
	for range maxPrologSteps {
		tok, err := dec.Token()
		if err != nil {
			if err == io.EOF {
				return 0, 0, false
			}
			return 0, 0, false
		}
		if se, isStart := tok.(xml.StartElement); isStart {
			if se.Name.Local != "svg" {
				return 0, 0, false
			}
			root = se
			found = true
			break
		}
	}
	if !found {
		return 0, 0, false
	}

	var wVal, hVal, vbW, vbH float64
	var hasW, hasH, hasVB bool
	for _, attr := range root.Attr {
		if attr.Name.Space != "" {
			continue
		}
		switch strings.ToLower(attr.Name.Local) {
		case "width":
			if v, valid := parseSVGLength(attr.Value); valid {
				wVal, hasW = v, true
			}
		case "height":
			if v, valid := parseSVGLength(attr.Value); valid {
				hVal, hasH = v, true
			}
		case "viewbox":
			if vw, vh, valid := parseSVGViewBox(attr.Value); valid {
				vbW, vbH, hasVB = vw, vh, true
			}
		}
	}

	switch {
	case hasW && hasH:
		return roundDim(wVal, hVal)
	case hasW && hasVB:
		return roundDim(wVal, wVal*(vbH/vbW))
	case hasH && hasVB:
		return roundDim(hVal*(vbW/vbH), hVal)
	case hasVB:
		return roundDim(vbW, vbH)
	default:
		return 0, 0, false
	}
}

func roundDim(w, h float64) (int64, int64, bool) {
	if math.IsNaN(w) || math.IsInf(w, 0) || math.IsNaN(h) || math.IsInf(h, 0) {
		return 0, 0, false
	}
	rw := math.Round(w)
	rh := math.Round(h)
	if rw < 1 || rh < 1 || rw > maxSVGDim || rh > maxSVGDim {
		return 0, 0, false
	}
	return int64(rw), int64(rh), true
}

func parseSVGLength(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasSuffix(s, "%") {
		return 0, false
	}
	// Split numeric prefix from optional unit suffix.
	end := len(s)
	for end > 0 {
		c := s[end-1]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
			end--
			continue
		}
		break
	}
	numStr := strings.TrimSpace(s[:end])
	unit := strings.ToLower(strings.TrimSpace(s[end:]))
	val, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
		return 0, false
	}
	var scale float64
	switch unit {
	case "", "px":
		scale = 1
	case "pt":
		scale = 96.0 / 72.0
	case "pc":
		scale = 16.0
	case "in":
		scale = 96.0
	case "cm":
		scale = 96.0 / 2.54
	case "mm":
		scale = 96.0 / 25.4
	default:
		// Relative units (em, rem, ex, vw, vh, etc.) have no fixed pixel size.
		return 0, false
	}
	px := val * scale
	if math.IsNaN(px) || math.IsInf(px, 0) || px <= 0 || px > maxSVGDim {
		return 0, false
	}
	return px, true
}

func parseSVGViewBox(raw string) (w, h float64, ok bool) {
	// SVG viewBox accepts spaces and/or commas as separators.
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	})
	if len(fields) != 4 {
		return 0, 0, false
	}
	if _, err := strconv.ParseFloat(fields[0], 64); err != nil {
		return 0, 0, false
	}
	if _, err := strconv.ParseFloat(fields[1], 64); err != nil {
		return 0, 0, false
	}
	vw, errW := strconv.ParseFloat(fields[2], 64)
	vh, errH := strconv.ParseFloat(fields[3], 64)
	if errW != nil || errH != nil || math.IsNaN(vw) || math.IsInf(vw, 0) || math.IsNaN(vh) || math.IsInf(vh, 0) {
		return 0, 0, false
	}
	if vw <= 0 || vh <= 0 || vw > maxSVGDim || vh > maxSVGDim {
		return 0, 0, false
	}
	return vw, vh, true
}
