// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import "github.com/tidwall/gjson"

// TypedContent handles typed content.
func TypedContent(content gjson.Result, emit func(text string, thinking bool)) {
	typedContent(content, emit)
}
