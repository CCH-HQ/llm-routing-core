package gemini

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestResponseFactsMatchDecodeOnCorpus(t *testing.T) {
	adapter := NewAdapter()
	corpus := protocoltest.ResponseCorpus("gemini")
	if len(corpus) == 0 {
		t.Fatal("empty gemini response corpus")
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
		body := protocoltest.GeminiGenerateContentResponse(rt)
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

func TestResponseFactsDeclinesNonConversation(t *testing.T) {
	for _, body := range []string{
		`{"predictions":[{"bytesBase64Encoded":"aGk=","mimeType":"image/png"}]}`,
		`{"PREDICTIONS":[{"gcsUri":"gs://b/o"}]}`,
		`{"name":"models/veo/operations/123","done":false}`,
		`{"totalTokens":12}`,
		`{"candidates":[],"promptFeedback":{"blockReason":"SAFETY"}}`,
		`{"usageMetadata":{"promptTokenCount":3}}`,
	} {
		resp, handled, err := NewAdapter().ReadResponseFacts([]byte(body), nil)
		if handled || resp != nil || err != nil {
			t.Fatalf("%s: handled=%v resp=%v err=%v", body, handled, resp, err)
		}
	}
}

func TestResponseFactsTypeErrorsMatchDecode(t *testing.T) {
	adapter := NewAdapter()
	bodies := []string{
		`{"candidates":{}}`,

		`{"candidates":[{"content":{"parts":[{"text":"a"}]},"citationMetadata":5}]}`,
		`{"candidates":[{"content":{"parts":[{"text":"a"}]},"citationMetadata":{"citations":{}}}]}`,
		`{"candidates":[{"content":{"parts":[{"text":"a"}]},"citationMetadata":{"citations":[5]}}]}`,
		`{"candidates":[{"content":{"parts":[{"text":"a"}]},"citationMetadata":{"citations":[{"startIndex":"1"}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"text":"a"}]},"citationMetadata":{"citations":[null,{"URI":"https://a.example","endIndex":1}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"thought":true,"text":"t"}]},"citationMetadata":{"citations":[5]}}]}`,
		`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f"}}]},"citationMetadata":{"citations":[{"uri":1}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"text":"a"}]}},{"content":{"parts":[{"text":"b"}]},"citationMetadata":{"citations":[5]}}]}`,
		`{"candidates":[1]}`,
		`{"candidates":[null]}`,
		`{"candidates":[{}]}`,
		`{"candidates":[{"content":"x"}]}`,
		`{"candidates":[{"content":null,"finishReason":"MAX_TOKENS"}]}`,
		`{"candidates":[{"finishReason":1}]}`,
		`{"candidates":[{"content":{"role":1}}]}`,
		`{"candidates":[{"content":{"parts":{}}}]}`,
		`{"candidates":[{"content":{"parts":[1]}}]}`,
		`{"candidates":[{"content":{"parts":[null,{"text":"a"}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"text":1}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"thought":"yes"}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"inlineData":"x"}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":1}}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"inline_data":{"mime_type":"image/png"}},{"inlineData":null,"inline_data":{"mimeType":"IMAGE/png"}}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png"},"thought":true}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f","args":[]}}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f"}},{"function_call":{"name":"g"}},{"text":"t","functionCall":{"name":"h"}},{"functionCall":null}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"fileData":{"fileUri":1}}]}}]}`,

		`{"candidates":[{"content":{"parts":[{"functionCall":{"id":5,"name":"f"}}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"functionCall":{"id":"call_1","name":"f"}}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"functionResponse":{"id":{},"name":"f"}}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"functionResponse":{"response":"x"}}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"TEXT":"a","Thought":true}]}}]}`,
		`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"f"}}]}},{"content":{"parts":[{"functionCall":{"name":"g"}}]}}]}`,
		`{"candidates":[{"groundingMetadata":[]}]}`,
		`{"candidates":[{"groundingMetadata":{"webSearchQueries":[1]}}]}`,
		`{"candidates":[{"groundingMetadata":{"webSearchQueries":["a","b"],"searchEntryPoint":{}}}]}`,
		`{"candidates":[{"groundingMetadata":{"searchEntryPoint":null}}]}`,
		`{"candidates":[{"groundingMetadata":{"groundingChunks":[{"web":null},{"maps":{}}]}}]}`,
		`{"candidates":[{"groundingMetadata":{"groundingChunks":[1]}}]}`,
		`{"candidates":[{"groundingMetadata":{"groundingChunks":{}}}]}`,
		`{"candidates":[{}],"usageMetadata":[]}`,
		`{"candidates":[{}],"usageMetadata":{"promptTokenCount":"1"}}`,
		`{"candidates":[{}],"usageMetadata":{"promptTokenCount":1.5}}`,
		`{"candidates":[{}],"usageMetadata":{"promptTokensDetails":[{"modality":"IMAGE","tokenCount":"2"}]}}`,
		`{"candidates":[{}],"usageMetadata":{"promptTokensDetails":[null,{"modality":"image","tokenCount":2}],"cacheTokensDetails":{}}}`,
		`{"candidates":[{}],"modelVersion":5}`,
		`{"candidates":[{}],"modelVersion":"gemini-x","MODELVERSION":"gemini-y"}`,
		`{"candidates":[{}],"promptFeedback":"x"}`,
		`{"candidates":[{}],"promptFeedback":{"blockReason":1}}`,
		`{"candidates":[{}],"predictions":[]}`,
		`{"candidates":[{}],"name":"x"}`,
		`{"candidates":[{}],"predictions":"bad"}`,
		`{"candidates":"x","predictions":[{"mimeType":"image/png"}]}`,
		`{"candidates":"x","totalTokens":3}`,
		`{"candidates":null}`,
		`{}`,
		`null`,
		`[]`,
		`{"candidates":[{}]} x`,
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
