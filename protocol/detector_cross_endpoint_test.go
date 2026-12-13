package protocol

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

func makeRegistry() *Registry {
	return NewRegistry()
}

func TestDetectorRejectsImageBodyOutsideCatalog_DT01(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"gpt-image-2","prompt":"a red cube","size":"1024x1024","quality":"high"}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/foo/bar",
		Headers:               http.Header{"Content-Type": []string{"application/json"}},
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if !errors.Is(err, errDetectionUnsupported) {
		t.Fatalf("DetectRequest error = %v, want errDetectionUnsupported", err)
	}
	if result.CatalogEndpointID != "" || result.EndpointType != "" || result.OperationID != "" {
		t.Fatalf("unknown path invented image identity: %+v", result)
	}
	if !result.Unsupported || result.Conflict {
		t.Fatalf("reject flags: unsupported=%v conflict=%v, want unsupported only", result.Unsupported, result.Conflict)
	}
	if got := result.ExtractedFacts["request.model.name"]; got != "gpt-image-2" {
		t.Fatalf("extracted model = %q, want gpt-image-2", got)
	}
}

func TestDetectorPathBodyConflictKeepsCatalogIdentity_DT02(t *testing.T) {

	reg := makeRegistry()
	body := []byte(`{"model":"gpt-image-2","prompt":"a red cube","size":"1024x1024"}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/chat/completions",
		Headers:               http.Header{"Content-Type": []string{"application/json"}},
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if err != nil {
		t.Fatalf("DetectRequest: %v (want no hard reject under relaxed mode)", err)
	}
	if result.CatalogEndpointID != "openai.conversation.chat_completions.create" ||
		result.EndpointType != "conversation" || result.OperationID != "conversation.chat_completions.create" {
		t.Fatalf("result = %+v, want Catalog chat-completions create identity", result)
	}
	if !result.Conflict {
		t.Fatal("expected Conflict flag to record body/path mismatch")
	}
	found := false
	for _, d := range result.Diagnostics {
		if d.Code == "format_path_mismatch" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected format_path_mismatch diagnostic, got %+v", result.Diagnostics)
	}
}

func TestDetectorPathBodyConflictHardRejectsInStrictMode_DT03(t *testing.T) {

	reg := makeRegistry()
	body := []byte(`{"model":"gpt-image-2","prompt":"a red cube","size":"1024x1024"}`)
	_, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/chat/completions",
		Headers:               http.Header{"Content-Type": []string{"application/json"}},
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: false,
	})
	if err == nil {
		t.Fatal("strict mode should hard-reject body/path conflict")
	}
	if !errors.Is(err, ErrDetectionConflict) {
		t.Fatalf("error = %v, want ErrDetectionConflict wrap", err)
	}
	var appErr *routingerr.Error
	if !errors.As(err, &appErr) || appErr.Kind != routingerr.KindInvalidParam {
		t.Fatalf("error code = %v, want routingerr.KindInvalidParam", appErr)
	}
}

func TestDetectorAnthropicServiceTierIsNotOpenAIEvidence(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"claude-opus-5-5","max_tokens":16,"system":[{"type":"text","text":"s"}],"messages":[{"role":"user","content":"hi"}],"service_tier":"auto"}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:      http.MethodPost,
		Path:        "/v1/messages",
		Headers:     http.Header{"Content-Type": []string{"application/json"}},
		ContentType: "application/json",
		Body:        body,
	})
	if err != nil {
		t.Fatalf("strict detection rejected an Anthropic body with service_tier: %v", err)
	}
	if result.Conflict || result.AdapterName != "anthropic" {
		t.Fatalf("adapter = %q conflict = %v, want anthropic without conflict", result.AdapterName, result.Conflict)
	}
}

func TestDetectorInteractionsInputIsNotResponsesConflict(t *testing.T) {
	reg := makeRegistry()
	for _, body := range []string{
		`{"model":"gemini-3-flash","input":"Hello"}`,
		`{"model":"gemini-3-flash","input":[{"type":"user_input","content":[{"type":"text","text":"hi"}]},{"type":"model_output","content":[{"type":"text","text":"hello"}]},{"type":"user_input","content":[{"type":"text","text":"cutoff?"}]}],"system_instruction":"s","generation_config":{"max_output_tokens":64},"stream":true}`,
	} {
		result, err := reg.DetectRequest(DetectionInput{
			Method:      http.MethodPost,
			Path:        "/v1beta/interactions",
			Headers:     http.Header{"Content-Type": []string{"application/json"}},
			ContentType: "application/json",
			Body:        []byte(body),
		})
		if err != nil {
			t.Fatalf("strict detection rejected an Interactions body %s: %v", body, err)
		}
		if result.Conflict || result.CatalogEndpointID != "google.conversation.interactions.create" {
			t.Fatalf("endpoint = %q conflict = %v, want google.conversation.interactions.create without conflict", result.CatalogEndpointID, result.Conflict)
		}
	}
	_, err := reg.DetectRequest(DetectionInput{
		Method:      http.MethodPost,
		Path:        "/v1beta/interactions",
		Headers:     http.Header{"Content-Type": []string{"application/json"}},
		ContentType: "application/json",
		Body:        []byte(`{"model":"claude-opus-5-5","max_tokens":16,"system":"s","messages":[{"role":"user","content":"hi"}]}`),
	})
	if !errors.Is(err, ErrDetectionConflict) {
		t.Fatalf("error = %v, want ErrDetectionConflict for an Anthropic body on the Interactions path", err)
	}
}

func TestDetectorUnrecognizedBodyReturnsUnsupported_DT04(t *testing.T) {

	reg := makeRegistry()
	body := []byte(`{"completely":"unknown","format":42}`)
	_, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v17/some/random",
		Headers:               http.Header{"Content-Type": []string{"application/json"}},
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if err == nil {
		t.Fatal("unrecognizable body + no catalog path must return errDetectionUnsupported")
	}
	if !errors.Is(err, errDetectionUnsupported) {
		t.Fatalf("error = %v, want errDetectionUnsupported wrap", err)
	}
}

func TestDetectorCatalogRecognizesEmbeddingEndpoint_DT05(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"text-embedding-3","input":"hello world","dimensions":1536,"encoding_format":"float"}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/embeddings",
		Headers:               http.Header{"Content-Type": []string{"application/json"}},
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if err != nil {
		t.Fatalf("DetectRequest: %v", err)
	}
	if result.EndpointType != "embedding" || result.OperationID != "embedding.create" {
		t.Fatalf("EndpointType=%q OperationID=%q, want embedding / embedding.create", result.EndpointType, result.OperationID)
	}
	if result.Unsupported || result.Conflict {
		t.Fatalf("unexpected reject flags: unsupported=%v conflict=%v", result.Unsupported, result.Conflict)
	}
}

func TestDetectorCatalogRecognizesRerankEndpoints(t *testing.T) {
	reg := makeRegistry()
	cohere := []byte(`{"model":"rerank-v3.5","query":"what is rust","documents":["a","b"],"top_n":1}`)
	cases := []struct {
		name, path, format, wantKey string
		body                        []byte
	}{
		{"cohere v2", "/v2/rerank", "", "cohere.rerank.create", cohere},
		{"cohere v1", "/v1/rerank", "", "cohere.rerank.create~v1", cohere},
		{"cohere unversioned", "/rerank", "", "cohere.rerank.create~unversioned", cohere},
		{"jina", "/v1/rerank", "jina", "jina.rerank.create", cohere},
		{"voyage", "/v1/rerank", "voyage", "voyage.rerank.create", []byte(`{"model":"rerank-2.5","query":"q","documents":["a"],"top_k":1}`)},
		{"tei", "/rerank", "tei", "tei.rerank.create", []byte(`{"query":"q","texts":["a","b"]}`)},
		{"dashscope native", "/api/v1/services/rerank/text-rerank/text-rerank", "", "dashscope.rerank.create",
			[]byte(`{"model":"qwen3-rerank","input":{"query":"q","documents":["a"]},"parameters":{"top_n":1}}`)},
		{"dashscope compatible", "/compatible-api/v1/reranks", "", "dashscope.rerank.create~compatible", cohere},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{"Content-Type": []string{"application/json"}}
			if tc.format != "" {
				headers.Set("X-CCHP-Request-Format", tc.format)
			}
			result, err := reg.DetectRequest(DetectionInput{
				Method:                http.MethodPost,
				Path:                  tc.path,
				Headers:               headers,
				ContentType:           "application/json",
				Body:                  tc.body,
				GenericIngressAllowed: true,
			})
			if err != nil {
				t.Fatalf("DetectRequest: %v", err)
			}
			if result.CatalogEndpointID != tc.wantKey || result.EndpointType != "rerank" || result.OperationID != "rerank.create" {
				t.Fatalf("endpoint=%q type=%q operation=%q, want %s / rerank / rerank.create", result.CatalogEndpointID, result.EndpointType, result.OperationID, tc.wantKey)
			}
			if result.Unsupported || result.Conflict {
				t.Fatalf("unexpected reject flags: unsupported=%v conflict=%v", result.Unsupported, result.Conflict)
			}
		})
	}
}

func TestDetectorInputBodyOutsideCatalogDoesNotCreateResponsesIdentity(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"gpt-4o-mini","input":"hi"}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/foo/bar",
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if !errors.Is(err, errDetectionUnsupported) {
		t.Fatalf("DetectRequest error = %v, want errDetectionUnsupported", err)
	}
	if result.CatalogEndpointID != "" || result.EndpointType != "" || result.OperationID != "" {
		t.Fatalf("plain input body invented identity outside catalog: %+v", result)
	}
}

func TestDetectorCatalogRecognizesVideoEndpoint_DT06(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"sora-1","prompt":"a dog","duration_seconds":5,"resolution":"1024x576","aspect_ratio":"16:9"}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/videos",
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if err != nil {
		t.Fatalf("DetectRequest: %v", err)
	}
	if result.EndpointType != "video" || result.OperationID != "video.generate" {
		t.Fatalf("EndpointType=%q OperationID=%q, want video / video.generate", result.EndpointType, result.OperationID)
	}
}

func TestDetectorRealtimeWSUpgradeDetected_DT07(t *testing.T) {
	upgrade := http.Header{"Connection": []string{"Upgrade"}, "Upgrade": []string{"websocket"}}
	cases := []struct {
		name, path, query, endpoint, operation, format string
	}{
		{
			name: "openai realtime", path: "/v1/realtime", query: "model=gpt-realtime",
			endpoint: "openai.realtime.session.connect", operation: "realtime.session.connect", format: "openai_realtime",
		},
		{
			name: "gemini live", path: "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent",
			endpoint: "google.realtime.connect", operation: "realtime.connect", format: "google_gemini_live",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reg := makeRegistry()
			result, err := reg.DetectRequest(DetectionInput{
				Method: http.MethodGet, Path: tc.path, RawQuery: tc.query, Headers: upgrade.Clone(),
				ContentType: "websocket", GenericIngressAllowed: true,
			})
			if err != nil {
				t.Fatalf("DetectRequest: %v; result=%+v", err, result)
			}
			if result.CatalogEndpointID != tc.endpoint || result.EndpointType != "realtime" || result.OperationID != tc.operation ||
				result.Transport != "websocket" || result.RequestFormatName != tc.format {
				t.Fatalf("result endpoint=%q type=%q operation=%q transport=%q format=%q, want %s / realtime / %s / websocket / %s",
					result.CatalogEndpointID, result.EndpointType, result.OperationID, result.Transport, result.RequestFormatName, tc.endpoint, tc.operation, tc.format)
			}
			plain, err := reg.DetectRequest(DetectionInput{Method: http.MethodGet, Path: tc.path, RawQuery: tc.query, GenericIngressAllowed: true})
			if err == nil && plain.EndpointType == "realtime" {
				t.Fatalf("the path without the upgrade headers was detected as a realtime session: %+v", plain)
			}
		})
	}
}

func TestDetectorImagePromptWithoutHintsIsNotImage(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"dall-e-3","prompt":"a red cube"}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/foo",
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if !errors.Is(err, errDetectionUnsupported) {
		t.Fatalf("DetectRequest error = %v, want errDetectionUnsupported", err)
	}
	if result.CatalogEndpointID != "" || result.EndpointType != "" {
		t.Fatalf("bare prompt outside catalog invented identity: %+v", result)
	}
}

func TestDetectorPathBodyConflictDiagnosticMentionsBothFormats(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"gpt-image-2","prompt":"x","size":"1024x1024"}`)
	result, _ := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/chat/completions",
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	for _, d := range result.Diagnostics {
		if d.Code == "format_path_mismatch" {
			if !strings.Contains(d.Message, "body") || !strings.Contains(d.Message, "catalog path") {
				t.Fatalf("format_path_mismatch message should mention both body and path, got %q", d.Message)
			}
			return
		}
	}
	t.Fatalf("expected format_path_mismatch diagnostic, got %+v", result.Diagnostics)
}
