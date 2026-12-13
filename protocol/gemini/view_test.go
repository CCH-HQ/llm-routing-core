package gemini

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

var geminiViewOptions = protocoltest.ViewCompareOptions{SemanticToolJSON: true}

func TestRequestViewMatchesDecodeOnCorpus(t *testing.T) {
	adapter := NewAdapter()
	for _, item := range protocoltest.RequestCorpus("gemini") {
		t.Run(item.Name, func(t *testing.T) {
			if diff := protocoltest.CompareRequestView(adapter, item.Body, item.Headers, geminiViewOptions); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestPropertyRequestViewMatchesDecode(t *testing.T) {
	adapter := NewAdapter()
	rapid.Check(t, func(t *rapid.T) {
		req := protocoltest.GeminiGenerateContentRequest(t)
		if diff := protocoltest.CompareRequestView(adapter, req.Body, req.RequestHeaders(), geminiViewOptions); diff != "" {
			t.Fatal(diff)
		}
	})
}
