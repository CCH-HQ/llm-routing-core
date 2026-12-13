// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"unicode"
	"unicode/utf8"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

// HanChars handles han chars.
func HanChars(s string) int64 {
	var n int64
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			n++
		}
	}
	return n
}

// CharCount handles char count.
func CharCount(extract catgen.RequestFeatureExtract, s string) (n int64, ok bool) {
	switch extract {
	case catgen.RequestFeatureExtractCharCount:
		return int64(utf8.RuneCountInString(s)), true
	case catgen.RequestFeatureExtractCharCountHanDouble:
		return int64(utf8.RuneCountInString(s)) + HanChars(s), true
	}
	return 0, false
}

// CharCountRule handles char count rule.
func CharCountRule(ep *catgen.Endpoint, feature catgen.RequestFeatureFeature) (catgen.RequestFeatureExtract, bool) {
	if ep == nil {
		return "", false
	}
	for i := range ep.RequestFeatures {
		f := &ep.RequestFeatures[i]
		if f.Feature != feature {
			continue
		}
		if _, ok := CharCount(f.Extract, ""); ok {
			return f.Extract, true
		}
	}
	return "", false
}
