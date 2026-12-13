// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestfacts_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/catalog/requestfacts"
)

func TestMatchFeaturePathsArePlain(t *testing.T) {
	checked := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		for _, f := range ep.RequestFeatures {
			if f.Source != catgen.RequestFeatureSourceBody {
				continue
			}
			switch f.Extract {
			case catgen.RequestFeatureExtractPresent, catgen.RequestFeatureExtractExists, catgen.RequestFeatureExtractNonEmpty, catgen.RequestFeatureExtractCount:
			default:
				continue
			}
			for _, p := range f.Paths {
				require.True(t, catalog.IsPlainPath(p), "%s %s: %s", ep.Key, f.Feature, p.Path)
				checked++
			}
		}
	}
	require.Greater(t, checked, 100)
}

func TestMatchFeaturesDoNotCopyLargeValues(t *testing.T) {
	const size = 8 << 20
	escaped := strings.Repeat(`line \"quoted\"\n`, size/16)
	image := strings.Repeat("iVBORw0KGgoAAAANSUhEUgAA", size/24)
	cases := []struct {
		key, body string
		facts     map[catgen.RequestFeatureFeature]bool
	}{
		{key: quirkMessages, body: `{"model":"m","max_tokens":16,"system":"` + escaped + `","messages":[{"role":"user","content":"hi"}]}`},
		{key: quirkMessages, body: `{"model":"m","max_tokens":16,"messages":[{"role":"user","content":[{"type":"text","text":"look"},` +
			`{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + image + `"}}]}]}`,
			facts: map[catgen.RequestFeatureFeature]bool{catgen.RequestFeatureFeatureImageInput: true}},
		{key: quirkChat, body: `{"model":"m","messages":[{"role":"user","content":[{"type":"text","text":"look"},` +
			`{"type":"image_url","image_url":{"url":"data:image/png;base64,` + image + `"}}]}]}`,
			facts: map[catgen.RequestFeatureFeature]bool{catgen.RequestFeatureFeatureImageInput: true}},
		{key: responsesKeys[0], body: `{"model":"m","instructions":"` + escaped + `","input":"hi"}`},
		{key: responsesKeys[0], body: `{"model":"m","input":"` + escaped + `"}`},
		{key: responsesKeys[0], body: `{"model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"look"},` +
			`{"type":"input_image","image_url":"data:image/png;base64,` + image + `"}]}]}`,
			facts: map[catgen.RequestFeatureFeature]bool{catgen.RequestFeatureFeatureImageInput: true}},
		{key: quirkGemini, body: `{"contents":[{"role":"user","parts":[{"text":"look"},{"inlineData":{"mimeType":"image/png","data":"` + image + `"}}]}]}`},
	}
	for _, tc := range cases {
		ep, ok := catalog.EndpointByID(tc.key)
		require.True(t, ok, tc.key)
		u, err := url.Parse(defaultPath(catalog.AdapterFor(ep)))
		require.NoError(t, err)
		vars, _, matched := catalog.MatchEndpoint(ep, u.Path, u.Query())
		require.True(t, matched, tc.key)
		raw := []byte(tc.body)
		var (
			res        requestfacts.Result
			extractErr error
		)
		allocated := allocatedBytes(func() {
			res, extractErr = requestfacts.Extract(context.Background(), requestfacts.Request{Endpoint: ep, ContentType: "application/json", Body: raw, PathVars: vars, Query: u.Query()}, requestfacts.Options{})
		})
		require.NoError(t, extractErr, tc.key)
		for feature, want := range tc.facts {
			require.Equal(t, want, res.Facts[feature].Bool(), "%s %s", tc.key, feature)
		}
		require.Less(t, allocated, uint64(size/16), "%s allocated %d bytes for a %d-byte body", tc.key, allocated, len(raw))
	}
}
