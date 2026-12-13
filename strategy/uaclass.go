// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package strategy

import "strings"

const maxUAClassLen = 32

const UAClassUnknown = "unknown"

// ClassifyUA handles classify UA.
func ClassifyUA(ua string) string {
	product := ua
	if i := strings.IndexByte(product, '/'); i >= 0 {
		product = product[:i]
	}
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(product)) {
		if b.Len() >= maxUAClassLen {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == ' ', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return UAClassUnknown
	}
	return out
}
