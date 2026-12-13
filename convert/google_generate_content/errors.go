// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import "net/http"

// RPCStatus handles rpc status.
// See https://github.com/googleapis/googleapis/blob/master/google/rpc/code.proto
func RPCStatus(statusCode int) string {
	switch statusCode {
	case http.StatusBadRequest:
		return "INVALID_ARGUMENT"
	case http.StatusUnauthorized:
		return "UNAUTHENTICATED"
	case http.StatusForbidden:
		return "PERMISSION_DENIED"
	case http.StatusNotFound:
		return "NOT_FOUND"
	case http.StatusConflict:
		return "ABORTED"
	case http.StatusTooManyRequests:
		return "RESOURCE_EXHAUSTED"
	case 499:
		return "CANCELLED"
	case http.StatusInternalServerError:
		return "INTERNAL"
	case http.StatusNotImplemented:
		return "UNIMPLEMENTED"
	case http.StatusServiceUnavailable:
		return "UNAVAILABLE"
	case http.StatusGatewayTimeout:
		return "DEADLINE_EXCEEDED"
	}
	if statusCode < http.StatusInternalServerError {
		return "FAILED_PRECONDITION"
	}
	return "INTERNAL"
}
