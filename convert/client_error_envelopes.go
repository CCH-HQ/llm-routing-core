// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	bedrockconverse "github.com/CCH-HQ/llm-routing-core/convert/bedrock_converse"
	dashscopegen "github.com/CCH-HQ/llm-routing-core/convert/dashscope_generation"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	googleinteractions "github.com/CCH-HQ/llm-routing-core/convert/google_interactions"
	hunyuanchat "github.com/CCH-HQ/llm-routing-core/convert/hunyuan_chat"
	openaichat "github.com/CCH-HQ/llm-routing-core/convert/openai_chat"
)

type openAIErrorEnvelope struct {
	Error openAIErrorDetail `json:"error"`
}

type openAIErrorDetail struct {
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    *string `json:"code"`
}

func encodeOpenAIError(statusCode int, clientError ClientError) ([]byte, error) {
	detail := openAIErrorDetail{Message: clientError.Message, Type: clientError.Type}
	if detail.Type == "" {
		detail.Type = openAIErrorType(statusCode)
	}
	if clientError.Code != "" {
		code := clientError.Code
		detail.Code = &code
	}
	return json.Marshal(openAIErrorEnvelope{Error: detail})
}

func openAIErrorType(statusCode int) string { return openaichat.ErrorType(statusCode) }

type anthropicErrorEnvelope struct {
	Type  string               `json:"type"`
	Error anthropicErrorDetail `json:"error"`
}

type anthropicErrorDetail struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

func encodeAnthropicError(statusCode int, clientError ClientError) ([]byte, error) {
	return json.Marshal(anthropicErrorEnvelope{
		Type:  "error",
		Error: anthropicErrorDetail{Type: anthropicmessages.HTTPErrorType(statusCode, clientError.Type), Message: clientError.Message},
	})
}

type googleErrorEnvelope struct {
	Error googleErrorDetail `json:"error"`
}

type googleErrorDetail struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Status  string `json:"status"`
}

func encodeGoogleError(statusCode int, clientError ClientError) ([]byte, error) {
	return json.Marshal(googleErrorEnvelope{Error: googleErrorDetail{
		Code:    statusCode,
		Message: clientError.Message,
		Status:  googleRPCStatus(statusCode),
	}})
}

func encodeInteractionsError(statusCode int, clientError ClientError) ([]byte, error) {
	return googleinteractions.EncodeError(statusCode, clientError.Message)
}

func googleRPCStatus(statusCode int) string { return googlegeneratecontent.RPCStatus(statusCode) }

func structuredDetail(message string) ([]byte, bool) {
	text := strings.TrimSpace(message)
	if text == "" || !gjson.Valid(text) {
		return nil, false
	}
	parsed := gjson.Parse(text)
	switch {
	case parsed.IsObject() && parsed.Get("detail").Exists():
		return []byte(text), true
	case parsed.IsArray():
		body, err := json.Marshal(map[string]json.RawMessage{"detail": json.RawMessage(text)})
		if err != nil {
			return nil, false
		}
		return body, true
	}
	return nil, false
}

type detailError struct {
	Detail string `json:"detail"`
}

func encodeDetailError(_ int, clientError ClientError) ([]byte, error) {
	if body, ok := structuredDetail(clientError.Message); ok {
		return body, nil
	}
	return json.Marshal(detailError{Detail: clientError.Message})
}

type mistralError struct {
	Object  string  `json:"object"`
	Message string  `json:"message"`
	Type    string  `json:"type"`
	Param   *string `json:"param"`
	Code    *string `json:"code"`
}

func encodeMistralError(statusCode int, clientError ClientError) ([]byte, error) {
	if body, ok := structuredDetail(clientError.Message); ok {
		return body, nil
	}
	out := mistralError{Object: "error", Message: clientError.Message, Type: clientError.Type}
	if out.Type == "" {
		out.Type = openAIErrorType(statusCode)
	}
	if clientError.Code != "" {
		code := clientError.Code
		out.Code = &code
	}
	return json.Marshal(out)
}

type typeSafeError struct {
	Detail    json.RawMessage `json:"detail"`
	ErrorType string          `json:"error_type,omitempty"`
}

func encodeTypeSafeError(_ int, clientError ClientError) ([]byte, error) {
	if body, ok := structuredDetail(clientError.Message); ok {
		return body, nil
	}
	detail, err := json.Marshal(clientError.Message)
	if err != nil {
		return nil, err
	}
	return json.Marshal(typeSafeError{Detail: detail, ErrorType: clientError.Type})
}

type elevenLabsError struct {
	Detail elevenLabsErrorDetail `json:"detail"`
}

type elevenLabsErrorDetail struct {
	Type    string `json:"type"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Status  string `json:"status"`
}

func encodeElevenLabsError(statusCode int, clientError ClientError) ([]byte, error) {
	if body, ok := structuredDetail(clientError.Message); ok {
		return body, nil
	}
	code := vendorErrorCode(clientError)
	return json.Marshal(elevenLabsError{Detail: elevenLabsErrorDetail{
		Type: elevenLabsErrorType(statusCode), Code: code, Message: clientError.Message, Status: code,
	}})
}

func elevenLabsErrorType(statusCode int) string {
	switch statusCode {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "validation_error"
	case http.StatusUnauthorized:
		return "authentication_error"
	case http.StatusPaymentRequired:
		return "payment_required"
	case http.StatusForbidden:
		return "authorization_error"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusConflict:
		return "conflict"
	case http.StatusTooManyRequests:
		return "rate_limit_error"
	case http.StatusServiceUnavailable:
		return "service_unavailable"
	}
	if statusCode >= http.StatusInternalServerError {
		return "internal_error"
	}
	return "invalid_request"
}

type deepgramError struct {
	ErrCode string `json:"err_code"`
	ErrMsg  string `json:"err_msg"`
}

func encodeDeepgramError(_ int, clientError ClientError) ([]byte, error) {
	return json.Marshal(deepgramError{ErrCode: vendorErrorCode(clientError), ErrMsg: clientError.Message})
}

func vendorErrorCode(clientError ClientError) string {
	if clientError.Code != "" {
		return clientError.Code
	}
	return clientError.Type
}

type messageError struct {
	Message string `json:"message"`
}

func encodeMessageError(_ int, clientError ClientError) ([]byte, error) {
	return json.Marshal(messageError{Message: clientError.Message})
}

type assemblyAIError struct {
	Error  string `json:"error"`
	Status string `json:"status"`
}

func encodeAssemblyAIError(_ int, clientError ClientError) ([]byte, error) {
	return json.Marshal(assemblyAIError{Error: clientError.Message, Status: "error"})
}

type volcSpeechError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func encodeVolcSpeechError(statusCode int, clientError ClientError) ([]byte, error) {
	code := 45000000
	if statusCode >= http.StatusInternalServerError {
		code = 55000000
	}
	return json.Marshal(volcSpeechError{Code: code, Message: clientError.Message})
}

type dashScopeError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func encodeDashScopeError(statusCode int, clientError ClientError) ([]byte, error) {
	code := clientError.Code
	if code == "" {
		code = dashScopeErrorCode(statusCode)
	}
	return json.Marshal(dashScopeError{Code: code, Message: clientError.Message})
}

type aliyunPOPError struct {
	Code      string `json:"Code"`
	Message   string `json:"Message"`
	RequestId string `json:"RequestId"`
}

func encodeAliyunPOPError(statusCode int, clientError ClientError) ([]byte, error) {
	code := clientError.Code
	if code == "" {
		switch {
		case statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden:
			code = "InvalidAccessKeyId.NotFound"
		case statusCode == http.StatusTooManyRequests:
			code = "Throttling"
		case statusCode >= http.StatusInternalServerError:
			code = "InternalError"
		default:
			code = "InvalidParameter"
		}
	}
	return json.Marshal(aliyunPOPError{Code: code, Message: clientError.Message})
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

type arkErrorEnvelope struct {
	Error arkErrorDetail `json:"error"`
}

type arkErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Type    string `json:"type"`
}

func encodeArkError(statusCode int, clientError ClientError) ([]byte, error) {
	errorType := clientError.Type
	if errorType == "" {
		errorType = "BadRequest"
		if statusCode >= http.StatusInternalServerError {
			errorType = "InternalServiceError"
		}
	}
	return json.Marshal(arkErrorEnvelope{Error: arkErrorDetail{Code: clientError.Code, Message: clientError.Message, Type: errorType}})
}

type teiError struct {
	Error     string `json:"error"`
	ErrorType string `json:"error_type"`
}

func encodeTEIError(statusCode int, clientError ClientError) ([]byte, error) {
	errorType := clientError.Type
	if errorType == "" {
		errorType = teiErrorType(statusCode)
	}
	return json.Marshal(teiError{Error: clientError.Message, ErrorType: errorType})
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

type falError struct {
	Detail string `json:"detail"`
}

func encodeFalError(_ int, clientError ClientError) ([]byte, error) {
	return sonic.Marshal(falError{Detail: clientError.Message})
}

type klingError struct {
	Code      int    `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func encodeKlingError(statusCode int, clientError ClientError) ([]byte, error) {
	code := 1200
	switch {
	case statusCode == http.StatusUnauthorized:
		code = 1000
	case statusCode == http.StatusTooManyRequests:
		code = 1302
	case statusCode >= http.StatusInternalServerError:
		code = 5000
	}
	return sonic.Marshal(klingError{Code: code, Message: clientError.Message})
}

type miniMaxError struct {
	BaseResp miniMaxBaseResp `json:"base_resp"`
}

type miniMaxBaseResp struct {
	StatusCode int    `json:"status_code"`
	StatusMsg  string `json:"status_msg"`
}

func encodeMiniMaxError(statusCode int, clientError ClientError) ([]byte, error) {
	code := 1000
	switch {
	case statusCode == http.StatusUnauthorized:
		code = 1004
	case statusCode == http.StatusTooManyRequests:
		code = 1002
	case statusCode < http.StatusInternalServerError:
		code = 2013
	}
	return sonic.Marshal(miniMaxError{BaseResp: miniMaxBaseResp{StatusCode: code, StatusMsg: clientError.Message}})
}

type replicateError struct {
	Detail string `json:"detail"`
	Status int    `json:"status"`
}

func encodeReplicateError(statusCode int, clientError ClientError) ([]byte, error) {
	return sonic.Marshal(replicateError{Detail: clientError.Message, Status: statusCode})
}

type textError struct {
	Error string `json:"error"`
}

func encodeRunwayError(_ int, clientError ClientError) ([]byte, error) {
	return sonic.Marshal(textError{Error: clientError.Message})
}

type stabilityError struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	Errors []string `json:"errors"`
}

func encodeStabilityError(statusCode int, clientError ClientError) ([]byte, error) {
	name := clientError.Type
	if name == "" {
		switch {
		case statusCode == http.StatusUnauthorized:
			name = "unauthorized"
		case statusCode == http.StatusForbidden:
			name = "content_moderation"
		case statusCode == http.StatusTooManyRequests:
			name = "rate_limit_exceeded"
		case statusCode >= http.StatusInternalServerError:
			name = "internal_error"
		default:
			name = "bad_request"
		}
	}
	return sonic.Marshal(stabilityError{ID: clientError.Code, Name: name, Errors: []string{clientError.Message}})
}

type tripoError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func encodeTripoError(statusCode int, clientError ClientError) ([]byte, error) {
	return json.Marshal(tripoError{Code: statusCode, Message: clientError.Message})
}

type tencentCloudError struct {
	Response tencentCloudErrorResponse `json:"Response"`
}

type tencentCloudErrorResponse struct {
	Error tencentCloudErrorDetail `json:"Error"`
}

type tencentCloudErrorDetail struct {
	Code    string `json:"Code"`
	Message string `json:"Message"`
}

func encodeTencentCloudError(_ int, clientError ClientError) ([]byte, error) {
	return json.Marshal(tencentCloudError{Response: tencentCloudErrorResponse{Error: tencentCloudErrorDetail{Code: clientError.Type, Message: clientError.Message}}})
}

func encodeRodinError(_ int, clientError ClientError) ([]byte, error) {
	return json.Marshal(textError{Error: clientError.Message})
}

func encodeZhipuError(_ int, clientError ClientError) ([]byte, error) {
	code := clientError.Code
	if code == "" {
		code = "invalid_request_error"
	}
	return json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": clientError.Message}})
}

func encodeQianfanError(_ int, clientError ClientError) ([]byte, error) {
	code := clientError.Code
	if code == "" {
		code = "invalid_argument"
	}
	errType := clientError.Type
	if errType == "" {
		errType = "invalid_request_error"
	}
	return json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": clientError.Message, "type": errType}})
}

func encodeBedrockConverseError(statusCode int, clientError ClientError) ([]byte, error) {
	return bedrockconverse.EncodeError(statusCode, clientError.Message)
}

func encodeSiliconFlowError(statusCode int, clientError ClientError) ([]byte, error) {
	code := 20012
	if statusCode >= http.StatusInternalServerError {
		code = 50505
	}
	return json.Marshal(map[string]any{"code": code, "message": clientError.Message, "data": nil})
}

func encodeInfiniAIError(statusCode int, clientError ClientError) ([]byte, error) {
	code := 10001
	if statusCode == http.StatusUnauthorized {
		code = 10009
	} else if statusCode >= http.StatusInternalServerError {
		code = 50000
	}
	return json.Marshal(map[string]any{"object": "error", "message": clientError.Message, "code": code})
}

func encodeAzureContentSafetyError(statusCode int, clientError ClientError) ([]byte, error) {
	code := clientError.Code
	if code == "" {
		switch statusCode {
		case http.StatusUnauthorized:
			code = "Unauthorized"
		case http.StatusForbidden:
			code = "Forbidden"
		case http.StatusNotFound:
			code = "ResourceNotFound"
		case http.StatusTooManyRequests:
			code = "TooManyRequests"
		default:
			if statusCode < http.StatusInternalServerError {
				code = "InvalidRequestBody"
			} else {
				code = "InternalServerError"
			}
		}
	}
	return json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": clientError.Message}})
}

func encodeDashScopeGenerationError(statusCode int, clientError ClientError) ([]byte, error) {
	return dashscopegen.EncodeError(statusCode, clientError.Code, clientError.Message)
}

func encodeHunyuanChatError(statusCode int, clientError ClientError) ([]byte, error) {
	return hunyuanchat.EncodeError(statusCode, clientError.Code, clientError.Message)
}

type cloudflareErrorEnvelope struct {
	Result   any                   `json:"result"`
	Success  bool                  `json:"success"`
	Errors   []cloudflareErrorItem `json:"errors"`
	Messages []any                 `json:"messages"`
}

type cloudflareErrorItem struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func encodeCloudflareError(statusCode int, clientError ClientError) ([]byte, error) {
	code := cloudflareErrorCode(statusCode, clientError.Code)
	return json.Marshal(cloudflareErrorEnvelope{
		Result:   nil,
		Success:  false,
		Errors:   []cloudflareErrorItem{{Code: code, Message: clientError.Message}},
		Messages: []any{},
	})
}

func cloudflareErrorCode(statusCode int, rawCode string) int {
	if n, err := strconv.Atoi(strings.TrimSpace(rawCode)); err == nil && n > 0 {
		return n
	}
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return 10000
	case http.StatusNotFound:
		return 7003
	case http.StatusTooManyRequests:
		return 971
	}
	if statusCode >= http.StatusInternalServerError {
		return 5000
	}
	return 1000
}
