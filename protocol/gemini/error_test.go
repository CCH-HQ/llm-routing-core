package gemini

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type geminiErrorEnvelope struct {
	Error struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Status  string `json:"status"`
	} `json:"error"`
}

func TestEncodeError_StatusToRPCStatus(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{400, "INVALID_ARGUMENT"},
		{401, "UNAUTHENTICATED"},
		{403, "PERMISSION_DENIED"},
		{404, "NOT_FOUND"},
		{409, "ABORTED"},
		{429, "RESOURCE_EXHAUSTED"},
		{499, "CANCELLED"},
		{451, "FAILED_PRECONDITION"},
		{500, "INTERNAL"},
		{501, "UNIMPLEMENTED"},
		{503, "UNAVAILABLE"},
		{504, "DEADLINE_EXCEEDED"},
		{502, "INTERNAL"},
	}
	adapter := &Adapter{}
	for _, tc := range cases {
		body, err := adapter.EncodeError(tc.status, protocol.ClientError{Message: "内容 \"blocked\"", Type: "invalid_request_error", Code: "invalid_request"})
		if err != nil {
			t.Fatalf("EncodeError(%d) error = %v", tc.status, err)
		}
		var got geminiErrorEnvelope
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("EncodeError(%d) body not JSON: %v (%s)", tc.status, err, body)
		}
		if got.Error.Code != tc.status || got.Error.Status != tc.want || got.Error.Message != "内容 \"blocked\"" {
			t.Fatalf("EncodeError(%d) = %+v, want status=%s", tc.status, got, tc.want)
		}
	}
}

func TestEncodeError_RejectsNonErrorStatus(t *testing.T) {
	adapter := &Adapter{}
	for _, status := range []int{0, 200, 399, 600} {
		if _, err := adapter.EncodeError(status, protocol.ClientError{Message: "x"}); err == nil {
			t.Fatalf("EncodeError(%d) error = nil, want error", status)
		}
	}
}
