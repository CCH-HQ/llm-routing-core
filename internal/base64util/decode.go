// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package base64util

import (
	"encoding/base64"
	"strings"
)

// Decode accepts padded or unpadded standard and URL-safe base64 with whitespace.
func Decode(s string) ([]byte, error) {
	var clean strings.Builder
	for i := range len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
		default:
			clean.WriteByte(s[i])
		}
	}
	value := clean.String()
	if value == "" {
		return nil, base64.CorruptInputError(0)
	}
	if strings.ContainsAny(value, "-_") {
		if strings.Contains(value, "=") {
			return base64.URLEncoding.DecodeString(value)
		}
		return base64.RawURLEncoding.DecodeString(value)
	}
	if strings.Contains(value, "=") {
		return base64.StdEncoding.DecodeString(value)
	}
	return base64.RawStdEncoding.DecodeString(value)
}
