package openaicompat

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestResponseFactsMatchDecodeOnCorpus(t *testing.T) {
	adapter := NewAdapter()
	corpus := protocoltest.ResponseCorpus("openaicompat")
	if len(corpus) == 0 {
		t.Fatal("empty openaicompat response corpus")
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
		body := protocoltest.OpenAIChatResponse(rt)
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

func TestResponseFactsDeclinesImagesResponse(t *testing.T) {
	resp, handled, err := NewAdapter().ReadResponseFacts([]byte(`{"created":1,"data":[{"url":"https://x"}]}`), nil)
	if handled || resp != nil || err != nil {
		t.Fatalf("images response: handled=%v resp=%v err=%v", handled, resp, err)
	}
	if handled, diff := protocoltest.CompareResponseFacts(NewAdapter(), []byte(`{"id":"c","data":[],"choices":[]}`), nil); !handled || diff != "" {
		t.Fatalf("data+choices is a chat response: handled=%v diff=%s", handled, diff)
	}
}

func TestResponseFactsTypeErrorsMatchDecode(t *testing.T) {
	adapter := NewAdapter()
	bodies := []string{
		`{"id":1}`,
		`{"id":"c","Id":"d"}`,
		`{"id":"c","created":1.5}`,
		`{"id":"c","created":"1"}`,
		`{"id":"c","object":1}`,
		`{"id":"c","model":[]}`,
		`{"id":"c","choices":{}}`,
		`{"id":"c","choices":[1]}`,
		`{"id":"c","choices":[null]}`,
		`{"id":"c","choices":[{"index":"0"}]}`,
		`{"id":"c","choices":[{"finish_reason":1}]}`,
		`{"id":"c","choices":[{"message":"x"}]}`,
		`{"id":"c","choices":[{"message":null,"finish_reason":"stop"}]}`,
		`{"id":"c","choices":[{"message":{"role":1}}]}`,
		`{"id":"c","choices":[{"message":{"content":{"a":1}}}]}`,
		`{"id":"c","choices":[{"message":{"reasoning_content":1}}]}`,
		`{"id":"c","choices":[{"message":{"tool_call_id":1}}]}`,
		`{"id":"c","choices":[{"message":{"name":1}}]}`,
		`{"id":"c","choices":[{"message":{"tool_calls":{}}}]}`,
		`{"id":"c","choices":[{"message":{"tool_calls":[1]}}]}`,
		`{"id":"c","choices":[{"message":{"tool_calls":[null,null]}}]}`,
		`{"id":"c","choices":[{"message":{"tool_calls":[{"function":"f"}]}}]}`,
		`{"id":"c","choices":[{"message":{"tool_calls":[{"function":{"arguments":{}}}]}}]}`,
		`{"id":"c","choices":[{"message":{"annotations":[{"type":1}]}}]}`,
		`{"id":"c","choices":[{"message":{"annotations":[null,{"type":"url_citation"}]}}]}`,
		`{"id":"c","choices":[{"message":{"annotations":[{"type":"url_citation","url_citation":[]}]}}]}`,
		`{"id":"c","choices":[{"message":{"annotations":[{"type":"url_citation","url_citation":{"url":1}}]}}]}`,
		`{"id":"c","choices":[{"message":{"annotations":[{"type":"url_citation","url_citation":{"url":"https://a.example","title":"t","start_index":1.5}}]}}]}`,
		`{"id":"c","choices":[{"message":{"annotations":[{"type":"url_citation","url_citation":{"url":"https://a.example","start_index":0,"end_index":4}}]}}]}`,
		`{"id":"c","choices":[{"message":{"Annotations":[{"TYPE":"url_citation"}]}}]}`,
		`{"id":"c","choices":[{"message":{"annotations":[{"type":"url_citation"},{"type":"url_citation"}]}},{"message":{"annotations":[{"type":"url_citation"}]}}]}`,
		`{"id":"c","choices":[{"finish_reason":"tool_calls"},{"finish_reason":null}]}`,
		`{"id":"c","usage":[]}`,
		`{"id":"c","usage":null}`,
		`{"id":"c","usage":{"prompt_tokens":1.0}}`,
		`{"id":"c","usage":{"prompt_tokens_details":{"cached_tokens":"1"}}}`,
		`{"id":"c","usage":{"prompt_tokens_details":null,"completion_tokens_details":{"reasoning_tokens":2,"audio_tokens":3}}}`,
		`{"id":"c","usage":{"prompt_tokens_details":{"image_tokens":4,"audio_tokens":5,"cached_tokens":6}}}`,
		`{"id":"c","usage":{"completion_tokens_details":[]}}`,
		`{"error":{"message":"m","type":"t","code":"c"}}`,
		`{"error":{"message":"m","type":"t","code":429}}`,
		`{"error":null}`,
		`{"error":"boom"}`,
		`{"ERROR":{"MESSAGE":"m"}}`,
		`{"data":[]}`,
		`{"data":[],"choices":null}`,
		`{"Data":[]}`,
		`{}`,
		`null`,
		`[]`,
		`1`,
		`{"id":"c"} x`,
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
