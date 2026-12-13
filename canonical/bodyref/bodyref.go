// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package bodyref provides bodyref primitives.
package bodyref

type BodyRef struct {
	SpoolPath string
	SizeBytes int64
	SHA256    string
}
