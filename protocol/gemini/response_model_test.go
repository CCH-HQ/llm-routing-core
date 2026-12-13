// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package gemini

import "testing"

func TestDecodeResponseCarriesModelVersion(t *testing.T) {
	body := []byte(`{"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP","index":0}],"modelVersion":"gemini-2.5-flash-001","usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1,"totalTokenCount":2}}`)
	resp, err := NewAdapter().DecodeResponse(body, nil)
	if err != nil {
		t.Fatalf("DecodeResponse: %v", err)
	}
	if resp.Model != "gemini-2.5-flash-001" {
		t.Fatalf("Model = %q, want gemini-2.5-flash-001", resp.Model)
	}
	events, err := NewAdapter().DecodeStreamEvent("", body)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	for _, evt := range events {
		if evt.Model != resp.Model {
			t.Fatalf("stream event model = %q, want %q", evt.Model, resp.Model)
		}
	}
}
