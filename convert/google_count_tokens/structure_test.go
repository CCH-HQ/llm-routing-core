// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlecounttokens_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func wire(body string) *structure.Wire {
	return &structure.Wire{Body: []byte(body), Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}}
}

func codec(t *testing.T, id string) *convert.Codec {
	t.Helper()
	c, err := convert.Default().Codec(id)
	if err != nil {
		t.Fatalf("codec %s: %v", id, err)
	}
	return c
}

func TestToolChoiceTravelsInGenerateContentRequest(t *testing.T) {
	const anthropicBody = `{"messages":[{"role":"user","content":[{"type":"text","text":"Is the brass lamp in stock?"}]}],"tools":[{"name":"get_stock","description":"Look up lamp stock","input_schema":{"type":"object","properties":{"sku":{"type":"string"}}}}],"tool_choice":{"type":"tool","name":"get_stock"}}`
	anthropicCall := structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.token_count.create", ClientCodec: "anthropic_count_tokens"}
	for _, endpoint := range []string{"google.token_count.create", "google.token_count.create~v1"} {
		t.Run(endpoint, func(t *testing.T) {
			req, _, err := codec(t, "anthropic_count_tokens").DecodeRequest(anthropicCall, wire(anthropicBody))
			if err != nil {
				t.Fatalf("decode anthropic count_tokens: %v", err)
			}
			googleCall := structure.Call{Model: "gemini-2.5-pro", Endpoint: endpoint, ClientCodec: "anthropic_count_tokens"}
			upstream, _, err := codec(t, "google_count_tokens").EncodeRequest(googleCall, req)
			if err != nil {
				t.Fatalf("encode google countTokens: %v", err)
			}
			body := gjson.ParseBytes(upstream.Body)
			if body.Get("contents").Exists() || !body.Get("generateContentRequest").IsObject() {
				t.Fatalf("want generateContentRequest only: %s", upstream.Body)
			}
			if got := body.Get("generateContentRequest.model").String(); got != "models/gemini-2.5-pro" {
				t.Fatalf("generateContentRequest.model = %q: %s", got, upstream.Body)
			}
			config := body.Get("generateContentRequest.toolConfig.functionCallingConfig")
			if config.Get("mode").String() != "ANY" || config.Get("allowedFunctionNames.#").Int() != 1 || config.Get("allowedFunctionNames.0").String() != "get_stock" {
				t.Fatalf("toolConfig.functionCallingConfig = %s: %s", config.Raw, upstream.Body)
			}

			back, _, err := codec(t, "google_count_tokens").DecodeRequest(structure.Call{Model: "gemini-2.5-pro", Endpoint: endpoint, ClientCodec: "google_count_tokens"}, upstream)
			if err != nil {
				t.Fatalf("decode google countTokens: %v", err)
			}
			again, _, err := codec(t, "anthropic_count_tokens").EncodeRequest(structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.token_count.create", ClientCodec: "google_count_tokens"}, back)
			if err != nil {
				t.Fatalf("encode anthropic count_tokens: %v", err)
			}
			choice := gjson.GetBytes(again.Body, "tool_choice")
			if choice.Get("type").String() != "tool" || choice.Get("name").String() != "get_stock" {
				t.Fatalf("tool_choice = %s: %s", choice.Raw, again.Body)
			}
			if gjson.GetBytes(again.Body, "tools.0.name").String() != "get_stock" {
				t.Fatalf("tools lost: %s", again.Body)
			}
		})
	}
}

func TestContentsOnlyStaysTopLevel(t *testing.T) {
	const anthropicBody = `{"messages":[{"role":"user","content":[{"type":"text","text":"How heavy is a teapot?"}]}]}`
	req, _, err := codec(t, "anthropic_count_tokens").DecodeRequest(structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.token_count.create", ClientCodec: "anthropic_count_tokens"}, wire(anthropicBody))
	if err != nil {
		t.Fatalf("decode anthropic count_tokens: %v", err)
	}
	upstream, _, err := codec(t, "google_count_tokens").EncodeRequest(structure.Call{Model: "gemini-2.5-pro", Endpoint: "google.token_count.create", ClientCodec: "anthropic_count_tokens"}, req)
	if err != nil {
		t.Fatalf("encode google countTokens: %v", err)
	}
	body := gjson.ParseBytes(upstream.Body)
	if body.Get("generateContentRequest").Exists() || body.Get("contents.0.parts.0.text").String() != "How heavy is a teapot?" {
		t.Fatalf("want top-level contents only: %s", upstream.Body)
	}
}

func TestDiscoveryOptionsInCountTokens(t *testing.T) {
	const body = `{"generateContentRequest":{"contents":[{"role":"user","parts":[{"text":"normalize"}]}],"cacheControl":{"mode":"OFF"},"generationConfig":{"speechConfig":{"textNormalization":"DISABLED"}}}}`
	c := codec(t, "google_count_tokens")
	for _, endpoint := range []string{"google.token_count.create", "google.token_count.create~v1"} {
		call := structure.Call{Model: "gemini-3-pro", Endpoint: endpoint, ClientCodec: "google_count_tokens"}
		req, _, err := c.DecodeRequest(call, wire(body))
		if err != nil {
			t.Fatal(err)
		}
		out, _, err := c.EncodeRequest(call, req)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"cacheControl.mode", "generationConfig.speechConfig.textNormalization", "contents.0.parts.0.text"} {
			path := "generateContentRequest." + field
			want := gjson.Get(body, path).Raw
			if endpoint == "google.token_count.create~v1" && field == "generationConfig.speechConfig.textNormalization" {
				want = ""
			}
			if got := out.Get(path).Raw; got != want {
				t.Fatalf("%s %s: %s", endpoint, path, out.Bytes())
			}
		}
	}
}
