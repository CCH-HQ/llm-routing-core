// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/taskformat"
)

func TestTaskEndpointsBindUnderSharedFormatKeys(t *testing.T) {
	bound := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ProviderOutbound || !ep.Runtime.Supported {
			continue
		}
		name := catalog.AdapterFor(ep)
		adapter, ok := NewAdapter(name)
		if !ok {
			continue
		}
		got, err := protocol.BindEndpoint(adapter, ep.Key)
		if err != nil {
			t.Errorf("%s (%s): %v", ep.Key, name, err)
			continue
		}
		if !taskformat.TaskEndpointType(ep.EndpointType) {
			continue
		}
		bound++

		if ep.AsyncTask != nil {
			resp, err := protocol.DecodeResponseFor(got, ep.Operation, []byte(`{"id":"task-1","object":"video","name":"operations/task-1","status":"queued"}`), http.Header{})
			if err != nil || resp == nil {
				t.Errorf("%s: decode task object = %+v, %v", ep.Key, resp, err)
			}
			if poll, ok := catalog.EndpointByID(ep.AsyncTask.PollEndpoint); ok {
				if _, err := protocol.DecodeResponseFor(got, poll.Operation, []byte(`{"id":"task-1","object":"video","name":"operations/task-1","status":"in_progress","done":false}`), http.Header{}); err != nil {
					t.Errorf("%s: decode the poll answer of %s: %v", ep.Key, poll.Key, err)
				}
			}
		}
		if body, err := got.EncodeError(http.StatusBadRequest, protocol.ClientError{Type: "invalid_request_error", Message: "bad prompt"}); err != nil || len(body) == 0 {
			t.Errorf("%s: encode error = %q, %v", ep.Key, body, err)
		}
	}
	if bound == 0 {
		t.Fatal("no video or 3D endpoint is open for outbound")
	}
}
