// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import "strings"

// ResourceClientTaskID handles resource client task ID.
func ResourceClientTaskID(upstreamID, publicID string) string {
	if i := strings.LastIndexByte(upstreamID, '/'); i >= 0 {
		return upstreamID[:i+1] + publicID
	}
	return publicID
}
