package protocol

import (
	"net/http"
	"testing"
)

func FuzzDetectRequest(f *testing.F) {

	type seed struct {
		method, path, ct, body string
	}
	seeds := []seed{
		{"POST", "/v1/messages", "application/json",
			`{"model":"claude-3-5-sonnet","max_tokens":1024,"messages":[{"role":"user","content":"hi"}]}`},
		{"POST", "/v1/chat/completions", "application/json",
			`{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`},
		{"POST", "/v1/embeddings", "application/json",
			`{"model":"text-embedding-3-large","input":"hi"}`},

		{"POST", "/v1/chat/completions", "application/json",
			`{"model":"claude-3-5-sonnet","max_tokens":1024,"messages":[]}`},

		{"POST", "/v1/messages", "application/octet-stream", "binary blob"},

		{"GET", "/v1/models", "", ""},

		{"POST", "/v1/messages", "application/json",
			`{"model":"测试","messages":[{"role":"user","content":"😀"}]}`},
	}
	for _, s := range seeds {
		f.Add(s.method, s.path, s.ct, s.body)
	}

	f.Fuzz(func(t *testing.T, method, path, ct, body string) {
		reg := NewRegistry()
		input := DetectionInput{
			Method:      method,
			Path:        path,
			ContentType: ct,
			Headers:     http.Header{"Content-Type": {ct}},
			Body:        []byte(body),
		}

		_, _ = reg.DetectRequest(input)
	})
}
