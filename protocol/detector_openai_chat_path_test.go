package protocol

import (
	"errors"
	"net/http"
	"testing"
)

func TestDetectorOpenAIChatCompletionsPathBeatsMaxTokensHeuristic(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":32,"messages":[{"role":"system","content":"respond with ok"},{"role":"user","content":"ping"}]}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/chat/completions",
		Headers:               http.Header{"Content-Type": []string{"application/json"}},
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if err != nil {
		t.Fatalf("DetectRequest: %v (want successful path-driven decision)", err)
	}
	if result.AdapterName != "openaicompat" {
		t.Fatalf("AdapterName = %q, want openaicompat (path is authoritative when body shape is ambiguous between OpenAI and Anthropic)", result.AdapterName)
	}
	if result.OperationID != "conversation.chat_completions.create" {
		t.Fatalf("OperationID = %q, want conversation.chat_completions.create", result.OperationID)
	}
	if result.RequestFormatName != "openai_compatible" {
		t.Fatalf("RequestFormatName = %q, want openai_compatible", result.RequestFormatName)
	}
}

func TestDetectorOpenAIChatCompletionsPathPlainBody(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hi"}]}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/chat/completions",
		Headers:               http.Header{"Content-Type": []string{"application/json"}},
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if err != nil {
		t.Fatalf("DetectRequest: %v", err)
	}
	if result.AdapterName != "openaicompat" {
		t.Fatalf("AdapterName = %q, want openaicompat", result.AdapterName)
	}
}

func TestDetectorAnthropicMessagesPathStillCanonical(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":32,"messages":[{"role":"user","content":"ping"}]}`)
	result, err := reg.DetectRequest(DetectionInput{
		Method:                http.MethodPost,
		Path:                  "/v1/messages",
		Headers:               http.Header{"Content-Type": []string{"application/json"}},
		ContentType:           "application/json",
		Body:                  body,
		GenericIngressAllowed: true,
	})
	if err != nil {
		t.Fatalf("DetectRequest: %v", err)
	}
	if result.AdapterName != "anthropic" {
		t.Fatalf("AdapterName = %q, want anthropic (path /v1/messages is authoritative)", result.AdapterName)
	}
}

func TestDetectorAnthropicBodyOnUnknownPathIsUnsupported(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"claude-haiku-4-5-20251001","system":"be brief","max_tokens":32,"messages":[{"role":"user","content":"hi"}]}`)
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
	if result.CatalogEndpointID != "" || result.AdapterName != "" || result.OperationID != "" {
		t.Fatalf("unknown path invented routing identity: %+v", result)
	}
}

func TestDetectorMaxTokensMessagesAmbiguousOnUnknownPathDefers(t *testing.T) {
	reg := makeRegistry()
	body := []byte(`{"model":"claude-haiku-4-5-20251001","max_tokens":32,"messages":[{"role":"user","content":"hi"}]}`)
	_, err := reg.DetectRequest(DetectionInput{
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
}
