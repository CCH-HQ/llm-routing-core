// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"encoding/json"
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type googleDocRulesTarget struct {
	name, codec, endpoint, model, path string
	writeModel                         bool
}

func googleDocRulesRequire(rt *rapid.T, src string, dst googleDocRulesTarget, wire *structure.Wire) {
	if violations := docrules.CheckBody(dst.endpoint, dst.path, wire.Header, wire.Body); len(violations) > 0 {
		rt.Fatalf("%s -> %s (%s) violates %d official rule(s):\n%s\nupstream request: %s", src, dst.endpoint, dst.model, len(violations), docrules.Join(violations), wire.Body)
	}
}

func TestPropertyGoogleCountTokensFollowOfficialRules(t *testing.T) {
	sources := []pbtEndpointSpec{
		{codec: "anthropic_count_tokens", endpoint: "anthropic.token_count.create", model: "claude-sonnet-4-5"},
		{codec: "google_count_tokens", endpoint: docrules.GeminiCountTokens, model: "gemini-2.5-pro"},
		{codec: "google_count_tokens", endpoint: docrules.GeminiCountTokensV1, model: "gemini-2.5-pro"},
		{codec: "google_count_tokens", endpoint: docrules.GeminiCountTokensVertex, model: "gemini-2.5-pro"},
	}
	targets := []googleDocRulesTarget{
		{"count_tokens_v1beta", "google_count_tokens", docrules.GeminiCountTokens, "gemini-2.5-pro", "/v1beta/models/gemini-2.5-pro:countTokens", false},
		{"count_tokens_v1", "google_count_tokens", docrules.GeminiCountTokensV1, "gemini-2.5-pro", "/v1/models/gemini-2.5-pro:countTokens", false},
		{"count_tokens_vertex", "google_count_tokens", docrules.GeminiCountTokensVertex, "gemini-2.5-pro", "/v1beta1/projects/proj-test/locations/us-central1/publishers/google/models/gemini-2.5-pro:countTokens", false},
	}
	for _, dst := range targets {
		t.Run(dst.name, func(t *testing.T) {
			if len(docrules.For(dst.endpoint)) == 0 {
				t.Fatalf("no official rule is registered for %s", dst.endpoint)
			}
			rapid.Check(t, func(rt *rapid.T) {
				src := rapid.SampledFrom(sources).Draw(rt, "src")
				seedMap := map[string]any{"messages": []any{map[string]any{"role": "user", "content": []any{map[string]string{"type": "text", "text": pbtText(rt, "msg")}}}}}
				if rapid.Bool().Draw(rt, "sys") {
					seedMap["system"] = []any{map[string]string{"type": "text", "text": "helpful guide to lamps"}}
				}
				if rapid.Bool().Draw(rt, "tools") {
					seedMap["tools"] = []any{map[string]any{"name": "calc_area", "description": "area of a round table", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"r": map[string]string{"type": "number"}}}}}
				}
				seedBytes, _ := json.Marshal(seedMap)
				seedReq, _, err := pbtCodec(rt, "anthropic_count_tokens").DecodeRequest(structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.token_count.create", ClientCodec: "anthropic_count_tokens"}, pbtWire(seedBytes))
				if err != nil {
					rt.Fatalf("seed decode: %v", err)
				}
				srcWire, _, err := pbtCodec(rt, src.codec).EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: "anthropic_count_tokens"}, seedReq)
				if err != nil {
					rt.Fatalf("seed encode %s: %v", src.endpoint, err)
				}
				req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
				if err != nil {
					rt.Fatalf("decode %s: %v", src.endpoint, err)
				}
				dstWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
				if err != nil {
					rt.Fatalf("encode %s -> %s: %v", src.endpoint, dst.endpoint, err)
				}
				googleDocRulesRequire(rt, src.endpoint, dst, dstWire)
			})
		})
	}
}
