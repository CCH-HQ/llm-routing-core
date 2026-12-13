package anthropic

import (
	"encoding/json"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestEncodeError_UpstreamType(t *testing.T) {
	cases := []struct {
		upstreamType string
		want         string
	}{
		{"overloaded_error", "overloaded_error"},
		{"upstream_error", "invalid_request_error"},
		{"", "invalid_request_error"},
	}
	for _, tc := range cases {
		body, err := (&Adapter{}).EncodeError(400, protocol.ClientError{Message: "m", Type: tc.upstreamType, Code: "invalid_request"})
		if err != nil {
			t.Fatalf("EncodeError(%q) error = %v", tc.upstreamType, err)
		}
		var got anthropicErrorEnvelope
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("body not JSON: %v (%s)", err, body)
		}
		if got.Error.Type != tc.want || got.Error.Message != "m" {
			t.Fatalf("EncodeError(%q) = %+v, want error.type=%s", tc.upstreamType, got, tc.want)
		}
	}
}

type anthropicErrorEnvelope struct {
	Type  string `json:"type"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

func TestEncodeError_StatusToType(t *testing.T) {
	cases := []struct {
		status int
		want   string
	}{
		{400, "invalid_request_error"},
		{401, "authentication_error"},
		{402, "billing_error"},
		{403, "permission_error"},
		{404, "not_found_error"},
		{413, "request_too_large"},
		{429, "rate_limit_error"},
		{451, "invalid_request_error"},
		{500, "api_error"},
		{503, "api_error"},
		{529, "overloaded_error"},
	}
	adapter := &Adapter{}
	for _, tc := range cases {
		body, err := adapter.EncodeError(tc.status, protocol.ClientError{Message: "内容 \"blocked\""})
		if err != nil {
			t.Fatalf("EncodeError(%d) error = %v", tc.status, err)
		}
		var got anthropicErrorEnvelope
		if err := json.Unmarshal(body, &got); err != nil {
			t.Fatalf("EncodeError(%d) body not JSON: %v (%s)", tc.status, err, body)
		}
		if got.Type != "error" || got.Error.Type != tc.want || got.Error.Message != "内容 \"blocked\"" {
			t.Fatalf("EncodeError(%d) = %+v, want type=error error.type=%s", tc.status, got, tc.want)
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
