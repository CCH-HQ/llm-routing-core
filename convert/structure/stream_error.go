// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/tidwall/gjson"
)

type StreamError struct {
	Message string

	Type string

	Code string

	Param string

	RPCStatus string

	Status int
}

var errorNameStatus = map[string]int{
	"invalid_request_error": http.StatusBadRequest,
	"authentication_error":  http.StatusUnauthorized,
	"billing_error":         http.StatusPaymentRequired,
	"permission_error":      http.StatusForbidden,
	"not_found_error":       http.StatusNotFound,
	"conflict_error":        http.StatusConflict,
	"request_too_large":     http.StatusRequestEntityTooLarge,
	"rate_limit_error":      http.StatusTooManyRequests,
	"api_error":             http.StatusInternalServerError,
	"timeout_error":         http.StatusGatewayTimeout,
	"overloaded_error":      529,

	"INVALID_ARGUMENT":    http.StatusBadRequest,
	"FAILED_PRECONDITION": http.StatusBadRequest,
	"OUT_OF_RANGE":        http.StatusBadRequest,
	"UNAUTHENTICATED":     http.StatusUnauthorized,
	"PERMISSION_DENIED":   http.StatusForbidden,
	"NOT_FOUND":           http.StatusNotFound,
	"ALREADY_EXISTS":      http.StatusConflict,
	"ABORTED":             http.StatusConflict,
	"RESOURCE_EXHAUSTED":  http.StatusTooManyRequests,
	"CANCELLED":           499,
	"UNKNOWN":             http.StatusInternalServerError,
	"INTERNAL":            http.StatusInternalServerError,
	"DATA_LOSS":           http.StatusInternalServerError,
	"UNIMPLEMENTED":       http.StatusNotImplemented,
	"UNAVAILABLE":         http.StatusServiceUnavailable,
	"DEADLINE_EXCEEDED":   http.StatusGatewayTimeout,

	"invalid_request":     http.StatusBadRequest,
	"authentication":      http.StatusUnauthorized,
	"payment_required":    http.StatusPaymentRequired,
	"permission_denied":   http.StatusForbidden,
	"not_found":           http.StatusNotFound,
	"aborted":             http.StatusConflict,
	"out_of_range":        http.StatusRequestedRangeNotSatisfiable,
	"rate_limit_exceeded": http.StatusTooManyRequests,
	"cancelled":           499,
	"unimplemented":       http.StatusNotImplemented,
	"service_unavailable": http.StatusServiceUnavailable,
	"deadline_exceeded":   http.StatusGatewayTimeout,

	"server_error":              http.StatusInternalServerError,
	"service_unavailable_error": http.StatusServiceUnavailable,
}

// ReadStreamError handles read stream error.
func ReadStreamError(raw json.RawMessage) StreamError {
	v := gjson.ParseBytes(raw)
	if inner := v.Get("error"); inner.IsObject() {
		v = inner
	}
	e := StreamError{Message: v.Get("message").String(), Status: http.StatusInternalServerError}
	if e.Message == "" {
		e.Message = v.String()
	}
	if t := v.Get("type"); t.Type == gjson.String && t.Str != "error" {
		e.Type = t.Str
	}
	if s := v.Get("status"); s.Type == gjson.String {
		e.RPCStatus = s.Str
	}
	if p := v.Get("param"); p.Type == gjson.String {
		e.Param = p.Str
	}
	status := 0
	switch code := v.Get("code"); code.Type {
	case gjson.Number:
		status = int(code.Int())
	case gjson.String:
		if n, err := strconv.Atoi(code.Str); err == nil {
			status = n
		} else {
			e.Code = code.Str
		}
	}
	if status < http.StatusBadRequest || status > 599 {
		status = 0
		for _, name := range [...]string{e.Type, e.RPCStatus, e.Code} {
			if s, ok := errorNameStatus[name]; ok {
				status = s
				break
			}
		}
	}
	if status != 0 {
		e.Status = status
	}
	return e
}
