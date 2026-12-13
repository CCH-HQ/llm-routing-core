// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

type RequestCorpusBody struct {
	Name    string
	Body    []byte
	Headers http.Header
}

// RequestCorpus handles request corpus.
func RequestCorpus(protocolName string) []RequestCorpusBody {
	var out []RequestCorpusBody
	for _, c := range All() {
		if c.Protocol != protocolName || c.WireBody == "" || c.Endpoint != "" {
			continue
		}
		switch c.Direction {
		case DirDecodeRequest, DirRequestRoundTrip, DirCrossRequest:
		default:
			continue
		}
		out = append(out, RequestCorpusBody{Name: c.Name, Body: []byte(c.WireBody), Headers: http.Header(headersOrDefault(c.WireHeaders))})
	}
	return append(out, wireCorpusRequests(protocolName)...)
}

func wireCorpusRequests(protocolName string) []RequestCorpusBody {
	dirs := map[string]string{
		"anthropic":       "anthropic/anthropic-messages",
		"openaicompat":    "openai/openai-compatible/conversation.chat_completion",
		"openairesponses": "openai/openai-responses",
		"gemini":          "google/gemini-generate",
	}
	sub, ok := dirs[protocolName]
	if !ok {
		return nil
	}
	root := wireFixtureRoot()
	if root == "" {
		return nil
	}
	var out []RequestCorpusBody
	_ = filepath.WalkDir(filepath.Join(root, filepath.FromSlash(sub)), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "outbound.request.json" {
			return nil
		}
		body, readErr := os.ReadFile(path) // #nosec G304 G122 -- validated or intentional usage
		if readErr != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		headers := http.Header{}
		if protocolName == "gemini" {
			headers.Set("X-Gateway-Request-Path", geminiFixturePath(rel))
		}
		out = append(out, RequestCorpusBody{Name: "wire/" + filepath.ToSlash(rel), Body: body, Headers: headers})
		return nil
	})
	return out
}

func geminiFixturePath(rel string) string {
	if strings.Contains(filepath.ToSlash(rel), "/stream_generate/") {
		return "/v1beta/models/gemini-2.0-flash:streamGenerateContent"
	}
	return "/v1beta/models/gemini-2.0-flash:generateContent"
}

func wireFixtureRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return ""
	}

	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", ".."))
	dir := filepath.Join(root, "test", "fixtures", "wire")
	if _, err := os.Stat(dir); err != nil {
		return ""
	}
	return dir
}

type ConversationFormat struct {
	Adapter  string
	Endpoint string
	Generate func(*rapid.T) GeneratedRequest
}

// ConversationFormats handles conversation formats.
func ConversationFormats() []ConversationFormat {
	return []ConversationFormat{
		{Adapter: "anthropic", Endpoint: "anthropic.conversation.anthropic_messages.create", Generate: AnthropicMessagesRequest},
		{Adapter: "openaicompat", Endpoint: "openai.conversation.chat_completions.create", Generate: OpenAIChatRequest},
		{Adapter: "openairesponses", Endpoint: "openai.conversation.responses.create", Generate: OpenAIResponsesRequest},
		{Adapter: "gemini", Endpoint: "google.conversation.gemini_generate_content.create", Generate: GeminiGenerateContentRequest},
	}
}

// ConversationEndpoint handles conversation endpoint.
func ConversationEndpoint(adapter string) *catgen.Endpoint {
	for _, f := range ConversationFormats() {
		if f.Adapter == adapter {
			return catalog.MustEndpoint(f.Endpoint)
		}
	}
	panic("protocoltest: no conversation format for adapter " + adapter)
}

// DrawConversationRequest handles draw conversation request.
func DrawConversationRequest(t *rapid.T) (string, GeneratedRequest) {
	format := rapid.SampledFrom(ConversationFormats()).Draw(t, "format")
	return format.Adapter, format.Generate(t)
}

// RequestHeaders handles request headers.
func (g GeneratedRequest) RequestHeaders() http.Header {
	headers := g.Headers.Clone()
	if headers == nil {
		headers = http.Header{}
	}
	headers.Set("X-Gateway-Request-Path", g.Path)
	return headers
}
