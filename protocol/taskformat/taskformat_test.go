// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package taskformat

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestErrorEnvelopes(t *testing.T) {
	cases := map[string]string{
		FormatLuma:  `{"detail":"no credits"}`,
		FormatTripo: `{"code":402,"message":"no credits"}`,
		FormatMeshy: `{"message":"no credits"}`,
	}
	for format, want := range cases {
		body, err := NewAdapter(format).EncodeError(http.StatusPaymentRequired, protocol.ClientError{Message: "no credits"})
		if err != nil || string(body) != want {
			t.Errorf("%s error = %s %v, want %s", format, body, err, want)
		}
	}
	if NewAdapter("ark") != nil {
		t.Error("ark is not a task-only format")
	}
}

func TestDecodeResponse(t *testing.T) {
	a := NewAdapter(FormatTripo)
	resp, err := a.DecodeResponse([]byte(`{"code":0,"data":{"task_id":"t-1"}}`), http.Header{"X-Id": {"1"}})
	if err != nil || !resp.Shallow || resp.RawHeaders.Get("X-Id") != "1" {
		t.Fatalf("resp = %+v %v", resp, err)
	}
	if _, err := a.DecodeResponse([]byte(`[]`), nil); err == nil {
		t.Fatal("a JSON array is not a task object")
	}
}
