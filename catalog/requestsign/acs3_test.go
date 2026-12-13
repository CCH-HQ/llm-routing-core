// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestsign

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func aliyunKey(t *testing.T, ak, sk, securityToken string) string {
	t.Helper()
	doc := map[string]string{
		"type":              catalog.CredentialTypeAliyunAKSK,
		"access_key_id":     ak,
		"secret_access_key": sk,
	}
	if securityToken != "" {
		doc["security_token"] = securityToken
	}
	raw, err := json.Marshal(doc)
	require.NoError(t, err)
	return string(raw)
}

// TestACS3OfficialOpenAPIUtilVector verifies exact byte-for-byte parity with the official
// Alibaba Cloud Go SDK test vector in github.com/alibabacloud-go/openapi-util/service/service_test.go.
func TestACS3OfficialOpenAPIUtilVector(t *testing.T) {
	query := url.Values{
		"test":  {"ok"},
		"empty": {""},
	}
	headers := http.Header{
		"x-acs-test": {"http"},
		"x-acs-TEST": {"https"},
	}
	payloadHash := "55e12e91650d2fec56ec74e1d3e4ddbfce2ef3a65890c2a19ecf88a307e76a23"

	got := ACS3Authorization("acesskey", "secret", "", "", query, headers, payloadHash)
	want := "ACS3-HMAC-SHA256 Credential=acesskey,SignedHeaders=x-acs-test,Signature=4ab59fffe3c5738ff8a2729f90cc04fe18b02a4b15b2102cbaf92f9ff3df2ea3"
	require.Equal(t, want, got)
}

func TestACS3QueryEncodingRFC3986(t *testing.T) {
	// Verify space -> %20 (not +), * -> %2A, ~ stays unescaped, sorted ascending by key.
	q := url.Values{
		"ZParam": {"hello world*~"},
		"AParam": {`{"Prompt":"a cat & dog"}`},
		"Empty":  {""},
	}
	got := acs3CanonicalQuery(q)
	want := "AParam=%7B%22Prompt%22%3A%22a%20cat%20%26%20dog%22%7D&Empty=&ZParam=hello%20world%2A~"
	require.Equal(t, want, got)
}

func TestACS3SignAndVerifyYikeEndpoints(t *testing.T) {
	ep, ok := catalog.EndpointByID("aliyun_yike.video.generate")
	require.True(t, ok, "aliyun_yike.video.generate must exist in catalog")
	require.Equal(t, catgen.CredentialSchemeAcs3HmacSha256, ep.Credential.Scheme)

	origNonce := acs3NonceGenerator
	acs3NonceGenerator = func() (string, error) { return "0123456789abcdef0123456789abcdef", nil }
	t.Cleanup(func() { acs3NonceGenerator = origNonce })

	now := time.Date(2026, 7, 7, 12, 34, 56, 0, time.UTC)
	ak, sk := "LTAI5tTestAccessKeyId", "TestSecretAccessKeyValue123456"

	t.Run("empty body RPC POST with query params", func(t *testing.T) {
		u := "https://yike.cn-shanghai.aliyuncs.com/?Model=happyhorse-1.1&JobType=text_to_video&Input=%7B%22Prompt%22%3A%22a+sunrise+over+mountains%22%7D"
		req, err := http.NewRequest(http.MethodPost, u, nil)
		require.NoError(t, err)

		require.NoError(t, SignRequest(req, nil, ep, aliyunKey(t, ak, sk, ""), now))

		require.Equal(t, "SubmitVideoGenerationJob", req.Header.Get(HeaderACSAction))
		require.Equal(t, "2026-07-07", req.Header.Get(HeaderACSVersion))
		require.Equal(t, "2026-07-07T12:34:56Z", req.Header.Get(HeaderACSDate))
		require.Equal(t, "0123456789abcdef0123456789abcdef", req.Header.Get(HeaderACSSignatureNonce))
		require.Equal(t, acs3EmptyPayloadHash, req.Header.Get(HeaderACSContentSHA256))
		require.Empty(t, req.Header.Get(HeaderACSSecurityToken))

		parts, err := ParseACS3Authorization(req.Header.Get("Authorization"))
		require.NoError(t, err)
		require.Equal(t, ak, parts.AccessKeyID)
		require.Equal(t, []string{"host", "x-acs-action", "x-acs-content-sha256", "x-acs-date", "x-acs-signature-nonce", "x-acs-version"}, parts.SignedHeaders)

		creds := catalog.AliyunAKSKCredentials{AccessKeyID: ak, SecretAccessKey: sk}
		require.NoError(t, VerifyACS3Request(req, nil, creds, now))

		// Tampering query fails verification.
		tampered := req.Clone(req.Context())
		q := tampered.URL.Query()
		q.Set("Model", "other-model")
		tampered.URL.RawQuery = q.Encode()
		require.ErrorIs(t, VerifyACS3Request(tampered, nil, creds, now), errACS3Authorization)

		// Wrong secret fails verification.
		require.ErrorIs(t, VerifyACS3Request(req, nil, catalog.AliyunAKSKCredentials{AccessKeyID: ak, SecretAccessKey: "wrong"}, now), errACS3Authorization)

		// Clock skew outside +/-15m fails verification.
		require.ErrorIs(t, VerifyACS3Request(req, nil, creds, now.Add(20*time.Minute)), errACS3Authorization)
	})

	t.Run("non-empty body and STS security token", func(t *testing.T) {
		body := []byte(`{"example":"payload"}`)
		req, err := http.NewRequest(http.MethodPost, "https://yike.cn-shanghai.aliyuncs.com/?JobId=ag_123", bytes.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")

		sts := "CAIS+wJ1q6Ft5B2yfSjIr5f..."
		require.NoError(t, SignRequest(req, body, ep, aliyunKey(t, ak, sk, sts), now))

		require.Equal(t, sts, req.Header.Get(HeaderACSSecurityToken))
		require.Equal(t, acs3SHA256Hex(body), req.Header.Get(HeaderACSContentSHA256))

		parts, err := ParseACS3Authorization(req.Header.Get("Authorization"))
		require.NoError(t, err)
		require.Contains(t, parts.SignedHeaders, "content-type")
		require.Contains(t, parts.SignedHeaders, HeaderACSSecurityToken)

		creds := catalog.AliyunAKSKCredentials{AccessKeyID: ak, SecretAccessKey: sk, SecurityToken: sts}
		require.NoError(t, VerifyACS3Request(req, body, creds, now))

		// Body tamper fails verification.
		require.ErrorIs(t, VerifyACS3Request(req, []byte(`{"example":"tampered"}`), creds, now), errACS3Authorization)

		// Missing expected STS token fails verification.
		require.ErrorIs(t, VerifyACS3Request(req, body, catalog.AliyunAKSKCredentials{AccessKeyID: ak, SecretAccessKey: sk}, now), errACS3Authorization)
	})

	t.Run("credential validation and endpoint fit", func(t *testing.T) {
		validKey := aliyunKey(t, ak, sk, "")
		require.NoError(t, catalog.ValidateCredential(validKey))
		require.Equal(t, catalog.CredentialTypeAliyunAKSK, catalog.CredentialType(validKey))
		require.Equal(t, ak, catalog.CredentialIdentity(validKey))

		require.ErrorIs(t, catalog.ValidateCredential(`{"type":"aliyun_ak_sk","access_key_id":"only-ak"}`), catalog.ErrCredentialFormat)
		require.ErrorIs(t, SignRequest(&http.Request{Method: http.MethodPost, URL: &url.URL{Scheme: "https", Host: "yike.cn-shanghai.aliyuncs.com", Path: "/"}, Header: http.Header{}}, nil, ep, "plain-api-key", now), catalog.ErrCredentialFormat)

		require.True(t, catalog.CredentialFitsEndpoint(ep.Credential, catalog.CredentialTypeAliyunAKSK))
		require.False(t, catalog.CredentialFitsEndpoint(ep.Credential, catalog.CredentialTypeAPIKey))
		require.False(t, catalog.CredentialFitsEndpoint(ep.Credential, catalog.CredentialTypeBCEAKSK))

		bearer := catgen.Credential{HeaderName: "Authorization", ValuePrefix: "Bearer ", Scheme: catgen.CredentialSchemeAPIKey}
		require.False(t, catalog.CredentialFitsEndpoint(bearer, catalog.CredentialTypeAliyunAKSK))
	})

	t.Run("canonical URI preserves literal plus in escaped path", func(t *testing.T) {
		require.Equal(t, "/v1+beta/rpc%20path/%2A/~user", acs3CanonicalURI("/v1+beta/rpc%20path/*/%7Euser"))
		req := &http.Request{
			Method: http.MethodPost,
			URL:    &url.URL{Scheme: "https", Host: "proxy.example.com", Path: "/v1+beta/"},
			Header: http.Header{},
		}
		require.NoError(t, SignRequest(req, nil, ep, aliyunKey(t, ak, sk, ""), now))
		require.NoError(t, VerifyACS3Request(req, nil, catalog.AliyunAKSKCredentials{AccessKeyID: ak, SecretAccessKey: sk}, now))
	})
}
