// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package bedrockconverse provides bedrockconverse primitives.
package bedrockconverse

import (
	"encoding/json"
	"net/http"
	"strings"
)

const (
	pkgPath   = "pkg/convert/bedrock_converse."
	codecID   = "bedrock_converse"
	namespace = "bedrock"
)

type restJSONError struct {
	Message string `json:"message"`
}

// EncodeError encodes error into wire format.
func EncodeError(status int, message string) ([]byte, error) {
	if strings.TrimSpace(message) == "" {
		message = http.StatusText(status)
		if message == "" {
			message = "request failed"
		}
	}
	return json.Marshal(restJSONError{Message: message})
}

// ErrorTypeHeader handles error type header.
func ErrorTypeHeader(status int) string {
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "ValidationException"
	case http.StatusUnauthorized, http.StatusForbidden:
		return "AccessDeniedException"
	case http.StatusNotFound:
		return "ResourceNotFoundException"
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		return "ModelTimeoutException"
	case http.StatusFailedDependency:
		return "ModelErrorException"
	case http.StatusTooManyRequests:
		return "ThrottlingException"
	case http.StatusServiceUnavailable, http.StatusBadGateway:
		return "ServiceUnavailableException"
	default:
		if status >= 400 && status < 500 {
			return "ValidationException"
		}
		return "InternalServerException"
	}
}

// StreamExceptionType handles stream exception type.
func StreamExceptionType(code, typ string) string {
	norm := strings.ToLower(strings.TrimSpace(code))
	if norm == "" {
		norm = strings.ToLower(strings.TrimSpace(typ))
	}
	switch {
	case strings.Contains(norm, "throttl") || strings.Contains(norm, "rate_limit") || strings.Contains(norm, "too_many") || norm == "429":
		return "throttlingException"
	case strings.Contains(norm, "unavailable") || strings.Contains(norm, "overloaded") || norm == "503":
		return "serviceUnavailableException"
	case strings.Contains(norm, "validation") || strings.Contains(norm, "invalid") || strings.Contains(norm, "bad_request") || strings.Contains(norm, "content_filter") || norm == "400":
		return "validationException"
	case strings.Contains(norm, "model_stream") || strings.Contains(norm, "failed_dependency") || norm == "424":
		return "modelStreamErrorException"
	default:
		return "internalServerException"
	}
}

// CanonicalStreamErrorCode handles canonical stream error code.
func CanonicalStreamErrorCode(exceptionType string) string {
	norm := strings.ToLower(strings.TrimSpace(exceptionType))
	if idx := strings.LastIndex(norm, "#"); idx >= 0 {
		norm = norm[idx+1:]
	}
	if idx := strings.Index(norm, ":"); idx >= 0 {
		norm = norm[:idx]
	}
	switch norm {
	case "throttlingexception":
		return "rate_limit_exceeded"
	case "serviceunavailableexception", "modelnotreadyexception":
		return "service_unavailable"
	case "validationexception":
		return "invalid_request_error"
	case "modelstreamerrorexception":
		return "model_stream_error"
	case "modeltimeoutexception":
		return "timeout"
	case "accessdeniedexception":
		return "permission_denied"
	default:
		return "server_error"
	}
}
