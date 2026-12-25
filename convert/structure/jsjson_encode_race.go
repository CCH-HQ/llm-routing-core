// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

//go:build race

package structure

import (
	"bytes"
	"encoding/json"
)

// Under -race, sonic runs both its uninstrumented JIT encoder (allocating 64 KiB
// stacks from a sync.Pool that -race randomly drops) and encoding/json.Marshal
// for race detection. Calling encoding/json directly preserves full TSAN
// coverage and identical output while avoiding sonic's duplicate work.

func encodeJSFallback(v any) ([]byte, error) {
	return stdEncodeJS(v)
}

func encodeRawFallback(v any) ([]byte, error) {
	return json.Marshal(v)
}

func encodeTrustedFallback(v any) ([]byte, error) {
	return json.Marshal(v)
}

var escapedLineSepPrefix = []byte(`\u202`)

func encodePromptFallback(v any, size int) ([]byte, error) {
	var b bytes.Buffer
	if size > 0 {
		b.Grow(size + size/8 + 128)
	}
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return unescapeLineSeparators(bytes.TrimSuffix(b.Bytes(), []byte("\n"))), nil
}

func unescapeLineSeparators(in []byte) []byte {
	if !bytes.Contains(in, escapedLineSepPrefix) {
		return in
	}
	out := make([]byte, 0, len(in))
	inString := false
	for i := 0; i < len(in); {
		c := in[i]
		if !inString {
			if c == '"' {
				inString = true
			}
			out = append(out, c)
			i++
			continue
		}
		if c == '"' {
			inString = false
			out = append(out, c)
			i++
			continue
		}
		if c == '\\' {
			if i+6 <= len(in) && in[i+1] == 'u' && in[i+2] == '2' && in[i+3] == '0' && in[i+4] == '2' {
				if in[i+5] == '8' {
					out = append(out, "\u2028"...)
					i += 6
					continue
				}
				if in[i+5] == '9' {
					out = append(out, "\u2029"...)
					i += 6
					continue
				}
			}
			if i+1 < len(in) {
				out = append(out, c, in[i+1])
				i += 2
				continue
			}
		}
		out = append(out, c)
		i++
	}
	return out
}
