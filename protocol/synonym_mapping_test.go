package protocol_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func jsonHdr() http.Header {
	h := http.Header{}
	h.Set("Content-Type", "application/json")
	return h
}

func TestSynonym_MaxTokensConvergence(t *testing.T) {
	const want = 1234
	cases := []struct {
		name    string
		adapter protocol.Adapter
		body    string
	}{
		{"anthropic.max_tokens", anthropic.NewAdapter(),
			`{"model":"m","max_tokens":1234,"messages":[{"role":"user","content":"hi"}]}`},
		{"openaicompat.max_tokens", openaicompat.NewAdapter(),
			`{"model":"m","max_tokens":1234,"messages":[{"role":"user","content":"hi"}]}`},
		{"openaicompat.max_completion_tokens", openaicompat.NewAdapter(),
			`{"model":"m","max_completion_tokens":1234,"messages":[{"role":"user","content":"hi"}]}`},
		{"openairesponses.max_output_tokens", openairesponses.NewAdapter(),
			`{"model":"m","input":"hi","max_output_tokens":1234}`},
		{"gemini.generationConfig.maxOutputTokens", gemini.NewAdapter(),
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":1234}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req, err := c.adapter.DecodeRequest([]byte(c.body), jsonHdr())
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if req.MaxTokens != want {
				t.Errorf("[VAL-TRANSFORM] %s -> canonical MaxTokens = %d, want %d", c.name, req.MaxTokens, want)
			}
		})
	}
}

func TestSynonym_ReasoningBudgetConvergence(t *testing.T) {
	const want = 512
	cases := []struct {
		name    string
		adapter protocol.Adapter
		body    string
	}{
		{"anthropic.thinking.budget_tokens", anthropic.NewAdapter(),
			`{"model":"m","max_tokens":4000,"thinking":{"type":"enabled","budget_tokens":512},"messages":[{"role":"user","content":"hi"}]}`},
		{"gemini.thinkingConfig.thinkingBudget", gemini.NewAdapter(),
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":512}}}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req, err := c.adapter.DecodeRequest([]byte(c.body), jsonHdr())
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if req.Reasoning == nil || req.Reasoning.BudgetTokens == nil {
				t.Fatalf("[VAL-TRANSFORM] %s -> Reasoning.BudgetTokens not set: %+v", c.name, req.Reasoning)
			}
			if *req.Reasoning.BudgetTokens != want {
				t.Errorf("[VAL-TRANSFORM] %s -> BudgetTokens = %d, want %d", c.name, *req.Reasoning.BudgetTokens, want)
			}
		})
	}
}

func TestSynonym_ReasoningEffort(t *testing.T) {
	req, err := openairesponses.NewAdapter().DecodeRequest(
		[]byte(`{"model":"m","input":"hi","reasoning":{"effort":"low"}}`), jsonHdr())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning == nil || req.Reasoning.Effort != "low" {
		t.Errorf("[VAL-TRANSFORM] reasoning.effort -> Reasoning.Effort = %+v, want low", req.Reasoning)
	}
}

func TestSynonym_CrossEncodeMaxTokens(t *testing.T) {
	req, err := anthropic.NewAdapter().DecodeRequest(
		[]byte(`{"model":"m","max_tokens":777,"messages":[{"role":"user","content":"hi"}]}`), jsonHdr())
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	out, err := openaicompat.NewAdapter().EncodeRequest(req)
	if err != nil {
		t.Fatalf("EncodeRequest (openaicompat): %v", err)
	}

	if !strings.Contains(string(out), `"max_tokens":777`) {
		t.Errorf("[VAL-TRANSFORM] cross-encode anthropic->openai-compat lost max_tokens: %s", out)
	}
}
