// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package audiovendor provides audiovendor primitives.
package audiovendor

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/vendorformat"
)

const (
	FormatElevenLabs     = "elevenlabs"
	FormatDeepgram       = "deepgram"
	FormatMiniMax        = "minimax"
	FormatMistral        = "mistral"
	FormatDashScope      = "dashscope"
	FormatVolcSpeech     = "volcspeech"
	FormatAssemblyAI     = "assemblyai"
	FormatGoogleCloudTTS = "google_cloud_tts"
	FormatGoogleCloudSTT = "google_cloud_stt"
	FormatPolly          = "polly"
	FormatSiliconFlow    = "siliconflow"
)

var Formats = []string{FormatAssemblyAI, FormatDashScope, FormatDeepgram, FormatElevenLabs, FormatGoogleCloudSTT, FormatGoogleCloudTTS, FormatMiniMax, FormatMistral, FormatPolly, FormatSiliconFlow, FormatVolcSpeech}

var (
	StandaloneFormats = []string{FormatAssemblyAI, FormatDeepgram, FormatElevenLabs, FormatGoogleCloudSTT, FormatGoogleCloudTTS, FormatPolly, FormatVolcSpeech}
	ComposedFormats   = []string{FormatDashScope, FormatMiniMax, FormatSiliconFlow}
)

func Handles(key string) bool {
	ep, ok := catalog.EndpointByID(key)
	if !ok {
		return false
	}
	return handles(ep)
}

func handles(ep *catgen.Endpoint) bool {
	if !slices.Contains(Formats, ep.Format) {
		return false
	}
	if slices.Contains(StandaloneFormats, ep.Format) {
		return true
	}
	return ep.EndpointType == catgen.EndpointTypeIDAudio && (ep.Codec != "" || ep.AsyncTask != nil || ep.TaskBinding != nil)
}

type Adapter struct {
	vendorformat.Base
}

var (
	_ protocol.Adapter                      = (*Adapter)(nil)
	_ protocol.OperationResponseDecoder     = (*Adapter)(nil)
	_ protocol.OperationResponseFactsReader = (*Adapter)(nil)
	_ protocol.StreamFrameReaderFactory     = (*Adapter)(nil)
)

// NewAdapter constructs and initializes a adapter.
func NewAdapter(format string) *Adapter {
	return &Adapter{Base: vendorformat.Base{FormatName: format}}
}

// Capabilities handles capabilities.
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true, Streaming: true}
}

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(_ []byte, headers http.Header) (*canonical.Response, error) {
	return &canonical.Response{Shallow: true, RawHeaders: headers.Clone()}, nil
}

// DecodeOperationResponse decodes operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, _ []byte, headers http.Header) (*canonical.Response, error) {
	return &canonical.Response{Shallow: true, Resource: canonical.CanonicalResource{OperationID: operationID}, RawHeaders: headers.Clone()}, nil
}

// ReadOperationResponseFacts handles read operation response facts.
func (a *Adapter) ReadOperationResponseFacts(operationID string, body []byte, headers http.Header) (*canonical.Response, bool, error) {
	resp, err := a.DecodeOperationResponse(operationID, body, headers)
	return resp, true, err
}

// EncodeResponse encodes response into wire format.
func (a *Adapter) EncodeResponse(_ *canonical.Response) ([]byte, error) {
	return nil, fmt.Errorf("%s encode response: audio responses are written by the conversion engine", a.FormatName)
}

// DecodeStreamEvent decodes stream event from wire format.
func (a *Adapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return []*canonical.StreamEvent{{Type: canonical.StreamEventDelta, RawEventType: eventType, RawData: data, SourceProtocol: a.FormatName}}, nil
}

// EncodeStreamEvent encodes stream event into wire format.
func (a *Adapter) EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error) {
	if evt.RawDataPassthroughAllowed(a.FormatName) {
		return evt.RawEventType, evt.RawData, nil
	}
	switch evt.Type {
	case canonical.StreamEventDone, canonical.StreamEventPing, canonical.StreamEventStart:
		return "", nil, nil
	}
	return "", nil, fmt.Errorf("%s encode stream: only %s frames can be written", a.FormatName, a.FormatName)
}

// NewStreamFrameReader constructs and initializes a stream frame reader.
func (a *Adapter) NewStreamFrameReader() protocol.StreamFrameReader {
	return frameReader{adapter: a}
}

type frameReader struct {
	adapter *Adapter
}

// ReadStreamFrame handles read stream frame.
func (r frameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	return &canonical.StreamEvent{Type: canonical.StreamEventDelta, RawEventType: eventType, RawData: data, SourceProtocol: r.adapter.FormatName}, true
}

// DecodeStreamFrame decodes stream frame from wire format.
func (r frameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return r.adapter.DecodeStreamEvent(eventType, data)
}

// EncodeError encodes error into wire format.
// See https://elevenlabs.io/docs/eleven-api/resources/errors
func (a *Adapter) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	if err := protocol.CheckErrorStatus(statusCode); err != nil {
		return nil, err
	}
	code := clientError.Code
	if code == "" {
		code = clientError.Type
	}
	switch a.FormatName {
	case FormatElevenLabs:
		if body, ok := vendorformat.StructuredDetail(clientError.Message); ok {
			return body, nil
		}
		return json.Marshal(elevenLabsError{Detail: elevenLabsErrorDetail{
			Type: elevenLabsErrorType(statusCode), Code: code, Message: clientError.Message, Status: code,
		}})
	case FormatDeepgram:
		return json.Marshal(map[string]string{"err_code": code, "err_msg": clientError.Message})
	case FormatMiniMax:
		return json.Marshal(map[string]map[string]any{"base_resp": {"status_code": minimaxStatusCode(statusCode), "status_msg": clientError.Message}})
	case FormatAssemblyAI:
		return json.Marshal(map[string]string{"error": clientError.Message, "status": "error"})
	case FormatVolcSpeech:
		return json.Marshal(map[string]any{"code": volcSpeechStatusCode(statusCode), "message": clientError.Message})
	case FormatPolly:
		msg := clientError.Message
		if msg == "" {
			msg = http.StatusText(statusCode)
		}
		if msg == "" {
			msg = "request failed"
		}
		return json.Marshal(map[string]string{"message": msg})
	case FormatGoogleCloudTTS, FormatGoogleCloudSTT:
		type detail struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
		}
		return json.Marshal(struct {
			Error detail `json:"error"`
		}{Error: detail{Code: statusCode, Message: clientError.Message, Status: googlegeneratecontent.RPCStatus(statusCode)}})
	}
	return nil, fmt.Errorf("%s encode error: the format's errors are written by its own adapter", a.FormatName)
}

func volcSpeechStatusCode(statusCode int) int {
	if statusCode >= http.StatusInternalServerError {
		return 55000000
	}
	return 45000000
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

func minimaxStatusCode(statusCode int) int {
	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return 1004
	case http.StatusTooManyRequests:
		return 1002
	case http.StatusPaymentRequired:
		return 1008
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return 2013
	}
	return 1000
}

// Bind handles bind.
func Bind(key string, errors protocol.Adapter) (protocol.Adapter, bool, error) {
	ep, ok := catalog.EndpointByID(key)
	if !ok || !handles(ep) {
		return nil, false, nil
	}
	audio := NewAdapter(ep.Format)
	if errors == nil {
		return audio, true, nil
	}
	if errors.Name() != ep.Format {
		return nil, true, fmt.Errorf("audiovendor: endpoint %q has format %s, not %s", key, ep.Format, errors.Name())
	}
	return &errorsFrom{Adapter: audio, errors: errors}, true, nil
}

type Composed struct {
	protocol.Adapter
	format string
}

var _ protocol.EndpointBinder = (*Composed)(nil)

// Compose handles compose.
func Compose(format string, other protocol.Adapter) protocol.Adapter {
	return &Composed{Adapter: other, format: format}
}

// ForEndpoint handles for endpoint.
func (c *Composed) ForEndpoint(key string) (protocol.Adapter, error) {
	ep, ok := catalog.EndpointByID(key)
	if !ok || !handles(ep) {
		return protocol.BindEndpoint(c.Adapter, key)
	}
	if ep.Format != c.format {
		return nil, fmt.Errorf("audiovendor: endpoint %q has format %s, not %s", key, ep.Format, c.format)
	}
	return NewAdapter(ep.Format), nil
}

type errorsFrom struct {
	*Adapter
	errors protocol.Adapter
}

// EncodeError encodes error into wire format.
func (e *errorsFrom) EncodeError(statusCode int, clientError protocol.ClientError) ([]byte, error) {
	return e.errors.EncodeError(statusCode, clientError)
}
