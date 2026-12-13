// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package headerclass

import (
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestIsCredentialHeader(t *testing.T) {
	cases := map[string]bool{
		"Authorization":                true,
		"authorization":                true,
		"Proxy-Authorization":          true,
		"x-api-key":                    true,
		"Api-Key":                      true,
		"anthropic-api-key":            true,
		"X-Goog-Api-Key":               true,
		"x-auth-token":                 true,
		"Cookie":                       true,
		"Set-Cookie":                   true,
		"OpenAI-Api-Key":               true,
		"X-CCH-Replay-Proxy-Signature": true,
		"X-CCH-Challenge-Proof":        true,
		"X-Hub-Signature":              true,
		"X-Custom-Secret":              true,
		"X-Session-Token":              true,
		"X-Amz-Security-Token":         true,
		"Ocp-Apim-Subscription-Key":    true,
		"ocp-apim-subscription-key":    true,
		"X-Api-App-Key":                true,
		"X-Api-App-Id":                 true,
		"X-Api-Access-Key":             true,
		"X-Api-Resource-Id":            false,
		"Content-Type":                 false,
		"anthropic-version":            false,
		"anthropic-beta":               false,
		"X-Request-Id":                 false,
		"User-Agent":                   false,
		"Accept":                       false,
		"X-Stainless-Lang":             false,
		"OpenAI-Organization":          false,
	}
	for name, want := range cases {
		if got := IsCredentialHeader(name); got != want {
			t.Errorf("IsCredentialHeader(%q) = %v, want %v", name, got, want)
		}
	}
}

func isCredentialHeaderReference(name string) bool {
	if IsKnownCredentialHeader(name) {
		return true
	}
	lower := strings.ToLower(name)
	for _, marker := range CredentialHeaderMarkers() {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func TestIsCredentialHeaderMatchesDefinition(t *testing.T) {
	names := append(KnownCredentialHeaders(), CredentialHeaderMarkers()...)
	rapid.Check(t, func(rt *rapid.T) {
		name := rapid.OneOf(
			rapid.SampledFrom(names),
			rapid.StringMatching(`[A-Za-z0-9\-_]{0,80}`),
			rapid.String(),
			rapid.StringMatching(`[xX]-[aA][pP][iI]-[\x{212A}kK][eE][yY]|[\x{17F}sS][eE][cC][rR][eE][tT]`),
		).Draw(rt, "name")
		if got, want := IsCredentialHeader(name), isCredentialHeaderReference(name); got != want {
			rt.Fatalf("IsCredentialHeader(%q) = %v, want %v", name, got, want)
		}
	})
}

func TestClassifyTemplateHeader(t *testing.T) {
	connTokens := ConnectionTokens([]string{"keep-alive, X-Custom-Hop"})
	cases := []struct {
		name     string
		wantCat  Category
		wantOmit bool
	}{
		{"Authorization", CategoryCredential, true},
		{"X-Api-Key", CategoryCredential, true},
		{"OpenAI-Organization", CategoryCredential, true},
		{"Host", CategoryTransport, true},
		{"Content-Length", CategoryTransport, true},
		{"Connection", CategoryTransport, true},
		{"Content-Encoding", CategoryTransport, true},
		{"Accept-Encoding", CategoryTransport, true},
		{"X-Custom-Hop", CategoryTransport, true},
		{"Sec-WebSocket-Key", CategoryTransport, true},
		{"Forwarded", CategoryProxy, true},
		{"X-Forwarded-For", CategoryProxy, true},
		{"CF-Connecting-IP", CategoryProxy, true},
		{"Via", CategoryProxy, true},
		{"X-Real-IP", CategoryProxy, true},
		{"X-CCH-Debug", CategoryGatewayInternal, true},
		{"Traceparent", CategoryGatewayInternal, true},
		{"Content-Type", "", false},
		{"Accept", "", false},
		{"User-Agent", "", false},
		{"anthropic-beta", "", false},
		{"x-claude-code-session-id", "", false},
		{"X-Codex-Turn-Metadata", "", false},
	}
	for _, tc := range cases {
		cat, omit := ClassifyTemplateHeader(tc.name, connTokens)
		if cat != tc.wantCat || omit != tc.wantOmit {
			t.Errorf("ClassifyTemplateHeader(%q) = (%q, %v), want (%q, %v)", tc.name, cat, omit, tc.wantCat, tc.wantOmit)
		}
	}
}

func TestClassifyForwardExcluded(t *testing.T) {
	connTokens := ConnectionTokens([]string{"keep-alive, X-Hop-Custom"})
	cases := map[string]Category{
		"Content-Type":        CategoryHopByHop,
		"Accept":              CategoryHopByHop,
		"X-Hop-Custom":        CategoryHopByHop,
		"Authorization":       CategoryCredential,
		"Chatgpt-Account-Id":  CategoryCredential,
		"X-Request-Id":        CategoryGatewayInternal,
		"X-Cchp-Format":       CategoryGatewayInternal,
		"X-Forwarded-For":     CategoryClientNetwork,
		"Cf-Ray":              CategoryClientNetwork,
		"User-Agent":          "",
		"Anthropic-Beta":      "",
		"X-Client-Request-Id": "",
	}
	for name, want := range cases {
		if got := ClassifyForwardExcluded(name, connTokens); got != want {
			t.Errorf("ClassifyForwardExcluded(%q) = %q, want %q", name, got, want)
		}
	}
}
