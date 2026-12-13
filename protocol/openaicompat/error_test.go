package openaicompat

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestEncodeError_KeepsUpstreamTypeAndCode(t *testing.T) {
	body, err := (&Adapter{}).EncodeError(400, protocol.ClientError{
		Message: "The request could not be processed.", Type: "invalid_request_error", Code: "invalid_request",
	})
	if err != nil {
		t.Fatalf("EncodeError error = %v", err)
	}
	var got map[string]map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, body)
	}
	inner := got["error"]
	if inner["message"] != "The request could not be processed." || inner["type"] != "invalid_request_error" || inner["code"] != "invalid_request" {
		t.Fatalf("EncodeError = %s, want upstream message / type / code", body)
	}
}

func TestEncodeError_StatusToType(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{400, "invalid_request_error"},
		{401, "authentication_error"},
		{403, "permission_error"},
		{404, "not_found_error"},
		{409, "invalid_request_error"},
		{429, "rate_limit_error"},
		{451, "invalid_request_error"},
		{500, "server_error"},
		{503, "server_error"},
	}
	adapter := &Adapter{}
	for _, tc := range cases {
		body, err := adapter.EncodeError(tc.status, protocol.ClientError{Message: "内容 \"blocked\""})
		if err != nil {
			t.Fatalf("EncodeError(%d) error = %v", tc.status, err)
		}
		var got map[string]map[string]any
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("EncodeError(%d) body not JSON: %v (%s)", tc.status, err, body)
		}
		inner := got["error"]
		if inner["message"] != "内容 \"blocked\"" || inner["type"] != tc.want {
			t.Fatalf("EncodeError(%d) = %s, want type=%s", tc.status, body, tc.want)
		}
		if v, ok := inner["param"]; !ok || v != nil {
			t.Fatalf("EncodeError(%d) param = %v (present=%v), want null", tc.status, v, ok)
		}
		if v, ok := inner["code"]; !ok || v != nil {
			t.Fatalf("EncodeError(%d) code = %v (present=%v), want null", tc.status, v, ok)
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
