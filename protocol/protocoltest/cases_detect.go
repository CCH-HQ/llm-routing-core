// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type DetectCase struct {
	Name      string
	Field     string
	SourceRef string
	Method    string
	Path      string
	RawQuery  string
	Headers   http.Header
	Body      string
	WantErr   bool
	Check     func(t *testing.T, res protocol.DetectionResult)
}

// DetectCases handles detect cases.
func DetectCases() []DetectCase {
	jsonHeaders := http.Header{"Content-Type": []string{"application/json"}}
	return []DetectCase{
		{
			Name: "detect/anthropic_messages_path", Field: "/v1/messages → anthropic",
			SourceRef: "research §A.2/§A.3;pkg/protocol/detector.go DetectRequest",
			Method:    "POST", Path: "/v1/messages", Headers: jsonHeaders,
			Body: `{"model":"claude-sonnet-4","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`,
			Check: func(t *testing.T, res protocol.DetectionResult) {
				assert.Equal(t, "anthropic", res.AdapterName)
				assert.Equal(t, "conversation", res.EndpointType)
				assert.Equal(t, "anthropic.conversation.anthropic_messages.create", res.CatalogEndpointID)
				assert.False(t, res.Stream)
				assert.False(t, res.Unsupported)
			},
		},
		{
			Name: "detect/anthropic_messages_stream_body", Field: "/v1/messages + stream:true → 同一 create 端点,Stream=true",
			SourceRef: "pkg/protocol/detector.go DetectRequest(body stream 选择)",
			Method:    "POST", Path: "/v1/messages", Headers: jsonHeaders,
			Body: `{"model":"claude-sonnet-4","max_tokens":10,"messages":[{"role":"user","content":"hi"}],"stream":true}`,
			Check: func(t *testing.T, res protocol.DetectionResult) {
				assert.Equal(t, "anthropic", res.AdapterName)
				assert.Equal(t, "anthropic.conversation.anthropic_messages.create", res.CatalogEndpointID)
				assert.Equal(t, "conversation.anthropic_messages.create", res.OperationID)
				assert.True(t, res.Stream)
				assert.False(t, res.Unsupported)
			},
		},
		{
			Name: "detect/openai_chat_completions_path", Field: "/v1/chat/completions → openaicompat",
			SourceRef: "pkg/protocol/detector.go(catalog path 匹配)",
			Method:    "POST", Path: "/v1/chat/completions", Headers: jsonHeaders,
			Body: `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
			Check: func(t *testing.T, res protocol.DetectionResult) {
				assert.Equal(t, "openaicompat", res.AdapterName)
				assert.Equal(t, "conversation", res.EndpointType)
			},
		},
		{
			Name: "detect/openai_responses_path", Field: "/v1/responses → openairesponses",
			SourceRef: "research §B.1(/v1/responses HTTP 面)",
			Method:    "POST", Path: "/v1/responses", Headers: jsonHeaders,
			Body: `{"model":"gpt-4o","input":"hi"}`,
			Check: func(t *testing.T, res protocol.DetectionResult) {
				assert.Equal(t, "openairesponses", res.AdapterName)
			},
		},
		{
			Name: "detect/gemini_generate_content_path", Field: ":generateContent → gemini(path 携带 model)",
			SourceRef: "pkg/protocol/detector.go(gemini path template)",
			Method:    "POST", Path: "/v1beta/models/gemini-2.5-pro:generateContent", Headers: jsonHeaders,
			Body: `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			Check: func(t *testing.T, res protocol.DetectionResult) {
				assert.Equal(t, "gemini", res.AdapterName)
				assert.Equal(t, "google.conversation.gemini_generate_content.create", res.CatalogEndpointID)
				assert.False(t, res.Stream)
			},
		},
		{
			Name: "detect/gemini_stream_generate_content_path", Field: ":streamGenerateContent → 同一 generateContent 端点,Stream=true",
			SourceRef: "pkg/catalog/template.go MatchEndpoint(streamPath)",
			Method:    "POST", Path: "/v1beta/models/gemini-2.5-pro:streamGenerateContent", RawQuery: "alt=sse",
			Headers: jsonHeaders,
			Body:    `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`,
			Check: func(t *testing.T, res protocol.DetectionResult) {
				assert.Equal(t, "gemini", res.AdapterName)
				assert.Equal(t, "google.conversation.gemini_generate_content.create", res.CatalogEndpointID)
				assert.Equal(t, "conversation.gemini_generate_content.create", res.OperationID)
				assert.True(t, res.Stream)
			},
		},
	}
}

// RunDetect handles run detect.
func RunDetect(t *testing.T, registry *protocol.Registry) {
	t.Helper()
	require.NotNil(t, registry, "registry must be defined")
	for _, c := range DetectCases() {
		t.Run(c.Name, func(t *testing.T) {
			res, err := registry.DetectRequest(protocol.DetectionInput{
				Method:      c.Method,
				Path:        c.Path,
				RawQuery:    c.RawQuery,
				Headers:     c.Headers,
				ContentType: c.Headers.Get("Content-Type"),
				Body:        []byte(c.Body),
			})
			if c.WantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, c.Check, "Check must be defined when WantErr is false")
			c.Check(t, res)
		})
	}
}
