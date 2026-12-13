// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/builtin"
)

func bodyFeatureField(ep *catgen.Endpoint, feature catgen.RequestFeatureFeature) string {
	for _, f := range ep.RequestFeatures {
		if f.Feature == feature && f.Source == catgen.RequestFeatureSourceBody && len(f.Paths) > 0 {
			return f.Paths[0].GJSON
		}
	}
	return ""
}

func TestStateHoldingEndpointsEncodeSessionContinuation(t *testing.T) {
	type engine struct {
		name    string
		adapter protocol.Adapter
	}
	var endpoints []*catgen.Endpoint
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ProviderOutbound || ep.EndpointType != "conversation" {
			continue
		}
		holds, err := catalog.HoldsConversationState(ep)
		if err != nil {
			t.Fatalf("HoldsConversationState(%s): %v", ep.Key, err)
		}
		if holds && bodyFeatureField(ep, catgen.RequestFeatureFeaturePreviousResponseID) != "" {
			endpoints = append(endpoints, ep)
		}
	}
	if len(endpoints) == 0 {
		t.Fatal("目录里没有上游持有会话状态的出站会话端点")
	}
	for _, ep := range endpoints {
		previousField := bodyFeatureField(ep, catgen.RequestFeatureFeaturePreviousResponseID)
		conversationField := bodyFeatureField(ep, catgen.RequestFeatureFeatureConversation)
		inner, ok := builtin.NewAdapter(catalog.AdapterFor(ep))
		if !ok {
			t.Fatalf("%s: 没有适配器 %q", ep.Key, catalog.AdapterFor(ep))
		}
		bridge, err := NewAdapter(inner).(*Adapter).ForEndpoint(ep.Key)
		if err != nil {
			t.Fatalf("%s: 绑定桥接适配器: %v", ep.Key, err)
		}
		engines := []engine{{"新引擎", bridge}}
		if catalog.AdapterFor(ep) != "google_interactions" {
			old, err := protocol.BindEndpoint(inner, ep.Key)
			if err != nil {
				t.Fatalf("%s: 绑定原适配器: %v", ep.Key, err)
			}
			engines = append(engines, engine{"原适配器", old})
		}
		for _, e := range engines {
			t.Run(ep.Key+"/"+e.name, func(t *testing.T) {
				store := true
				req := &canonical.Request{
					Model:    "gpt-5",
					Stream:   true,
					Messages: []canonical.Message{{Role: canonical.RoleUser, Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: "turn two"}}}},
					Session:  canonical.CanonicalSession{PreviousResponseID: "resp_upstream_1", Store: &store},
				}
				body, err := e.adapter.EncodeRequest(req)
				if err != nil {
					t.Fatal(err)
				}
				if got := gjson.GetBytes(body, previousField).String(); got != "resp_upstream_1" {
					t.Fatalf("上游请求体的 %s = %q,want resp_upstream_1:%s", previousField, got, body)
				}

				if conversationField != "" {
					req.Session = canonical.CanonicalSession{ConversationID: "conv_upstream_1"}
					body, err = e.adapter.EncodeRequest(req)
					if err != nil {
						t.Fatal(err)
					}
					if got := gjson.GetBytes(body, conversationField+".id").String(); got != "conv_upstream_1" {
						t.Fatalf("上游请求体的 %s.id = %q,want conv_upstream_1:%s", conversationField, got, body)
					}
					if gjson.GetBytes(body, previousField).Exists() {
						t.Fatalf("没有 %s 的请求不得写出该字段:%s", previousField, body)
					}
				}

				req.Session = canonical.CanonicalSession{}
				body, err = e.adapter.EncodeRequest(req)
				if err != nil {
					t.Fatal(err)
				}
				for _, field := range []string{previousField, conversationField} {
					if field != "" && gjson.GetBytes(body, field).Exists() {
						t.Fatalf("展开历史的请求体不得带 %s:%s", field, body)
					}
				}
			})
		}
	}
}
