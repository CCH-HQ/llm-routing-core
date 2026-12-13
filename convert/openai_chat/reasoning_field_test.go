// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat_test

import (
	"testing"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestStreamDecodesReasoningField(t *testing.T) {
	tests := []struct {
		name  string
		delta string
		want  string
	}{
		{"reasoning_content", `{"reasoning_content":"Counting primes."}`, "Counting primes."},
		{"reasoning", `{"reasoning":"Counting primes."}`, "Counting primes."},
		{"both fields", `{"reasoning_content":"Counting primes.","reasoning":"Counting primes."}`, "Counting primes."},
		{"empty reasoning_content falls back to reasoning", `{"reasoning_content":"","reasoning":"Counting primes."}`, "Counting primes."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			codec, err := convert.NewDefault().Codec("openai_chat")
			if err != nil {
				t.Fatal(err)
			}
			dec, err := codec.NewStreamDecoder(structure.Call{Model: "gemini-4-carbon", Streaming: true, ClientCodec: "openai_chat"})
			if err != nil {
				t.Fatal(err)
			}
			frames := []string{
				`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gemini-4-carbon","choices":[{"index":0,"delta":` + tt.delta + `,"finish_reason":null}]}`,
				`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gemini-4-carbon","choices":[{"index":0,"delta":{"content":"430"},"finish_reason":null}]}`,
				`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gemini-4-carbon","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
				`[DONE]`,
			}
			var reasoning, text string
			for _, f := range frames {
				evs, err := dec.Decode(structure.Frame{Data: []byte(f)})
				if err != nil {
					t.Fatalf("decode %s: %v", f, err)
				}
				for _, e := range evs {
					switch e.Type {
					case v4.LanguageModelStreamPartTypeReasoningDelta:
						reasoning += structure.Deref(e.Delta)
					case v4.LanguageModelStreamPartTypeTextDelta:
						text += structure.Deref(e.Delta)
					}
				}
			}
			if _, err := dec.Close(); err != nil {
				t.Fatal(err)
			}
			if reasoning != tt.want || text != "430" {
				t.Fatalf("reasoning %q text %q, want reasoning %q text %q", reasoning, text, tt.want, "430")
			}
		})
	}
}
