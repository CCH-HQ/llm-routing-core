// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func finishUsageExt(t *testing.T, codecID string, chunks ...string) *ext.UsageExtension {
	t.Helper()
	c, err := NewDefault().Codec(codecID)
	if err != nil {
		t.Fatal(err)
	}
	d, err := c.NewStreamDecoder(structure.Call{Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, chunk := range chunks {
		if _, err := d.Decode(structure.Frame{Data: []byte(chunk)}); err != nil {
			t.Fatal(err)
		}
	}
	fin, _, err := d.FinishSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	if fin.Ext == nil || fin.Ext.UsageExtension == nil {
		return &ext.UsageExtension{}
	}
	return fin.Ext.UsageExtension
}

func TestFinishCountSurvivesLaterChunks(t *testing.T) {
	x := finishUsageExt(t, "openai_chat",
		`{"id":"c","model":"m","choices":[{"index":0,"delta":{"content":"x","annotations":[{"type":"url_citation","url_citation":{"url":"https://a"}}]},"finish_reason":"stop"}]}`,
		`{"id":"c","model":"m","choices":[{"index":0,"delta":{"content":""}}]}`,
		`{"id":"c","model":"m","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`,
	)
	if x.WebSearchCalls == nil || *x.WebSearchCalls != 1 {
		t.Fatalf("webSearchCalls = %v, want 1", x.WebSearchCalls)
	}
}

func TestGroundingCountSurvivesLaterChunks(t *testing.T) {
	grounded := `{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"x"}]},"groundingMetadata":{"webSearchQueries":["a","b"],"groundingChunks":[{"web":{"uri":"https://a"}}]}}],"modelVersion":"g"}`
	want := finishUsageExt(t, "google_generate_content", grounded).GoogleSearchGroundingCalls
	if want == nil || *want == 0 {
		t.Fatalf("grounding calls on the grounded chunk = %v, want a positive count", want)
	}
	got := finishUsageExt(t, "google_generate_content", grounded,
		`{"candidates":[{"index":0,"content":{"role":"model","parts":[{"text":"y"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":2,"totalTokenCount":5},"modelVersion":"g"}`,
	).GoogleSearchGroundingCalls
	if got == nil || *got != *want {
		t.Fatalf("grounding calls = %v, want %d", got, *want)
	}
}

func TestPresent(t *testing.T) {
	doc := gjson.Parse(`{"a":[{"b":[]},{"c":1}],"d":null,"e":[],"f":[[null],[2]]}`)
	for path, want := range map[string]bool{
		"a.#.b.#(x==1)#": false,
		"a.#.c":          true,
		"d":              false,
		"e":              true,
		"e.#":            true,
		"f.#.#":          true,
		"g":              false,
	} {
		if got := present(doc.Get(path), strings.Contains(path, "#")); got != want {
			t.Errorf("present(%s) = %v, want %v", path, got, want)
		}
	}
	if present(gjson.Parse(`[[null],[]]`), true) {
		t.Error("a multi-value result holding only null and empty arrays is not present")
	}
}
