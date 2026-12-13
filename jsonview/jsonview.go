// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package jsonview provides zero-allocation read-only string views over immutable JSON byte slices.
package jsonview

import "unsafe"

// Of handles of.
func Of(body []byte) string {
	if len(body) == 0 {
		return ""
	}

	return unsafe.String(unsafe.SliceData(body), len(body)) // #nosec G103 -- validated or intentional usage
}

// Bytes handles bytes.
func Bytes(s string) []byte {
	if s == "" {
		return nil
	}

	return unsafe.Slice(unsafe.StringData(s), len(s)) // #nosec G103 -- validated or intentional usage
}

// Offset handles offset.
func Offset(outer, inner []byte) int {
	if !Within(outer, inner) {
		return -1
	}

	base, p := uintptr(unsafe.Pointer(unsafe.SliceData(outer))), uintptr(unsafe.Pointer(unsafe.SliceData(inner))) // #nosec G103 -- validated or intentional usage

	return int(p - base) // #nosec G115 -- validated or intentional usage
}

func Within(outer, inner []byte) bool {
	if len(outer) == 0 || len(inner) == 0 {
		return false
	}

	base, p := uintptr(unsafe.Pointer(unsafe.SliceData(outer))), uintptr(unsafe.Pointer(unsafe.SliceData(inner))) // #nosec G103 -- validated or intentional usage
	return p >= base && p-base <= uintptr(len(outer)) && uintptr(len(inner)) <= uintptr(len(outer))-(p-base)
}
