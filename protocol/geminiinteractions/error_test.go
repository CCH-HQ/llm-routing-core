// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package geminiinteractions

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestEncodeErrorUsesInteractionsCodes(t *testing.T) {
	cases := map[int]string{
		400: "invalid_request", 401: "authentication", 402: "payment_required", 403: "permission_denied",
		404: "not_found", 409: "aborted", 416: "out_of_range", 429: "rate_limit_exceeded", 499: "cancelled",
		500: "api_error", 501: "unimplemented", 503: "service_unavailable", 504: "deadline_exceeded",
		413: "request_entity_too_large", 422: "unprocessable_entity", 502: "bad_gateway", 418: "im_a_teapot",
		460: "invalid_request", 529: "api_error",
	}
	adapter := NewAdapter()
	for status, code := range cases {
		body, err := adapter.EncodeError(status, protocol.ClientError{Message: `内容 "blocked"`, Type: "invalid_request_error", Code: "x"})
		require.NoError(t, err)
		require.JSONEq(t, `{"error":{"code":"`+code+`","message":"内容 \"blocked\""}}`, string(body), "status %d", status)
	}
	for _, status := range []int{0, 200, 399, 600} {
		_, err := adapter.EncodeError(status, protocol.ClientError{Message: "x"})
		require.Error(t, err, "status %d", status)
	}
}
