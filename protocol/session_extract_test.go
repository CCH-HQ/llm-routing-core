package protocol_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestSession_OpenAIResponsesFieldOwnership(t *testing.T) {
	req, err := openairesponses.NewAdapter().DecodeRequest(
		[]byte(`{"model":"m","input":"hi","prompt_cache_key":"pck-abc","previous_response_id":"resp-prev-9"}`),
		jsonHdr())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Cache.PromptCacheKey != "pck-abc" {
		t.Errorf("[VAL-SESSION] prompt_cache_key -> Cache.PromptCacheKey = %q, want pck-abc", req.Cache.PromptCacheKey)
	}
	if req.Session.PreviousResponseID != "resp-prev-9" {
		t.Errorf("[VAL-SESSION] previous_response_id -> Session.PreviousResponseID = %q, want resp-prev-9", req.Session.PreviousResponseID)
	}
	if req.Session.ID == "resp-prev-9" {
		t.Errorf("[VAL-SESSION] previous_response_id MUST NOT map to Session.ID (KV-cache binding correctness)")
	}
	if req.Session.ID == "pck-abc" {
		t.Errorf("[VAL-SESSION] prompt_cache_key MUST NOT map to Session.ID directly (it is a cache field)")
	}
}

func TestSession_AbsentSessionFieldsDecodeClean(t *testing.T) {
	req, err := openairesponses.NewAdapter().DecodeRequest(
		[]byte(`{"model":"m","input":"hi"}`), jsonHdr())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Session.ID != "" || req.Session.PreviousResponseID != "" || req.Cache.PromptCacheKey != "" {
		t.Errorf("[VAL-SESSION] absent session/cache fields should stay empty, got %+v / cache=%q",
			req.Session, req.Cache.PromptCacheKey)
	}
}

func TestSession_AnthropicNoPhantomSessionID(t *testing.T) {
	req, err := anthropic.NewAdapter().DecodeRequest(
		[]byte(`{"model":"m","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`), jsonHdr())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Session.ID != "" {
		t.Errorf("[VAL-SESSION] anthropic request without a session carrier should leave Session.ID empty, got %q", req.Session.ID)
	}
}
