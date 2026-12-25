package openairesponses

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/protocol/protocoltest"
)

func TestResponseFactsMatchDecodeOnCorpus(t *testing.T) {
	adapter := NewAdapter()
	corpus := protocoltest.ResponseCorpus("openairesponses")
	if len(corpus) == 0 {
		t.Fatal("empty openairesponses response corpus")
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
		body := protocoltest.OpenAIResponsesResponse(rt)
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

func TestResponseFactsTypeErrorsMatchDecode(t *testing.T) {
	adapter := NewAdapter()
	bodies := []string{
		`{"id":1}`,
		`{"id":"r","ID":"s","model":"m","MODEL":"n"}`,
		`{"id":"r","status":1}`,
		`{"id":"r","object":[]}`,
		`{"id":"r","previous_response_id":5}`,
		`{"id":"r","previous_response_id":"  p  "}`,
		`{"id":"r","previous_response_id":"   "}`,
		`{"id":"r","output":{}}`,
		`{"id":"r","output":[1]}`,
		`{"id":"r","output":[null]}`,

		`{"id":"r","output":[{"type":"message","content":[{"type":"output_text","text":"a","annotations":{}}]}]}`,
		`{"id":"r","output":[{"type":"message","content":[{"type":"output_text","text":"a","annotations":[5]}]}]}`,
		`{"id":"r","output":[{"type":"message","content":[{"type":"output_text","text":"a","annotations":[{"start_index":"1"}]}]}]}`,
		`{"id":"r","output":[{"type":"message","content":[{"type":"output_text","text":"a","annotations":[null,{"type":"url_citation","URL":"https://a.example","start_index":0,"end_index":1}]}]}]}`,
		`{"id":"r","output":[{"content":[{"type":"output_text","text":"![image](data:image/jpeg;base64,/9j/4AAQ)","annotations":[]}]}]}`,
		`{"id":"r","output":[{"content":[{"type":"output_text","text":"a","annotations":[5]}]}]}`,
		`{"id":"r","output":[{"type":"message","content":[{"type":"refusal","annotations":[5]}]}]}`,
		`{"id":"r","output":[{"type":"reasoning","content":[{"type":"output_text","annotations":[5]}]}]}`,
		`{"id":"r","output":[{"type":"custom_tool_call","call_id":"c","name":"apply_patch","input":"patch"}],"status":"completed"}`,
		`{"id":"r","output":[{"type":"custom_tool_call","input":5}]}`,
		`{"id":"r","output":[{"type":"function_call","namespace":[]}]}`,
		`{"id":"r","output":[{"type":"compaction","encrypted_content":"e"}]}`,
		`{"id":"r","output":[{"type":1}]}`,
		`{"id":"r","output":[{"type":"message","content":[{"type":"output_text","text":1}]}]}`,
		`{"id":"r","output":[{"type":"message","content":[null,{"type":"output_text"}]}]}`,
		`{"id":"r","output":[{"type":"message","content":[{"type":"refusal","text":"no"}]}]}`,
		`{"id":"r","output":[{"type":"message","content":"x"}]}`,
		`{"id":"r","output":[{"type":"function_call","arguments":{}}]}`,
		`{"id":"r","output":[{"type":"function_call","arguments":{"command":"ls"}}]}`,
		`{"id":"r","output":[{"type":"function_call","arguments":["a"]}]}`,
		`{"id":"r","output":[{"type":"function_call","arguments":42}]}`,
		`{"id":"r","output":[{"type":"custom_tool_call","input":{"patch":"x"}}]}`,
		`{"id":"r","output":[{"type":"custom_tool_call","input":true}]}`,
		`{"id":"r","output":[{"type":"function_call"}]}`,
		`{"id":"r","output":[{"type":"tool_calls","tool_calls":[null,{"function":{"name":"f"}}]}]}`,
		`{"id":"r","output":[{"type":"tool_calls","tool_calls":[]}]}`,
		`{"id":"r","output":[{"type":"tool_calls","tool_calls":[{"function":"f"}]}]}`,
		`{"id":"r","output":[{"type":"image_generation_call","result":" "}]}`,
		`{"id":"r","output":[{"type":"image_generation_call","result":"aGk=","size":"1024x1024"}]}`,
		`{"id":"r","output":[{"type":"image_generation_call","size":5}]}`,
		`{"id":"r","output":[{"type":"code_interpreter_call","container_id":7}]}`,
		`{"id":"r","output":[{"type":"code_interpreter_call","container_id":"c1"},{"type":"code_interpreter_call","container_id":"c1"}],"tools":[{"type":"code_interpreter","container":{"type":"auto","memory_limit":"4G"}}]}`,
		`{"id":"r","tools":[{"type":"code_interpreter","container":{"memory_limit":4}}],"output":[{"type":"code_interpreter_call","container_id":"c"}]}`,
		`{"id":"r","tools":[{"type":"code_interpreter","container":"cntr"}],"output":[{"type":"code_interpreter_call","container_id":"c"}]}`,
		`{"id":"r","tools":{}}`,
		`{"id":"r","tools":[1]}`,
		`{"id":"r","tools":[{"type":"image_generation","size":1}]}`,
		`{"id":"r","output":[{"type":"web_search_call"},{"type":"file_search_call"},{"Type":"web_search_call"}]}`,
		`{"id":"r","output":[{"type":"reasoning","summary":[]}]}`,
		`{"id":"r","output":[{"type":"reasoning","summary":null}]}`,
		`{"id":"r","output":[{"type":"reasoning","summary":[{"type":"summary_text","text":"s"}]}]}`,
		`{"id":"r","output":[{"type":"reasoning","summary":[null]}]}`,
		`{"id":"r","output":[{"type":"reasoning","summary":"text"}]}`,
		`{"id":"r","output":[{"type":"reasoning","summary":[{"text":5}]}]}`,
		`{"id":"r","output":[{"type":"reasoning","summary":{}}]}`,
		`{"id":"r","output":[{"type":"reasoning","content":[{"type":"reasoning_text","text":""},{"type":"other","text":"x"}]}]}`,
		`{"id":"r","output":[{"type":"reasoning","content":[{"type":"text","text":"x"}]}]}`,
		`{"id":"r","output":[{"type":"reasoning","encrypted_content":"e"}]}`,
		`{"id":"r","output":[{"type":"reasoning","encrypted_content":1}]}`,
		`{"id":"r","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}`,
		`{"id":"r","status":"incomplete","incomplete_details":null,"output":[{"type":"function_call"}]}`,
		`{"id":"r","status":"incomplete","incomplete_details":{"reason":1}}`,
		`{"id":"r","incomplete_details":[]}`,
		`{"id":"r","usage":null}`,
		`{"id":"r","usage":[]}`,
		`{"id":"r","usage":{"input_tokens":1.5}}`,
		`{"id":"r","usage":{"input_tokens_details":{"cached_tokens":"1"}}}`,
		`{"id":"r","usage":{"input_tokens_details":{"cached_tokens":1,"image_tokens":2,"audio_tokens":3},"output_tokens_details":{"reasoning_tokens":4,"audio_tokens":5}}}`,
		`{"id":"r","usage":{"output_tokens_details":"x"}}`,
		`{"id":"r","error":null}`,
		`{"id":"r","error":{"message":"m"}}`,
		`{}`,
		`null`,
		`[]`,
		`{"id":"r"}}`,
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
