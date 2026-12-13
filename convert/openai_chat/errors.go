// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import "net/http"

// ErrorType handles error type.
func ErrorType(statusCode int) string {
	switch statusCode {
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusForbidden:
		return "permission_error"
	case http.StatusNotFound:
		return "not_found_error"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	}
	if statusCode < http.StatusInternalServerError {
		return "invalid_request_error"
	}
	return "server_error"
}
