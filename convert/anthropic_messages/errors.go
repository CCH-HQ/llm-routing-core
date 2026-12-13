// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import "net/http"

var errorTypes = map[string]bool{
	"invalid_request_error": true,
	"authentication_error":  true,
	"billing_error":         true,
	"permission_error":      true,
	"not_found_error":       true,
	"request_too_large":     true,
	"rate_limit_error":      true,
	"api_error":             true,
	"overloaded_error":      true,
	"timeout_error":         true,
}

var statusErrorTypes = map[int]string{
	http.StatusUnauthorized:          "authentication_error",
	http.StatusPaymentRequired:       "billing_error",
	http.StatusForbidden:             "permission_error",
	http.StatusNotFound:              "not_found_error",
	http.StatusRequestEntityTooLarge: "request_too_large",
	http.StatusTooManyRequests:       "rate_limit_error",
	529:                              "overloaded_error",
}

// ErrorType handles error type.
func ErrorType(statusCode int) string {
	if t, ok := statusErrorTypes[statusCode]; ok {
		return t
	}
	if statusCode < http.StatusInternalServerError {
		return "invalid_request_error"
	}
	return "api_error"
}

// HTTPErrorType handles HTTP error type.
func HTTPErrorType(statusCode int, upstreamType string) string {
	if t, ok := statusErrorTypes[statusCode]; ok {
		return t
	}
	if errorTypes[upstreamType] {
		return upstreamType
	}
	return ErrorType(statusCode)
}

// StreamErrorType handles stream error type.
// See https://platform.claude.com/docs/en/build-with-claude/streaming
func StreamErrorType(upstreamType string, statusCode int) string {
	if errorTypes[upstreamType] {
		return upstreamType
	}
	return ErrorType(statusCode)
}
