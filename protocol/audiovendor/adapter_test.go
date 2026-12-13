// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package audiovendor

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestEncodeErrorFollowsVendorDocs(t *testing.T) {
	cases := []struct {
		format string
		status int
		err    protocol.ClientError
		want   string
	}{
		{FormatElevenLabs, http.StatusBadRequest, protocol.ClientError{Message: "bad voice", Code: "invalid_voice_id"},
			`{"detail":{"type":"validation_error","code":"invalid_voice_id","message":"bad voice","status":"invalid_voice_id"}}`},
		{FormatElevenLabs, http.StatusUnauthorized, protocol.ClientError{Message: "no key", Type: "authentication_error"},
			`{"detail":{"type":"authentication_error","code":"authentication_error","message":"no key","status":"authentication_error"}}`},
		{FormatElevenLabs, http.StatusTooManyRequests, protocol.ClientError{Message: "slow down"},
			`{"detail":{"type":"rate_limit_error","code":"","message":"slow down","status":""}}`},
		{FormatElevenLabs, http.StatusServiceUnavailable, protocol.ClientError{Message: "busy"},
			`{"detail":{"type":"service_unavailable","code":"","message":"busy","status":""}}`},
		{FormatElevenLabs, http.StatusBadGateway, protocol.ClientError{Message: "upstream"},
			`{"detail":{"type":"internal_error","code":"","message":"upstream","status":""}}`},
		{FormatElevenLabs, http.StatusRequestEntityTooLarge, protocol.ClientError{Message: "too big"},
			`{"detail":{"type":"invalid_request","code":"","message":"too big","status":""}}`},
		{FormatElevenLabs, http.StatusUnprocessableEntity, protocol.ClientError{Message: `[{"loc":["body","text"],"msg":"Field required","type":"missing"}]`},
			`{"detail":[{"loc":["body","text"],"msg":"Field required","type":"missing"}]}`},
		{FormatDeepgram, http.StatusUnauthorized, protocol.ClientError{Message: "Invalid credentials.", Code: "INVALID_AUTH"},
			`{"err_code":"INVALID_AUTH","err_msg":"Invalid credentials."}`},
		{FormatMiniMax, http.StatusTooManyRequests, protocol.ClientError{Message: "rate limited"},
			`{"base_resp":{"status_code":1002,"status_msg":"rate limited"}}`},
		{FormatPolly, http.StatusBadRequest, protocol.ClientError{Message: "Invalid SSML", Code: "InvalidSsmlException"},
			`{"message":"Invalid SSML"}`},
		{FormatPolly, http.StatusNotImplemented, protocol.ClientError{},
			`{"message":"Not Implemented"}`},
		{FormatPolly, http.StatusNotImplemented, protocol.ClientError{Message: " ", Code: "0"},
			`{"message":"Not Implemented"}`},
		{FormatPolly, http.StatusTooManyRequests, protocol.ClientError{Message: "\t\n"},
			`{"message":"Too Many Requests"}`},
		{FormatPolly, 499, protocol.ClientError{Message: " "},
			`{"message":"request failed"}`},
		{FormatPolly, http.StatusBadGateway, protocol.ClientError{Message: " upstream "},
			`{"message":" upstream "}`},
	}
	for _, tc := range cases {
		got, err := NewAdapter(tc.format).EncodeError(tc.status, tc.err)
		if err != nil {
			t.Fatalf("%s %d: %v", tc.format, tc.status, err)
		}
		if string(got) != tc.want {
			t.Errorf("%s %d:\n got %s\nwant %s", tc.format, tc.status, got, tc.want)
		}
	}
}
