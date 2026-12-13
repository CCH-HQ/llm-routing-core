// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestfacts_test

import (
	"context"
	"net/url"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/catalog/requestfacts"
)

func TestTypeCheckedPathsArePlain(t *testing.T) {
	checked := 0
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		for _, f := range ep.RequestFeatures {
			if f.Source != catgen.RequestFeatureSourceBody {
				continue
			}
			elements := f.Extract == catgen.RequestFeatureExtractContains || f.Extract == catgen.RequestFeatureExtractContainsOther
			validation := f.Feature == catgen.RequestFeatureFeatureContainers || f.Feature == catgen.RequestFeatureFeatureDiscriminators
			if f.ValueType == "" && !elements && !validation {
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

func TestTypeChecksDoNotCopyLongStrings(t *testing.T) {
	const size = 8 << 20
	content := strings.Repeat(`line \"quoted\"\n`, size/16)
	cases := []struct{ key, body string }{
		{quirkMessages, `{"model":"m","max_tokens":16,"messages":[{"role":"user","content":"` + content + `"}]}`},
		{quirkChat, `{"model":"m","messages":[{"role":"user","content":"` + content + `"}]}`},
		{responsesKeys[0], `{"model":"m","input":[{"type":"message","role":"user","content":"` + content + `"}]}`},
		{responsesKeys[0], `{"model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"` + content + `"}]}]}`},
		{quirkGemini, `{"contents":[{"role":"user","parts":[{"text":"` + content + `"}]}]}`},
	}
	for _, tc := range cases {
		key, body := tc.key, tc.body
		ep, ok := catalog.EndpointByID(key)
		require.True(t, ok, key)
		u, err := url.Parse(defaultPath(catalog.AdapterFor(ep)))
		require.NoError(t, err)
		vars, _, matched := catalog.MatchEndpoint(ep, u.Path, u.Query())
		require.True(t, matched, key)
		raw := []byte(body)
		var extractErr error
		allocated := allocatedBytes(func() {
			_, extractErr = requestfacts.Extract(context.Background(), requestfacts.Request{Endpoint: ep, ContentType: "application/json", Body: raw, PathVars: vars, Query: u.Query()}, requestfacts.Options{})
		})
		require.NoError(t, extractErr, key)
		require.Less(t, allocated, uint64(size/16), "%s allocated %d bytes for a %d-byte content string", key, allocated, len(content))
	}
}

func allocatedBytes(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
