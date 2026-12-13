// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestsign

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func awsKey(t *testing.T, ak, sk, token, region string) string {
	t.Helper()
	m := map[string]string{
		"type":              catalog.CredentialTypeAWSSigV4,
		"access_key_id":     ak,
		"secret_access_key": sk,
	}
	if token != "" {
		m["session_token"] = token
	}
	if region != "" {
		m["region"] = region
	}
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	return string(raw)
}

func sigv4Endpoint(key, service string) *catgen.Endpoint {
	return &catgen.Endpoint{
		Key: key,
		Credential: catgen.Credential{
			HeaderName:  "Authorization",
			ValuePrefix: "",
			Scheme:      catgen.CredentialSchemeAwsSigv4,
			Service:     service,
		},
	}
}

func TestSigV4OfficialIAMWorkedExample(t *testing.T) {
	const (
		ak     = "AKIAIOSFODNN7EXAMPLE"
		sk     = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY" // #nosec G101 -- validated or intentional usage
		region = "us-east-1"
	)
	at := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)

	iamReq, err := http.NewRequest(http.MethodGet, "https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08", nil)
	require.NoError(t, err)
	iamReq.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	emptySum := sha256.Sum256(nil)
	emptyHash := hex.EncodeToString(emptySum[:])
	require.NoError(t, v4.NewSigner().SignHTTP(t.Context(), aws.Credentials{AccessKeyID: ak, SecretAccessKey: sk}, iamReq, emptyHash, "iam", region, at))
	iamParts, err := ParseSigV4Authorization(iamReq.Header.Get("Authorization"))
	require.NoError(t, err)
	require.Equal(t, "5d672d79c15b13162d9279b0855cfba6789a8edb4c82c400e06b5924a6f2b5d7", iamParts.Signature)

	ep := sigv4Endpoint("aws.iam.test", "iam")
	hdr := http.Header{"Content-Type": {"application/x-www-form-urlencoded; charset=utf-8"}}
	require.NoError(t, SignHeaders(ep, awsKey(t, ak, sk, "", region), http.MethodGet, "https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08", hdr, nil, at))
	require.Equal(t, "20150830T123600Z", hdr.Get(HeaderAMZDate))
	require.Equal(t, emptyHash, hdr.Get(HeaderAMZContentSHA256))

	parts, err := ParseSigV4Authorization(hdr.Get("Authorization"))
	require.NoError(t, err)
	require.Equal(t, []string{"content-type", "host", "x-amz-content-sha256", "x-amz-date"}, parts.SignedHeaders)

	verifyReq, err := http.NewRequest(http.MethodGet, "https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08", nil)
	require.NoError(t, err)
	verifyReq.Header = hdr.Clone()
	require.NoError(t, VerifySigV4Request(verifyReq, nil, catalog.AWSSigV4Credentials{AccessKeyID: ak, SecretAccessKey: sk}, "iam", region, at))
}

func TestExtractAWSRegion(t *testing.T) {
	cases := []struct {
		host   string
		region string
		ok     bool
	}{
		{"bedrock-runtime.us-east-1.amazonaws.com", "us-east-1", true},
		{"bedrock-runtime-fips.us-west-2.amazonaws.com", "us-west-2", true},
		{"bedrock-runtime.eu-central-1.amazonaws.com:443", "eu-central-1", true},
		{"bedrock-mantle.us-east-1.api.aws", "us-east-1", true},
		{"bedrock-agent-runtime.ap-northeast-1.amazonaws.com", "ap-northeast-1", true},
		{"polly.eu-west-1.amazonaws.com", "eu-west-1", true},
		{"transcribe.cn-northwest-1.amazonaws.com.cn", "cn-northwest-1", true},
		{"transcribestreaming.us-gov-west-1.amazonaws.com", "us-gov-west-1", true},
		{"comprehend.us-east-2.amazonaws.com", "us-east-2", true},
		{"bedrock.amazonaws.com", "", false},
		{"127.0.0.1:8080", "", false},
		{"gateway.internal.example.com", "", false},
	}
	for _, tc := range cases {
		got, ok := ExtractAWSRegion(tc.host)
		require.Equal(t, tc.ok, ok, tc.host)
		require.Equal(t, tc.region, got, tc.host)
	}
}

func TestSigV4ServicesDoubleEncodedARNAndSessionToken(t *testing.T) {
	const (
		ak  = "ASIAIOSFODNN7EXAMPLE"
		sk  = "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY" // #nosec G101 -- validated or intentional usage
		tok = "IQoJb3JpZ2luX2VjEJf//////////wEaCXVzLWVhc3QtMSJGMEQCI"
	)
	now := time.Date(2026, 11, 14, 9, 30, 0, 0, time.UTC)

	services := []struct {
		service string
		url     string
		region  string
		headers map[string]string
		body    string
	}{
		{
			service: "bedrock",
			url:     "https://bedrock-runtime.us-east-1.amazonaws.com/model/arn%3Aaws%3Abedrock%3Aus-east-1%3A123456789012%3Ainference-profile%2Fus.anthropic.claude-sonnet-4-5-20250929-v1%3A0/converse",
			region:  "us-east-1",
			headers: map[string]string{"Content-Type": "application/json"},
			body:    `{"messages":[{"role":"user","content":[{"text":"hello"}]}]}`,
		},
		{
			service: "bedrock-mantle",
			url:     "https://bedrock-mantle.us-west-2.api.aws/anthropic/v1/messages",
			region:  "us-west-2",
			headers: map[string]string{"Content-Type": "application/json", "Anthropic-Version": "2023-06-01"},
			body:    `{"model":"us.anthropic.claude-sonnet-4-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`,
		},
		{
			service: "polly",
			url:     "https://polly.eu-west-1.amazonaws.com/v1/speech",
			region:  "eu-west-1",
			headers: map[string]string{"Content-Type": "application/json"},
			body:    `{"OutputFormat":"mp3","Text":"Hello world","VoiceId":"Joanna"}`,
		},
		{
			service: "transcribe",
			url:     "https://transcribe.ap-northeast-1.amazonaws.com/",
			region:  "ap-northeast-1",
			headers: map[string]string{"Content-Type": "application/x-amz-json-1.1", "X-Amz-Target": "Transcribe.StartTranscriptionJob"},
			body:    `{"TranscriptionJobName":"job-1","Media":{"MediaFileUri":"https://example.com/a.wav"}}`,
		},
		{
			service: "comprehend",
			url:     "https://comprehend.us-east-1.amazonaws.com/",
			region:  "us-east-1",
			headers: map[string]string{"Content-Type": "application/x-amz-json-1.1", "X-Amz-Target": "Comprehend_20171127.DetectToxicContent"},
			body:    `{"LanguageCode":"en","TextSegments":[{"Text":"benign text"}]}`,
		},
	}

	for _, tc := range services {
		t.Run(tc.service, func(t *testing.T) {
			ep := sigv4Endpoint("test."+tc.service, tc.service)
			req, err := http.NewRequest(http.MethodPost, tc.url, strings.NewReader(tc.body))
			require.NoError(t, err)
			for k, v := range tc.headers {
				req.Header.Set(k, v)
			}

			req.Header.Set("Authorization", "Bearer stale-client-key")
			req.Header.Set("X-Amz-Date", "19990101T000000Z")
			req.Header.Set("X-Amz-Security-Token", "stale-token")
			req.Header.Set("Connection", "keep-alive")
			req.Header.Set("User-Agent", "cchp-gateway/1.0")
			req.Header.Set("X-Amzn-Trace-Id", "Root=1-00000000-000000000000000000000000")

			key := awsKey(t, ak, sk, tok, "")
			require.NoError(t, SignRequest(req, []byte(tc.body), ep, key, now))

			if tc.service == "bedrock" {
				require.Contains(t, req.URL.EscapedPath(), "inference-profile%2Fus.anthropic.claude-sonnet-4-5-20250929-v1%3A0")
			}

			parts, err := ParseSigV4Authorization(req.Header.Get("Authorization"))
			require.NoError(t, err)
			require.Equal(t, tc.service, parts.Service)
			require.Equal(t, tc.region, parts.Region)
			require.Equal(t, tok, req.Header.Get(HeaderAMZSecurityToken))
			require.NotContains(t, parts.SignedHeaders, "connection")
			require.NotContains(t, parts.SignedHeaders, "user-agent")
			require.NotContains(t, parts.SignedHeaders, "x-amzn-trace-id")
			require.Contains(t, parts.SignedHeaders, "x-amz-content-sha256")
			require.Contains(t, parts.SignedHeaders, "x-amz-security-token")

			sdkReq, err := http.NewRequest(http.MethodPost, tc.url, strings.NewReader(tc.body))
			require.NoError(t, err)
			sdkReq.ContentLength = 0
			for k, v := range tc.headers {
				sdkReq.Header.Set(k, v)
			}
			sum := sha256.Sum256([]byte(tc.body))
			bodyHash := hex.EncodeToString(sum[:])
			sdkReq.Header.Set(HeaderAMZContentSHA256, bodyHash)
			require.NoError(t, v4.NewSigner().SignHTTP(t.Context(), aws.Credentials{
				AccessKeyID: ak, SecretAccessKey: sk, SessionToken: tok,
			}, sdkReq, bodyHash, tc.service, tc.region, now))
			require.Equal(t, sdkReq.Header.Get("Authorization"), req.Header.Get("Authorization"))

			creds := catalog.AWSSigV4Credentials{AccessKeyID: ak, SecretAccessKey: sk, SessionToken: tok}
			require.NoError(t, VerifySigV4Request(req, []byte(tc.body), creds, tc.service, tc.region, now))

			require.ErrorIs(t, VerifySigV4Request(req, []byte(tc.body+" "), creds, tc.service, tc.region, now), errSigV4Authorization)
			require.ErrorIs(t, VerifySigV4Request(req, []byte(tc.body), creds, "wrong-service", tc.region, now), errSigV4Authorization)
		})
	}

	ep := sigv4Endpoint("test.local", "bedrock")
	var verifiedErr error
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			verifiedErr = readErr
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		verifiedErr = VerifySigV4Request(r, b, catalog.AWSSigV4Credentials{AccessKeyID: ak, SecretAccessKey: sk}, "bedrock", "us-east-1", now)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	noRegionReq, err := http.NewRequest(http.MethodPost, srv.URL+"/model/amazon.nova-pro-v1%3A0/converse", nil)
	require.NoError(t, err)
	require.ErrorIs(t, SignRequest(noRegionReq, []byte(`{}`), ep, awsKey(t, ak, sk, "", ""), now), catalog.ErrCredentialFormat)

	body := `{"messages":[{"role":"user","content":[{"text":"ping"}]}]}`
	signedReq, err := http.NewRequest(http.MethodPost, srv.URL+"/model/amazon.nova-pro-v1%3A0/converse", strings.NewReader(body))
	require.NoError(t, err)
	signedReq.Header.Set("Content-Type", "application/json")
	require.NoError(t, SignRequest(signedReq, []byte(body), ep, awsKey(t, ak, sk, "", "us-east-1"), now))
	resp, err := srv.Client().Do(signedReq)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.NoError(t, verifiedErr)
}

func TestSigV4CredentialFitsEndpoint(t *testing.T) {
	sigv4Cred := sigv4Endpoint("test.bedrock", "bedrock").Credential
	bearerCred := catgen.Credential{HeaderName: "Authorization", ValuePrefix: "Bearer ", Scheme: catgen.CredentialSchemeAPIKey}
	bceCred := catgen.Credential{HeaderName: "Authorization", Scheme: catgen.CredentialSchemeBceAuthV1}

	require.True(t, catalog.CredentialFitsEndpoint(sigv4Cred, catalog.CredentialTypeAWSSigV4))
	require.False(t, catalog.CredentialFitsEndpoint(sigv4Cred, catalog.CredentialTypeAPIKey))
	require.False(t, catalog.CredentialFitsEndpoint(sigv4Cred, catalog.CredentialTypeBCEAKSK))

	require.True(t, catalog.CredentialFitsEndpoint(bearerCred, catalog.CredentialTypeAPIKey))
	require.False(t, catalog.CredentialFitsEndpoint(bearerCred, catalog.CredentialTypeAWSSigV4))
	require.False(t, catalog.CredentialFitsEndpoint(bceCred, catalog.CredentialTypeAWSSigV4))
}
