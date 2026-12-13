// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"fmt"
	"strings"
	"unicode"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const (
	TransportHTTP      = "http"
	TransportSSE       = "sse"
	TransportWebSocket = "websocket"
)

type Resolved struct {
	Endpoint  *catgen.Endpoint
	Operation *catgen.Operation

	Adapter string

	Transport         string
	SupportsStream    bool
	SupportsWebsocket bool

	RuntimeSupported bool

	Overrides PathOverrides
}

// RequestFormat handles request format.
func (r Resolved) RequestFormat() string { return r.Endpoint.Format }

// RenderURL handles render URL.
func (r Resolved) RenderURL(base string, values map[string]string, stream bool) (string, error) {
	return RenderEndpointURL(base, r.Endpoint, r.Overrides, values, stream)
}

// PathParams handles path params.
func PathParams(ep *catgen.Endpoint) []string {
	var out []string
	for _, p := range ep.Parameters {
		if p.In == catgen.ParameterInPath {
			out = append(out, p.Name)
		}
	}
	return out
}

// EndpointByID handles endpoint by ID.
func EndpointByID(id string) (*catgen.Endpoint, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, false
	}
	if key, removed, _, ok := LegacyEndpointID(id); ok {
		if removed {
			return nil, false
		}
		id = key
	}
	return Endpoint(id)
}

// IsInferenceEndpoint handles is inference endpoint.
func IsInferenceEndpoint(id string) (bool, error) {
	ep, ok := EndpointByID(id)
	if !ok {
		return false, fmt.Errorf("catalog: endpoint %q not found", strings.TrimSpace(id))
	}
	return OperationOf(ep).Inference, nil
}

// OperationID handles operation ID.
func OperationID(id string) string {
	id = strings.TrimSpace(id)
	if newID, removed, _, ok := LegacyOperationID(id); ok && !removed {
		return newID
	}
	return id
}

func SameOperation(a, b string) bool {
	return a != "" && OperationID(a) == OperationID(b)
}

// FormatKey handles format key.
func FormatKey(key string) string {
	key = strings.TrimSpace(key)
	if newKey, removed, _, ok := LegacyFormatKey(key); ok && !removed {
		return newKey
	}
	return key
}

// NormalizeFormat handles normalize format.
func NormalizeFormat(format string) string {
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(format)), func(r rune) bool {
		return unicode.IsSpace(r) || r == '-' || r == '_'
	})
	return FormatKey(strings.Join(parts, "_"))
}

var adapterByFormat = map[string]string{
	"openai_responses":               "openairesponses",
	"openai_compatible":              "openaicompat",
	"openai_admin":                   "openaicompat",
	"openai_realtime":                "openaicompat",
	"openai_live":                    "openaicompat",
	"dashscope_inference":            "openaicompat",
	"mistral_realtime_transcription": "openaicompat",
	"elevenlabs_stream_input":        "openaicompat",
	"minimax_t2a_ws":                 "openaicompat",
	"volcspeech_sauc":                "openaicompat",
	"volcspeech_tts":                 "openaicompat",
	"anthropic_messages":             "anthropic",
	"anthropic_managed_agents":       "anthropic",
	"anthropic_skills":               "anthropic",
	"google_gemini":                  "gemini",
	"google_gemini_live":             "google_gemini_live",
	"xai":                            "openaicompat",
	"azure_inference":                "openaicompat",
}

// AdapterFor handles adapter for.
func AdapterFor(ep *catgen.Endpoint) string {
	if name, ok := adapterByFormat[ep.Format]; ok {
		return name
	}
	return ep.Format
}

// TransportOf handles transport of.
func TransportOf(ep *catgen.Endpoint) string {
	switch {
	case ep.Transport == catgen.EndpointTransportWebsocket ||
		ep.RequestBodyKind == catgen.EndpointRequestBodyKindWebsocket ||
		ep.ResponseBodyKind == catgen.EndpointResponseBodyKindWebsocket:
		return TransportWebSocket
	case ep.ResponseBodyKind == catgen.EndpointResponseBodyKindSSE:
		return TransportSSE
	}
	return TransportHTTP
}

// ResolveEndpoint resolves endpoint.
func ResolveEndpoint(id string) (Resolved, bool) {
	ep, ok := EndpointByID(id)
	if !ok {
		return Resolved{}, false
	}
	return resolve(ep), true
}

// ResolveOutbound resolves outbound.
func ResolveOutbound(id string) (Resolved, error) {
	ep, ok := EndpointByID(id)
	if !ok {
		return Resolved{}, fmt.Errorf("catalog: endpoint %q not found", strings.TrimSpace(id))
	}
	if !ep.Eligibility.ProviderOutbound {
		return Resolved{}, fmt.Errorf("catalog: endpoint %q is not provider-outbound eligible", ep.Key)
	}
	return resolve(ep), nil
}

// ResolveForwarding resolves forwarding.
func ResolveForwarding(id string) (Resolved, error) {
	ep, ok := EndpointByID(id)
	if !ok {
		return Resolved{}, fmt.Errorf("catalog: endpoint %q not found", strings.TrimSpace(id))
	}
	forwarded := ep.Eligibility.ClientInbound && ep.Runtime.Supported
	if !ep.Eligibility.ProviderOutbound && !forwarded {
		return Resolved{}, fmt.Errorf("catalog: endpoint %q is neither provider-outbound eligible nor a forwarded client endpoint", ep.Key)
	}
	return resolve(ep), nil
}

func streamSelectable(mode catgen.StreamingMode) bool {
	i, ok := catgen.StreamingModeIndex[string(mode)]
	return ok && catgen.StreamingModes[i].CallerSelectable
}

const websocketVariantSuffix = "~websocket"

// WebSocketVariant handles web socket variant.
func WebSocketVariant(ep *catgen.Endpoint) (*catgen.Endpoint, bool) {
	if ep == nil {
		return nil, false
	}
	variant, ok := Endpoint(ep.Key + websocketVariantSuffix)
	if !ok || TransportOf(variant) != TransportWebSocket || variant.Operation != ep.Operation {
		return nil, false
	}
	return variant, true
}

func resolve(ep *catgen.Endpoint) Resolved {
	transport := TransportOf(ep)
	_, websocketVariant := WebSocketVariant(ep)
	return Resolved{
		Endpoint:       ep,
		Operation:      OperationOf(ep),
		Adapter:        AdapterFor(ep),
		Transport:      transport,
		SupportsStream: streamSelectable(ep.Streaming.Mode) || transport == TransportSSE,

		SupportsWebsocket: transport == TransportWebSocket || websocketVariant,
		RuntimeSupported:  ep.Runtime.Supported,
	}
}
