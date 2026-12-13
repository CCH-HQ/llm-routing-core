package jsonfacts

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestProviderScopedSpecsFromProbeRecordsOfficialFields(t *testing.T) {
	probe := map[string]json.RawMessage{
		"service_tier": []byte(`"flex"`),
		"metadata":     []byte(`{"trace":"ok"}`),
	}
	req := &canonical.Request{
		InboundSDKType:       "openai",
		InboundRequestFormat: "OpenAI Compatible",
		InboundEndpointType:  "conversation",
		InboundOperation:     "conversation.chat_completions.create",
	}

	specs := ProviderScopedSpecsFromProbe(probe, map[string]string{
		"service_tier": "provider.openai.service_tier",
	})
	AddProviderScopedFields(req, specs)

	if got := req.ProviderScopedFields["provider.openai.service_tier"]; got != "flex" {
		t.Fatalf("provider scoped service_tier = %#v, want flex", got)
	}
	if len(req.UnknownFields) != 0 {
		t.Fatalf("UnknownFields = %+v, want none", req.UnknownFields)
	}
	if len(req.FieldAudit) != 1 || req.FieldAudit[0].FieldClass != canonical.FieldClassProviderScoped ||
		!req.FieldAudit[0].ProviderScoped || req.FieldAudit[0].MappingName != "provider.openai.service_tier" {
		t.Fatalf("FieldAudit = %+v, want provider-scoped service_tier audit", req.FieldAudit)
	}
}

func TestProviderScopedSpecsFromProbeAtUsesNestedWirePath(t *testing.T) {
	probe := map[string]json.RawMessage{
		"topK": []byte(`12`),
	}
	req := &canonical.Request{
		InboundSDKType:       "google",
		InboundRequestFormat: "Google Gemini",
		InboundEndpointType:  "conversation",
		InboundOperation:     "conversation.gemini_generate_content.create",
	}

	specs := ProviderScopedSpecsFromProbeAt(probe, "$.generationConfig", map[string]string{
		"topK": "provider.google.top_k",
	})
	AddProviderScopedFields(req, specs)

	if got := req.ProviderScopedFields["provider.google.top_k"]; fmt.Sprint(got) != "12" {
		t.Fatalf("provider scoped topK = %#v, want 12", got)
	}
	if len(req.FieldAudit) != 1 || req.FieldAudit[0].WirePath != "$.generationConfig.topK" {
		t.Fatalf("FieldAudit = %+v, want nested generationConfig path", req.FieldAudit)
	}
}
