package openairesponses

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
		{"max", "max", canonical.EffortMax},
		{"upper_case_high", "HIGH", canonical.EffortHigh},
	}
	a := NewAdapter()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"model":"o4-mini","reasoning":{"effort":"` + tc.raw + `"},"input":[]}`)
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

func TestDecodeRequest_ReasoningEffort_UnknownValueDropped(t *testing.T) {
	body := []byte(`{"model":"o4-mini","reasoning":{"effort":"ultra"},"input":[]}`)
	a := NewAdapter()
	req, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Reasoning == nil {
		t.Fatal("Reasoning is nil")
	}
	if req.Reasoning.Effort != "" {
		t.Fatalf("Reasoning.Effort = %q, want empty (unknown value dropped)", req.Reasoning.Effort)
	}
}

func TestEncodeRequest_ReasoningEffort_ResolvedToModelEfforts(t *testing.T) {
	gpt5 := []string{"minimal", "low", "medium", "high"}
	oSeries := []string{"low", "medium", "high"}
	gpt6Astra := []string{"low", "medium", "high", "xhigh", "max"}
	cases := []struct {
		name    string
		model   string
		efforts []string
		effort  string
		want    string
	}{
		{"gpt-5 none", "gpt-5", gpt5, canonical.EffortNone, "minimal"},
		{"gpt-5 xhigh", "gpt-5", gpt5, canonical.EffortXHigh, "high"},
		{"o4-mini none", "o4-mini", oSeries, canonical.EffortNone, "low"},
		{"o4-mini max", "o4-mini", oSeries, canonical.EffortMax, "high"},
		{"gpt-6-astra none", "gpt-6-astra", gpt6Astra, canonical.EffortNone, "low"},
		{"gpt-6-astra max", "gpt-6-astra", gpt6Astra, canonical.EffortMax, "max"},
		{"gpt-5.4-pro low", "gpt-5.4-pro", []string{"medium", "high", "xhigh"}, canonical.EffortLow, "medium"},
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
				Reasoning *struct {
					Effort string `json:"effort"`
				} `json:"reasoning"`
			}
			if err := json.Unmarshal(encoded, &raw); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if raw.Reasoning == nil || raw.Reasoning.Effort != tc.want {
				t.Fatalf("reasoning.effort = %+v, want %q; body=%s", raw.Reasoning, tc.want, encoded)
			}
			audited := len(req.FieldAudit) == 1 && req.FieldAudit[0].Kind == canonical.FieldAuditKindReasoningEffortResolved &&
				req.FieldAudit[0].WirePath == "reasoning.effort" && req.FieldAudit[0].Reason == tc.effort+">"+tc.want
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
				Model:     "o4-mini",
				Reasoning: &canonical.ReasoningConfig{Effort: eff},
			})
			if err != nil {
				t.Fatalf("EncodeRequest: %v", err)
			}
			var raw struct {
				Reasoning *struct {
					Effort string `json:"effort"`
				} `json:"reasoning"`
			}
			if err := json.Unmarshal(encoded, &raw); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if raw.Reasoning == nil || raw.Reasoning.Effort != eff {
				t.Fatalf("reasoning.effort = %+v, want %q", raw.Reasoning, eff)
			}
		})
	}
}

func TestEncodeRequest_ReasoningEffort_UnknownDropped(t *testing.T) {
	a := NewAdapter()
	encoded, err := a.EncodeRequest(&canonical.Request{
		Model:     "o4-mini",
		Reasoning: &canonical.ReasoningConfig{Effort: "ULTRA-BOGUS"},
	})
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if strings.Contains(string(encoded), "\"effort\"") {
		t.Fatalf("encoded = %s, want no effort field for unknown value", encoded)
	}
}
