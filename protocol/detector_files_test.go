// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocol

import (
	"net/http"
	"testing"
)

func TestDetectorDistinguishesAnthropicAndOpenAIFiles(t *testing.T) {
	reg := makeRegistry()
	cases := []struct {
		name, method, path, query string
		anthropic                 bool
		wantKey                   string
	}{
		{"anthropic list", http.MethodGet, "/v1/files", "", true, "anthropic.file.list"},
		{"anthropic list beta", http.MethodGet, "/v1/files", "beta=true", true, "anthropic.file.list"},
		{"anthropic get", http.MethodGet, "/v1/files/file_011CNha8iCJcU1wXNR6q4V8w", "", true, "anthropic.file.get"},
		{"anthropic get beta", http.MethodGet, "/v1/files/file_011CNha8iCJcU1wXNR6q4V8w", "beta=true", true, "anthropic.file.get"},
		{"anthropic content", http.MethodGet, "/v1/files/file_011CNha8iCJcU1wXNR6q4V8w/content", "beta=true", true, "anthropic.file.content"},
		{"anthropic delete", http.MethodDelete, "/v1/files/file_011CNha8iCJcU1wXNR6q4V8w", "beta=true", true, "anthropic.file.delete"},
		{"openai list", http.MethodGet, "/v1/files", "", false, "openai.file.list"},
		{"openai get", http.MethodGet, "/v1/files/file-abc123", "", false, "openai.file.get"},
		{"openai content", http.MethodGet, "/v1/files/file-abc123/content", "", false, "openai.file.content"},
		{"openai delete", http.MethodDelete, "/v1/files/file-abc123", "", false, "openai.file.delete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			headers := http.Header{}
			if tc.anthropic {
				headers.Set("anthropic-version", "2023-06-01")
				headers.Set("anthropic-beta", "files-api-2025-04-14")
				headers.Set("x-api-key", "sk-test")
			} else {
				headers.Set("Authorization", "Bearer sk-test")
			}
			result, err := reg.DetectRequest(DetectionInput{
				Method:                tc.method,
				Path:                  tc.path,
				RawQuery:              tc.query,
				Headers:               headers,
				GenericIngressAllowed: true,
			})
			if err != nil {
				t.Fatalf("DetectRequest: %v", err)
			}
			if result.CatalogEndpointID != tc.wantKey || result.EndpointType != "file" {
				t.Fatalf("endpoint=%q type=%q, want %s / file", result.CatalogEndpointID, result.EndpointType, tc.wantKey)
			}
			if result.Unsupported || result.Conflict {
				t.Fatalf("unexpected reject flags: unsupported=%v conflict=%v", result.Unsupported, result.Conflict)
			}
		})
	}
}

func TestDetectorDistinguishesGeminiUploadStartAndChunks(t *testing.T) {
	reg := makeRegistry()
	header := func(pairs ...string) http.Header {
		h := http.Header{"X-Goog-Api-Key": {"test"}, "Content-Type": {"application/json"}}
		for i := 0; i < len(pairs); i += 2 {
			h.Set(pairs[i], pairs[i+1])
		}
		return h
	}
	cases := []struct {
		name, query string
		headers     http.Header
		body        []byte
		wantKey     string
	}{
		{"start", "", header("X-Goog-Upload-Protocol", "resumable", "X-Goog-Upload-Command", "start"), []byte(`{"file":{"displayName":"a"}}`), "google.file.upload"},
		{"chunk", "upload_id=abc&upload_protocol=resumable", header("X-Goog-Upload-Command", "upload", "X-Goog-Upload-Offset", "0"), []byte("{\"key\":\"k1\",\"req"), "google.file.upload~resumable"},
		{"json chunk", "upload_id=abc&upload_protocol=resumable", header("X-Goog-Upload-Command", "upload, finalize", "X-Goog-Upload-Offset", "0"), []byte(`{"a":1}`), "google.file.upload~resumable"},
		{"empty final chunk", "upload_id=abc&upload_protocol=resumable", header("X-Goog-Upload-Command", "upload, finalize", "X-Goog-Upload-Offset", "16"), nil, "google.file.upload~resumable"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := reg.DetectRequest(DetectionInput{
				Method:                http.MethodPost,
				Path:                  "/upload/v1beta/files",
				RawQuery:              tc.query,
				Headers:               tc.headers,
				ContentType:           tc.headers.Get("Content-Type"),
				Body:                  tc.body,
				GenericIngressAllowed: true,
			})
			if err != nil {
				t.Fatalf("DetectRequest: %v", err)
			}
			if result.CatalogEndpointID != tc.wantKey || result.Unsupported {
				t.Fatalf("endpoint=%q unsupported=%v, want %s", result.CatalogEndpointID, result.Unsupported, tc.wantKey)
			}
		})
	}
}
