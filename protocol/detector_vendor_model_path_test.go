package protocol

import (
	"net/http"
	"testing"
)

func TestDetectorAcceptsVendorPrefixedGeminiModelPath(t *testing.T) {
	registry := NewRegistry()
	body := []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)
	tests := []struct {
		name   string
		path   string
		stream bool
	}{
		{name: "generateContent", path: "/v1beta/models/google/gemini-2.5-flash:generateContent"},
		{name: "streamGenerateContent", path: "/v1beta/models/google/gemini-2.5-flash:streamGenerateContent", stream: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result, err := registry.DetectRequest(DetectionInput{
				Method: http.MethodPost, Path: tt.path, RawQuery: "alt=sse",
				ContentType: "application/json", Body: body,
			})
			if err != nil {
				t.Fatalf("DetectRequest(%s): %v; result=%+v", tt.path, err, result)
			}
			if result.AdapterName != "gemini" || result.OperationID != "conversation.gemini_generate_content.create" {
				t.Fatalf("result adapter=%s operation=%s, want gemini generateContent", result.AdapterName, result.OperationID)
			}
			if got := result.PathParams["model"]; got != "google/gemini-2.5-flash" {
				t.Fatalf("path model param=%q want google/gemini-2.5-flash", got)
			}
			if got := result.ExtractedFacts["request.model.name"]; got != "google/gemini-2.5-flash" {
				t.Fatalf("request.model.name=%q want google/gemini-2.5-flash", got)
			}
			if result.Stream != tt.stream {
				t.Fatalf("stream=%v want %v", result.Stream, tt.stream)
			}
		})
	}
}

func TestDetectorRejectsMultiSegmentModelOutsideTrailingInlineParam(t *testing.T) {
	registry := NewRegistry()
	for _, path := range []string{
		"/v1beta/models/google/gemini-2.5-flash:unknownMethod",
		"/v1beta/models/google/gemini-2.5-flash:generateContent/extra",
		"/v1beta/google/gemini-2.5-flash:generateContent",
	} {
		if result, err := registry.DetectRequest(DetectionInput{
			Method: http.MethodPost, Path: path, ContentType: "application/json",
			Body: []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`),
		}); err == nil {
			t.Fatalf("DetectRequest(%s) accepted: %+v", path, result)
		}
	}
}
