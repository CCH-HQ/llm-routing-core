// Package geminilive provides the minimal protocol registration for Google
// Gemini Live WebSocket requests. Frame forwarding is handled by the realtime
// WebSocket bridge because bidirectional WebSocket sessions do not use the
// buffered/SSE adapter surfaces.
package geminilive

import (
	"net/http"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

// Adapter registers the google_gemini_live inbound protocol with preflight.
type Adapter struct{}

// NewAdapter creates the Gemini Live adapter registration.
func NewAdapter() *Adapter { return &Adapter{} }

// Name returns the registry name used by the detector catalog.
func (a *Adapter) Name() string { return "google_gemini_live" }

// Capabilities reports that this adapter is WebSocket-only.
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{}
}

// DecodeRequest is not used for catalog-detected realtime requests.
func (a *Adapter) DecodeRequest(_ []byte, _ http.Header) (*canonical.Request, error) {
	return nil, unsupported()
}

// EncodeRequest is not used for WebSocket frame forwarding.
func (a *Adapter) EncodeRequest(_ *canonical.Request) ([]byte, error) {
	return nil, unsupported()
}

// EncodeResponse is not used for WebSocket frame forwarding.
func (a *Adapter) EncodeResponse(_ *canonical.Response) ([]byte, error) {
	return nil, unsupported()
}

// DecodeResponse is not used for WebSocket frame forwarding.
func (a *Adapter) DecodeResponse(_ []byte, _ http.Header) (*canonical.Response, error) {
	return nil, unsupported()
}

// DecodeStreamEvent is not used for WebSocket frame forwarding.
func (a *Adapter) DecodeStreamEvent(_ string, _ []byte) ([]*canonical.StreamEvent, error) {
	return nil, unsupported()
}

// EncodeStreamEvent is not used for WebSocket frame forwarding.
func (a *Adapter) EncodeStreamEvent(_ *canonical.StreamEvent) (string, []byte, error) {
	return "", nil, unsupported()
}

// OutboundPath returns the Gemini Live catalog path shape.
func (a *Adapter) OutboundPath(_ canonical.Operation) string {
	return "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent"
}

// OutboundHeaders returns no adapter-level headers; the bridge injects the
// selected provider key as x-goog-api-key.
func (a *Adapter) OutboundHeaders(_ *canonical.Request) http.Header { return http.Header{} }

func unsupported() error {
	return routingerr.New(routingerr.KindNotImplemented, "google gemini live uses the realtime websocket bridge")
}
