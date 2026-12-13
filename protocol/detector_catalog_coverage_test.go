package protocol

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func catalogSampleRequest(t *testing.T, ep *catgen.Endpoint) DetectionInput {
	t.Helper()
	values := map[string]string{}
	for _, seg := range ep.Template.Segments {
		switch seg.Kind {
		case catgen.PathSegmentKindSimple:
			values[seg.Var] = "sample-" + strings.ReplaceAll(seg.Var, "_", "-")
		case catgen.PathSegmentKindResource:
			parts := make([]string, len(seg.Resource))
			for i, part := range seg.Resource {
				parts[i] = part
				if part == "*" {
					parts[i] = "sample"
				}
			}
			values[seg.Var] = strings.Join(parts, "/")
		}
	}
	samplePath, query, err := catalog.RenderPath(&ep.Template, values)
	if err != nil {
		t.Fatalf("%s: render sample path: %v", ep.Key, err)
	}
	headers := http.Header{}
	for _, name := range requiredHeaderNames(ep) {
		headers.Set(name, "sample")
	}
	input := DetectionInput{Method: string(ep.Method), Path: samplePath, RawQuery: query}
	switch ep.RequestBodyKind {
	case catgen.EndpointRequestBodyKindJSON, catgen.EndpointRequestBodyKindJSONOrMultipart:
		input.ContentType = "application/json"
		input.Body = []byte(`{"model":"sample-model"}`)
	case catgen.EndpointRequestBodyKindMultipart:
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		if err := writer.WriteField("model", "sample-model"); err != nil {
			t.Fatalf("multipart field: %v", err)
		}
		if err := writer.Close(); err != nil {
			t.Fatalf("multipart close: %v", err)
		}
		input.ContentType = writer.FormDataContentType()
		input.Body = body.Bytes()
	case catgen.EndpointRequestBodyKindBinary:
		input.ContentType = "application/octet-stream"
		input.Body = []byte{0x00, 0x01}
	}
	if isWebSocketEndpoint(ep) {
		headers.Set("Upgrade", "websocket")
		headers.Set("Connection", "Upgrade")
	}
	input.Headers = headers
	return input
}

func TestDetectorUnsupportedDiagnosticsNameTheRejection(t *testing.T) {
	tests := []struct {
		name        string
		input       DetectionInput
		wantCode    string
		wantAllowed []string
	}{
		{
			name:     "sub2api billing probe is not an LLM API",
			input:    DetectionInput{Method: http.MethodGet, Path: "/v1/sub2api/billing"},
			wantCode: DiagnosticCatalogPathNotFound,
		},
		{

			name:     "codex standalone search answers only POST",
			input:    DetectionInput{Method: http.MethodGet, Path: "/v1/alpha/search"},
			wantCode: DiagnosticCatalogPathNotFound,
		},
		{
			name:        "GET on a POST-only endpoint",
			input:       DetectionInput{Method: http.MethodGet, Path: "/v1/embeddings"},
			wantCode:    DiagnosticCatalogMethodMismatch,
			wantAllowed: []string{http.MethodPost},
		},
		{

			name:     "unparseable body on a path whose POST endpoint exists",
			input:    DetectionInput{Method: http.MethodPost, Path: "/v1/chat/completions", ContentType: "application/json", Body: []byte(`{"model":`)},
			wantCode: DiagnosticCatalogBodyKindMismatch,
		},
		{
			name:        "HEAD probe of the models list",
			input:       DetectionInput{Method: http.MethodHead, Path: "/v1/models"},
			wantCode:    DiagnosticCatalogMethodMismatch,
			wantAllowed: []string{http.MethodGet},
		},
		{
			name: "declared request format has no endpoint at the path",
			input: DetectionInput{
				Method: http.MethodPost, Path: "/v1/decisions", ContentType: "application/json",
				Headers: http.Header{http.CanonicalHeaderKey(catalog.RequestFormatHeader): {"typesafe"}},
				Body:    []byte(`{"model":"gpt-6-luna","input":"hi","questions":{"q":{"type":"boolean"}}}`),
			},
			wantCode: DiagnosticCatalogRequestFormatNotServed,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := NewRegistry().DetectRequest(tt.input)
			if err == nil {
				t.Fatalf("DetectRequest succeeded with %s, want rejection", result.CatalogEndpointID)
			}
			diagnostic, ok := result.UnsupportedDiagnostic()
			if !ok {
				t.Fatalf("UnsupportedDiagnostic missing: %+v", result.Diagnostics)
			}
			if diagnostic.Code != tt.wantCode {
				t.Fatalf("diagnostic code = %q, want %q (%s)", diagnostic.Code, tt.wantCode, diagnostic.Message)
			}
			if strings.Join(result.AllowedMethods, ",") != strings.Join(tt.wantAllowed, ",") {
				t.Fatalf("AllowedMethods = %v, want %v", result.AllowedMethods, tt.wantAllowed)
			}
		})
	}
}

func TestDetectorAcceptsJSONObjectBodyWithMislabeledContentType(t *testing.T) {
	for _, contentType := range []string{"application/x-www-form-urlencoded", "text/plain", "application/octet-stream"} {
		t.Run(contentType, func(t *testing.T) {
			result, err := NewRegistry().DetectRequest(DetectionInput{
				Method:      http.MethodPost,
				Path:        "/v1/chat/completions",
				ContentType: contentType,
				Body:        []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`),
			})
			if err != nil {
				t.Fatalf("DetectRequest: %v diagnostics=%+v", err, result.Diagnostics)
			}
			if result.CatalogEndpointID != "openai.conversation.chat_completions.create" {
				t.Fatalf("CatalogEndpointID = %q", result.CatalogEndpointID)
			}
			if !hasEvidence(result.Evidence, "content_type", "json_body_mislabeled") {
				t.Fatalf("Evidence = %+v, want json_body_mislabeled", result.Evidence)
			}
		})
	}
	result, err := NewRegistry().DetectRequest(DetectionInput{
		Method:      http.MethodPost,
		Path:        "/v1/chat/completions",
		ContentType: "text/plain",
		Body:        []byte(`model=gpt-4o`),
	})
	if err == nil {
		t.Fatalf("non-JSON body detected as %s, want rejection", result.CatalogEndpointID)
	}
}

func TestDetectorRecognizesCodexStandaloneSearch(t *testing.T) {
	body := []byte(`{"id":"01a056a2-424f-7622-8147-e1864b8e7fa0","model":"gpt-5.6","reasoning":null,` +
		`"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"Search the web"}]}],` +
		`"commands":{"search_query":[{"q":"cchp","recency":7,"domains":["github.com"]}],"response_length":"short"},` +
		`"settings":{"search_context_size":"low"},"max_output_tokens":2500}`)
	result, err := NewRegistry().DetectRequest(DetectionInput{
		Method: http.MethodPost, Path: "/v1/alpha/search", ContentType: "application/json", Body: body,
	})
	if err != nil {
		t.Fatalf("DetectRequest: %v diagnostics=%+v", err, result.Diagnostics)
	}
	if result.CatalogEndpointID != "openai.web_search.alpha_search" || result.OperationID != "web_search.alpha_search" ||
		result.RequestFormatName != "openai_responses" || result.EndpointType != "web_search" || result.AdapterName != "openairesponses" {
		t.Fatalf("detected %+v, want the Codex standalone search endpoint in the OpenAI Responses family", result)
	}
	if got := result.ExtractedFacts["request.model.name"]; got != "gpt-5.6" {
		t.Fatalf("extracted model = %q, want gpt-5.6", got)
	}
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
		rejected, err := NewRegistry().DetectRequest(DetectionInput{Method: method, Path: "/v1/alpha/search"})
		if err == nil {
			t.Fatalf("%s detected as %s, want 404", method, rejected.CatalogEndpointID)
		}
		if diagnostic, ok := rejected.UnsupportedDiagnostic(); !ok || diagnostic.Code != DiagnosticCatalogPathNotFound || len(rejected.AllowedMethods) != 0 {
			t.Fatalf("%s diagnostic = %+v allowed=%v, want path not found without Allow", method, diagnostic, rejected.AllowedMethods)
		}
	}
}

func TestDetectorEveryCatalogEndpointIsDetectable(t *testing.T) {
	registry := NewRegistry()
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ClientInbound {
			continue
		}
		input := catalogSampleRequest(t, ep)
		result, err := registry.DetectRequest(input)
		if err != nil {
			t.Errorf("%s %s (%s, template %s): detect error %v diagnostics=%+v", input.Method, input.Path, ep.Key, ep.Path, err, result.Diagnostics)
			continue
		}
		selected, ok := catalog.Endpoint(result.CatalogEndpointID)
		if !ok {
			t.Errorf("%s %s (%s): detected endpoint %q is not in the catalog", input.Method, input.Path, ep.Key, result.CatalogEndpointID)
			continue
		}
		if selected.Method != ep.Method {
			t.Errorf("%s %s (%s): detected %s with method %s", input.Method, input.Path, ep.Key, selected.Key, selected.Method)
		}
	}
}
