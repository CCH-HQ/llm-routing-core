package geminilive

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestEncodeError_GeminiEnvelope(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{400, "INVALID_ARGUMENT"},
		{403, "PERMISSION_DENIED"},
		{429, "RESOURCE_EXHAUSTED"},
		{451, "FAILED_PRECONDITION"},
		{503, "UNAVAILABLE"},
	}
	adapter := NewAdapter()
	for _, tc := range cases {
		body, err := adapter.EncodeError(tc.status, protocol.ClientError{Message: "blocked"})
		if err != nil {
			t.Fatalf("EncodeError(%d) error = %v", tc.status, err)
		}
		var got struct {
			Error struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
				Status  string `json:"status"`
			} `json:"error"`
		}
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("EncodeError(%d) body not JSON: %v (%s)", tc.status, err, body)
		}
		if got.Error.Code != tc.status || got.Error.Status != tc.want || got.Error.Message != "blocked" {
			t.Fatalf("EncodeError(%d) = %+v, want status=%s", tc.status, got, tc.want)
		}
	}
}

func TestEncodeError_RejectsNonErrorStatus(t *testing.T) {
	if _, err := NewAdapter().EncodeError(200, protocol.ClientError{Message: "x"}); err == nil {
		t.Fatal("EncodeError(200) error = nil, want error")
	}
}
