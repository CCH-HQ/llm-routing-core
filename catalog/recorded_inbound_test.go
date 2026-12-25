// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func detectBodyKind(ep *catgen.Endpoint) BodyKind {
	if TransportOf(ep) == TransportWebSocket {
		return BodyWebSocket
	}
	switch ep.RequestBodyKind {
	case catgen.EndpointRequestBodyKindMultipart:
		return BodyMultipart
	case catgen.EndpointRequestBodyKindBinary:
		return BodyBinary
	case catgen.EndpointRequestBodyKindNone:
		return BodyNone
	default:
		return BodyJSON
	}
}

var queryDependentInbound = map[string]bool{
	"anthropic.managed_agent.archive POST /v1/agents/v-agent_id/archive?beta=true":                                 true,
	"anthropic.managed_agent.create POST /v1/agents?beta=true":                                                     true,
	"anthropic.managed_agent.get GET /v1/agents/v-agent_id?beta=true":                                              true,
	"anthropic.managed_agent.list GET /v1/agents?beta=true":                                                        true,
	"anthropic.skill.create POST /v1/skills?beta=true":                                                             true,
	"anthropic.skill.delete DELETE /v1/skills/v-skill_id?beta=true":                                                true,
	"anthropic.skill.get GET /v1/skills/v-skill_id?beta=true":                                                      true,
	"anthropic.skill.list GET /v1/skills?beta=true":                                                                true,
	"google.conversation.gemini_generate_content.create POST /v1beta/models/v-model:streamGenerateContent?alt=sse": true,
	"google.conversation.gemini_generate_content.create~v1 POST /v1/models/v-model:streamGenerateContent?alt=sse":  true,
	"google.conversation.gemini_generate_content.create~vertex POST /v1beta1/projects/v-project/locations/v-location/publishers/google/models/v-model:streamGenerateContent?alt=sse": true,
	"google.conversation.gemini_generate_content.create~vertex_express POST /v1/publishers/google/models/v-model:streamGenerateContent?alt=sse":                                      true,
	"google.conversation.interactions.get GET /v1beta/interactions/v-id?stream=true":                                                                                                 true,
	"google.conversation.interactions.get~v1 GET /v1/interactions/v-id?stream=true":                                                                                                  true,
	"google.file.content GET /download/v1beta/files/idb:download?alt=media":                                                                                                          true,
	"google.file.upload~resumable POST /upload/v1beta/files?upload_protocol=resumable":                                                                                               true,
	"google.file.upload~v1_resumable POST /upload/v1/files?upload_protocol=resumable":                                                                                                true,
}

func TestResolveRecordedInboundMatchesDetect(t *testing.T) {
	checked := 0
	withQuery := map[string]bool{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ClientInbound {
			continue
		}
		for _, tmpl := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
			if tmpl == nil {
				continue
			}
			path, rawQuery, err := RenderPath(tmpl, sampleValues(tmpl))
			require.NoError(t, err, ep.Key)
			query, err := url.ParseQuery(rawQuery)
			require.NoError(t, err, ep.Key)
			if rawQuery != "" {
				withQuery[ep.Key+" "+string(ep.Method)+" "+path+"?"+rawQuery] = true
			}
			detected, err := Detect(DetectInput{Method: string(ep.Method), Path: path, Query: query, Body: detectBodyKind(ep)})
			require.NoError(t, err, "%s %s?%s", ep.Key, path, rawQuery)
			resolved, ok := ResolveRecordedInbound(string(ep.Method), path, AdapterFor(detected.Endpoint))
			if !ok || resolved.Key != detected.Endpoint.Key {
				got := ""
				if ok {
					got = resolved.Key
				}
				t.Errorf("%s %s %s?%s: detect %s, resolved %q", ep.Key, ep.Method, path, rawQuery, detected.Endpoint.Key, got)
			}
			checked++
		}
	}
	require.Positive(t, checked)
	require.Equal(t, queryDependentInbound, withQuery)

	_, ok := ResolveRecordedInbound(http.MethodPost, "/v1/messages", "anthropic-other")
	require.False(t, ok)
	_, ok = ResolveRecordedInbound(http.MethodPost, "/not/a/catalog/path", "anthropic")
	require.False(t, ok)
	_, ok = ResolveRecordedInbound(http.MethodDelete, "/v1/messages", "anthropic")
	require.False(t, ok)
	_, ok = ResolveRecordedInbound("", "", "")
	require.False(t, ok)
}

var siblingChosenInbound = map[string]bool{
	"GET ^/(?P<app>fal-ai/[^/:]+)/requests/(?P<request_id>[^/]+)$":        true,
	"GET ^/(?P<app>fal-ai/[^/:]+)/requests/(?P<request_id>[^/]+)/status$": true,
	"GET ^/v1/predictions/(?P<id>[^/]+)$":                                 true,
	"POST ^/(?P<model>fal-ai/[^/:]+)$":                                    true,
	"POST ^/(?P<model>fal-ai/[^/:]+/[^/:]+)$":                             true,
	"POST ^/(?P<model>fal-ai/[^/:]+/[^/:]+/[^/:]+)$":                      true,
	"POST ^/api/v1/services/aigc/multimodal-generation/generation$":       true,
	"POST ^/v1/predictions$":                                              true,
	"POST ^/v1/predictions/(?P<id>[^/]+)/cancel$":                         true,
	"POST ^/v1/projects/(?P<project>[^/]+)/locations/(?P<location>[^/]+)/publishers/anthropic/models/count-tokens:rawPredict$": true,
	"PUT ^/(?P<app>fal-ai/[^/:]+)/requests/(?P<request_id>[^/]+)/cancel$":                                                      true,
}

func TestRecordedInboundCandidatesCoverDetect(t *testing.T) {
	multiOperation := map[string]bool{}
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		if !ep.Eligibility.ClientInbound {
			continue
		}
		for _, tmpl := range []*catgen.PathTemplate{&ep.Template, ep.Streaming.StreamTemplate} {
			if tmpl == nil {
				continue
			}
			path, rawQuery, err := RenderPath(tmpl, sampleValues(tmpl))
			require.NoError(t, err, ep.Key)
			query, err := url.ParseQuery(rawQuery)
			require.NoError(t, err, ep.Key)
			var siblings []Detection
			detected, err := Detect(DetectInput{
				Method: string(ep.Method), Path: path, Query: query, Body: detectBodyKind(ep),
				Choose: func(s []Detection) (int, bool) {
					siblings = s
					return 0, false
				},
			})
			require.NoError(t, err, "%s %s?%s", ep.Key, path, rawQuery)
			reachable := []*catgen.Endpoint{detected.Endpoint}
			for _, s := range siblings {
				reachable = append(reachable, s.Endpoint)
			}
			for _, want := range reachable {
				candidates := RecordedInboundCandidates(string(ep.Method), path, AdapterFor(want))
				keys := make([]string, len(candidates))
				for i, c := range candidates {
					keys[i] = c.Key
				}
				require.Contains(t, keys, want.Key, "%s %s %s", ep.Key, ep.Method, path)
				resolved, ok := ResolveRecordedInbound(string(ep.Method), path, AdapterFor(want))
				require.True(t, ok)
				require.Equal(t, candidates[0].Key, resolved.Key)
				operations := map[string]bool{}
				for _, c := range candidates {
					operations[c.Operation] = true
				}
				if len(operations) > 1 {
					multiOperation[string(ep.Method)+" "+tmpl.Pattern.String()] = true
				}
			}
		}
	}
	require.Equal(t, siblingChosenInbound, multiOperation)
	require.Empty(t, RecordedInboundCandidates(http.MethodPost, "/not/a/catalog/path", "openaicompat"))
	require.Empty(t, RecordedInboundCandidates("", "/v1/images/edits", "openaicompat"))
}
