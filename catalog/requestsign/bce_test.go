// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestsign

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func bceKey(t *testing.T, accessKeyID, secretAccessKey string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]string{"type": catalog.CredentialTypeBCEAKSK, "access_key_id": accessKeyID, "secret_access_key": secretAccessKey})
	require.NoError(t, err)
	return string(raw)
}

func TestBCEOfficialWorkedExample(t *testing.T) {
	at, err := time.Parse(time.RFC3339, "2015-04-27T08:23:49Z")
	require.NoError(t, err)
	query := url.Values{"partNumber": {"9"}, "uploadId": {"a44cc9bab11cbd156984767aad637851"}}
	headers := map[string]string{
		"Host":           "bj.bcebos.com",
		"Content-Type":   "text/plain",
		"Content-Length": "8",
		"Content-Md5":    "NFzcPqhviddjRNnSOGo4rw==",
		"x-bce-date":     "2015-04-27T08:23:49Z",
	}
	signed := map[string]struct{}{"host": {}, "content-length": {}, "content-type": {}, "content-md5": {}}
	authorization, err := BCEAuthorization(strings.Repeat("a", 32), strings.Repeat("b", 32), http.MethodPut, "/v1/test/myfolder/readme.txt", query, headers, signed, at)
	require.NoError(t, err)
	parts, err := ParseBCEAuthorization(authorization)
	require.NoError(t, err)
	require.Equal(t, "d74a04362e6a848f5b39b15421cb449427f419c95a480fd6b8cf9fc783e2999e", parts.Signature)
	require.Equal(t, strings.Repeat("a", 32), parts.AccessKeyID)
	require.Equal(t, at, parts.Timestamp)
	require.Equal(t, 1800, parts.ExpireSeconds)
	require.Equal(t, []string{"content-length", "content-md5", "content-type", "host", "x-bce-date"}, parts.SignedHeaders)
}

func bceEndpoint(t *testing.T, key string) *catgen.Endpoint {
	t.Helper()
	ep, ok := catalog.Endpoint(key)
	require.True(t, ok, key)
	require.Equal(t, catgen.CredentialSchemeBceAuthV1, ep.Credential.Scheme)
	return ep
}

func TestBCESignedRequestVerifies(t *testing.T) {
	const ak, sk = "ak-vod-test", "sk-vod-test"
	now := time.Date(2026, 10, 26, 8, 0, 0, 0, time.UTC)
	var verified []error
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		verified = append(verified, VerifyBCERequest(r, ak, sk, now))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()

	for _, tc := range []struct {
		key, method, path string
		body              string
	}{
		{key: "baiduvod.video.generate~v2_aksk", method: http.MethodPost, path: "/v2/aigc/minimax/v2/video_generation", body: `{"model":"MiniMax-H3"}`},
		{key: "baiduvod.video.get~aksk", method: http.MethodGet, path: "/v2/aigc/minimax/v1/query/video_generation?task_id=tsk-abc"},
		{key: "baiduvod.video.cancel~v2_aksk", method: http.MethodDelete, path: "/v2/aigc/minimax/v2/video_generation/tsk-abc"},
		{key: "baiduvod.video.get~task_aksk", method: http.MethodGet, path: "/v2/tasks/tsk-abc"},
	} {
		ep := bceEndpoint(t, tc.key)
		req, err := http.NewRequest(tc.method, server.URL+tc.path, strings.NewReader(tc.body))
		require.NoError(t, err)
		if tc.body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		require.NoError(t, SignRequest(req, []byte(tc.body), ep, bceKey(t, ak, sk), now))
		require.Equal(t, "2026-10-26T08:00:00Z", req.Header.Get(HeaderBCEDate))
		parts, err := ParseBCEAuthorization(req.Header.Get("Authorization"))
		require.NoError(t, err)
		want := []string{"host", "x-bce-date"}
		if tc.body != "" {
			want = []string{"content-type", "host", "x-bce-date"}
		}
		require.Equal(t, want, parts.SignedHeaders, tc.key)
		resp, err := server.Client().Do(req)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}
	require.Len(t, verified, 4)
	for i, err := range verified {
		require.NoError(t, err, "request %d", i)
	}

	ep := bceEndpoint(t, "baiduvod.video.get~v2_aksk")
	signed := func() *http.Request {
		req := httptest.NewRequest(http.MethodGet, "http://vod.bj.baidubce.com/v2/aigc/minimax/v2/query/video_generation/tsk-abc", nil)
		require.NoError(t, SignRequest(req, nil, ep, bceKey(t, ak, sk), now))
		return req
	}
	require.NoError(t, VerifyBCERequest(signed(), ak, sk, now))
	tampered := signed()
	tampered.URL.Path = "/v2/aigc/minimax/v2/query/video_generation/tsk-other"
	require.ErrorIs(t, VerifyBCERequest(tampered, ak, sk, now), errBCEAuthorization)
	tampered = signed()
	tampered.Method = http.MethodDelete
	require.ErrorIs(t, VerifyBCERequest(tampered, ak, sk, now), errBCEAuthorization)
	tampered = signed()
	tampered.Header.Set(HeaderBCEDate, "2026-10-26T08:00:01Z")
	require.ErrorIs(t, VerifyBCERequest(tampered, ak, sk, now), errBCEAuthorization)
	require.ErrorIs(t, VerifyBCERequest(signed(), ak, "other-sk", now), errBCEAuthorization)
	require.ErrorIs(t, VerifyBCERequest(signed(), ak, sk, now.Add(time.Hour)), errBCEAuthorization)
}

func TestBCECredentialFormat(t *testing.T) {
	now := time.Now()
	ep := bceEndpoint(t, "baiduvod.video.generate~aksk")
	req := httptest.NewRequest(http.MethodPost, "https://vod.bj.baidubce.com/v2/aigc/minimax/v1/video_generation", nil)
	require.ErrorIs(t, SignRequest(req, nil, ep, "bce-v3/ALTAK-plain", now), catalog.ErrCredentialFormat)
	require.ErrorIs(t, SignRequest(req, nil, ep, `{"type":"bce_ak_sk","access_key_id":"ak"}`, now), catalog.ErrCredentialFormat)
	require.ErrorIs(t, catalog.ValidateCredential(`{"type":"bce_ak_sk","access_key_id":"ak"}`), catalog.ErrCredentialFormat)
	require.NoError(t, catalog.ValidateCredential(bceKey(t, "ak", "sk")))
	require.Equal(t, "ak", catalog.CredentialIdentity(bceKey(t, "ak", "sk")))
	require.Equal(t, catalog.CredentialTypeBCEAKSK, catalog.CredentialType(bceKey(t, "ak", "sk")))

	bearer, ok := catalog.Endpoint("baiduvod.video.generate")
	require.True(t, ok)
	err := catalog.ApplyCredentialContext(t.Context(), http.Header{}, bearer.Credential, bceKey(t, "ak", "sk"), now)
	require.ErrorIs(t, err, catalog.ErrCredentialFormat)
	_, err = catalog.CredentialValue(ep.Credential, "x", now)
	require.True(t, errors.Is(err, catalog.ErrRequestSigning))

	require.True(t, catalog.CredentialFitsEndpoint(ep.Credential, catalog.CredentialTypeBCEAKSK))
	require.False(t, catalog.CredentialFitsEndpoint(ep.Credential, catalog.CredentialTypeAPIKey))
	require.True(t, catalog.CredentialFitsEndpoint(bearer.Credential, catalog.CredentialTypeAPIKey))
	require.False(t, catalog.CredentialFitsEndpoint(bearer.Credential, catalog.CredentialTypeBCEAKSK))
}

func TestSignHeadersEmptyKeyAndPlainEndpoints(t *testing.T) {
	now := time.Unix(1760500000, 0)
	for _, key := range []string{"hunyuan3d.model3d.generate", "baiduvod.video.generate~v2_aksk"} {
		ep := catalog.MustEndpoint(key)
		header := http.Header{}
		require.NoError(t, SignHeaders(ep, "", http.MethodPost, "https://example.com/", header, []byte(`{}`), now), key)
		require.Empty(t, header, "%s: an empty key leaves the request unauthenticated", key)
	}
	plain := catalog.MustEndpoint("minimax.video.generate")
	require.Error(t, SignHeaders(plain, "sk-1", http.MethodPost, "https://example.com/", http.Header{}, nil, now))
}
