// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type AdapterResolver func(name string) (protocol.Adapter, bool)

// RunProtocol handles run protocol.
func RunProtocol(t *testing.T, adapter protocol.Adapter) {
	t.Helper()
	require.NotNil(t, adapter, "adapter must be defined")
	var mine []ConversionCase
	for _, c := range All() {
		if c.Protocol == adapter.Name() && c.Direction != DirCrossRequest {
			mine = append(mine, c)
		}
	}
	require.NotEmpty(t, mine, "corpus has no cases for adapter %q", adapter.Name())
	RunCases(t, adapter, mine)
}

// RunProtocolEndpoints handles run protocol endpoints.
func RunProtocolEndpoints(t *testing.T, adapter protocol.Adapter, handles func(endpoint string) bool) {
	t.Helper()
	require.NotNil(t, adapter, "adapter must be defined")
	var mine []ConversionCase
	for _, c := range All() {
		if c.Protocol == adapter.Name() && c.Direction != DirCrossRequest && handles(c.Endpoint) {
			mine = append(mine, c)
		}
	}
	require.NotEmpty(t, mine, "corpus has no cases for adapter %q", adapter.Name())
	RunCases(t, adapter, mine)
}

// RunCases handles run cases.
func RunCases(t *testing.T, adapter protocol.Adapter, cases []ConversionCase) {
	t.Helper()
	require.NotNil(t, adapter, "adapter must be defined")
	require.NoError(t, Validate(cases), "invalid conversion corpus")
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.Skip != "" {
				t.Skip(c.Skip)
			}
			runOne(t, bindCase(t, adapter, c.Endpoint), c)
		})
	}
}

func bindCase(t *testing.T, adapter protocol.Adapter, endpoint string) protocol.Adapter {
	t.Helper()
	if endpoint == "" {
		return adapter
	}
	bound, err := protocol.BindEndpoint(adapter, endpoint)
	require.NoError(t, err, "bind %s to %s", adapter.Name(), endpoint)
	return bound
}

// RunCross handles run cross.
func RunCross(t *testing.T, resolve AdapterResolver) {
	t.Helper()
	require.NotNil(t, resolve, "AdapterResolver must be defined")
	require.NoError(t, Validate(All()), "invalid conversion corpus")
	ran := 0
	for _, c := range All() {
		if c.Direction != DirCrossRequest {
			continue
		}
		ran++
		t.Run(c.Name, func(t *testing.T) {
			if c.Skip != "" {
				t.Skip(c.Skip)
			}
			in, ok := resolve(c.Protocol)
			require.True(t, ok, "resolve inbound adapter %q", c.Protocol)
			out, ok := resolve(c.TargetProtocol)
			require.True(t, ok, "resolve outbound adapter %q", c.TargetProtocol)
			in = bindCase(t, in, c.Endpoint)
			out = bindCase(t, out, c.TargetEndpoint)

			req, err := in.DecodeRequest([]byte(c.WireBody), headersOrDefault(c.WireHeaders))
			require.NoError(t, err, "inbound decode")
			body, err := out.EncodeRequest(req)
			if c.WantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err, "outbound encode")
			if c.CheckJSON != nil {
				c.CheckJSON(t, body)
			}
			if c.CheckRequest != nil {
				c.CheckRequest(t, req)
			}
		})
	}
	require.NotZero(t, ran, "corpus has no cross-protocol cases")
}

func runOne(t *testing.T, adapter protocol.Adapter, c ConversionCase) {
	t.Helper()
	switch c.Direction {
	case DirDecodeRequest:
		req, err := adapter.DecodeRequest([]byte(c.WireBody), headersOrDefault(c.WireHeaders))
		if c.WantErr {
			require.Error(t, err)
			return
		}
		require.NoError(t, err)
		if c.CheckRequest != nil {
			c.CheckRequest(t, req)
		}
	case DirEncodeRequest:
		body, err := adapter.EncodeRequest(c.NewRequest())
		if c.WantErr {
			require.Error(t, err)
			return
		}
		require.NoError(t, err)
		if c.CheckJSON != nil {
			c.CheckJSON(t, body)
		}
	case DirRequestRoundTrip:
		req, err := adapter.DecodeRequest([]byte(c.WireBody), headersOrDefault(c.WireHeaders))
		require.NoError(t, err, "round-trip decode")
		body, err := adapter.EncodeRequest(req)
		if c.WantErr {
			require.Error(t, err)
			return
		}
		require.NoError(t, err, "round-trip encode")
		if body == nil {
			t.Error("round-trip encode returned no body")
			return
		}
		if c.CheckJSON != nil {
			c.CheckJSON(t, body)
		}
		if c.CheckRequest != nil {
			again, err := adapter.DecodeRequest(body, headersOrDefault(c.WireHeaders))
			require.NoError(t, err, "round-trip second decode")
			c.CheckRequest(t, again)
		}
	case DirDecodeResponse:
		resp, err := adapter.DecodeResponse([]byte(c.WireBody), headersOrDefault(c.WireHeaders))
		if c.WantErr {
			require.Error(t, err)
			return
		}
		require.NoError(t, err)
		if c.CheckResponse != nil {
			c.CheckResponse(t, resp)
		}
	case DirEncodeResponse:
		body, err := adapter.EncodeResponse(c.NewResponse())
		if c.WantErr {
			require.Error(t, err)
			return
		}
		require.NoError(t, err)
		if c.CheckJSON != nil {
			c.CheckJSON(t, body)
		}
	case DirDecodeStream:
		events, err := adapter.DecodeStreamEvent(c.EventType, []byte(c.WireBody))
		if c.WantErr {
			require.Error(t, err)
			return
		}
		require.NoError(t, err)
		if c.CheckEvents != nil {
			c.CheckEvents(t, events)
		}
	case DirEncodeStream:
		name, data, err := adapter.EncodeStreamEvent(c.NewStreamEvent())
		if c.WantErr {
			require.Error(t, err)
			return
		}
		require.NoError(t, err)
		if c.CheckEncodedEvent != nil {
			c.CheckEncodedEvent(t, name, data)
		}
	default:
		t.Fatalf("case %q: direction %q not runnable via RunCases", c.Name, c.Direction)
	}
}

func headersOrDefault(h map[string][]string) map[string][]string {
	if h == nil {
		return map[string][]string{}
	}
	return h
}

// WireGet handles wire get.
func WireGet(t *testing.T, body []byte, path string) gjson.Result {
	t.Helper()
	require.True(t, gjson.ValidBytes(body), "invalid wire JSON: %s", body)
	return gjson.GetBytes(body, path)
}

// WireString handles wire string.
func WireString(t *testing.T, body []byte, path string) string {
	t.Helper()
	r := WireGet(t, body, path)
	require.True(t, r.Exists(), "wire path %q missing in: %s", path, body)
	return r.String()
}

// WireEqual handles wire equal.
func WireEqual(t *testing.T, body []byte, path string, want any) {
	t.Helper()
	r := WireGet(t, body, path)
	require.True(t, r.Exists(), "wire path %q missing in: %s", path, body)
	require.EqualValues(t, want, r.Value(), "wire path %q", path)
}

// WireAbsent handles wire absent.
func WireAbsent(t *testing.T, body []byte, path string) {
	t.Helper()
	r := WireGet(t, body, path)
	require.False(t, r.Exists(), "wire path %q should be absent, got %s", path, r.Raw)
}

// OnlyChoiceContent handles only choice content.
func OnlyChoiceContent(t *testing.T, resp *canonical.Response) []canonical.ContentBlock {
	t.Helper()
	require.Len(t, resp.Choices, 1, "expected exactly one choice")
	return resp.Choices[0].Message.Content
}

// BlocksOfType handles blocks of type.
func BlocksOfType(blocks []canonical.ContentBlock, typ canonical.ContentType) []canonical.ContentBlock {
	var out []canonical.ContentBlock
	for _, b := range blocks {
		if b.Type == typ {
			out = append(out, b)
		}
	}
	return out
}
