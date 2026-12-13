// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var errorCodes = map[int]string{
	http.StatusBadRequest:                   "invalid_request",
	http.StatusUnauthorized:                 "authentication",
	http.StatusPaymentRequired:              "payment_required",
	http.StatusForbidden:                    "permission_denied",
	http.StatusNotFound:                     "not_found",
	http.StatusConflict:                     "aborted",
	http.StatusRequestedRangeNotSatisfiable: "out_of_range",
	http.StatusTooManyRequests:              "rate_limit_exceeded",
	499:                                     "cancelled",
	http.StatusInternalServerError:          "api_error",
	http.StatusNotImplemented:               "unimplemented",
	http.StatusServiceUnavailable:           "service_unavailable",
	http.StatusGatewayTimeout:               "deadline_exceeded",
}

// ErrorCode handles error code.
func ErrorCode(status int) string {
	if code, ok := errorCodes[status]; ok {
		return code
	}
	if text := http.StatusText(status); text != "" {
		return strings.ToLower(strings.NewReplacer(" ", "_", "-", "_", "'", "").Replace(text))
	}
	if status < http.StatusInternalServerError {
		return errorCodes[http.StatusBadRequest]
	}
	return errorCodes[http.StatusInternalServerError]
}

type errorEnvelope struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// EncodeError encodes error into wire format.
func EncodeError(status int, message string) ([]byte, error) {
	return json.Marshal(errorEnvelope{Error: errorDetail{Code: ErrorCode(status), Message: message}})
}

var errorCodeNames = func() map[string]bool {
	names := make(map[string]bool, len(errorCodes))
	for _, code := range errorCodes {
		names[code] = true
	}
	return names
}()

func streamErrorCode(se structure.StreamError) string {
	if errorCodeNames[se.Code] {
		return se.Code
	}
	return ErrorCode(se.Status)
}
