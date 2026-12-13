// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package base64util

import (
	"encoding/base64"
	"io"
	"strings"
)

// headChars is the base64 text that decodes to 513 bytes, one more than
// http.DetectContentType reads.
const headChars = 684

// Decode accepts padded or unpadded standard and URL-safe base64 with whitespace.
func Decode(s string) ([]byte, error) {
	value := stripWhitespace(s, 0)
	if value == "" {
		return nil, base64.CorruptInputError(0)
	}
	return encodingOf(value).DecodeString(value)
}

// DecodeHead decodes, as Decode does, only the leading text of s that
// http.DetectContentType needs, so a large payload can be sniffed cheaply.
func DecodeHead(s string) ([]byte, error) {
	return Decode(stripWhitespace(s, headChars))
}

// NewDecoder streams the bytes Decode returns for s without holding a cleaned
// copy of s or the decoded bytes. Reading fails wherever Decode fails.
func NewDecoder(s string) io.Reader {
	return base64.NewDecoder(encodingOf(s), &cleanReader{rest: s})
}

// stripWhitespace drops the whitespace Decode ignores. It stops once maxChars
// characters are kept; maxChars <= 0 keeps them all.
func stripWhitespace(s string, maxChars int) string {
	var b strings.Builder
	if maxChars > 0 && maxChars < len(s) {
		b.Grow(maxChars)
	}
	for i := range len(s) {
		if isSpace(s[i]) {
			continue
		}
		b.WriteByte(s[i])
		if maxChars > 0 && b.Len() >= maxChars {
			break
		}
	}
	return b.String()
}

func encodingOf(s string) *base64.Encoding {
	urlSafe, padded := strings.ContainsAny(s, "-_"), strings.Contains(s, "=")
	switch {
	case urlSafe && padded:
		return base64.URLEncoding
	case urlSafe:
		return base64.RawURLEncoding
	case padded:
		return base64.StdEncoding
	}
	return base64.RawStdEncoding
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// cleanReader hands a base64 stream decoder the text Decode would decode. The
// stream decoder decodes each chunk on its own and so accepts data after a
// padded chunk; cleanReader rejects that data itself, as Decode does.
type cleanReader struct {
	rest   string
	kept   int
	padded bool
}

func (r *cleanReader) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) && r.rest != "" {
		c := r.rest[0]
		r.rest = r.rest[1:]
		switch {
		case isSpace(c):
			continue
		case c == '=':
			r.padded = true
		case r.padded:
			return n, base64.CorruptInputError(r.kept)
		}
		p[n] = c
		n++
		r.kept++
	}
	if r.rest != "" {
		return n, nil
	}
	if r.kept == 0 {
		return 0, base64.CorruptInputError(0)
	}
	return n, io.EOF
}
