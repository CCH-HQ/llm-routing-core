package protocol

import (
	"errors"
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/catalog"
)

func TestDetectorRequiresCatalogPathEvenWithStrongBodyEvidence(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "OpenAI Responses body", body: `{"model":"gpt-5","input":"hello"}`},
		{name: "Anthropic Messages body", body: `{"model":"claude-sonnet-4-5","system":"brief","messages":[{"role":"user","content":"hi"}]}`},
		{name: "Gemini body", body: `{"model":"gemini-2.5-pro","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{name: "image body", body: `{"model":"gpt-image-1","prompt":"hi","size":"1024x1024"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := NewRegistry().DetectRequest(DetectionInput{
				Method:                http.MethodPost,
				Path:                  "/v1/not-in-the-catalog",
				ContentType:           "application/json",
				Body:                  []byte(tt.body),
				GenericIngressAllowed: true,
			})
			if !errors.Is(err, errDetectionUnsupported) {
				t.Fatalf("DetectRequest error = %v, want errDetectionUnsupported", err)
			}
			if !result.Unsupported || result.Ambiguous || result.Conflict {
				t.Fatalf("result flags = unsupported:%v ambiguous:%v conflict:%v, want unsupported only", result.Unsupported, result.Ambiguous, result.Conflict)
			}
			if result.CatalogEndpointID != "" || result.SDKType != "" || result.RequestFormatName != "" ||
				result.EndpointType != "" || result.OperationID != "" || result.AdapterName != "" {
				t.Fatalf("unknown path invented routing identity: %+v", result)
			}
			if len(result.Candidates) != 0 {
				t.Fatalf("Candidates = %+v, want no non-catalog candidates", result.Candidates)
			}
			if !result.BodyUsed || !hasEvidence(result.Evidence, "body", "strong_json") {
				t.Fatalf("Evidence = %+v, want body evidence retained for diagnostics", result.Evidence)
			}
		})
	}
}

func assertCatalogDerivedIdentity(t *testing.T, got DetectionCandidate, transport string) {
	t.Helper()
	resolved, ok := catalog.ResolveEndpoint(got.CatalogEndpointID)
	if !ok {
		t.Fatalf("CatalogEndpointID %q does not resolve", got.CatalogEndpointID)
	}
	if resolved.Endpoint.Key != got.CatalogEndpointID ||
		got.SDKType != resolved.Endpoint.Provider ||
		got.RequestFormatName != resolved.RequestFormat() ||
		got.EndpointType != resolved.Endpoint.EndpointType ||
		got.OperationID != resolved.Operation.ID ||
		got.AdapterName != resolved.Adapter ||
		(transport != "" && transport != resolved.Transport) {
		t.Fatalf("identity = %+v transport %q, want catalog-derived %+v", got, transport, resolved)
	}
}

func TestDetectorSuccessfulIdentityComesFromPhysicalCatalogEndpoint(t *testing.T) {
	tests := []struct {
		name                  string
		input                 DetectionInput
		wantCatalogEndpointID string
		wantConflict          bool
		wantStream            bool
	}{
		{
			name: "Anthropic path remains authoritative over conflicting body",
			input: DetectionInput{
				Method:                http.MethodPost,
				Path:                  "/v1/messages",
				ContentType:           "application/json",
				Body:                  []byte(`{"model":"gpt-5","input":"hello","stream":false}`),
				GenericIngressAllowed: true,
			},
			wantCatalogEndpointID: "anthropic.conversation.anthropic_messages.create",
			wantConflict:          true,
		},
		{
			name: "OpenAI Chat streaming request shares the create endpoint",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/chat/completions",
				ContentType: "application/json",
				Body:        []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"stream":true}`),
			},
			wantCatalogEndpointID: "openai.conversation.chat_completions.create",
			wantStream:            true,
		},
		{
			name: "OpenAI Chat non-streaming request",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/chat/completions",
				ContentType: "application/json",
				Body:        []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`),
			},
			wantCatalogEndpointID: "openai.conversation.chat_completions.create",
		},
		{
			name: "Gemini stream generate content path shares the generate content endpoint",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1beta/models/gemini-2.5-pro:streamGenerateContent",
				RawQuery:    "alt=sse",
				ContentType: "application/json",
				Body:        []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
			},
			wantCatalogEndpointID: "google.conversation.gemini_generate_content.create",
			wantStream:            true,
		},
		{
			name: "Gemini generate content endpoint",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1beta/models/gemini-2.5-pro:generateContent",
				ContentType: "application/json",
				Body:        []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
			},
			wantCatalogEndpointID: "google.conversation.gemini_generate_content.create",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := NewRegistry().DetectRequest(tt.input)
			if err != nil {
				t.Fatalf("DetectRequest: %v; result=%+v", err, result)
			}
			if result.CatalogEndpointID != tt.wantCatalogEndpointID {
				t.Fatalf("CatalogEndpointID = %q, want %q", result.CatalogEndpointID, tt.wantCatalogEndpointID)
			}
			if result.Conflict != tt.wantConflict {
				t.Fatalf("Conflict = %v, want %v", result.Conflict, tt.wantConflict)
			}
			if result.Stream != tt.wantStream {
				t.Fatalf("Stream = %v, want %v", result.Stream, tt.wantStream)
			}
			assertCatalogDerivedIdentity(t, DetectionCandidate{
				CatalogEndpointID: result.CatalogEndpointID,
				AdapterName:       result.AdapterName,
				SDKType:           result.SDKType,
				RequestFormatName: result.RequestFormatName,
				EndpointType:      result.EndpointType,
				OperationID:       result.OperationID,
			}, result.Transport)
		})
	}
}

func TestDetectorStreamSelectionSharesCatalogEndpoint(t *testing.T) {
	tests := []struct {
		name                  string
		input                 DetectionInput
		wantCatalogEndpointID string
		wantOperationID       string
		wantStream            bool
		wantPathParams        map[string]string
	}{
		{
			name: "Gemini streamGenerateContent path selects stream",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1beta/models/gemini-2.5-pro:streamGenerateContent",
				RawQuery:    "alt=sse",
				ContentType: "application/json",
				Body:        []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
			},
			wantCatalogEndpointID: "google.conversation.gemini_generate_content.create",
			wantOperationID:       "conversation.gemini_generate_content.create",
			wantStream:            true,
			wantPathParams:        map[string]string{"model": "gemini-2.5-pro"},
		},
		{
			name: "Gemini generateContent path is non-stream",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1beta/models/gemini-2.5-pro:generateContent",
				ContentType: "application/json",
				Body:        []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
			},
			wantCatalogEndpointID: "google.conversation.gemini_generate_content.create",
			wantOperationID:       "conversation.gemini_generate_content.create",
			wantPathParams:        map[string]string{"model": "gemini-2.5-pro"},
		},
		{
			name: "Anthropic Messages body stream true selects stream",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/messages",
				ContentType: "application/json",
				Headers:     http.Header{"Anthropic-Version": []string{"2023-06-01"}},
				Body:        []byte(`{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}],"stream":true}`),
			},
			wantCatalogEndpointID: "anthropic.conversation.anthropic_messages.create",
			wantOperationID:       "conversation.anthropic_messages.create",
			wantStream:            true,
		},
		{
			name: "Anthropic Messages body without stream is non-stream",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/messages",
				ContentType: "application/json",
				Headers:     http.Header{"Anthropic-Version": []string{"2023-06-01"}},
				Body:        []byte(`{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`),
			},
			wantCatalogEndpointID: "anthropic.conversation.anthropic_messages.create",
			wantOperationID:       "conversation.anthropic_messages.create",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := NewRegistry().DetectRequest(tt.input)
			if err != nil {
				t.Fatalf("DetectRequest: %v; result=%+v", err, result)
			}
			if result.CatalogEndpointID != tt.wantCatalogEndpointID {
				t.Fatalf("CatalogEndpointID = %q, want %q; result=%+v", result.CatalogEndpointID, tt.wantCatalogEndpointID, result)
			}
			if result.OperationID != tt.wantOperationID {
				t.Fatalf("OperationID = %q, want %q", result.OperationID, tt.wantOperationID)
			}
			if result.Stream != tt.wantStream {
				t.Fatalf("Stream = %v, want %v", result.Stream, tt.wantStream)
			}
			if result.Unsupported || result.Ambiguous {
				t.Fatalf("result flags = unsupported:%v ambiguous:%v, want a supported unambiguous match", result.Unsupported, result.Ambiguous)
			}
			for key, want := range tt.wantPathParams {
				if got := result.PathParams[key]; got != want {
					t.Fatalf("PathParams[%q] = %q, want %q", key, got, want)
				}
			}
			resolved, ok := catalog.ResolveEndpoint(result.CatalogEndpointID)
			if !ok {
				t.Fatalf("CatalogEndpointID %q does not resolve", result.CatalogEndpointID)
			}
			if !resolved.SupportsStream {
				t.Fatalf("resolved endpoint %q SupportsStream = false, want true for an endpoint that serves stream requests", result.CatalogEndpointID)
			}
		})
	}
}

func TestDetectorMismatchCandidatesArePhysicalCatalogEndpoints(t *testing.T) {
	result, err := NewRegistry().DetectRequest(DetectionInput{
		Method:      http.MethodPost,
		Path:        "/v1/models",
		ContentType: "application/json",
		Body:        []byte(`{"model":"gpt-5","input":"hello"}`),
	})
	if !errors.Is(err, errDetectionUnsupported) {
		t.Fatalf("DetectRequest error = %v, want errDetectionUnsupported", err)
	}
	if len(result.Candidates) == 0 {
		t.Fatal("Candidates is empty, want catalog path alternatives")
	}
	for _, candidate := range result.Candidates {
		assertCatalogDerivedIdentity(t, candidate, "")
	}
}
