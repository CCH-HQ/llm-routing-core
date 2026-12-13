package gemini

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeResponseUsageInclusive(t *testing.T) {
	body := []byte(`{
	  "candidates":[{"content":{"role":"model","parts":[
	      {"text":"answer"},
	      {"inlineData":{"mimeType":"image/png","data":"AAAA"}}]},
	    "finishReason":"STOP",
	    "groundingMetadata":{"webSearchQueries":["q1","q2"],
	      "groundingChunks":[{"web":{"uri":"https://example.com"}},{"maps":{"uri":"https://maps.example"}}]}}],
	  "usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":200,"totalTokenCount":1350,
	    "cachedContentTokenCount":600,"thoughtsTokenCount":100,"toolUsePromptTokenCount":50,
	    "promptTokensDetails":[{"modality":"TEXT","tokenCount":700},{"modality":"IMAGE","tokenCount":200},
	                           {"modality":"AUDIO","tokenCount":60},{"modality":"VIDEO","tokenCount":40}],
	    "cacheTokensDetails":[{"modality":"IMAGE","tokenCount":150},{"modality":"AUDIO","tokenCount":30}],
	    "candidatesTokensDetails":[{"modality":"TEXT","tokenCount":80},{"modality":"IMAGE","tokenCount":120}]},
	  "modelVersion":"gemini-3-pro"
	}`)
	resp, err := NewAdapter().DecodeResponse(body, nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	want := canonical.Usage{
		InputTokens: 1050, OutputTokens: 300, TotalTokens: 1350,
		ReasoningTokens: 100, CacheReadTokens: 600,
		ImageInputTokens: 200, InputAudioTokens: 60, VideoInputTokens: 40,
		ImageCacheReadTokens: 150, AudioCacheReadTokens: 30,
		ImageOutputTokens: 120, ImageOutputCount: 1,
		GoogleSearchGroundingCalls: 2, GoogleMapsGroundingCalls: 1,
	}
	if resp.Usage != want {
		t.Fatalf("usage=%+v\nwant %+v", resp.Usage, want)
	}
}

func TestCanonicalUsageFromGeminiGroundingWithoutQueries(t *testing.T) {
	candidates := []geminiCandidate{{GroundingMetadata: &geminiGroundingMetadata{
		GroundingChunks: []geminiGroundingChunk{{Web: []byte(`{"uri":"https://example.com"}`)}},
	}}}
	got := canonicalUsageFromGemini(nil, candidates)
	if got.GoogleSearchGroundingCalls != 1 || got.GoogleMapsGroundingCalls != 0 || got.InputTokens != 0 {
		t.Fatalf("usage=%+v", got)
	}
}

func TestGeminiUsageMetadataRoundTrip(t *testing.T) {
	meta := geminiUsageMetadataFrom(canonical.Usage{
		InputTokens: 500, OutputTokens: 300, ReasoningTokens: 100, CacheReadTokens: 200,
	})
	if meta.PromptTokenCount != 500 || meta.CandidatesTokenCount != 200 ||
		meta.ThoughtsTokenCount != 100 || meta.CachedContentTokenCount != 200 {
		t.Fatalf("meta=%+v", meta)
	}
	back := canonicalUsageFromGemini(meta, nil)
	if back.InputTokens != 500 || back.OutputTokens != 300 || back.ReasoningTokens != 100 || back.CacheReadTokens != 200 {
		t.Fatalf("round trip=%+v", back)
	}
}
