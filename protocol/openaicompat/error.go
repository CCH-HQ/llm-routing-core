package openaicompat

import (
	"encoding/json"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type errorEnvelope struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    *string `json:"code"`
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
	detail := errorDetail{
		Message: clientError.Message,
		Type:    clientError.Type,
	}
	if detail.Type == "" {
		detail.Type = errorTypeForStatus(statusCode)
	}
	if clientError.Param != "" {
		detail.Param = &clientError.Param
	}
	if clientError.Code != "" {
		code := clientError.Code
		detail.Code = &code
	}
	return json.Marshal(errorEnvelope{Error: detail})
}

func errorTypeForStatus(statusCode int) string {
	switch statusCode {
	case 401:
		return "authentication_error"
	case 403:
		return "permission_error"
	case 404:
		return "not_found_error"
	case 429:
		return "rate_limit_error"
	}
	if statusCode < 500 {
		return "invalid_request_error"
	}
	return "server_error"
}
