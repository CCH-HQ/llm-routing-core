// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

var FormatAdapterNames = []string{"ark", "dashscope", "google_discovery_engine", "infiniai", "jina", "qianfan", "siliconflow", "tei", "voyage", "zhipu"}

var errorEncoders = map[string]func(statusCode int, clientError protocol.ClientError) ([]byte, error){

	"cohere": func(_ int, ce protocol.ClientError) ([]byte, error) {
		return json.Marshal(map[string]string{"message": ce.Message})
	},

	"jina":   vendorformat.EncodeDetailError,
	"voyage": vendorformat.EncodeDetailError,

	"dashscope": func(statusCode int, ce protocol.ClientError) ([]byte, error) {
		code := ce.Code
		if code == "" {
			code = dashScopeErrorCode(statusCode)
		}
		return json.Marshal(map[string]string{"code": code, "message": ce.Message})
	},

	"ark": func(statusCode int, ce protocol.ClientError) ([]byte, error) {
		errType := ce.Type
		if errType == "" {
			errType = "BadRequest"
			if statusCode >= http.StatusInternalServerError {
				errType = "InternalServiceError"
			}
		}
		return json.Marshal(map[string]any{"error": map[string]string{"code": ce.Code, "message": ce.Message, "type": errType}})
	},

	"tei": func(statusCode int, ce protocol.ClientError) ([]byte, error) {
		errType := ce.Type
		if errType == "" {
			errType = teiErrorType(statusCode)
		}
		return json.Marshal(map[string]string{"error": ce.Message, "error_type": errType})
	},

	"google_discovery_engine": func(statusCode int, ce protocol.ClientError) ([]byte, error) {
		type detail struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
		}
		return json.Marshal(struct {
			Error detail `json:"error"`
		}{Error: detail{Code: statusCode, Message: ce.Message, Status: googlegeneratecontent.RPCStatus(statusCode)}})
	},

	"zhipu": func(_ int, ce protocol.ClientError) ([]byte, error) {
		code := ce.Code
		if code == "" {
			code = "invalid_request_error"
		}
		return json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": ce.Message}})
	},

	"qianfan": func(_ int, ce protocol.ClientError) ([]byte, error) {
		code := ce.Code
		if code == "" {
			code = "invalid_argument"
		}
		errType := ce.Type
		if errType == "" {
			errType = "invalid_request_error"
		}
		return json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": ce.Message, "type": errType}})
	},

	"siliconflow": func(statusCode int, ce protocol.ClientError) ([]byte, error) {
		code := 20012
		if statusCode >= http.StatusInternalServerError {
			code = 50505
		}
		return json.Marshal(map[string]any{"code": code, "message": ce.Message, "data": nil})
	},

	"infiniai": func(statusCode int, ce protocol.ClientError) ([]byte, error) {
		code := 10001
		if statusCode == http.StatusUnauthorized {
			code = 10009
		} else if statusCode >= http.StatusInternalServerError {
			code = 50000
		}
		return json.Marshal(map[string]any{"object": "error", "message": ce.Message, "code": code})
	},
}

func dashScopeErrorCode(statusCode int) string {
	switch statusCode {
	case http.StatusUnauthorized:
		return "InvalidApiKey"
	case http.StatusTooManyRequests:
		return "Throttling"
	}
	if statusCode >= http.StatusInternalServerError {
		return "InternalError"
	}
	return "InvalidParameter"
}

func teiErrorType(statusCode int) string {
	switch statusCode {
	case http.StatusRequestEntityTooLarge:
		return "Validation"
	case http.StatusTooManyRequests:
		return "Overloaded"
	}
	if statusCode >= http.StatusInternalServerError {
		return "Backend"
	}
	return "Validation"
}

type FormatAdapter struct {
	vendorformat.Base
}

var _ protocol.EndpointBinder = (*FormatAdapter)(nil)

// NewFormatAdapter constructs and initializes a format adapter.
func NewFormatAdapter(format string) *FormatAdapter {
	if _, ok := errorEncoders[format]; !ok {
		return nil
	}
	return &FormatAdapter{Base: vendorformat.Base{FormatName: format}}
}

// ForEndpoint handles for endpoint.
func (a *FormatAdapter) ForEndpoint(key string) (protocol.Adapter, error) {
	if !Handles(key) {
		if ep, ok := catalog.EndpointByID(key); ok && ep.Format == a.FormatName && catalog.ModellessRouting(ep) {
			return a, nil
		}
		return nil, fmt.Errorf("embedrerank: endpoint %q is not an embedding, rerank, file or batch endpoint of format %s", key, a.FormatName)
	}
	bound, err := Bind(a, key)
	if err != nil {
		return nil, err
	}
	if format := bound.(*BoundAdapter).endpoint.ep.Format; format != a.FormatName {
		return nil, fmt.Errorf("embedrerank: endpoint %q has format %s, not %s", key, format, a.FormatName)
	}
	return bound, nil
}

// DecodeResponse decodes response from wire format.
func (a *FormatAdapter) DecodeResponse(_ []byte, _ http.Header) (*canonical.Response, error) {
	return nil, fmt.Errorf("%s decode response: the adapter is not bound to a catalog endpoint", a.FormatName)
}

// EncodeResponse encodes response into wire format.
func (a *FormatAdapter) EncodeResponse(_ *canonical.Response) ([]byte, error) {
	return nil, fmt.Errorf("%s encode response: the adapter is not bound to a catalog endpoint", a.FormatName)
}

// EncodeError encodes error into wire format.
func (a *FormatAdapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	return errorEncoders[a.FormatName](statusCode, clientError)
}
