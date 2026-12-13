package openairesponses

import (
	"testing"
)

func TestCanonicalUsageFromResponseBodyTools(t *testing.T) {
	body := []byte(`{
	  "id":"resp_1","object":"response","status":"completed","model":"gpt-5.5",
	  "tools":[{"type":"code_interpreter","container":{"type":"auto","memory_limit":"4g"}},
	           {"type":"image_generation","size":"1024x1024"}],
	  "output":[
	    {"type":"web_search_call","id":"ws_1","status":"completed"},
	    {"type":"web_search_call","id":"ws_2","status":"completed"},
	    {"type":"file_search_call","id":"fs_1","status":"completed"},
	    {"type":"image_generation_call","id":"ig_1","status":"completed"},
	    {"type":"image_generation_call","id":"ig_2","status":"completed","size":"1536x1024"},
	    {"type":"code_interpreter_call","id":"ci_1","container_id":"cntr_a"},
	    {"type":"code_interpreter_call","id":"ci_2","container_id":"cntr_a"},
	    {"type":"code_interpreter_call","id":"ci_3","container_id":"cntr_b"},
	    {"type":"message","id":"msg_1","role":"assistant","content":[]}
	  ],
	  "usage":{"input_tokens":2000,"output_tokens":500,"total_tokens":2500,
	    "input_tokens_details":{"cached_tokens":1500,"image_tokens":64,"audio_tokens":8},
	    "output_tokens_details":{"reasoning_tokens":200,"audio_tokens":4}}
	}`)
	u, err := canonicalUsageFromResponseBody(body)
	if err != nil {
		t.Fatalf("canonicalUsageFromResponseBody: %v", err)
	}
	if u.InputTokens != 2000 || u.OutputTokens != 500 || u.TotalTokens != 2500 ||
		u.CacheReadTokens != 1500 || u.ReasoningTokens != 200 ||
		u.ImageInputTokens != 64 || u.InputAudioTokens != 8 || u.OutputAudioTokens != 4 {
		t.Fatalf("token usage=%+v", u)
	}
	if u.WebSearchCalls != 2 || u.FileSearchCalls != 1 {
		t.Fatalf("web/file search=%d/%d want 2/1", u.WebSearchCalls, u.FileSearchCalls)
	}
	if u.ImageOutputCount != 2 || u.ImageOutputCount1024px != 1 || u.ImageOutputCount2048px != 1 {
		t.Fatalf("image outputs=%+v", u)
	}
	if u.ContainerSessionMinutes1GB != 0 || u.ContainerSessionMinutes4GB != 0 {
		t.Fatalf("容器由网关跟踪计费,响应 usage 不计容器:%+v", u)
	}
}

func TestCanonicalUsageFromResponseBodyInvalid(t *testing.T) {
	if _, err := canonicalUsageFromResponseBody([]byte(`{`)); err == nil {
		t.Fatal("非法 JSON 必须报错")
	}
}

func TestDecodeResponseUsesBillingView(t *testing.T) {
	body := []byte(`{
	  "id":"resp_2","object":"response","status":"completed","model":"gpt-5.5",
	  "output":[{"type":"web_search_call","id":"ws_1","status":"completed"},
	            {"type":"message","id":"msg_1","role":"assistant","status":"completed",
	             "content":[{"type":"output_text","text":"hi","annotations":[]}]}],
	  "usage":{"input_tokens":100,"output_tokens":20,"total_tokens":120,
	    "input_tokens_details":{"cached_tokens":40},"output_tokens_details":{"reasoning_tokens":5}}
	}`)
	resp, err := NewAdapter().DecodeResponse(body, nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Usage.InputTokens != 100 || resp.Usage.CacheReadTokens != 40 ||
		resp.Usage.ReasoningTokens != 5 || resp.Usage.WebSearchCalls != 1 {
		t.Fatalf("usage=%+v", resp.Usage)
	}
}
