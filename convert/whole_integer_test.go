// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestWholeNumberIntegersDecodeAsIntegers(t *testing.T) {
	cases := []struct {
		codec, body string
		canonical   map[string]string
	}{
		{"openai_chat", `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"max_tokens":1e3,"seed":7.0}`,
			map[string]string{"maxOutputTokens": "1000", "seed": "7"}},
		{"openai_chat", `{"model":"o3","messages":[{"role":"user","content":"hi"}],"max_completion_tokens":2.0E2}`,
			map[string]string{"maxOutputTokens": "200"}},
		{"openai_responses", `{"model":"gpt-5","input":"hi","max_output_tokens":1.0}`,
			map[string]string{"maxOutputTokens": "1"}},
		{"anthropic_messages", `{"model":"claude-sonnet-4-5","max_tokens":5e2,"top_k":4.0,"messages":[{"role":"user","content":"hi"}]}`,
			map[string]string{"maxOutputTokens": "500", "topK": "4"}},
		{"google_generate_content", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":3e1,"topK":2.0}}`,
			map[string]string{"maxOutputTokens": "30", "topK": "2"}},
		{"anthropic_messages", `{"model":"claude-sonnet-4-5","max_tokens":4096,"thinking":{"type":"enabled","budget_tokens":1.024e3},"messages":[{"role":"user","content":"hi"}]}`,
			map[string]string{"maxOutputTokens": "3072"}},
		{"google_generate_content", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":5.12e2}}}`,
			map[string]string{}},
	}
	engine := convert.NewDefault()
	targets := map[string][]string{
		"openai_chat":             {"max_tokens", "max_completion_tokens", "seed"},
		"openai_responses":        {"max_output_tokens"},
		"anthropic_messages":      {"max_tokens", "top_k", "thinking.budget_tokens"},
		"google_generate_content": {"generationConfig.maxOutputTokens", "generationConfig.topK", "generationConfig.thinkingConfig.thinkingBudget"},
	}
	for _, tc := range cases {
		t.Run(tc.codec, func(t *testing.T) {
			codec, err := engine.Codec(tc.codec)
			if err != nil {
				t.Fatal(err)
			}
			req, _, err := codec.DecodeRequest(structure.Call{Model: "m", ClientCodec: tc.codec}, &structure.Wire{Body: []byte(tc.body)})
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if err := req.Validate(); err != nil {
				t.Fatalf("canonical request invalid: %v", err)
			}
			doc, err := req.MarshalPayload()
			if err != nil {
				t.Fatal(err)
			}
			for path, want := range tc.canonical {
				if got := gjson.GetBytes(doc, path).Raw; got != want {
					t.Fatalf("canonical %s = %s, want %s\ncanonical=%s", path, got, want, doc)
				}
			}
			for target, fields := range targets {
				if target == tc.codec {

					continue
				}
				out, err := engine.Codec(target)
				if err != nil {
					t.Fatal(err)
				}
				wire, _, err := out.EncodeRequest(structure.Call{Model: "gpt-4o", ClientCodec: tc.codec}, req)
				if err != nil {
					t.Fatalf("encode %s: %v", target, err)
				}
				for _, field := range fields {
					v := gjson.GetBytes(wire.Body, field)
					if v.Exists() && strings.ContainsAny(v.Raw, ".eE") {
						t.Fatalf("%s %s = %s, want an integer literal\nbody=%s", target, field, v.Raw, wire.Body)
					}
				}
			}
		})
	}
	for _, body := range []string{
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"max_tokens":1.5}`,
		`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"max_tokens":1e19}`,
	} {
		codec, err := engine.Codec("openai_chat")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := codec.DecodeRequest(structure.Call{Model: "m", ClientCodec: "openai_chat"}, &structure.Wire{Body: []byte(body)}); err == nil {
			t.Fatalf("decode %s: want an error for a value that is not a 64-bit integer", body)
		}
	}
}
