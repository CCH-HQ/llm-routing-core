package openaicompat

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestDecodeRequest_ReasoningEffort_NormalizesAllCanonicalValues(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"none", "none", canonical.EffortNone},
		{"minimal", "minimal", canonical.EffortMinimal},
		{"low", "low", canonical.EffortLow},
		{"medium", "medium", canonical.EffortMedium},
		{"high", "high", canonical.EffortHigh},
		{"xhigh", "xhigh", canonical.EffortXHigh},
		{"upper_high", "HIGH", canonical.EffortHigh},
	}
	a := NewAdapter()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"model":"gpt-5","reasoning_effort":"` + tc.raw + `","messages":[{"role":"user","content":"hi"}]}`)
			req, err := a.DecodeRequest(body, http.Header{})
			if err != nil {
				t.Fatalf("DecodeRequest: %v", err)
			}
			if req.Reasoning == nil {
				t.Fatal("Reasoning is nil")
			}
			if req.Reasoning.Effort != tc.want {
				t.Fatalf("Reasoning.Effort = %q, want %q", req.Reasoning.Effort, tc.want)
			}
		})
	}
}

func TestDecodeRequest_ReasoningEffort_UnknownDropped(t *testing.T) {
	body := []byte(`{"model":"gpt-5","reasoning_effort":"ultra","messages":[{"role":"user","content":"hi"}]}`)
	a := NewAdapter()
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning != nil && req.Reasoning.Effort != "" {
		t.Fatalf("Reasoning.Effort = %q, want empty (unknown dropped)", req.Reasoning.Effort)
	}
}

func TestEncodeRequest_ReasoningEffort_ResolvedToModelEfforts(t *testing.T) {
	gpt5 := []string{"minimal", "low", "medium", "high"}
	gpt51 := []string{"none", "low", "medium", "high"}
	oSeries := []string{"low", "medium", "high"}
	gpt56 := []string{"none", "low", "medium", "high", "xhigh", "max"}
	cases := []struct {
		name    string
		model   string
		efforts []string
		effort  string
		want    string
	}{
		{"gpt-5 none", "gpt-5", gpt5, canonical.EffortNone, "minimal"},
		{"gpt-5 max", "gpt-5", gpt5, canonical.EffortMax, "high"},
		{"gpt-5.1 none", "gpt-5.1", gpt51, canonical.EffortNone, "none"},
		{"gpt-5.1 minimal", "gpt-5.1", gpt51, canonical.EffortMinimal, "none"},
		{"o3 none", "o3", oSeries, canonical.EffortNone, "low"},
		{"o3 minimal", "o3", oSeries, canonical.EffortMinimal, "low"},
		{"o3 xhigh", "o3", oSeries, canonical.EffortXHigh, "high"},
		{"gpt-5.6 max", "gpt-5.6", gpt56, canonical.EffortMax, "max"},
		{"gpt-5.6 minimal", "gpt-5.6", gpt56, canonical.EffortMinimal, "none"},
		{"gpt-5.6 medium", "gpt-5.6", gpt56, canonical.EffortMedium, "medium"},
	}
	a := NewAdapter()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &canonical.Request{
				Model:                 tc.model,
				ModelReasoningEfforts: tc.efforts,
				Reasoning:             &canonical.ReasoningConfig{Effort: tc.effort},
			}
			encoded, err := a.EncodeRequest(req)
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			var raw struct {
				ReasoningEffort *string `json:"reasoning_effort"`
			}
			if err := json.Unmarshal(encoded, &raw); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if raw.ReasoningEffort == nil || *raw.ReasoningEffort != tc.want {
				t.Fatalf("reasoning_effort = %v, want %q; body=%s", raw.ReasoningEffort, tc.want, encoded)
			}
			audited := len(req.FieldAudit) == 1 && req.FieldAudit[0].Kind == canonical.FieldAuditKindReasoningEffortResolved &&
				req.FieldAudit[0].WirePath == "reasoning_effort" && req.FieldAudit[0].Reason == tc.effort+">"+tc.want
			if (tc.effort != tc.want) != audited {
				t.Fatalf("FieldAudit = %+v, want an audit only when the effort changed", req.FieldAudit)
			}
		})
	}
}

func TestEncodeRequest_ReasoningEffort_OriginalLevelsKept(t *testing.T) {
	cases := []string{
		canonical.EffortNone,
		canonical.EffortMinimal,
		canonical.EffortLow,
		canonical.EffortMedium,
		canonical.EffortHigh,
		canonical.EffortXHigh,
		canonical.EffortMax,
	}
	a := NewAdapter()
	for _, eff := range cases {
		t.Run(eff, func(t *testing.T) {
			encoded, err := a.EncodeRequest(&canonical.Request{
				Model:     "gpt-5",
				Reasoning: &canonical.ReasoningConfig{Effort: eff},
			})
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			var raw struct {
				ReasoningEffort *string `json:"reasoning_effort"`
			}
			if err := json.Unmarshal(encoded, &raw); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if raw.ReasoningEffort == nil || *raw.ReasoningEffort != eff {
				t.Fatalf("reasoning_effort = %+v, want %q", raw.ReasoningEffort, eff)
			}
		})
	}
}

func TestEncodeRequest_ReasoningEffort_UnknownDropped(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "gpt-5",
		Reasoning: &canonical.ReasoningConfig{Effort: "ULTRA-BOGUS"},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if strings.Contains(string(encoded), "reasoning_effort") {
		t.Fatalf("encoded = %s, want no reasoning_effort field for unknown value", encoded)
	}
}
