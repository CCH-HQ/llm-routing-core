// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/builtin"
)

func TestCorpusIntegrity(t *testing.T) {
	require.NoError(t, Validate(All()))
}

func TestValidateRejectsWrongDirectionCallback(t *testing.T) {
	checkRequest := func(*testing.T, *canonical.Request) {}
	checkJSON := func(*testing.T, []byte) {}
	checkResponse := func(*testing.T, *canonical.Response) {}
	checkEvents := func(*testing.T, []*canonical.StreamEvent) {}

	tests := []struct {
		name    string
		caseDef ConversionCase
		wantErr string
	}{
		{
			name: "decode request",
			caseDef: ConversionCase{
				Name: "test/decode_request", Protocol: "openaicompat", Direction: DirDecodeRequest,
				SourceRef: "test", WireBody: `{}`, CheckJSON: checkJSON,
			},
			wantErr: "requires CheckRequest",
		},
		{
			name: "encode request",
			caseDef: ConversionCase{
				Name: "test/encode_request", Protocol: "openaicompat", Direction: DirEncodeRequest,
				SourceRef: "test", NewRequest: func() *canonical.Request { return &canonical.Request{} },
				CheckResponse: checkResponse,
			},
			wantErr: "requires CheckJSON",
		},
		{
			name: "request round trip",
			caseDef: ConversionCase{
				Name: "test/request_round_trip", Protocol: "openaicompat", Direction: DirRequestRoundTrip,
				SourceRef: "test", WireBody: `{}`, CheckResponse: checkResponse,
			},
			wantErr: "requires CheckJSON or CheckRequest",
		},
		{
			name: "decode response",
			caseDef: ConversionCase{
				Name: "test/decode_response", Protocol: "openaicompat", Direction: DirDecodeResponse,
				SourceRef: "test", WireBody: `{}`, CheckRequest: checkRequest,
			},
			wantErr: "requires CheckResponse",
		},
		{
			name: "encode response",
			caseDef: ConversionCase{
				Name: "test/encode_response", Protocol: "openaicompat", Direction: DirEncodeResponse,
				SourceRef: "test", NewResponse: func() *canonical.Response { return &canonical.Response{} },
				CheckRequest: checkRequest,
			},
			wantErr: "requires CheckJSON",
		},
		{
			name: "decode stream",
			caseDef: ConversionCase{
				Name: "test/decode_stream", Protocol: "openaicompat", Direction: DirDecodeStream,
				SourceRef: "test", WireBody: `{}`, CheckJSON: checkJSON,
			},
			wantErr: "requires CheckEvents",
		},
		{
			name: "encode stream",
			caseDef: ConversionCase{
				Name: "test/encode_stream", Protocol: "openaicompat", Direction: DirEncodeStream,
				SourceRef: "test", NewStreamEvent: func() *canonical.StreamEvent { return &canonical.StreamEvent{} },
				CheckJSON: checkJSON,
			},
			wantErr: "requires CheckEncodedEvent",
		},
		{
			name: "cross request",
			caseDef: ConversionCase{
				Name: "test/cross_request", Protocol: "openaicompat", TargetProtocol: "anthropic",
				Direction: DirCrossRequest, SourceRef: "test", WireBody: `{}`, CheckEvents: checkEvents,
			},
			wantErr: "requires CheckJSON or CheckRequest",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate([]ConversionCase{tt.caseDef})
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestCorpusKnownGapsReferenceTrackingIssue(t *testing.T) {
	type knownGapCase struct {
		name     string
		knownGap string
	}
	cases := make([]knownGapCase, 0, len(All())+len(EnvelopeCases()))
	for _, c := range All() {
		cases = append(cases, knownGapCase{name: c.Name, knownGap: c.KnownGap})
	}
	for _, c := range EnvelopeCases() {
		cases = append(cases, knownGapCase{name: c.Name, knownGap: c.KnownGap})
	}

	for _, c := range cases {
		if c.knownGap == "" {
			continue
		}
		assert.Contains(t, c.knownGap, "#402", "case %q KnownGap 缺 issue 引用", c.name)
	}
}

func TestCorpusCrossProtocol(t *testing.T) {
	RunCross(t, func(name string) (protocol.Adapter, bool) {
		return builtin.NewAdapter(name)
	})
}

func TestCorpusDetect(t *testing.T) {
	RunDetect(t, builtin.NewRegistry())
}

func TestCorpusEnvelope(t *testing.T) {
	RunEnvelope(t)
}

func TestCorpusNamesFollowConvention(t *testing.T) {
	for _, c := range All() {
		ok := strings.HasPrefix(c.Name, c.Protocol+"/") || strings.HasPrefix(c.Name, "cross/")
		assert.True(t, ok, "case %q 命名不符合 <protocol>/... 或 cross/... 约定", c.Name)
	}
}
