package reasoningfallback

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol/fallbackcatalog"
)

func TestResolverProfileDrivenBudgetToEffort(t *testing.T) {
	resolver := mustReasoningResolver(t)

	decision, ok := resolver.Resolve(Key{
		TargetSDK:           "openai",
		TargetRequestFormat: "OpenAI Responses",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "conversation.responses.create",
		SourceField:         FieldBudgetTokens,
	}, FieldValue{Int: intPtr(2048)})
	if !ok {
		t.Fatal("Resolve() ok = false, want true")
	}
	if decision.CapabilityID != "reasoning.conversation.responses.create" {
		t.Fatalf("CapabilityID = %q, want reasoning.conversation.responses.create", decision.CapabilityID)
	}
	if decision.FallbackID != "reasoning_fallback.reasoning_budget_tokens.conversation.responses.create" {
		t.Fatalf("FallbackID = %q, want generated budget fallback row", decision.FallbackID)
	}
	if decision.SelectedAction != "budget_to_effort" {
		t.Fatalf("SelectedAction = %q, want budget_to_effort", decision.SelectedAction)
	}
	if decision.TargetField != FieldEffort {
		t.Fatalf("TargetField = %q, want %q", decision.TargetField, FieldEffort)
	}
	if decision.SelectedProfileID != "openai.default" {
		t.Fatalf("SelectedProfileID = %q, want openai.default", decision.SelectedProfileID)
	}
	if decision.TargetValue.String != "medium" {
		t.Fatalf("TargetValue.String = %q, want medium", decision.TargetValue.String)
	}
}

func TestResolverAnthropicEffortNative(t *testing.T) {
	resolver := mustReasoningResolver(t)

	decision, ok := resolver.Resolve(Key{
		TargetSDK:           "anthropic",
		TargetRequestFormat: "Anthropic Messages",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "conversation.anthropic_messages.create",
		SourceField:         FieldEffort,
	}, FieldValue{String: "high"})
	if !ok {
		t.Fatal("Resolve() ok = false, want true")
	}
	if decision.SelectedAction != "exact_native_field" {
		t.Fatalf("SelectedAction = %q, want exact_native_field", decision.SelectedAction)
	}
	if decision.TargetField != FieldEffort {
		t.Fatalf("TargetField = %q, want %q", decision.TargetField, FieldEffort)
	}
	if decision.SelectedProfileID != "anthropic.adaptive_effort" {
		t.Fatalf("SelectedProfileID = %q, want anthropic.adaptive_effort", decision.SelectedProfileID)
	}
	if decision.TargetValue.String != "high" {
		t.Fatalf("TargetValue.String = %q, want high", decision.TargetValue.String)
	}
}

func TestResolverGeminiEffortNative(t *testing.T) {
	resolver := mustReasoningResolver(t)

	decision, ok := resolver.Resolve(Key{
		TargetSDK:           "google",
		TargetRequestFormat: "Google Gemini",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "conversation.gemini_generate_content.create",
		SourceField:         FieldEffort,
	}, FieldValue{String: "high"})
	if !ok {
		t.Fatal("Resolve() ok = false, want true")
	}
	if decision.SelectedAction != "exact_native_field" {
		t.Fatalf("SelectedAction = %q, want exact_native_field", decision.SelectedAction)
	}
	if decision.TargetField != FieldEffort {
		t.Fatalf("TargetField = %q, want %q", decision.TargetField, FieldEffort)
	}
	if decision.SelectedProfileID != "google.default" {
		t.Fatalf("SelectedProfileID = %q, want google.default", decision.SelectedProfileID)
	}
	if decision.TargetValue.String != "high" {
		t.Fatalf("TargetValue.String = %q, want high", decision.TargetValue.String)
	}
}

func TestResolverAnthropicBudgetTokensNative(t *testing.T) {
	resolver := mustReasoningResolver(t)

	decision, ok := resolver.Resolve(Key{
		TargetSDK:           "anthropic",
		TargetRequestFormat: "Anthropic Messages",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "conversation.anthropic_messages.create",
		SourceField:         FieldBudgetTokens,
	}, FieldValue{Int: intPtr(4096)})
	if !ok {
		t.Fatal("Resolve() ok = false, want true")
	}
	if decision.SelectedAction != "exact_native_field" {
		t.Fatalf("SelectedAction = %q, want exact_native_field", decision.SelectedAction)
	}
	if decision.TargetField != FieldBudgetTokens {
		t.Fatalf("TargetField = %q, want %q", decision.TargetField, FieldBudgetTokens)
	}
}

func TestResolverProfileDrivenThinkingLevelToEffort(t *testing.T) {
	resolver := mustReasoningResolver(t)

	decision, ok := resolver.Resolve(Key{
		TargetSDK:           "openai",
		TargetRequestFormat: "OpenAI Responses",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "conversation.responses.create",
		SourceField:         FieldThinkingLevel,
	}, FieldValue{String: "high"})
	if !ok {
		t.Fatal("Resolve() ok = false, want true")
	}
	if decision.SelectedAction != "effort_to_thinking_level" {
		t.Fatalf("SelectedAction = %q, want generated effort_to_thinking_level action", decision.SelectedAction)
	}
	if decision.TargetField != FieldEffort {
		t.Fatalf("TargetField = %q, want %q", decision.TargetField, FieldEffort)
	}
	if decision.SelectedProfileID != "google.default" {
		t.Fatalf("SelectedProfileID = %q, want google.default", decision.SelectedProfileID)
	}
	if decision.TargetValue.String != "high" {
		t.Fatalf("TargetValue.String = %q, want high", decision.TargetValue.String)
	}
}

func TestResolverClampAndDowngradeWarnings(t *testing.T) {
	resolver := mustReasoningResolver(t)

	clamped, ok := resolver.Resolve(Key{
		TargetSDK:           "openai",
		TargetRequestFormat: "OpenAI Responses",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "conversation.responses.create",
		SourceField:         FieldBudgetTokens,
	}, FieldValue{Int: intPtr(999999)})
	if !ok {
		t.Fatal("Resolve(clamp) ok = false, want true")
	}
	if clamped.TargetValue.String != "high" {
		t.Fatalf("clamped target = %q, want high", clamped.TargetValue.String)
	}
	if clamped.WarningReason != WarningBudgetClamped {
		t.Fatalf("clamp warning = %q, want %q", clamped.WarningReason, WarningBudgetClamped)
	}

	downgraded, ok := resolver.Resolve(Key{
		TargetSDK:           "openai",
		TargetRequestFormat: "OpenAI Responses",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "conversation.responses.create",
		SourceField:         FieldThinkingLevel,
	}, FieldValue{String: "ultra"})
	if !ok {
		t.Fatal("Resolve(downgrade) ok = false, want true")
	}
	if downgraded.WarningReason != WarningEffortDowngraded {
		t.Fatalf("downgrade warning = %q, want %q", downgraded.WarningReason, WarningEffortDowngraded)
	}
	if downgraded.TargetField != FieldEffort {
		t.Fatalf("downgrade target field = %q, want %q", downgraded.TargetField, FieldEffort)
	}
}

func TestResolverMissingProfileWarning(t *testing.T) {
	resolver, err := NewResolver(
		[]fallbackcatalog.ReasoningCapability{{
			ID:              "reasoning_fixture",
			SDK:             "openai",
			RequestFormat:   "OpenAI Responses",
			EndpointType:    "conversation",
			OperationID:     "conversation.responses.create",
			ModelProfileKey: "missing.default",
			SupportedFields: []string{FieldEffort},
		}},
		[]fallbackcatalog.ReasoningFallback{{
			ID:                  "fallback_fixture",
			SourceField:         FieldBudgetTokens,
			TargetSDK:           "openai",
			TargetRequestFormat: "OpenAI Responses",
			TargetEndpointType:  "conversation",
			TargetOperationID:   "conversation.responses.create",
			ProfileIDs:          []string{"missing.default"},
			FallbackOrder:       []string{"budget_to_effort", "drop_with_warn"},
			WarningReasons:      []string{WarningMissingProfile, WarningCapabilityGap},
		}},
		nil,
	)
	if err != nil {
		t.Fatalf("NewResolver() error = %v", err)
	}

	decision, ok := resolver.Resolve(Key{
		TargetSDK:           "openai",
		TargetRequestFormat: "OpenAI Responses",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "conversation.responses.create",
		SourceField:         FieldBudgetTokens,
	}, FieldValue{Int: intPtr(2048)})
	if !ok {
		t.Fatal("Resolve() ok = false, want true warning decision")
	}
	if decision.SelectedAction != "drop_with_warn" {
		t.Fatalf("SelectedAction = %q, want drop_with_warn", decision.SelectedAction)
	}
	if decision.WarningReason != WarningMissingProfile {
		t.Fatalf("WarningReason = %q, want %q", decision.WarningReason, WarningMissingProfile)
	}
}

func TestResolverRequiresExactOperationID(t *testing.T) {
	resolver := mustReasoningResolver(t)

	_, ok := resolver.Resolve(Key{
		TargetSDK:           "openai",
		TargetRequestFormat: "OpenAI Responses",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "create",
		SourceField:         FieldBudgetTokens,
	}, FieldValue{Int: intPtr(2048)})
	if ok {
		t.Fatal("Resolve() ok = true for non-catalog operation ID, want false")
	}
}

func mustReasoningResolver(t *testing.T) *Resolver {
	t.Helper()
	cat, err := fallbackcatalog.Reasoning()
	if err != nil {
		t.Fatalf("fallbackcatalog.Reasoning() error = %v", err)
	}
	resolver, err := NewResolver(cat.Capabilities, cat.Fallbacks, cat.Profiles)
	if err != nil {
		t.Fatalf("NewResolver() error = %v", err)
	}
	return resolver
}

func intPtr(v int) *int {
	return &v
}

func boolPtr(v bool) *bool {
	return &v
}

func TestResolverEnabledFalseToEffortNone(t *testing.T) {
	resolver := mustReasoningResolver(t)
	targets := []Key{
		{TargetSDK: "openai", TargetRequestFormat: "OpenAI Responses", TargetEndpointType: "conversation", TargetOperationID: "conversation.responses.create"},
		{TargetSDK: "openai", TargetRequestFormat: "OpenAI Chat Completions", TargetEndpointType: "conversation", TargetOperationID: "conversation.chat_completions.create"},
		{TargetSDK: "google", TargetRequestFormat: "Google Gemini", TargetEndpointType: "conversation", TargetOperationID: "conversation.gemini_generate_content.create"},
	}
	for _, key := range targets {
		key.SourceField = FieldEnabled
		t.Run(key.TargetOperationID, func(t *testing.T) {
			off, ok := resolver.Resolve(key, FieldValue{Bool: boolPtr(false)})
			if !ok {
				t.Fatal("Resolve(enabled=false) ok = false, want true")
			}
			if off.SelectedAction != "enabled_to_effort" || off.TargetField != FieldEffort || off.TargetValue.String != EffortNone {
				t.Fatalf("enabled=false decision = %+v, want enabled_to_effort → %s=%s", off, FieldEffort, EffortNone)
			}
			on, ok := resolver.Resolve(key, FieldValue{Bool: boolPtr(true)})
			if !ok {
				t.Fatal("Resolve(enabled=true) ok = false, want true")
			}
			if on.SelectedAction != "drop_with_warn" {
				t.Fatalf("enabled=true SelectedAction = %q, want drop_with_warn", on.SelectedAction)
			}
		})
	}
}
