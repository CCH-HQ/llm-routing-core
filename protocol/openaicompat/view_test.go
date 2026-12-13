package openaicompat

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

var openaicompatViewOptions = protocoltest.ViewCompareOptions{SemanticToolJSON: false}

func TestRequestViewMatchesDecodeOnCorpus(t *testing.T) {
	adapter := NewAdapter()
	for _, item := range protocoltest.RequestCorpus("openaicompat") {
		t.Run(item.Name, func(t *testing.T) {
			if diff := protocoltest.CompareRequestView(adapter, item.Body, item.Headers, openaicompatViewOptions); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestPropertyRequestViewMatchesDecode(t *testing.T) {
	adapter := NewAdapter()
	rapid.Check(t, func(t *rapid.T) {
		req := protocoltest.OpenAIChatRequest(t)
		if diff := protocoltest.CompareRequestView(adapter, req.Body, req.RequestHeaders(), openaicompatViewOptions); diff != "" {
			t.Fatal(diff)
		}
	})
}

func TestRequestViewMatchesDecodeOnEdgeBodies(t *testing.T) {
	adapter := NewAdapter()
	for _, body := range []string{
		`{"model":"m","messages":[{"role":"user","content":"u1"},{"role":"system","content":"s1"},{"role":"system","content":"s2"},{"role":"assistant","content":null}]}`,
		`{"model":"m","messages":[{"role":"system","content":[{"type":"text","text":"x"}]},{"role":"system"},{"role":"system","content":null}]}`,
		`{"model":"m","messages":[{"role":"user"},{"role":""},null,{"content":"no role"}]}`,
		`{"model":"m","messages":[{"role":"assistant","REASONING_CONTENT":"r"},{"role":"assistant","reasoning_content":""},{"role":"assistant","Tool_Calls":[]}]}`,
		`{"model":"m","messages":[{"role":"assistant","tool_calls":[null,{"function":null},{"function":{"name":"f","arguments":"{\"a\":1}"}}]}]}`,
		`{"model":"m","messages":[{"role":"tool","content":[{"type":"text","text":"a"},null,{"type":"output_text","text":"b"}]}]}`,
		`{"model":"m","messages":[{"role":"user","content":[{"type":"image_url","image_url":null},{"type":"file","file":{"file_data":"data:application/pdf;base64,QQ=="}}]}]}`,
		`{"model":"m","messages":[],"web_search_options":null}`,
		`{"model":"m","messages":[],"web_search_options":"x"}`,
		`{"model":"m","messages":[],"web_search_options":{"search_context_size":"  ","user_location":{"approximate":{"city":"x"}}}}`,
		`{"model":"m","messages":[],"tools":[null,{"type":"function","function":{"name":"a","parameters":{"type":"OBJECT","k":1}}}]}`,
	} {
		if diff := protocoltest.CompareRequestView(adapter, []byte(body), nil, openaicompatViewOptions); diff != "" {
			t.Error(diff)
		}
	}
}
