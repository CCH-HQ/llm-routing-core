// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package headerclass classifies HTTP request and response headers into
// credential, transport/hop-by-hop, proxy/network, and gateway-internal
// categories. Both the routing core (e.g. clienttemplate) and host gateway
// packages (headerguard, clientheaders) share this single source of truth.
package headerclass

import (
	"bytes"
	"net/http"
	"slices"
	"strings"
)

// Category identifies why a header is classified for omission or withholding.
type Category string

const (
	CategoryCredential      Category = "credential"
	CategoryTransport       Category = "transport"
	CategoryProxy           Category = "proxy"
	CategoryHopByHop        Category = "hop_by_hop"
	CategoryGatewayInternal Category = "gateway_internal"
	CategoryClientNetwork   Category = "client_network"
)

// credentialHeaders lists exact HTTP header names (case-insensitive) that carry
// credentials, session cookies, or internal replay/challenge signatures.
var credentialHeaders = []string{
	"Authorization",
	"Proxy-Authorization",
	"X-Api-Key",
	"Api-Key",
	"Anthropic-Api-Key",
	"X-Anthropic-Api-Key",
	"X-Goog-Api-Key",
	"OpenAI-Api-Key",
	"X-OpenAI-Api-Key",
	"X-Auth-Token",
	"X-Api-Access-Key",
	// Azure AI Content Safety / API Management subscription key.
	"Ocp-Apim-Subscription-Key",
	// Volcengine Speech legacy console app key / app id (paired with X-Api-Access-Key).
	"X-Api-App-Key",
	"X-Api-App-Id",
	"Cookie",
	"Set-Cookie",
	"X-Amz-Security-Token",
	"X-CCH-Replay-Proxy-Signature",
	"X-CCH-Challenge-Proof",
	"X-Hub-Signature",
}

// credentialHeaderMarkers lists lowercase substrings whose presence in a header
// name marks the header as carrying credentials.
var credentialHeaderMarkers = []string{
	"api-key",
	"apikey",
	"api_key",
	"secret",
	"token",
	"password",
	"signature",
	"credential",
	"cookie",
	"auth",
}

var (
	knownCredentialLower = func() map[string]struct{} {
		out := make(map[string]struct{}, len(credentialHeaders))
		for _, name := range credentialHeaders {
			out[strings.ToLower(name)] = struct{}{}
		}
		return out
	}()
	credentialHeaderMarkerBytes = func() [][]byte {
		out := make([][]byte, len(credentialHeaderMarkers))
		for i, m := range credentialHeaderMarkers {
			out[i] = []byte(m)
		}
		return out
	}()
)

// transportHeaders lists transport-layer and hop-by-hop headers (canonical
// HTTP header keys) that describe connection framing, transfer/content coding,
// or target host rather than semantic client identity.
var transportHeaders = map[string]struct{}{
	"Connection":         {},
	"Keep-Alive":         {},
	"Proxy-Connection":   {},
	"Proxy-Authenticate": {},
	"Te":                 {},
	"Trailer":            {},
	"Transfer-Encoding":  {},
	"Upgrade":            {},
	"Host":               {},
	"Content-Length":     {},
	"Content-Encoding":   {},
	"Accept-Encoding":    {},
	"Expect":             {},
	"Http2-Settings":     {},
}

var transportPrefixes = []string{"sec-websocket-"}

// contentNegotiationHeaders lists representation/negotiation headers that are
// withheld by outbound client-header forwarding (adapters set them) while
// preserved in recorded client templates.
var contentNegotiationHeaders = map[string]struct{}{
	"Content-Type": {},
	"Accept":       {},
}

// accountScopedHeaders lists upstream account/signing headers that are bound to
// a specific caller account or request signature rather than a reusable client
// template.
var accountScopedHeaders = map[string]struct{}{
	"Chatgpt-Account-Id":   {},
	"Openai-Organization":  {},
	"Openai-Project":       {},
	"X-Amz-Date":           {},
	"X-Amz-Content-Sha256": {},
}

var gatewayInternalPrefixes = []string{"x-cch-", "x-cchp-", "x-hub-"}

var gatewayInternalHeaders = map[string]struct{}{
	"X-Request-Id": {},
	"X-Trace-Id":   {},
	"Traceparent":  {},
	"Tracestate":   {},
}

// clientNetworkHeaders lists headers injected by reverse proxies, CDNs, or
// browser/network hops.
var clientNetworkHeaders = map[string]struct{}{
	"Forwarded":                {},
	"X-Real-Ip":                {},
	"True-Client-Ip":           {},
	"X-Client-Ip":              {},
	"X-Cluster-Client-Ip":      {},
	"Fastly-Client-Ip":         {},
	"X-Original-Forwarded-For": {},
	"X-Proxyuser-Ip":           {},
	"Via":                      {},
	"Cdn-Loop":                 {},
	"X-Amzn-Trace-Id":          {},
	"Origin":                   {},
	"Referer":                  {},
}

var clientNetworkPrefixes = []string{"x-forwarded-", "cf-", "x-envoy-"}

// KnownCredentialHeaders returns a copy of the exact credential header list.
func KnownCredentialHeaders() []string {
	return slices.Clone(credentialHeaders)
}

// CredentialHeaderMarkers returns a copy of the credential header substring markers.
func CredentialHeaderMarkers() []string {
	return slices.Clone(credentialHeaderMarkers)
}

// IsKnownCredentialHeader reports whether name matches one of the exact known
// credential headers (case-insensitive) without substring heuristics.
func IsKnownCredentialHeader(name string) bool {
	for _, exact := range credentialHeaders {
		if strings.EqualFold(name, exact) {
			return true
		}
	}
	return false
}

// IsCredentialHeader reports whether name carries credentials, either by exact
// match against the known list or by containing a credential marker substring.
func IsCredentialHeader(name string) bool {
	// Zero-allocation ASCII fast path for headers up to 64 bytes.
	var buf [64]byte
	if len(name) <= len(buf) {
		lower := buf[:len(name)]
		ascii := true
		for i := 0; i < len(name); i++ {
			c := name[i]
			if c >= 0x80 {
				ascii = false
				break
			}
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			lower[i] = c
		}
		if ascii {
			if _, ok := knownCredentialLower[string(lower)]; ok {
				return true
			}
			for _, marker := range credentialHeaderMarkerBytes {
				if bytes.Contains(lower, marker) {
					return true
				}
			}
			return false
		}
	}
	if IsKnownCredentialHeader(name) {
		return true
	}
	lower := strings.ToLower(name)
	for _, marker := range credentialHeaderMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// IsAccountScopedHeader reports whether name is an account- or signing-scoped
// header (such as OpenAI-Organization or X-Amz-Date).
func IsAccountScopedHeader(name string) bool {
	canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
	_, ok := accountScopedHeaders[canonical]
	return ok
}

// IsTransportHeader reports whether name is a transport/hop-by-hop header
// (including tokens declared in the request's Connection header and
// Sec-WebSocket-* handshake headers). It excludes Content-Type and Accept.
func IsTransportHeader(name string, connectionTokens map[string]struct{}) bool {
	canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
	if _, ok := transportHeaders[canonical]; ok {
		return true
	}
	lower := strings.ToLower(canonical)
	if _, ok := connectionTokens[lower]; ok {
		return true
	}
	return hasAnyPrefix(lower, transportPrefixes)
}

// IsContentNegotiationHeader reports whether name is Content-Type or Accept.
func IsContentNegotiationHeader(name string) bool {
	canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
	_, ok := contentNegotiationHeaders[canonical]
	return ok
}

// IsHopByHopHeader reports whether name is excluded as hop-by-hop or
// representation/framing overhead during outbound client header forwarding.
func IsHopByHopHeader(name string, connectionTokens map[string]struct{}) bool {
	return IsTransportHeader(name, connectionTokens) || IsContentNegotiationHeader(name)
}

// IsGatewayInternalHeader reports whether name is an internal gateway or
// distributed-tracing header.
func IsGatewayInternalHeader(name string) bool {
	canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
	if _, ok := gatewayInternalHeaders[canonical]; ok {
		return true
	}
	return hasAnyPrefix(strings.ToLower(canonical), gatewayInternalPrefixes)
}

// IsClientNetworkHeader reports whether name is injected by intermediate
// network proxies, CDNs, or browser origin tracking.
func IsClientNetworkHeader(name string) bool {
	canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
	if _, ok := clientNetworkHeaders[canonical]; ok {
		return true
	}
	return hasAnyPrefix(strings.ToLower(canonical), clientNetworkPrefixes)
}

// IsProxyHeader is an alias for IsClientNetworkHeader.
func IsProxyHeader(name string) bool {
	return IsClientNetworkHeader(name)
}

// IsWebSocketUpgrade reports whether the GET request has both RFC 6455 upgrade tokens.
func IsWebSocketUpgrade(method string, headers http.Header) bool {
	return method == http.MethodGet && headerHasToken(headers, "Connection", "upgrade") &&
		headerHasToken(headers, "Upgrade", "websocket")
}

func headerHasToken(headers http.Header, name, token string) bool {
	for _, value := range headers.Values(name) {
		for part := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

// ConnectionTokens parses comma-separated header names from Connection header
// values into a lowercase lookup set.
func ConnectionTokens(connectionValues []string) map[string]struct{} {
	tokens := make(map[string]struct{})
	for _, value := range connectionValues {
		for _, token := range strings.Split(value, ",") {
			if trimmed := strings.ToLower(strings.TrimSpace(token)); trimmed != "" {
				tokens[trimmed] = struct{}{}
			}
		}
	}
	return tokens
}

// ClassifyForwardExcluded classifies a header for outbound client header
// forwarding (matching internal/gateway/transform/clientheaders semantics).
// Returns "" when the header is not excluded.
func ClassifyForwardExcluded(name string, connectionTokens map[string]struct{}) Category {
	canonical := http.CanonicalHeaderKey(strings.TrimSpace(name))
	if IsHopByHopHeader(canonical, connectionTokens) {
		return CategoryHopByHop
	}
	if IsCredentialHeader(canonical) || IsAccountScopedHeader(canonical) {
		return CategoryCredential
	}
	if IsGatewayInternalHeader(canonical) {
		return CategoryGatewayInternal
	}
	if IsClientNetworkHeader(canonical) {
		return CategoryClientNetwork
	}
	return ""
}

// ClassifyTemplateHeader classifies a header for recorded client template
// omission. Credential, account-scoped, transport, proxy/network, and gateway
// internal headers are omitted; Content-Type, Accept, and all other client
// headers are kept verbatim.
func ClassifyTemplateHeader(name string, connectionTokens map[string]struct{}) (Category, bool) {
	trimmed := strings.TrimSpace(name)
	if IsCredentialHeader(trimmed) || IsAccountScopedHeader(trimmed) {
		return CategoryCredential, true
	}
	if IsTransportHeader(trimmed, connectionTokens) {
		return CategoryTransport, true
	}
	if IsProxyHeader(trimmed) {
		return CategoryProxy, true
	}
	if IsGatewayInternalHeader(trimmed) {
		return CategoryGatewayInternal, true
	}
	return "", false
}

func hasAnyPrefix(value string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	return false
}
