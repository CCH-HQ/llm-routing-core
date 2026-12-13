package openairesponses

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestEncodeError_KeepsUpstreamType(t *testing.T) {
	message := "gpt-6.1-sol requires Responses for tool calls; this account only supports Chat Completions"
	body, err := (&Adapter{}).EncodeError(400, protocol.ClientError{Message: message, Type: "invalid_request_error"})
	if err != nil {
		t.Fatalf("EncodeError error = %v", err)
	}
	var got map[string]map[string]any
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("body not JSON: %v (%s)", err, body)
	}
	inner := got["error"]
	if inner["message"] != message || inner["type"] != "invalid_request_error" || inner["code"] != nil {
		t.Fatalf("EncodeError = %s, want upstream message and type with null code", body)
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
		{429, "rate_limit_error"},
		{418, "invalid_request_error"},
		{502, "server_error"},
	}
	adapter := &Adapter{}
	for _, tc := range cases {
		body, err := adapter.EncodeError(tc.status, protocol.ClientError{Message: "blocked <x> & \"y\""})
		if err != nil {
			t.Fatalf("EncodeError(%d) error = %v", tc.status, err)
		}
		var got map[string]map[string]any
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("EncodeError(%d) body not JSON: %v (%s)", tc.status, err, body)
		}
		inner := got["error"]
		if inner["message"] != "blocked <x> & \"y\"" || inner["type"] != tc.want {
			t.Fatalf("EncodeError(%d) = %s, want type=%s", tc.status, body, tc.want)
		}
		if v, ok := inner["param"]; !ok || v != nil {
			t.Fatalf("EncodeError(%d) param = %v, want null", tc.status, v)
		}
		if v, ok := inner["code"]; !ok || v != nil {
			t.Fatalf("EncodeError(%d) code = %v, want null", tc.status, v)
		}
	}
}

func TestEncodeError_RejectsNonErrorStatus(t *testing.T) {
	adapter := &Adapter{}
	for _, status := range []int{0, 204, 399, 600} {
		if _, err := adapter.EncodeError(status, protocol.ClientError{Message: "x"}); err == nil {
			t.Fatalf("EncodeError(%d) error = nil, want error", status)
		}
	}
}
