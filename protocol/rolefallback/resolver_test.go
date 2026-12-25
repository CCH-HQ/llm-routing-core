package rolefallback

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/fallbackcatalog"
)

func TestResolverCatalogDrivenEndpointSpecificLookup(t *testing.T) {
	resolver := mustTestResolver(t)

	decision, ok := resolver.Resolve(Key{
		TargetSDK:           "google",
		TargetRequestFormat: "Google Gemini",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "conversation.gemini_generate_content.create",
		SourceRole:          "assistant",
	})
	if !ok {
		t.Fatal("Resolve() ok = false, want true")
	}
	if decision.CapabilityID != "google_create" {
		t.Fatalf("CapabilityID = %q, want google_create", decision.CapabilityID)
	}
	if decision.FallbackID != "role_fallback.assistant.conversation.gemini_generate_content.create" {
		t.Fatalf("FallbackID = %q, want Gemini assistant fallback row", decision.FallbackID)
	}
	if decision.SelectedAction != "model_role" {
		t.Fatalf("SelectedAction = %q, want model_role", decision.SelectedAction)
	}
	if decision.SelectedCarrier != "contents[].role=model" {
		t.Fatalf("SelectedCarrier = %q, want Gemini model carrier", decision.SelectedCarrier)
	}
	if decision.WarningReason != "role_fallback.assistant_demoted" {
		t.Fatalf("WarningReason = %q, want role_fallback.assistant_demoted", decision.WarningReason)
	}
}

func TestResolverRequiresExactOperationID(t *testing.T) {
	resolver := mustTestResolver(t)

	_, ok := resolver.Resolve(Key{
		TargetSDK:           "google",
		TargetRequestFormat: "Google Gemini",
		TargetEndpointType:  "conversation",
		TargetOperationID:   "generate",
		SourceRole:          "assistant",
	})
	if ok {
		t.Fatal("Resolve() ok = true for non-catalog operation ID, want false")
	}
}

func TestResolveRuntimeTargetMapsAdapterToCatalogKey(t *testing.T) {
	tests := []struct {
		name         string
		adapterName  string
		wantSDK      string
		wantFormat   string
		wantOpID     string
		wantCarrier  string
		wantFallback string
	}{
		{
			name:         "OpenAI Responses",
			adapterName:  "openairesponses",
			wantSDK:      "openai",
			wantFormat:   "OpenAI Responses",
			wantOpID:     "conversation.responses.create",
			wantCarrier:  "instructions",
			wantFallback: "role_fallback.system_instruction.conversation.responses.create",
		},
		{
			name:         "OpenAI compatible chat completions",
			adapterName:  "openaicompat",
			wantSDK:      "openai",
			wantFormat:   "OpenAI Compatible",
			wantOpID:     "conversation.chat_completions.create",
			wantCarrier:  "messages[].role=system",
			wantFallback: "role_fallback.system_instruction.conversation.chat_completions.create",
		},
		{
			name:         "Anthropic Messages",
			adapterName:  "anthropic",
			wantSDK:      "anthropic",
			wantFormat:   "Anthropic Messages",
			wantOpID:     "conversation.anthropic_messages.create",
			wantCarrier:  "top_level.system",
			wantFallback: "role_fallback.system_instruction.conversation.anthropic_messages.create",
		},
		{
			name:         "Gemini generateContent",
			adapterName:  "gemini",
			wantSDK:      "google",
			wantFormat:   "Google Gemini",
			wantOpID:     "conversation.gemini_generate_content.create",
			wantCarrier:  "systemInstruction",
			wantFallback: "role_fallback.system_instruction.conversation.gemini_generate_content.create",
		},
	}

	resolver := mustTestResolver(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, err := ResolveRuntimeTarget(RuntimeTargetInput{
				AdapterName:   tt.adapterName,
				EndpointType:  "conversation",
				OperationName: "generate",
			})
			if err != nil {
				t.Fatalf("ResolveRuntimeTarget() error = %v", err)
			}
			if target.SDK != tt.wantSDK || target.RequestFormat != tt.wantFormat || target.OperationID != tt.wantOpID {
				t.Fatalf("target = %#v, want sdk=%q format=%q op=%q", target, tt.wantSDK, tt.wantFormat, tt.wantOpID)
			}

			decision, ok := resolver.Resolve(Key{
				TargetSDK:           target.SDK,
				TargetRequestFormat: target.RequestFormat,
				TargetEndpointType:  target.EndpointType,
				TargetOperationID:   target.OperationID,
				SourceRole:          RoleSystemInstruction,
			})
			if !ok {
				t.Fatalf("Resolve() ok = false for target %#v", target)
			}
			if decision.FallbackID != tt.wantFallback {
				t.Fatalf("FallbackID = %q, want %q", decision.FallbackID, tt.wantFallback)
			}
			if decision.SelectedCarrier != tt.wantCarrier {
				t.Fatalf("SelectedCarrier = %q, want %q", decision.SelectedCarrier, tt.wantCarrier)
			}
		})
	}
}

func TestResolveRuntimeTargetRuntimeOperationIDsMapToCreateOperation(t *testing.T) {
	tests := []struct {
		adapterName         string
		outboundOperationID string
		wantOpID            string
	}{
		{adapterName: "openairesponses", outboundOperationID: "generate", wantOpID: "conversation.responses.create"},
		{adapterName: "openairesponses", outboundOperationID: "stream", wantOpID: "conversation.responses.create"},
		{adapterName: "openaicompat", outboundOperationID: "create", wantOpID: "conversation.chat_completions.create"},
		{adapterName: "openaicompat", outboundOperationID: "stream", wantOpID: "conversation.chat_completions.create"},
		{adapterName: "anthropic", outboundOperationID: "op-123", wantOpID: "conversation.anthropic_messages.create"},
		{adapterName: "anthropic", outboundOperationID: "stream", wantOpID: "conversation.anthropic_messages.create"},
		{adapterName: "gemini", outboundOperationID: "generate", wantOpID: "conversation.gemini_generate_content.create"},
		{adapterName: "gemini", outboundOperationID: "stream", wantOpID: "conversation.gemini_generate_content.create"},
	}
	for _, tt := range tests {
		t.Run(tt.adapterName+"/"+tt.outboundOperationID, func(t *testing.T) {
			target, err := ResolveRuntimeTarget(RuntimeTargetInput{
				AdapterName:         tt.adapterName,
				EndpointType:        "conversation",
				OutboundOperationID: tt.outboundOperationID,
			})
			if err != nil {
				t.Fatalf("ResolveRuntimeTarget() error = %v", err)
			}
			if target.OperationID != tt.wantOpID {
				t.Fatalf("OperationID = %q, want %q", target.OperationID, tt.wantOpID)
			}
			if _, ok := catalog.Operation(target.OperationID); !ok {
				t.Fatalf("OperationID %q missing from the endpoint catalog", target.OperationID)
			}
		})
	}
}

func TestResolverOpenAIResponsesNativeSystemAndDeveloperRoles(t *testing.T) {
	resolver := mustTestResolver(t)

	for _, tc := range []struct {
		sourceRole   string
		wantFallback string
		wantAction   string
		wantCarrier  string
	}{
		{
			sourceRole:   RoleSystemInstruction,
			wantFallback: "role_fallback.system_instruction.conversation.responses.create",
			wantAction:   "native_instruction_carrier",
			wantCarrier:  "instructions",
		},
		{
			sourceRole:   "developer",
			wantFallback: "role_fallback.developer.conversation.responses.create",
			wantAction:   "developer_role",
			wantCarrier:  "input[].role=developer",
		},
		{
			sourceRole:   "system",
			wantFallback: "role_fallback.system.conversation.responses.create",
			wantAction:   "native_role",
			wantCarrier:  "input[].role=system",
		},
	} {
		t.Run(tc.sourceRole, func(t *testing.T) {
			decision, ok := resolver.Resolve(Key{
				TargetSDK:           "openai",
				TargetRequestFormat: "OpenAI Responses",
				TargetEndpointType:  "conversation",
				TargetOperationID:   "conversation.responses.create",
				SourceRole:          tc.sourceRole,
			})
			if !ok {
				t.Fatalf("Resolve(%q) ok = false, want true", tc.sourceRole)
			}
			if decision.FallbackID != tc.wantFallback {
				t.Fatalf("FallbackID = %q, want %q", decision.FallbackID, tc.wantFallback)
			}
			if decision.SelectedAction != tc.wantAction {
				t.Fatalf("SelectedAction = %q, want %q", decision.SelectedAction, tc.wantAction)
			}
			if decision.SelectedCarrier != tc.wantCarrier {
				t.Fatalf("SelectedCarrier = %q, want %q", decision.SelectedCarrier, tc.wantCarrier)
			}
		})
	}
}

func mustTestResolver(t *testing.T) *Resolver {
	t.Helper()
	cat, err := fallbackcatalog.Roles()
	if err != nil {
		t.Fatalf("fallbackcatalog.Roles() error = %v", err)
	}
	resolver, err := NewResolver(cat.Capabilities, cat.Fallbacks)
	if err != nil {
		t.Fatalf("NewResolver() error = %v", err)
	}
	return resolver
}
