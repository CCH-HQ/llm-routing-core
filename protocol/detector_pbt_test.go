// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocol

import (
	"net/http"
	"reflect"
	"testing"

	"pgregory.net/rapid"
)

func genShortString(t *rapid.T, label string) string {
	return rapid.StringMatching(`[\x00-\x7f]{0,64}`).Draw(t, label)
}

func genContentType(t *rapid.T, label string) string {
	return rapid.SampledFrom([]string{
		"",
		"application/json",
		"application/json; charset=utf-8",
		"APPLICATION/JSON; Charset=UTF-8",
		"multipart/form-data; boundary=abc",
		"text/event-stream",
		"application/vnd.amazon.eventstream",
		"text/plain",
		genShortString(t, label+"_raw"),
	}).Draw(t, label)
}

func genHeaders(t *rapid.T, label string) http.Header {
	h := http.Header{}
	n := rapid.IntRange(0, 4).Draw(t, label+"_len")
	for i := range n {
		k := rapid.SampledFrom([]string{"Content-Type", "Anthropic-Version", "OpenAI-Beta", "X-Custom", "Accept"}).Draw(t, label+"_k")
		v := genShortString(t, label+"_v")
		h.Add(k, v)
		_ = i
	}
	return h
}

func TestDetectRequestNeverPanicsPBT(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		reg := NewRegistry()
		input := DetectionInput{
			Method:                rapid.SampledFrom([]string{"GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS", "", "post"}).Draw(t, "method"),
			Path:                  genShortString(t, "path"),
			RawQuery:              genShortString(t, "query"),
			Headers:               genHeaders(t, "headers"),
			ContentType:           genContentType(t, "ct"),
			Body:                  []byte(genShortString(t, "body")),
			GenericIngressAllowed: rapid.Bool().Draw(t, "generic"),
		}
		_, _ = reg.DetectRequest(input)
	})
}

func TestDetectRequestDeterministicPBT(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		reg := NewRegistry()
		input := DetectionInput{
			Method:                rapid.SampledFrom([]string{"GET", "POST"}).Draw(t, "method"),
			Path:                  genShortString(t, "path"),
			RawQuery:              genShortString(t, "query"),
			Headers:               genHeaders(t, "headers"),
			ContentType:           genContentType(t, "ct"),
			Body:                  []byte(genShortString(t, "body")),
			GenericIngressAllowed: rapid.Bool().Draw(t, "generic"),
		}
		r1, err1 := reg.DetectRequest(input)
		r2, err2 := reg.DetectRequest(input)
		if (err1 == nil) != (err2 == nil) {
			t.Fatalf("non-deterministic err presence: err1=%v err2=%v", err1, err2)
		}
		if err1 != nil && err2 != nil && err1.Error() != err2.Error() {
			t.Fatalf("non-deterministic error message: %q vs %q", err1.Error(), err2.Error())
		}
		if err1 == nil {
			if !reflect.DeepEqual(r1.AdapterName, r2.AdapterName) {
				t.Fatalf("non-deterministic AdapterName: %q vs %q", r1.AdapterName, r2.AdapterName)
			}
			if !reflect.DeepEqual(r1.OperationID, r2.OperationID) {
				t.Fatalf("non-deterministic OperationID: %q vs %q", r1.OperationID, r2.OperationID)
			}
			if r1.Score != r2.Score {
				t.Fatalf("non-deterministic Score: %v vs %v", r1.Score, r2.Score)
			}
		}
	})
}

func TestDetectRequestSuccessHasEvidencePBT(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		reg := NewRegistry()
		body := []byte(`{"model":"claude-3-5-sonnet-20240620","max_tokens":1024,"messages":[{"role":"user","content":"hi"}]}`)
		input := DetectionInput{
			Method:      "POST",
			Path:        "/v1/messages",
			Headers:     http.Header{"Content-Type": {"application/json"}},
			ContentType: "application/json",
			Body:        body,
		}
		result, err := reg.DetectRequest(input)
		if err != nil {
			t.Fatalf("unexpected error on canonical anthropic shape: %v", err)
		}
		if len(result.Evidence) == 0 {
			t.Fatalf("success must include evidence; got %+v", result)
		}
		if result.AdapterName == "" {
			t.Fatalf("success must set AdapterName")
		}
		if result.EndpointType != "conversation" {
			t.Fatalf("expected EndpointType=conversation, got %q", result.EndpointType)
		}
		_ = rapid.Bool().Draw(t, "sample")
	})
}

func TestNormalizePathPBT(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := genShortString(t, "raw")
		out := normalizePath(raw)
		if out != "" && out[0] != '/' {
			t.Fatalf("normalizePath(%q) = %q, want empty or leading slash", raw, out)
		}
	})
}

func TestNormalizeContentTypePBT(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		raw := genContentType(t, "raw")
		out := normalizeContentType(raw, genHeaders(t, "hdrs"))
		for i := 0; i < len(out); i++ {
			if out[i] >= 'A' && out[i] <= 'Z' {
				t.Fatalf("normalizeContentType(%q) = %q contains uppercase ASCII", raw, out)
			}
		}
	})
}
