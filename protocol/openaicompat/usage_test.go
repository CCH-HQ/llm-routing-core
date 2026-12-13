package openaicompat

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeResponseUsageInclusive(t *testing.T) {
	body := []byte(`{
	  "id":"chatcmpl-1","model":"gpt-5.5-search",
	  "choices":[{"index":0,"message":{"role":"assistant","content":"answer",
	    "annotations":[{"type":"url_citation","url_citation":{"url":"https://example.com"}},
	                   {"type":"url_citation","url_citation":{"url":"https://example.org"}}]},
	    "finish_reason":"stop"}],
	  "usage":{"prompt_tokens":1200,"completion_tokens":300,"total_tokens":1500,
	    "prompt_tokens_details":{"cached_tokens":800,"audio_tokens":20,"image_tokens":100},
	    "completion_tokens_details":{"reasoning_tokens":120,"audio_tokens":30}}
	}`)
	resp, err := NewAdapter().DecodeResponse(body, nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	want := canonical.Usage{
		InputTokens: 1200, OutputTokens: 300, TotalTokens: 1500,
		CacheReadTokens: 800, ReasoningTokens: 120,
		InputAudioTokens: 20, OutputAudioTokens: 30, ImageInputTokens: 100,
		WebSearchCalls: 1,
	}
	if resp.Usage != want {
		t.Fatalf("usage=%+v\nwant %+v", resp.Usage, want)
	}
}

func TestCanonicalUsageFromOAINil(t *testing.T) {
	if got := canonicalUsageFromOAI(nil); !got.IsZero() {
		t.Fatalf("nil usage=%+v want zero", got)
	}
	if got := webSearchCallsFromAnnotations([]oaiAnnotation{{Type: "file_citation"}}); got != 0 {
		t.Fatalf("file_citation 不是 web search,得 %d", got)
	}
}

func TestDecodeImagesResponseUsage(t *testing.T) {
	body := []byte(`{
	  "created":1,"size":"1536x1024","data":[{"b64_json":"AAAA"},{"b64_json":"BBBB"}],
	  "usage":{"input_tokens":50,"output_tokens":4000,"total_tokens":4050,
	    "input_tokens_details":{"text_tokens":40,"image_tokens":10}}
	}`)
	resp, err := NewAdapter().DecodeOperationResponse("image.generate", body, nil)
	if err != nil {
		t.Fatalf("DecodeOperationResponse: %v", err)
	}
	u := resp.Usage
	if u.InputTokens != 50 || u.OutputTokens != 4000 || u.ImageOutputTokens != 4000 ||
		u.ImageInputTokens != 10 || u.ImageOutputCount != 2 || u.ImageOutputCount2048px != 2 ||
		u.ImageOutputMegapixelMillis != 2*1573 {
		t.Fatalf("images usage=%+v", u)
	}
}
