// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestEndpointTypesRoutable(t *testing.T) {
	cases := []struct {
		inbound, outbound string
		want              bool
	}{
		{catgen.EndpointTypeIDConversation, catgen.EndpointTypeIDConversation, true},
		{catgen.EndpointTypeIDModel, catgen.EndpointTypeIDModel, true},
		{catgen.EndpointTypeIDConversation, catgen.EndpointTypeIDEmbedding, true},
		{catgen.EndpointTypeIDImage, catgen.EndpointTypeIDConversation, true},
		{catgen.EndpointTypeIDConversation, catgen.EndpointTypeIDModel, false},
		{catgen.EndpointTypeIDModel, catgen.EndpointTypeIDConversation, false},
		{catgen.EndpointTypeIDEmbedding, catgen.EndpointTypeIDImage, false},
		{catgen.EndpointTypeIDConversation, catgen.EndpointTypeIDRealtime, true},
		{catgen.EndpointTypeIDRealtime, catgen.EndpointTypeIDConversation, true},
		{catgen.EndpointTypeIDAudio, catgen.EndpointTypeIDRealtime, true},
		{catgen.EndpointTypeIDRealtime, catgen.EndpointTypeIDAudio, false},
		{catgen.EndpointTypeIDEmbedding, catgen.EndpointTypeIDRealtime, false},
		{catgen.EndpointTypeIDRerank, catgen.EndpointTypeIDEmbedding, true},
		{catgen.EndpointTypeIDEvaluation, catgen.EndpointTypeIDConversation, true},

		{catgen.EndpointTypeIDConversation, catgen.EndpointTypeIDAudio, true},
		{catgen.EndpointTypeIDAudio, catgen.EndpointTypeIDConversation, true},
		{catgen.EndpointTypeIDConversation, catgen.EndpointTypeIDModel3d, true},
		{catgen.EndpointTypeIDModel3d, catgen.EndpointTypeIDConversation, false},
	}
	for _, tc := range cases {
		if got := EndpointTypesRoutable(tc.inbound, tc.outbound); got != tc.want {
			t.Errorf("EndpointTypesRoutable(%q, %q) = %v, want %v", tc.inbound, tc.outbound, got, tc.want)
		}
	}
}

func TestCrossEndpointProjectionAndBridgeAreDisjoint(t *testing.T) {
	for _, r := range catgen.CrossEndpointBridgeRoutes {
		if CrossEndpointProjection(r.Inbound, r.Outbound) {
			t.Errorf("%s -> %s is declared both as a request projection and as an execution-layer bridge", r.Inbound, r.Outbound)
		}
		if !CrossEndpointBridge(r.Inbound, r.Outbound) {
			t.Errorf("CrossEndpointBridge(%s, %s) = false for a declared bridge", r.Inbound, r.Outbound)
		}
	}

	for _, r := range catgen.CrossEndpointTypeRoutes {
		inbound, outbound := routeEndpointType(r.Inbound), routeEndpointType(r.Outbound)
		if !CrossEndpointProjection(inbound, outbound) {
			t.Errorf("CrossEndpointProjection(%s, %s) = false for the declared projection %s -> %s", inbound, outbound, r.Inbound, r.Outbound)
		}
		if CrossEndpointBridge(inbound, outbound) {
			t.Errorf("%s -> %s is declared both as a request projection and as an execution-layer bridge", inbound, outbound)
		}
	}
}
