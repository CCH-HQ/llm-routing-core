package gemini

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type errorEnvelope struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Status  string `json:"status"`
}

// EncodeError encodes error into wire format.
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	return EncodeErrorEnvelope(statusCode, clientError)
}

// EncodeErrorEnvelope encodes error envelope into wire format.
func EncodeErrorEnvelope(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	return json.Marshal(errorEnvelope{Error: errorDetail{
		Code:    statusCode,
		Message: clientError.Message,
		Status:  rpcStatusForHTTP(statusCode),
	}})
}

func encodeStreamError(streamErr *canonical.StreamError) ([]byte, error) {
	message := "gemini stream error"
	errType, blockReason := "", ""
	if streamErr != nil {
		if streamErr.Message != "" {
			message = streamErr.Message
		}
		errType, blockReason = streamErr.Type, streamErr.BlockReason
	}
	if blockReason != "" {
		feedback := &geminiPromptFeedback{BlockReason: blockReason}
		if message != blockReason {
			feedback.BlockReasonMessage = message
		}
		return sonic.Marshal(geminiResponse{PromptFeedback: feedback})
	}
	return EncodeErrorEnvelope(streamErrorStatus(errType), protocol.ClientError{Message: message})
}

func streamErrorStatus(errType string) int {
	switch strings.ToUpper(errType) {
	case "RESOURCE_EXHAUSTED":
		return http.StatusTooManyRequests
	case "INVALID_ARGUMENT", "FAILED_PRECONDITION", "OUT_OF_RANGE":
		return http.StatusBadRequest
	case "UNAUTHENTICATED":
		return http.StatusUnauthorized
	case "PERMISSION_DENIED":
		return http.StatusForbidden
	case "NOT_FOUND":
		return http.StatusNotFound
	case "DEADLINE_EXCEEDED":
		return http.StatusGatewayTimeout
	case "INTERNAL":
		return http.StatusInternalServerError
	}
	switch strings.ToLower(errType) {
	case "rate_limit_error", "rate_limit_exceeded", "insufficient_quota":
		return http.StatusTooManyRequests
	case "invalid_request_error":
		return http.StatusBadRequest
	case "authentication_error":
		return http.StatusUnauthorized
	case "billing_error":
		return http.StatusPaymentRequired
	case "permission_error":
		return http.StatusForbidden
	case "not_found_error":
		return http.StatusNotFound
	case "request_too_large":
		return http.StatusRequestEntityTooLarge
	case "timeout_error":
		return http.StatusGatewayTimeout
	case "api_error":
		return http.StatusInternalServerError
	}
	return http.StatusServiceUnavailable
}

func rpcStatusForHTTP(statusCode int) string {
	switch statusCode {
	case 400:
		return "INVALID_ARGUMENT"
	case 401:
		return "UNAUTHENTICATED"
	case 403:
		return "PERMISSION_DENIED"
	case 404:
		return "NOT_FOUND"
	case 409:
		return "ABORTED"
	case 429:
		return "RESOURCE_EXHAUSTED"
	case 499:
		return "CANCELLED"
	case 500:
		return "INTERNAL"
	case 501:
		return "UNIMPLEMENTED"
	case 503:
		return "UNAVAILABLE"
	case 504:
		return "DEADLINE_EXCEEDED"
	}
	if statusCode < 500 {
		return "FAILED_PRECONDITION"
	}
	return "INTERNAL"
}
