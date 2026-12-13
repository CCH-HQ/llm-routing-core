package anthropic

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestResponseFactsMatchDecodeOnCorpus(t *testing.T) {
	adapter := NewAdapter()
	corpus := protocoltest.ResponseCorpus("anthropic")
	if len(corpus) == 0 {
		t.Fatal("empty anthropic response corpus")
	}
	for _, item := range corpus {
		t.Run(item.Name, func(t *testing.T) {
			if _, diff := protocoltest.CompareResponseFacts(adapter, item.Body, nil); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestPropertyResponseFactsMatchDecode(t *testing.T) {
	adapter := NewAdapter()
	var runs, handledRuns int
	rapid.Check(t, func(rt *rapid.T) {
		body := protocoltest.AnthropicMessagesResponse(rt)
		handled, diff := protocoltest.CompareResponseFacts(adapter, body, nil)
		if diff != "" {
			rt.Fatal(diff)
		}
		runs++
		if handled {
			handledRuns++
		}
	})
	protocoltest.RequireMostlyHandled(t, runs, handledRuns)
}

func TestResponseFactsHandlesPlainMessages(t *testing.T) {
	body := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-x","content":[{"type":"tool_use","id":"t","name":"n","input":{}}],"stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":2,"cache_read_input_tokens":4,"cache_creation":{"ephemeral_5m_input_tokens":1,"ephemeral_1h_input_tokens":2}}}`)
	handled, diff := protocoltest.CompareResponseFacts(NewAdapter(), body, nil)
	if !handled || diff != "" {
		t.Fatalf("handled=%v diff=%s", handled, diff)
	}
}

func TestResponseFactsTypeErrorsMatchDecode(t *testing.T) {
	adapter := NewAdapter()
	bodies := []string{
		`{"id":1,"content":[]}`,
		`{"id":"m","ID":"n","content":[]}`,
		`{"id":"m","Model":"x","model":"y","content":[]}`,
		`{"id":"m","model":5,"content":[]}`,
		`{"id":"m","type":true,"content":[]}`,
		`{"id":"m","role":[],"content":[]}`,
		`{"id":"m","stop_reason":1,"content":[]}`,
		`{"id":"m","stop_sequence":2,"content":[]}`,
		`{"id":"m","stop_sequence":null,"content":[]}`,
		`{"id":"m","content":{}}`,
		`{"id":"m","content":"text"}`,
		`{"id":"m","content":[1]}`,
		`{"id":"m","content":[null]}`,
		`{"id":"m","content":[{"type":"text","text":5}]}`,

		`{"id":"m","content":[{"type":"text","text":"a","citations":5}]}`,
		`{"id":"m","content":[{"type":"text","text":"a","citations":[5]}]}`,
		`{"id":"m","content":[{"type":"text","text":"a","citations":[{"url":1}]}]}`,
		`{"id":"m","content":[{"type":"text","text":"a","citations":[null,{"type":"web_search_result_location","URL":"https://a.example","cited_text":"c"}]}]}`,
		`{"id":"m","content":[{"type":"text","text":"a","citations":null}]}`,
		`{"id":"m","content":[{"type":"tool_use","citations":5,"input":{}}]}`,
		`{"id":"m","content":[{"type":"tool_use","input":"x"}]}`,
		`{"id":"m","content":[{"type":"image","source":"x"}]}`,
		`{"id":"m","content":[{"type":"image","source":{"data":1}}]}`,
		`{"id":"m","content":[{"Type":"tool_use"}]}`,
		`{"id":"m","content":[{"type":"tool_use","TYPE":"text"}]}`,
		`{"id":"m","content":[{"type":"text","is_error":"no"}]}`,
		`{"id":"m","usage":[]}`,
		`{"id":"m","usage":null}`,
		`{"id":"m","usage":{"input_tokens":1.5}}`,
		`{"id":"m","usage":{"input_tokens":"1"}}`,
		`{"id":"m","usage":{"input_tokens":1e2}}`,
		`{"id":"m","usage":{"input_tokens":-3}}`,
		`{"id":"m","usage":{"INPUT_TOKENS":7}}`,
		`{"id":"m","usage":{"total_tokens":null}}`,
		`{"id":"m","usage":{"total_tokens":0}}`,
		`{"id":"m","usage":{"cache_creation":[]}}`,
		`{"id":"m","usage":{"cache_creation":{"ephemeral_5m_input_tokens":"1"}}}`,
		`{"id":"m","usage":{"cache_creation_input_tokens":3,"cache_creation":{"ephemeral_5m_input_tokens":4,"ephemeral_1h_input_tokens":5}}}`,
		`{"id":"m","usage":{"server_tool_use":{"web_search_requests":2,"web_fetch_requests":"x"}}}`,
		`{"id":"m","usage":{"server_tool_use":{"web_search_requests":2}}}`,
		`{"id":"m","usage":{"service_tier":5}}`,
		`{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`,
		`{"type":"error","error":null}`,
		`{"type":"error","error":{"type":1}}`,
		`{"type":"ERROR","error":{"type":"x","message":"y"}}`,
		`{"TYPE":"error","Error":{"Type":"x","MESSAGE":"y"}}`,
		`{"input_tokens":12}`,
		`{"input_tokens":1.5}`,
		`{"id":"","content":[],"input_tokens":3}`,
		`{"id":"m","input_tokens":3}`,
		`{}`,
		`null`,
		`[]`,
		`"x"`,
		`{"id":"m"} trailing`,
		`{"id":"m",}`,
		``,
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			if _, diff := protocoltest.CompareResponseFacts(adapter, []byte(body), nil); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}
