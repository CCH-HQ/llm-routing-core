package protocol

import (
	"net/http"
	"strings"
	"testing"
)

func TestDetectorCatalogPathRemainsAuthoritativeOnBodyConflict(t *testing.T) {
	registry := NewRegistry()
	body := []byte(`{"model":"gpt-5","input":"hello","instructions":"be brief","stream":false}`)

	result, err := registry.DetectRequest(DetectionInput{
		Method:      http.MethodPost,
		Path:        "/v1/messages",
		ContentType: "application/json",
		Body:        body,
	})
	if err == nil {
		t.Fatal("DetectRequest accepted a strong body/path conflict")
	}
	if !result.Conflict {
		t.Fatalf("Conflict = false, want true; result=%+v", result)
	}
	if result.CatalogEndpointID != "anthropic.conversation.anthropic_messages.create" || result.AdapterName != "anthropic" {
		t.Fatalf("catalog identity = %q/%q, want Anthropic Messages create endpoint", result.CatalogEndpointID, result.AdapterName)
	}
	if !hasEvidence(result.Evidence, "body", "strong_json") {
		t.Fatalf("Evidence = %+v, want strong body evidence", result.Evidence)
	}
	if !hasEvidence(result.Evidence, "path", "catalog_path") {
		t.Fatalf("Evidence = %+v, want catalog path evidence", result.Evidence)
	}
	if !strings.Contains(result.Diagnostics[0].Code, "format_path_mismatch") {
		t.Fatalf("Diagnostics = %+v, want format_path_mismatch", result.Diagnostics)
	}

	result, err = registry.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/messages",
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if err != nil {
		t.Fatalf("DetectRequest generic ingress conflict override: %v", err)
	}
	if !result.Conflict || result.CatalogEndpointID != "anthropic.conversation.anthropic_messages.create" || result.AdapterName != "anthropic" {
		t.Fatalf("generic ingress result = %+v, want conflicted catalog-selected Anthropic endpoint", result)
	}
}

func TestDetectorAmbiguousWeakAndNonJSONCases(t *testing.T) {
	registry := NewRegistry()

	result, err := registry.DetectRequest(DetectionInput{
		Method:      http.MethodPost,
		Path:        "/v1/unknown",
		ContentType: "application/json",
		Body:        []byte(`{"model":"gpt-4o","stream":false,"tools":[]}`),
	})
	if err == nil {
		t.Fatal("DetectRequest accepted weak model/stream/tools-only evidence")
	}
	if !result.Unsupported {
		t.Fatalf("result = %+v, want unsupported weak evidence", result)
	}

	result, err = registry.DetectRequest(DetectionInput{
		Method:      http.MethodPost,
		Path:        "/v1/unknown",
		ContentType: "application/json",
		Body:        []byte(`{"messages":[{"role":"user","content":"hi"}]}`),
	})
	if err == nil {
		t.Fatal("DetectRequest accepted messages-only weak evidence")
	}
	if result.Ambiguous || !result.Unsupported {
		t.Fatalf("result = %+v, want unsupported catalog miss", result)
	}
	if len(result.Candidates) != 0 {
		t.Fatalf("Candidates = %+v, want no body-invented candidates", result.Candidates)
	}

	result, err = registry.DetectRequest(DetectionInput{
		Method:      http.MethodPost,
		Path:        "/v1/unknown",
		ContentType: "text/plain",
		Body:        []byte("not-json"),
	})
	if err == nil {
		t.Fatal("DetectRequest accepted non-JSON unsupported body")
	}
	if !result.Unsupported || !hasEvidence(result.Evidence, "content_type", "non_json") {
		t.Fatalf("result = %+v, want non_json unsupported evidence", result)
	}
}

func TestDetectorNonJSONNoBodyMultipartBinaryAndWebSocket(t *testing.T) {
	registry := NewRegistry()
	tests := []struct {
		name        string
		input       DetectionInput
		adapterName string
		endpoint    string
		operation   string
		transport   string
		bodyKind    string
		catalogID   string
	}{
		{
			name: "model list no body",
			input: DetectionInput{
				Method: http.MethodGet,
				Path:   "/v1/models",
			},
			adapterName: "openaicompat",
			endpoint:    "model",
			operation:   "model.list",
			bodyKind:    "none",
			catalogID:   "openai.model.list",
		},
		{
			name: "anthropic model list no body",
			input: DetectionInput{
				Method: http.MethodGet,
				Path:   "/v1/models",
				Headers: http.Header{
					"Anthropic-Version": []string{"2023-06-01"},
				},
			},
			adapterName: "anthropic",
			endpoint:    "model",
			operation:   "model.list",
			bodyKind:    "none",
			catalogID:   "anthropic.model.list",
		},
		{
			name: "file upload multipart",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/files",
				ContentType: "multipart/form-data; boundary=abc",
			},
			adapterName: "openaicompat",
			endpoint:    "file",
			operation:   "file.upload",
			bodyKind:    "multipart",
		},
		{
			name: "file content binary",
			input: DetectionInput{
				Method: http.MethodGet,
				Path:   "/v1/files/file_123/content",
			},
			adapterName: "openaicompat",
			endpoint:    "file",
			operation:   "file.content",
			bodyKind:    "binary",
		},
		{
			name: "gemini realtime websocket",
			input: DetectionInput{
				Method:      http.MethodGet,
				Path:        "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
				ContentType: "websocket",
				Headers: http.Header{
					"Connection": []string{"Upgrade"},
					"Upgrade":    []string{"websocket"},
				},
			},
			adapterName: "google_gemini_live",
			endpoint:    "realtime",
			operation:   "realtime.connect",
			transport:   "websocket",
			bodyKind:    "none",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := registry.DetectRequest(tt.input)
			if err != nil {
				t.Fatalf("DetectRequest: %v; result=%+v", err, result)
			}
			if result.AdapterName != tt.adapterName {
				t.Fatalf("AdapterName = %q, want %q", result.AdapterName, tt.adapterName)
			}
			if result.EndpointType != tt.endpoint {
				t.Fatalf("EndpointType = %q, want %q", result.EndpointType, tt.endpoint)
			}
			if result.OperationID != tt.operation {
				t.Fatalf("OperationID = %q, want %q", result.OperationID, tt.operation)
			}
			if tt.transport != "" && result.Transport != tt.transport {
				t.Fatalf("Transport = %q, want %q", result.Transport, tt.transport)
			}
			if result.BodyKind != tt.bodyKind {
				t.Fatalf("BodyKind = %q, want %q", result.BodyKind, tt.bodyKind)
			}
			if tt.catalogID != "" && result.CatalogEndpointID != tt.catalogID {
				t.Fatalf("CatalogEndpointID = %q, want %q", result.CatalogEndpointID, tt.catalogID)
			}
			if !result.CatalogUsed || !result.PathUsed {
				t.Fatalf("result = %+v, want catalog/path evidence", result)
			}
		})
	}
}

func TestDetectorCatalogFirstNonConversationPreemptsGenericConversationCoercion(t *testing.T) {
	registry := NewRegistry()
	tests := []struct {
		name      string
		input     DetectionInput
		endpoint  string
		operation string
		bodyKind  string
	}{
		{
			name: "embedding input is not openai responses",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/embeddings",
				ContentType: "application/json",
				Body:        []byte(`{"model":"text-embedding-3-large","input":"hello"}`),
			},
			endpoint:  "embedding",
			operation: "embedding.create",
			bodyKind:  "json",
		},
		{
			name: "image generation prompt is not generic chat",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/images/generations",
				ContentType: "application/json",
				Body:        []byte(`{"model":"gpt-image-1","prompt":"draw a red square"}`),
			},
			endpoint:  "image",
			operation: "image.generate",
			bodyKind:  "json",
		},
		{
			name: "moderation input is not openai responses",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/moderations",
				ContentType: "application/json",
				Body:        []byte(`{"model":"omni-moderation-latest","input":"check this"}`),
			},
			endpoint:  "moderation",
			operation: "moderation.create",
			bodyKind:  "json",
		},
		{
			name: "anthropic token count responses input is not openai responses",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/messages/count_tokens",
				ContentType: "application/json",
				Body:        []byte(`{"model":"claude-sonnet-4-5","input":"hello"}`),
			},
			endpoint:  "token_count",
			operation: "token_count.create",
			bodyKind:  "json",
		},
		{
			name: "anthropic token count gemini contents is not generate content",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/messages/count_tokens",
				ContentType: "application/json",
				Body:        []byte(`{"model":"claude-sonnet-4-5","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
			},
			endpoint:  "token_count",
			operation: "token_count.create",
			bodyKind:  "json",
		},
		{
			name: "anthropic token count chat messages is not chat completions",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/messages/count_tokens",
				ContentType: "application/json",
				Body:        []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}],"response_format":{"type":"text"}}`),
			},
			endpoint:  "token_count",
			operation: "token_count.create",
			bodyKind:  "json",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := registry.DetectRequest(tt.input)
			if err != nil {
				t.Fatalf("DetectRequest: %v; result=%+v", err, result)
			}
			if result.EndpointType != tt.endpoint || result.OperationID != tt.operation {
				t.Fatalf("detected endpoint/operation = %s/%s, want %s/%s; result=%+v", result.EndpointType, result.OperationID, tt.endpoint, tt.operation, result)
			}
			if result.BodyKind != tt.bodyKind {
				t.Fatalf("BodyKind = %q, want %q", result.BodyKind, tt.bodyKind)
			}
			if result.Conflict || result.Unsupported || result.Ambiguous {
				t.Fatalf("result flags conflict=%v unsupported=%v ambiguous=%v, want catalog non-conversation match", result.Conflict, result.Unsupported, result.Ambiguous)
			}
			if !result.CatalogUsed || !hasEvidence(result.Evidence, "catalog", "endpoint_operation") {
				t.Fatalf("Evidence = %+v, want catalog endpoint_operation evidence", result.Evidence)
			}
		})
	}
}

func TestDetectorCatalogMismatchPreemptsGenericConversationCoercion(t *testing.T) {
	registry := NewRegistry()
	tests := []struct {
		name               string
		input              DetectionInput
		wantDiagnosticCode string
		wantOperation      string
		wantMessageParts   []string
	}{
		{
			name: "model list POST with responses input JSON",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/models",
				ContentType: "application/json",
				Body:        []byte(`{"model":"gpt-5","input":"hello"}`),
			},
			wantDiagnosticCode: "unsupported.catalog_method_mismatch",
			wantOperation:      "model.list",
			wantMessageParts: []string{
				"catalog_path=/v1/models",
				"request_path=/v1/models",
				"expected_method=GET",
				"actual_method=POST",
				"expected_body_kind=none",
				"actual_body_kind=json",
				"endpoint_type=model",
				"operation_id=model.list",
			},
		},
		{
			name: "model list POST with gemini contents JSON",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/models",
				ContentType: "application/json",
				Body:        []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
			},
			wantDiagnosticCode: "unsupported.catalog_method_mismatch",
			wantOperation:      "model.list",
			wantMessageParts: []string{
				"catalog_path=/v1/models",
				"expected_method=GET",
				"actual_method=POST",
				"actual_body_kind=json",
				"endpoint_type=model",
				"operation_id=model.list",
			},
		},
		{
			name: "model get resource POST with responses input JSON",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/models/gpt-4o",
				ContentType: "application/json",
				Body:        []byte(`{"model":"gpt-5","input":"hello"}`),
			},
			wantDiagnosticCode: "unsupported.catalog_method_mismatch",
			wantOperation:      "model.get",
			wantMessageParts: []string{
				"catalog_path=/v1/models/{model_id}",
				"request_path=/v1/models/gpt-4o",
				"expected_method=GET",
				"actual_method=POST",
				"endpoint_type=model",
				"operation_id=model.get",
			},
		},
		{
			name: "file upload JSON body kind mismatch with responses input",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/files",
				ContentType: "application/json",
				Body:        []byte(`{"model":"gpt-5","input":"hello"}`),
			},
			wantDiagnosticCode: "unsupported.catalog_body_kind_mismatch",
			wantOperation:      "file.upload",
			wantMessageParts: []string{
				"catalog_path=/v1/files",
				"expected_method=POST",
				"actual_method=POST",
				"expected_body_kind=multipart",
				"actual_body_kind=json",
				"endpoint_type=file",
				"operation_id=file.upload",
			},
		},
		{
			name: "realtime catalog path without websocket transport",
			input: DetectionInput{
				Method: http.MethodGet,
				Path:   "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
			},
			wantDiagnosticCode: "unsupported.catalog_transport_mismatch",
			wantOperation:      "realtime.connect",
			wantMessageParts: []string{
				"catalog_path=/ws/google.ai.generativelanguage.{api_version}.GenerativeService.BidiGenerateContent",
				"expected_method=GET",
				"actual_method=GET",
				"expected_transport=websocket",
				"actual_transport=http",
				"endpoint_type=realtime",
				"operation_id=realtime.connect",
			},
		},
		{
			name: "token count GET with JSON body is method mismatch",
			input: DetectionInput{
				Method:      http.MethodGet,
				Path:        "/v1/messages/count_tokens",
				ContentType: "application/json",
				Body:        []byte(`{"model":"claude-sonnet-4-5","input":"hello"}`),
			},
			wantDiagnosticCode: "unsupported.catalog_method_mismatch",
			wantOperation:      "token_count.create",
			wantMessageParts: []string{
				"catalog_path=/v1/messages/count_tokens",
				"request_path=/v1/messages/count_tokens",
				"expected_method=POST",
				"actual_method=GET",
				"expected_body_kind=json",
				"actual_body_kind=json",
				"endpoint_type=token_count",
				"operation_id=token_count.create",
			},
		},
		{
			name: "token count POST no body is body kind mismatch",
			input: DetectionInput{
				Method: http.MethodPost,
				Path:   "/v1/messages/count_tokens",
			},
			wantDiagnosticCode: "unsupported.catalog_body_kind_mismatch",
			wantOperation:      "token_count.create",
			wantMessageParts: []string{
				"catalog_path=/v1/messages/count_tokens",
				"expected_method=POST",
				"actual_method=POST",
				"expected_body_kind=json",
				"actual_body_kind=none",
				"endpoint_type=token_count",
				"operation_id=token_count.create",
			},
		},
		{
			name: "token count POST text body is body kind mismatch",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/messages/count_tokens",
				ContentType: "text/plain",
				Body:        []byte("not json"),
			},
			wantDiagnosticCode: "unsupported.catalog_body_kind_mismatch",
			wantOperation:      "token_count.create",
			wantMessageParts: []string{
				"catalog_path=/v1/messages/count_tokens",
				"expected_method=POST",
				"actual_method=POST",
				"expected_body_kind=json",
				"actual_body_kind=non_json",
				"endpoint_type=token_count",
				"operation_id=token_count.create",
			},
		},
		{
			name: "token count POST malformed JSON is body kind mismatch",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/messages/count_tokens",
				ContentType: "application/json",
				Body:        []byte(`{"model":"claude-sonnet-4-5"`),
			},
			wantDiagnosticCode: "unsupported.catalog_body_kind_mismatch",
			wantOperation:      "token_count.create",
			wantMessageParts: []string{
				"catalog_path=/v1/messages/count_tokens",
				"expected_method=POST",
				"actual_method=POST",
				"expected_body_kind=json",
				"actual_body_kind=non_json",
				"endpoint_type=token_count",
				"operation_id=token_count.create",
			},
		},
		{
			name: "token count POST binary body is body kind mismatch",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/messages/count_tokens",
				ContentType: "application/octet-stream",
				Body:        []byte{0x00, 0x01, 0x02},
			},
			wantDiagnosticCode: "unsupported.catalog_body_kind_mismatch",
			wantOperation:      "token_count.create",
			wantMessageParts: []string{
				"catalog_path=/v1/messages/count_tokens",
				"expected_method=POST",
				"actual_method=POST",
				"expected_body_kind=json",
				"actual_body_kind=binary",
				"endpoint_type=token_count",
				"operation_id=token_count.create",
			},
		},
		{
			name: "token count POST multipart body is body kind mismatch",
			input: DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/messages/count_tokens",
				ContentType: "multipart/form-data; boundary=abc",
			},
			wantDiagnosticCode: "unsupported.catalog_body_kind_mismatch",
			wantOperation:      "token_count.create",
			wantMessageParts: []string{
				"catalog_path=/v1/messages/count_tokens",
				"expected_method=POST",
				"actual_method=POST",
				"expected_body_kind=json",
				"actual_body_kind=multipart",
				"endpoint_type=token_count",
				"operation_id=token_count.create",
			},
		},
		{
			name: "model list GET with websocket upgrade is a transport mismatch",
			input: DetectionInput{
				Method:  http.MethodGet,
				Path:    "/v1/models",
				Headers: http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}},
			},
			wantDiagnosticCode: "unsupported.catalog_transport_mismatch",
			wantOperation:      "model.list",
			wantMessageParts: []string{
				"catalog_path=/v1/models",
				"expected_method=GET",
				"actual_method=GET",
				"expected_transport=http",
				"actual_transport=websocket",
				"endpoint_type=model",
				"operation_id=model.list",
				"candidate_endpoints=anthropic.model.list,google.model.list~v1,openai.model.list",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := registry.DetectRequest(tt.input)
			if err == nil {
				t.Fatalf("DetectRequest accepted catalog mismatch as %s/%s; result=%+v", result.EndpointType, result.OperationID, result)
			}
			if !result.Unsupported || result.Ambiguous || result.Conflict {
				t.Fatalf("result flags unsupported=%v ambiguous=%v conflict=%v, want unsupported catalog mismatch", result.Unsupported, result.Ambiguous, result.Conflict)
			}
			if result.OperationID != "" || result.EndpointType == "conversation" {
				t.Fatalf("result selected endpoint/operation = %s/%s, want no generic conversation selection", result.EndpointType, result.OperationID)
			}
			if hasConversationCandidate(result.Candidates) {
				t.Fatalf("Candidates = %+v, want only catalog path alternatives and no conversation candidates", result.Candidates)
			}
			if !hasCandidateOperation(result.Candidates, tt.wantOperation) {
				t.Fatalf("Candidates = %+v, want operation %q", result.Candidates, tt.wantOperation)
			}
			if !hasDiagnostic(result.Diagnostics, tt.wantDiagnosticCode) {
				t.Fatalf("Diagnostics = %+v, want %s", result.Diagnostics, tt.wantDiagnosticCode)
			}
			diagnostic := diagnosticByCode(result.Diagnostics, tt.wantDiagnosticCode)
			for _, part := range tt.wantMessageParts {
				if !strings.Contains(diagnostic.Message, part) {
					t.Fatalf("diagnostic message %q missing %q", diagnostic.Message, part)
				}
			}
		})
	}
}

func TestDetectorClassifiesHTTPAndWebSocketTransport(t *testing.T) {
	registry := NewRegistry()
	for _, tc := range []struct {
		name, method, contentType string
		headers                   http.Header
		wantTransport, wantBody   string
	}{
		{"bare connection upgrade", http.MethodPost, "application/json", http.Header{"Connection": {"upgrade"}}, "http", "json"},
		{"h2c upgrade", http.MethodPost, "", http.Header{"Connection": {"Upgrade"}, "Upgrade": {"h2c"}}, "http", "json"},
		{"websocket-looking POST", http.MethodPost, "application/json", http.Header{"Connection": {"Upgrade"}, "Upgrade": {"websocket"}}, "http", "json"},
		{"websocket-looking content type", http.MethodPost, "websocket", nil, "http", "json"},
		{"mixed repeated upgrade headers", http.MethodGet, "", http.Header{
			"Connection": {"keep-alive", "other, UpGrAdE"}, "Upgrade": {"h2c", "other, WebSocket"},
		}, "websocket", "none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := DetectionInput{Method: tc.method, Path: "/v1/responses", ContentType: tc.contentType, Headers: tc.headers}
			if tc.method == http.MethodPost {
				input.Body = []byte(`{"model":"gpt-5","input":"hello"}`)
			}
			result, err := registry.DetectRequest(input)
			if err != nil {
				t.Fatalf("DetectRequest: %v, diagnostics=%+v", err, result.Diagnostics)
			}
			if result.Transport != tc.wantTransport || result.BodyKind != tc.wantBody {
				t.Fatalf("transport/body = %s/%s, want %s/%s", result.Transport, result.BodyKind, tc.wantTransport, tc.wantBody)
			}
		})
	}
}

func TestDetectorValidConversationPathsStillSelectConversationOperations(t *testing.T) {
	registry := NewRegistry()
	tests := []struct {
		name      string
		input     DetectionInput
		adapter   string
		operation string
	}{
		{
			name:      "OpenAI Responses",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/responses", ContentType: "application/json", Body: []byte(`{"model":"gpt-5","input":"hello"}`)},
			adapter:   "openairesponses",
			operation: "conversation.responses.create",
		},
		{
			name:      "OpenAI Compatible",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/chat/completions", ContentType: "application/json", Body: []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"response_format":{"type":"text"}}`)},
			adapter:   "openaicompat",
			operation: "conversation.chat_completions.create",
		},
		{
			name:      "Anthropic Messages",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/messages", ContentType: "application/json", Body: []byte(`{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)},
			adapter:   "anthropic",
			operation: "conversation.anthropic_messages.create",
		},
		{
			name:      "Gemini generateContent",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1beta/models/gemini-2.5-pro:generateContent", ContentType: "application/json", Body: []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)},
			adapter:   "gemini",
			operation: "conversation.gemini_generate_content.create",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := registry.DetectRequest(tt.input)
			if err != nil {
				t.Fatalf("DetectRequest: %v; result=%+v", err, result)
			}
			if result.EndpointType != "conversation" || result.OperationID != tt.operation || result.AdapterName != tt.adapter {
				t.Fatalf("result = %+v, want %s/%s", result, tt.adapter, tt.operation)
			}
		})
	}
}

func TestDetectorCatalogCoversRequiredNonConversationFamilies(t *testing.T) {
	registry := NewRegistry()
	tests := []struct {
		name      string
		input     DetectionInput
		endpoint  string
		operation string
		transport string
		bodyKind  string
	}{
		{
			name:      "token count anthropic",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/messages/count_tokens", ContentType: "application/json", Body: []byte(`{"model":"claude-sonnet-4-5","messages":[{"role":"user","content":"hi"}]}`)},
			endpoint:  "token_count",
			operation: "token_count.create",
			bodyKind:  "json",
		},
		{
			name:      "embedding",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/embeddings", ContentType: "application/json", Body: []byte(`{"model":"text-embedding-3-large","input":["hi"]}`)},
			endpoint:  "embedding",
			operation: "embedding.create",
			bodyKind:  "json",
		},
		{
			name:      "image",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/images/generations", ContentType: "application/json", Body: []byte(`{"model":"gpt-image-1","prompt":"hi"}`)},
			endpoint:  "image",
			operation: "image.generate",
			bodyKind:  "json",
		},
		{
			name:      "video",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/videos", ContentType: "application/json", Body: []byte(`{"model":"sora","prompt":"hi"}`)},
			endpoint:  "video",
			operation: "video.generate",
			bodyKind:  "json",
		},
		{
			name:      "audio multipart",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/audio/transcriptions", ContentType: "multipart/form-data; boundary=abc"},
			endpoint:  "audio",
			operation: "audio.transcribe",
			bodyKind:  "multipart",
		},
		{
			name:      "audio translation multipart",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/audio/translations", ContentType: "multipart/form-data; boundary=abc"},
			endpoint:  "audio",
			operation: "audio.translate",
			bodyKind:  "multipart",
		},
		{
			name:      "audio speech binary response",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/audio/speech", ContentType: "application/json", Body: []byte(`{"model":"tts-1","input":"hi","voice":"alloy"}`)},
			endpoint:  "audio",
			operation: "audio.speech",
			bodyKind:  "json",
		},
		{
			name:      "batch get no body",
			input:     DetectionInput{Method: http.MethodGet, Path: "/v1/batches/batch_123"},
			endpoint:  "batch",
			operation: "batch.get",
			bodyKind:  "none",
		},
		{
			name:      "moderation",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/moderations", ContentType: "application/json", Body: []byte(`{"model":"omni-moderation-latest","input":"hi"}`)},
			endpoint:  "moderation",
			operation: "moderation.create",
			bodyKind:  "json",
		},
		{
			name:      "model get no body",
			input:     DetectionInput{Method: http.MethodGet, Path: "/v1/models/gpt-4o"},
			endpoint:  "model",
			operation: "model.get",
			bodyKind:  "none",
		},
		{
			name:      "file delete no body",
			input:     DetectionInput{Method: http.MethodDelete, Path: "/v1/files/file_123"},
			endpoint:  "file",
			operation: "file.delete",
			bodyKind:  "none",
		},
		{
			name:      "cache delete no body",
			input:     DetectionInput{Method: http.MethodDelete, Path: "/v1beta/cachedContents/cache_123"},
			endpoint:  "cache",
			operation: "cache.delete",
			bodyKind:  "none",
		},
		{
			name:      "vector store",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/vector_stores", ContentType: "application/json", Body: []byte(`{"name":"docs"}`)},
			endpoint:  "vector_store",
			operation: "vector_store.create",
			bodyKind:  "json",
		},
		{
			name:      "fine tuning",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/fine_tuning/jobs", ContentType: "application/json", Body: []byte(`{"model":"gpt-4o-mini","training_file":"file_123"}`)},
			endpoint:  "fine_tuning",
			operation: "fine_tuning.job.create",
			bodyKind:  "json",
		},
		{
			name:      "assistant",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/assistants", ContentType: "application/json", Body: []byte(`{"model":"gpt-4o","name":"helper"}`)},
			endpoint:  "assistant",
			operation: "assistant.create",
			bodyKind:  "json",
		},
		{
			name:      "admin",
			input:     DetectionInput{Method: http.MethodGet, Path: "/v1/organization/usage"},
			endpoint:  "admin",
			operation: "admin.usage.list",
			bodyKind:  "none",
		},
		{
			name:      "managed agent",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/agents", RawQuery: "beta=true", ContentType: "application/json", Headers: http.Header{"Anthropic-Version": []string{"2023-06-01"}}, Body: []byte(`{"name":"agent"}`)},
			endpoint:  "managed_agent",
			operation: "managed_agent.create",
			bodyKind:  "json",
		},
		{
			name:      "skill multipart",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/skills", RawQuery: "beta=true", ContentType: "multipart/form-data; boundary=abc", Headers: http.Header{"Anthropic-Version": []string{"2023-06-01"}}},
			endpoint:  "skill",
			operation: "skill.create",
			bodyKind:  "multipart",
		},
		{
			name:      "container",
			input:     DetectionInput{Method: http.MethodPost, Path: "/v1/containers", ContentType: "application/json", Body: []byte(`{"name":"sandbox"}`)},
			endpoint:  "container",
			operation: "container.create",
			bodyKind:  "json",
		},
		{
			name: "realtime websocket",
			input: DetectionInput{
				Method:      http.MethodGet,
				Path:        "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
				ContentType: "websocket",
				Headers: http.Header{
					"Connection": []string{"Upgrade"},
					"Upgrade":    []string{"websocket"},
				},
			},
			endpoint:  "realtime",
			operation: "realtime.connect",
			transport: "websocket",
			bodyKind:  "none",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := registry.DetectRequest(tt.input)
			if err != nil {
				t.Fatalf("DetectRequest: %v; result=%+v", err, result)
			}
			if result.EndpointType != tt.endpoint || result.OperationID != tt.operation {
				t.Fatalf("detected endpoint/operation = %s/%s, want %s/%s; result=%+v", result.EndpointType, result.OperationID, tt.endpoint, tt.operation, result)
			}
			if tt.transport != "" && result.Transport != tt.transport {
				t.Fatalf("Transport = %q, want %q", result.Transport, tt.transport)
			}
			if result.BodyKind != tt.bodyKind {
				t.Fatalf("BodyKind = %q, want %q", result.BodyKind, tt.bodyKind)
			}
			if !result.CatalogUsed || !result.MethodUsed || !result.PathUsed {
				t.Fatalf("result = %+v, want catalog method/path evidence", result)
			}
		})
	}
}

func TestDetectorNoBodyUnsupportedHEADUsesCatalogDiagnostics(t *testing.T) {
	registry := NewRegistry()
	result, err := registry.DetectRequest(DetectionInput{
		Method: http.MethodHead,
		Path:   "/v1/models",
	})
	if err == nil {
		t.Fatal("DetectRequest accepted unsupported HEAD model list")
	}
	if !result.Unsupported || len(result.Candidates) == 0 {
		t.Fatalf("result = %+v, want unsupported catalog candidate diagnostics", result)
	}
	if result.Candidates[0].OperationID != "model.list" {
		t.Fatalf("candidate operation = %q, want model.list", result.Candidates[0].OperationID)
	}
	if !hasDiagnostic(result.Diagnostics, "unsupported.catalog_method_mismatch") {
		t.Fatalf("Diagnostics = %+v, want catalog method mismatch", result.Diagnostics)
	}
}

func TestDetectorSharedPathPrefersSatisfiedRequiredHeaders(t *testing.T) {
	registry := NewRegistry()
	tests := []struct {
		name    string
		headers http.Header
		want    string
	}{
		{name: "no provider header", want: "openai.model.list"},
		{name: "anthropic version header", headers: http.Header{"Anthropic-Version": []string{"2023-06-01"}}, want: "anthropic.model.list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := registry.DetectRequest(DetectionInput{Method: http.MethodGet, Path: "/v1/models", Headers: tt.headers})
			if err != nil {
				t.Fatalf("DetectRequest: %v; result=%+v", err, result)
			}
			if result.CatalogEndpointID != tt.want {
				t.Fatalf("CatalogEndpointID = %q, want %q", result.CatalogEndpointID, tt.want)
			}
			if !result.CatalogUsed || !result.PathUsed || !result.MethodUsed {
				t.Fatalf("result = %+v, want complete catalog path/method evidence", result)
			}
		})
	}
}

func TestDetectorOutputPreservesCompleteRequestFacts(t *testing.T) {
	registry := NewRegistry()
	result, err := registry.DetectRequest(DetectionInput{
		Method:      http.MethodPost,
		Path:        "/v1beta/models/gemini-2.5-pro:streamGenerateContent",
		RawQuery:    "alt=sse",
		ContentType: "application/json",
		Headers:     http.Header{"X-Goog-Api-Client": []string{"genai-go/1"}},
		Body:        []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"thinkingConfig":{"thinkingBudget":0}}}`),
	})
	if err != nil {
		t.Fatalf("DetectRequest: %v", err)
	}
	if result.SDKType != "google" ||
		result.RequestFormatName != "google_gemini" ||
		result.EndpointType != "conversation" ||
		result.CatalogEndpointID != "google.conversation.gemini_generate_content.create" ||
		result.OperationID != "conversation.gemini_generate_content.create" ||
		!result.Stream ||
		result.AdapterName != "gemini" ||
		result.Method != http.MethodPost ||
		result.ContentType != "application/json" ||
		result.ExtractedFacts["request.model.name"] != "gemini-2.5-pro" ||
		!result.BodyUsed ||
		!result.PathUsed ||
		!result.QueryUsed ||
		!result.HeaderUsed ||
		!result.CatalogUsed ||
		!result.ContentTypeUsed {
		t.Fatalf("result did not preserve complete facts: %+v", result)
	}
	if len(result.Candidates) == 0 || len(result.Evidence) == 0 {
		t.Fatalf("result = %+v, want candidate/evidence details", result)
	}
}

func hasEvidence(evidence []DetectionEvidence, source, kind string) bool {
	for _, item := range evidence {
		if item.Source == source && item.Kind == kind {
			return true
		}
	}
	return false
}

func hasDiagnostic(diagnostics []DetectionDiagnostic, code string) bool {
	for _, item := range diagnostics {
		if item.Code == code {
			return true
		}
	}
	return false
}

func diagnosticByCode(diagnostics []DetectionDiagnostic, code string) DetectionDiagnostic {
	for _, item := range diagnostics {
		if item.Code == code {
			return item
		}
	}
	return DetectionDiagnostic{}
}

func hasCandidateOperation(candidates []DetectionCandidate, operation string) bool {
	for _, item := range candidates {
		if item.OperationID == operation {
			return true
		}
	}
	return false
}

func hasConversationCandidate(candidates []DetectionCandidate) bool {
	for _, item := range candidates {
		if item.EndpointType == "conversation" || strings.HasPrefix(item.OperationID, "conversation.") {
			return true
		}
	}
	return false
}
