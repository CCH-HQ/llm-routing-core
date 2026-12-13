package openairesponses

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

var openairesponsesViewOptions = protocoltest.ViewCompareOptions{SemanticToolJSON: false}

func TestRequestViewMatchesDecodeOnCorpus(t *testing.T) {
	adapter := NewAdapter()
	for _, item := range protocoltest.RequestCorpus("openairesponses") {
		t.Run(item.Name, func(t *testing.T) {
			if diff := protocoltest.CompareRequestView(adapter, item.Body, item.Headers, openairesponsesViewOptions); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestPropertyRequestViewMatchesDecode(t *testing.T) {
	adapter := NewAdapter()
	rapid.Check(t, func(t *rapid.T) {
		req := protocoltest.OpenAIResponsesRequest(t)
		if diff := protocoltest.CompareRequestView(adapter, req.Body, req.RequestHeaders(), openairesponsesViewOptions); diff != "" {
			t.Fatal(diff)
		}
	})
}
