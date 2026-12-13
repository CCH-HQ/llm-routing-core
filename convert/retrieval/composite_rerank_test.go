// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGoogleRankRecordIDsSurviveCompositeRoundTrip(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		ids  []string
	}{
		"string record id":       {body: `{"records":[{"id":"doc-a","score":0.5}]}`, ids: []string{"doc-a"}},
		"leading zero record id": {body: `{"records":[{"id":"007","score":0.5}]}`, ids: []string{"007"}},
		"unresolved record ids":  {body: `{"records":[{},{"id":0.1}]}`, ids: []string{"0", "0.1"}},
	} {
		resp, err := decodeGoogleRankResponse([]byte(tc.body), true)
		require.NoError(t, err, name)
		want, err := encodeGoogleRankResponse(resp)
		require.NoError(t, err, name)

		c, err := ResponseToComposite(resp, OperationRerankCreate)
		require.NoError(t, err, name)
		back, err := ResponseFromComposite(c)
		require.NoError(t, err, name)
		require.Equal(t, resp.Rerank.Results, back.Rerank.Results, name)

		got, err := encodeGoogleRankResponse(back)
		require.NoError(t, err, name)
		require.JSONEq(t, string(want), string(got), name)
		var ids []string
		for _, rec := range gjson.GetBytes(got, "records").Array() {
			ids = append(ids, rec.Get("id").String())
		}
		require.Equal(t, tc.ids, ids, name)
	}
}
