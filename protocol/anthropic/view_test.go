package anthropic

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

var anthropicViewOptions = protocoltest.ViewCompareOptions{SemanticToolJSON: false}

func TestRequestViewMatchesDecodeOnCorpus(t *testing.T) {
	adapter := NewAdapter()
	for _, item := range protocoltest.RequestCorpus("anthropic") {
		t.Run(item.Name, func(t *testing.T) {
			if diff := protocoltest.CompareRequestView(adapter, item.Body, item.Headers, anthropicViewOptions); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestPropertyRequestViewMatchesDecode(t *testing.T) {
	adapter := NewAdapter()
	rapid.Check(t, func(t *rapid.T) {
		req := protocoltest.AnthropicMessagesRequest(t)
		if diff := protocoltest.CompareRequestView(adapter, req.Body, req.RequestHeaders(), anthropicViewOptions); diff != "" {
			t.Fatal(diff)
		}
	})
}

func TestRequestViewMatchesDecodeOnEdgeBodies(t *testing.T) {
	adapter := NewAdapter()
	for _, body := range []string{
		`{"model":"m","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":"a"},{"type":"text","text":5}]}]}]}`,
		`{"model":"m","messages":[{"role":"user","content":[{"type":"tool_result","content":[{"type":"text","text":"a"},null,{"type":"image"}]}]}]}`,
		`{"model":"m","messages":[{"role":"user","content":[{"type":"tool_result","content":{"type":"text"}}]}]}`,
		`{"model":"m","system":[{"type":"text","text":"a"},{"type":"text","text":1}],"messages":[]}`,
		`{"model":"m","system":{"type":"text"},"messages":[]}`,
		`{"model":"m","system":null,"messages":[]}`,
		`{"model":"m","system":[],"messages":[]}`,
		`{"model":"m","messages":[{"role":"user","content":[{"type":"tool_use","name":"n","input":  { "b" : 1 , "a":[ 1 ,2] } }]}]}`,
		`{"model":"m","tools":[{"name":"a","input_schema":{"type":" OBJECT ","type":"Array"}},{"name":"a","input_schema":null},null,{"type":"x","max_uses":null,"allowed_domains":[]}],"messages":[]}`,
	} {
		if diff := protocoltest.CompareRequestView(adapter, []byte(body), nil, anthropicViewOptions); diff != "" {
			t.Error(diff)
		}
	}
}
