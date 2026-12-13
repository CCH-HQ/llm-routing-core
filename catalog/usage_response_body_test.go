// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/require"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestUsageReadsResponseBodyOfBinaryEndpoints(t *testing.T) {
	var reading []string
	binary := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if ep.ResponseBodyKind != catgen.EndpointResponseBodyKindBinary {
			continue
		}
		binary++
		if UsageReadsResponseBody(ep) {
			reading = append(reading, ep.Key)
		}
	}
	sort.Strings(reading)

	require.Equal(t, []string{"amazon_polly.audio.speech", "azure.audio.speech", "azure.audio.speech~dated", "deepgram.audio.speech", "deepinfra.audio.speech", "elevenlabs.audio.speech", "groq.audio.speech", "ollama.audio.speech", "openai.audio.speech", "siliconflow.audio.speech", "together.audio.speech", "vllm.audio.speech", "volcspeech.audio.speech~chunked", "xai.audio.speech"}, reading)
	require.Greater(t, binary, len(reading))
}

func TestUsageReadsResponseBodySources(t *testing.T) {
	wire := &catgen.Operand{Side: catgen.OperandSideWire, From: catgen.OperandFromDocument, Path: catgen.Path{Path: "usage.seconds", GJSON: "usage.seconds"}}
	request := &catgen.Operand{Side: catgen.OperandSideRequest, Request: catgen.RequestFeatureFeatureTtsInputChars}
	header := &catgen.Operand{Side: catgen.OperandSideHeader, Header: "x-usage-seconds"}
	field := func(f catgen.UsageField) *catgen.Endpoint {
		return &catgen.Endpoint{Usage: &catgen.UsageRule{Fields: []catgen.UsageField{f}}}
	}
	cases := map[string]struct {
		ep   *catgen.Endpoint
		want bool
	}{
		"no rule":             {&catgen.Endpoint{}, false},
		"billable none":       {&catgen.Endpoint{Usage: &catgen.UsageRule{Free: true, Roots: catgen.UsageRuleRoots{Binary: true}}}, false},
		"request and header":  {field(catgen.UsageField{Expr: catgen.Expr{Kind: catgen.ExprKindOp, Op: catgen.ExprOpCoalesce, Args: []catgen.Expr{{Kind: catgen.ExprKindRef, Ref: request}, {Kind: catgen.ExprKindRef, Ref: header}}}}), false},
		"wire in an argument": {field(catgen.UsageField{Expr: catgen.Expr{Kind: catgen.ExprKindOp, Op: catgen.ExprOpCoalesce, Args: []catgen.Expr{{Kind: catgen.ExprKindRef, Ref: request}, {Kind: catgen.ExprKindRef, Ref: wire}}}}), true},
		"wire in a condition": {field(catgen.UsageField{Expr: catgen.Expr{Kind: catgen.ExprKindRef, Ref: request}, When: &catgen.Condition{Kind: catgen.ConditionKindAll, All: []catgen.Condition{{Kind: catgen.ConditionKindNot, Not: &catgen.Condition{Kind: catgen.ConditionKindRef, Ref: wire}}}}}), true},
		"wire in a key":       {field(catgen.UsageField{Expr: catgen.Expr{Kind: catgen.ExprKindRef, Ref: request}, Key: []catgen.Operand{*wire}}), true},
		"binary measure":      {field(catgen.UsageField{Expr: catgen.Expr{Kind: catgen.ExprKindRef, Ref: &catgen.Operand{Side: catgen.OperandSideBinary, Binary: catgen.OperandBinaryBytes}}}), true},
		"body root":           {&catgen.Endpoint{Usage: &catgen.UsageRule{Roots: catgen.UsageRuleRoots{Body: &catgen.Path{Path: "usage", GJSON: "usage"}}}}, true},
	}
	for name, tc := range cases {
		require.Equal(t, tc.want, UsageReadsResponseBody(tc.ep), name)
	}
}
