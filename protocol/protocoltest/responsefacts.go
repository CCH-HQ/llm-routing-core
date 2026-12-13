// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

// CompareResponseFacts handles compare response facts.
func CompareResponseFacts(adapter protocol.Adapter, body []byte, headers http.Header) (handled bool, diff string) {
	reader, ok := adapter.(protocol.ResponseFactsReader)
	if !ok {
		return false, fmt.Sprintf("adapter %s does not implement protocol.ResponseFactsReader", adapter.Name())
	}
	if headers == nil {
		headers = http.Header{}
	}
	shallow, handled, factsErr := reader.ReadResponseFacts(body, headers.Clone())
	if !handled {
		if factsErr != nil || shallow != nil {
			return false, fmt.Sprintf("handled=false must not return a response or error: resp=%+v err=%v", shallow, factsErr)
		}
		return false, ""
	}
	decoded, decodeErr := adapter.DecodeResponse(body, headers.Clone())
	if (factsErr != nil) != (decodeErr != nil) {
		return true, fmt.Sprintf("error mismatch: facts err=%v, decode err=%v\nbody=%s", factsErr, decodeErr, body)
	}
	if decodeErr != nil {
		return true, ""
	}
	if shallow == nil || !shallow.Shallow {
		return true, fmt.Sprintf("facts reader returned non-shallow response %+v", shallow)
	}
	if len(shallow.Choices) != 0 {
		return true, fmt.Sprintf("shallow response carries %d choices", len(shallow.Choices))
	}
	wantFacts := canonical.ResponseFacts{ToolCallCount: decoded.ToolCallCount(), ChoiceCount: decoded.ChoiceCount()}
	if shallow.Facts != wantFacts {
		return true, fmt.Sprintf("facts mismatch\n got: %+v\nwant: %+v\nbody=%s", shallow.Facts, wantFacts, body)
	}
	got := *shallow
	got.Shallow, got.Facts = false, canonical.ResponseFacts{}
	want := *decoded
	want.Choices, want.ExtractedMappings = nil, canonical.ExtractedMappings{}
	got.ExtractedMappings = canonical.ExtractedMappings{}
	if !reflect.DeepEqual(got, want) {
		return true, fmt.Sprintf("response mismatch\n got: %+v\nwant: %+v\nbody=%s", got, want, body)
	}
	return true, ""
}

type ResponseCorpusBody struct {
	Name string
	Body []byte
}

// ResponseCorpus handles response corpus.
func ResponseCorpus(protocolName string) []ResponseCorpusBody {
	var out []ResponseCorpusBody
	for _, c := range All() {
		if c.Protocol != protocolName || c.WireBody == "" || c.Direction != DirDecodeResponse {
			continue
		}
		out = append(out, ResponseCorpusBody{Name: c.Name, Body: []byte(c.WireBody)})
	}
	dirs := map[string]string{
		"anthropic":       "anthropic/anthropic-messages",
		"openaicompat":    "openai/openai-compatible/conversation.chat_completion",
		"openairesponses": "openai/openai-responses",
		"gemini":          "google/gemini-generate",
	}
	sub, ok := dirs[protocolName]
	root := wireFixtureRoot()
	if !ok || root == "" {
		return out
	}
	_ = filepath.WalkDir(filepath.Join(root, filepath.FromSlash(sub)), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "response.body.json" {
			return nil
		}
		body, readErr := os.ReadFile(path) // #nosec G304 G122 -- validated or intentional usage
		if readErr != nil {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		out = append(out, ResponseCorpusBody{Name: "wire/" + filepath.ToSlash(rel), Body: body})
		return nil
	})
	return out
}

type ResponseFormat struct {
	Adapter  string
	Generate func(*rapid.T) []byte
}

// ResponseFormats handles response formats.
func ResponseFormats() []ResponseFormat {
	return []ResponseFormat{
		{Adapter: "anthropic", Generate: AnthropicMessagesResponse},
		{Adapter: "openaicompat", Generate: OpenAIChatResponse},
		{Adapter: "openairesponses", Generate: OpenAIResponsesResponse},
		{Adapter: "gemini", Generate: GeminiGenerateContentResponse},
	}
}

// RequireMostlyHandled handles require mostly handled.
func RequireMostlyHandled(t testing.TB, runs, handled int) {
	t.Helper()
	if runs > 0 && handled*2 < runs {
		t.Fatalf("only %d of %d generated responses were handled by the facts reader", handled, runs)
	}
}
