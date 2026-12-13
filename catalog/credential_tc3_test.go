// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	tccommon "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common"
	tchttp "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/http"
	tcprofile "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/common/profile"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestTC3OfficialWorkedExample(t *testing.T) {

	escaped := strings.NewReplacer("未", `\`+"u672a", "命", `\`+"u547d", "名", `\`+"u540d").Replace("未命名")
	payload := []byte(`{"Limit": 1, "Filters": [{"Values": ["` + escaped + `"], "Name": "instance-name"}]}`)
	require.Equal(t, "35e9c5b0e3ae67532d3c9f17ead6c90222632e5b1ff7f6e89887f1398934f064", sha256Hex(payload))
	r := tc3Request{
		Method: http.MethodPost,
		Path:   "/",
		Headers: map[string]string{
			"content-type": "application/json; charset=utf-8",
			"host":         "cvm.tencentcloudapi.com",
			"x-tc-action":  "DescribeInstances",
		},
		Signed:        tc3SignedHeaders,
		PayloadSHA256: sha256Hex(payload),
		At:            1551113065,
	}
	canonical := tc3CanonicalRequest(r)
	require.Equal(t, "POST\n/\n\ncontent-type:application/json; charset=utf-8\nhost:cvm.tencentcloudapi.com\nx-tc-action:describeinstances\n\ncontent-type;host;x-tc-action\n35e9c5b0e3ae67532d3c9f17ead6c90222632e5b1ff7f6e89887f1398934f064", canonical)
	require.Equal(t, "7019a55be8395899b900fb5564e4200d984910f34794a27cb3fb7d10ff6a1e84", sha256Hex([]byte(canonical)))
	toSign := tc3StringToSign(r, "2019-02-25/cvm/tc3_request")
	require.Equal(t, "TC3-HMAC-SHA256\n1551113065\n2019-02-25/cvm/tc3_request\n7019a55be8395899b900fb5564e4200d984910f34794a27cb3fb7d10ff6a1e84", string(toSign))
	signing, err := hex.DecodeString("b596b923aad85185e2d1f6659d2a062e0a86731226e021e61bfe06f7ed05f5af")
	require.NoError(t, err)
	require.Equal(t, "10b1a37a7301a02ca19a647ad722d5e43b4b3cff309d421d85b46093f6ab6c4f", hex.EncodeToString(hmacSHA256(signing, toSign)))
}

func TestTC3MatchesOfficialSDK(t *testing.T) {
	var (
		mu       sync.Mutex
		captured *http.Request
		body     []byte
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		captured, body = r.Clone(r.Context()), raw
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"Response":{"RequestId":"req-1","Status":"RUN"}}`)
	}))
	defer server.Close()

	const secretID, secretKey = "AKIDcchpTestSecretId", "cchpTestSecretKey0123456789"
	profile := tcprofile.NewClientProfile()
	profile.HttpProfile.Endpoint = strings.TrimPrefix(server.URL, "http://")
	profile.HttpProfile.Scheme = "HTTP"
	client := tccommon.NewCommonClient(tccommon.NewCredential(secretID, secretKey), "ap-guangzhou", profile)
	req := tchttp.NewCommonRequest("ai3d", "2025-05-13", "QueryHunyuanTo3DProJob")
	require.NoError(t, req.SetActionParameters(map[string]any{"JobId": "1357237233311637504"}))
	require.NoError(t, client.Send(req, tchttp.NewCommonResponse()))

	mu.Lock()
	defer mu.Unlock()
	at, err := strconv.ParseInt(captured.Header.Get(HeaderTCTimestamp), 10, 64)
	require.NoError(t, err)
	got := tc3Authorization(secretID, secretKey, "ai3d", tc3Request{
		Method:        captured.Method,
		Path:          captured.URL.EscapedPath(),
		Query:         captured.URL.RawQuery,
		Headers:       map[string]string{"content-type": captured.Header.Get("Content-Type"), "host": captured.Host},
		Signed:        []string{"content-type", "host"},
		PayloadSHA256: sha256Hex(body),
		At:            at,
	})
	require.Equal(t, captured.Header.Get("Authorization"), got)
}

func TestSignTC3(t *testing.T) {
	ep := &catgen.Endpoint{
		Key:        "hunyuan3d.model3d.get",
		Credential: catgen.Credential{HeaderName: "Authorization", Scheme: catgen.CredentialSchemeTc3HmacSha256, Service: "ai3d"},
		Parameters: []catgen.Parameter{
			{Name: HeaderTCAction, In: catgen.ParameterInHeader, Required: true, Default: "QueryHunyuanTo3DProJob", HasDefault: true},
			{Name: HeaderTCVersion, In: catgen.ParameterInHeader, Required: true, Default: "2025-05-13", HasDefault: true},
			{Name: HeaderTCRegion, In: catgen.ParameterInHeader, Required: true, Default: "ap-guangzhou", HasDefault: true},
		},
	}
	now := time.Unix(1760500000, 0)
	body := []byte(`{"JobId":"j-1"}`)
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set(HeaderTCRegion, "ap-shanghai")
	require.NoError(t, SignTC3(ep, "sid:skey", http.MethodPost, "https://ai3d.tencentcloudapi.com/", header, bytes.NewReader(body), now))
	require.Equal(t, "QueryHunyuanTo3DProJob", header.Get(HeaderTCAction))
	require.Equal(t, "2025-05-13", header.Get(HeaderTCVersion))
	require.Equal(t, "ap-shanghai", header.Get(HeaderTCRegion), "a region the client sent is kept")
	require.Equal(t, "1760500000", header.Get(HeaderTCTimestamp))
	want := tc3Authorization("sid", "skey", "ai3d", tc3Request{
		Method: http.MethodPost, Path: "/",
		Headers: map[string]string{"content-type": "application/json", "host": "ai3d.tencentcloudapi.com", "x-tc-action": "QueryHunyuanTo3DProJob"},
		Signed:  tc3SignedHeaders, PayloadSHA256: sha256Hex(body), At: 1760500000,
	})
	require.Equal(t, want, header.Get("Authorization"))
	require.True(t, strings.HasPrefix(want, "TC3-HMAC-SHA256 Credential=sid/2025-10-15/ai3d/tc3_request, SignedHeaders=content-type;host;x-tc-action, Signature="))

	require.ErrorIs(t, SignTC3(ep, "no-colon", http.MethodPost, "https://ai3d.tencentcloudapi.com/", http.Header{}, bytes.NewReader(body), now), ErrCredentialFormat)
	_, err := CredentialValue(ep.Credential, "sid:skey", now)
	require.ErrorIs(t, err, ErrRequestSigning, "a whole-request signature cannot be written as a fixed header value")

	sum := sha256.Sum256(body)
	require.Equal(t, hex.EncodeToString(sum[:]), sha256Hex(body))
}
