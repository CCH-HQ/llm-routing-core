package catalog

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var bearer = catgen.Credential{HeaderName: "Authorization", ValuePrefix: "Bearer ", Scheme: catgen.CredentialSchemeAPIKey}

type tokenServer struct {
	server  *httptest.Server
	issued  atomic.Int64
	expires int
}

func (s *tokenServer) handle(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	switch r.Form.Get("grant_type") {
	case "urn:ietf:params:oauth:grant-type:jwt-bearer":
		if r.Form.Get("assertion") == "" {
			http.Error(w, "missing assertion", http.StatusBadRequest)
			return
		}
	case "client_credentials":
		if r.Form.Get("client_secret") != "entra-secret" || !strings.Contains(r.Form.Get("scope"), "ai.azure.com") {
			http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
			return
		}
	default:
		http.Error(w, "unsupported grant", http.StatusBadRequest)
		return
	}
	n := s.issued.Add(1)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"access_token": "token-" + string(rune('0'+n)), "token_type": "Bearer", "expires_in": s.expires, "ext_expires_in": s.expires,
	})
}

func serviceAccountJSON(t *testing.T, tokenURI string) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "proj-1", "private_key_id": uuid.NewString(),
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "svc@proj-1.iam.gserviceaccount.com", "client_id": "1", "token_uri": tokenURI,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(doc)
}

func TestServiceAccountTokenCachedAndRefreshed(t *testing.T) {
	ts := &tokenServer{expires: 3600}
	ts.server = httptest.NewServer(http.HandlerFunc(ts.handle))
	t.Cleanup(ts.server.Close)
	t.Cleanup(allowCustomTokenEndpointForTest(ts.server.URL + "/token"))
	key := serviceAccountJSON(t, ts.server.URL+"/token")
	if CredentialType(key) != CredentialTypeGCPServiceAccount || CredentialProjectID(key) != "proj-1" {
		t.Fatalf("credential type = %q project = %q", CredentialType(key), CredentialProjectID(key))
	}
	if err := ValidateCredential(key); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for range 3 {
		headers := http.Header{}
		if err := ApplyCredentialContext(ctx, headers, bearer, key, time.Now()); err != nil {
			t.Fatal(err)
		}
		if headers.Get("Authorization") != "Bearer token-1" {
			t.Fatalf("Authorization = %q", headers.Get("Authorization"))
		}
	}
	if n := ts.issued.Load(); n != 1 {
		t.Fatalf("token endpoint called %d times, want 1 (cached)", n)
	}

	short := &tokenServer{expires: 5}
	short.server = httptest.NewServer(http.HandlerFunc(short.handle))
	t.Cleanup(short.server.Close)
	t.Cleanup(allowCustomTokenEndpointForTest(short.server.URL + "/token"))
	shortKey := serviceAccountJSON(t, short.server.URL+"/token")
	for range 2 {
		if err := ApplyCredentialContext(ctx, http.Header{}, bearer, shortKey, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if n := short.issued.Load(); n != 2 {
		t.Fatalf("short-lived token endpoint called %d times, want 2 (refreshed)", n)
	}

	rejecting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
	}))
	t.Cleanup(rejecting.Close)
	t.Cleanup(allowCustomTokenEndpointForTest(rejecting.URL + "/token"))
	headers := http.Header{}
	err := ApplyCredentialContext(ctx, headers, bearer, serviceAccountJSON(t, rejecting.URL+"/token"), time.Now())
	if !errors.Is(err, ErrCredentialExchange) || headers.Get("Authorization") != "" {
		t.Fatalf("rejected exchange: err = %v, headers = %v", err, headers)
	}
}

func TestAzureCredentials(t *testing.T) {
	ctx := context.Background()
	headers := http.Header{"Authorization": {"Bearer stale"}}
	if err := ApplyCredentialContext(ctx, headers, bearer, `{"type":"azure_api_key","api_key":"azure-key"}`, time.Now()); err != nil {
		t.Fatal(err)
	}
	if headers.Get("api-key") != "azure-key" || headers.Get("Authorization") != "" {
		t.Fatalf("azure api-key headers = %v", headers)
	}

	ts := &tokenServer{expires: 3600}
	mux := http.NewServeMux()
	ts.server = httptest.NewTLSServer(mux)
	t.Cleanup(ts.server.Close)
	mux.HandleFunc("GET /tenant-1/v2.0/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token_endpoint":         ts.server.URL + "/tenant-1/oauth2/v2.0/token",
			"authorization_endpoint": ts.server.URL + "/tenant-1/oauth2/v2.0/authorize",
			"issuer":                 ts.server.URL + "/tenant-1/v2.0",
		})
	})
	mux.HandleFunc("POST /tenant-1/oauth2/v2.0/token", ts.handle)
	azureTransport = ts.server.Client()
	t.Cleanup(func() { azureTransport = nil })
	t.Cleanup(allowCustomTokenEndpointForTest(ts.server.URL))
	doc := `{"type":"azure_entra","tenant_id":"tenant-1","client_id":"client-1","client_secret":"entra-secret","authority_host":"` + ts.server.URL + `"}`
	if err := ValidateCredential(doc); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		headers := http.Header{}
		if err := ApplyCredentialContext(ctx, headers, bearer, doc, time.Now()); err != nil {
			t.Fatal(err)
		}
		if headers.Get("Authorization") != "Bearer token-1" {
			t.Fatalf("entra Authorization = %q", headers.Get("Authorization"))
		}
	}
	if n := ts.issued.Load(); n != 1 {
		t.Fatalf("entra token endpoint called %d times, want 1", n)
	}
	wrong := `{"type":"azure_entra","tenant_id":"tenant-1","client_id":"client-1","client_secret":"wrong","authority_host":"` + ts.server.URL + `"}`
	if err := ApplyCredentialContext(ctx, http.Header{}, bearer, wrong, time.Now()); !errors.Is(err, ErrCredentialExchange) {
		t.Fatalf("wrong client secret err = %v", err)
	}
}

func TestVolcSpeechHeaders(t *testing.T) {
	ctx := context.Background()
	legacy := `{"type":"volc_speech","app_key":"app","access_key":"access","resource_id":"volc.speech.dialog"}`
	first, second := http.Header{}, http.Header{}
	for _, h := range []http.Header{first, second} {
		if err := ApplyCredentialContext(ctx, h, bearer, legacy, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if first.Get("X-Api-App-Key") != "app" || first.Get("X-Api-Access-Key") != "access" || first.Get("X-Api-Resource-Id") != "volc.speech.dialog" || first.Get("Authorization") != "" {
		t.Fatalf("legacy headers = %v", first)
	}
	if _, err := uuid.Parse(first.Get("X-Api-Request-Id")); err != nil || first.Get("X-Api-Request-Id") == second.Get("X-Api-Request-Id") {
		t.Fatalf("request ids = %q, %q", first.Get("X-Api-Request-Id"), second.Get("X-Api-Request-Id"))
	}
	console := http.Header{}
	if err := ApplyCredentialContext(ctx, console, bearer, `{"type":"volc_speech","api_key":"new-key","resource_id":"volc.speech.dialog"}`, time.Now()); err != nil {
		t.Fatal(err)
	}
	if console.Get("X-Api-Key") != "new-key" || console.Get("X-Api-App-Key") != "" {
		t.Fatalf("console headers = %v", console)
	}

	task := http.Header{"X-Api-Request-Id": {"0b6c7f2e-5d3a-4c1e-9f0a-2b7d8e9c1a34"}}
	if err := ApplyCredentialContext(ctx, task, bearer, legacy, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := task.Get("X-Api-Request-Id"); got != "0b6c7f2e-5d3a-4c1e-9f0a-2b7d8e9c1a34" {
		t.Fatalf("task request id = %q", got)
	}

	ttsHeaders := http.Header{}
	ttsEp, ok := EndpointByID("volcspeech.audio.speech")
	if !ok {
		t.Fatal("missing volcspeech.audio.speech")
	}
	ttsLegacy := `{"type":"volc_speech","app_key":"tts-app","access_key":"tts-access","resource_id":"seed-tts-2.0"}`
	if err := ApplyEndpointCredentialContext(ctx, ttsHeaders, ttsEp, ttsLegacy, time.Now()); err != nil {
		t.Fatal(err)
	}
	if ttsHeaders.Get("X-Api-App-Id") != "tts-app" || ttsHeaders.Get("X-Api-App-Key") != "" {
		t.Fatalf("tts legacy headers = %v, want X-Api-App-Id=tts-app", ttsHeaders)
	}
	asrHeaders := http.Header{}
	asrEp, ok := EndpointByID("volcspeech.audio.transcribe")
	if !ok {
		t.Fatal("missing volcspeech.audio.transcribe")
	}
	asrLegacy := `{"type":"volc_speech","app_key":"asr-app","access_key":"asr-access","resource_id":"volc.seedasr.auc"}`
	if err := ApplyEndpointCredentialContext(ctx, asrHeaders, asrEp, asrLegacy, time.Now()); err != nil {
		t.Fatal(err)
	}
	if asrHeaders.Get("X-Api-App-Key") != "asr-app" || asrHeaders.Get("X-Api-App-Id") != "" {
		t.Fatalf("asr legacy headers = %v, want X-Api-App-Key=asr-app", asrHeaders)
	}
}

func TestValidateCredential(t *testing.T) {
	for _, bad := range []string{
		`{"type":"azure_api_key"}`,
		`{"type":"azure_entra","tenant_id":"t"}`,
		`{"type":"volc_speech","app_key":"a","resource_id":"r"}`,
		`{"type":"service_account","project_id":"p"}`,
		`{"type":"unknown"}`,
		`{"type":"aws_sigv4"}`,
		`{"type":"aws_sigv4","access_key_id":"AKIA"}`,
		`{"type":"aws_sigv4","secret_access_key":"secret"}`,
		"   ",
	} {
		if err := ValidateCredential(bad); !errors.Is(err, ErrCredentialFormat) {
			t.Fatalf("ValidateCredential(%q) = %v, want ErrCredentialFormat", bad, err)
		}
	}
	if err := ValidateCredential("sk-plain"); err != nil {
		t.Fatal(err)
	}
	headers := http.Header{}
	if err := ApplyCredentialContext(context.Background(), headers, bearer, "sk-plain", time.Now()); err != nil {
		t.Fatal(err)
	}
	if headers.Get("Authorization") != "Bearer sk-plain" || CredentialType("sk-plain") != CredentialTypeAPIKey {
		t.Fatalf("plain key headers = %v", headers)
	}
	awsCred := `{"type":"aws_sigv4","access_key_id":"AKIAIOSFODNN7EXAMPLE","secret_access_key":"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY","session_token":"AQoDYXdz","region":"us-west-2"}`
	if err := ValidateCredential(awsCred); err != nil {
		t.Fatalf("ValidateCredential(aws_sigv4) = %v", err)
	}
	if got := CredentialType(awsCred); got != CredentialTypeAWSSigV4 {
		t.Fatalf("CredentialType(aws_sigv4) = %q", got)
	}
	if got := CredentialIdentity(awsCred); got != "AKIAIOSFODNN7EXAMPLE" {
		t.Fatalf("CredentialIdentity(aws_sigv4) = %q", got)
	}
	if err := ApplyCredentialContext(context.Background(), http.Header{}, bearer, awsCred, time.Now()); !errors.Is(err, ErrCredentialFormat) {
		t.Fatalf("ApplyCredentialContext(aws_sigv4 on bearer) = %v, want ErrCredentialFormat", err)
	}
}

func TestStructuredCredentialSecurityValidation(t *testing.T) {
	// Malformed / truncated JSON starting with '{' must be rejected, never treated as a plain API key.
	for _, malformed := range []string{
		`{`,
		`{"type":"service_account",`,
		`{"project_id":"missing-type"}`,
		`   {"type":""}`,
	} {
		if err := ValidateCredential(malformed); !errors.Is(err, ErrCredentialFormat) {
			t.Fatalf("ValidateCredential(%q) = %v, want ErrCredentialFormat", malformed, err)
		}
		if err := ApplyCredentialContext(context.Background(), http.Header{}, bearer, malformed, time.Now()); !errors.Is(err, ErrCredentialFormat) {
			t.Fatalf("ApplyCredentialContext(%q) = %v, want ErrCredentialFormat", malformed, err)
		}
	}

	// aws_sigv4 region format validation.
	for _, validRegion := range []string{"", "us-east-1", "ap-southeast-2", "us-gov-west-1", "cn-north-1", "eusc-de-east-1"} {
		cred := `{"type":"aws_sigv4","access_key_id":"AKIAIOSFODNN7EXAMPLE","secret_access_key":"secret","region":"` + validRegion + `"}`
		if err := ValidateCredential(cred); err != nil {
			t.Fatalf("ValidateCredential(region=%q) = %v, want nil", validRegion, err)
		}
	}
	for _, badRegion := range []string{"US-EAST-1", "us-east", "global", "us-east-1/evil", "123-east-1", "us-east-10"} {
		cred := `{"type":"aws_sigv4","access_key_id":"AKIAIOSFODNN7EXAMPLE","secret_access_key":"secret","region":"` + badRegion + `"}`
		if err := ValidateCredential(cred); !errors.Is(err, ErrCredentialFormat) {
			t.Fatalf("ValidateCredential(bad region=%q) = %v, want ErrCredentialFormat", badRegion, err)
		}
		if _, err := AWSCredentials(cred); !errors.Is(err, ErrCredentialFormat) {
			t.Fatalf("AWSCredentials(bad region=%q) = %v, want ErrCredentialFormat", badRegion, err)
		}
	}

	// GCP service_account token_uri SSRF allowlist.
	for _, okURI := range []string{
		"",
		"https://oauth2.googleapis.com/token",
		"https://accounts.google.com/o/oauth2/token",
		"https://sts.googleapis.com/v1/token",
	} {
		if err := ValidateCredential(serviceAccountJSON(t, okURI)); err != nil {
			t.Fatalf("ValidateCredential(token_uri=%q) = %v, want nil", okURI, err)
		}
	}
	for _, badURI := range []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://127.0.0.1:8080/token",
		"https://evil.example/token",
		"http://oauth2.googleapis.com/token",
		"https://oauth2.googleapis.com/token?extra=1",
		"https://oauth2.googleapis.com:8443/token",
		"https://user@oauth2.googleapis.com/token",
	} {
		sa := serviceAccountJSON(t, badURI)
		if err := ValidateCredential(sa); !errors.Is(err, ErrCredentialFormat) {
			t.Fatalf("ValidateCredential(bad token_uri=%q) = %v, want ErrCredentialFormat", badURI, err)
		}
		if err := ApplyCredentialContext(context.Background(), http.Header{}, bearer, sa, time.Now()); !errors.Is(err, ErrCredentialFormat) {
			t.Fatalf("ApplyCredentialContext(bad token_uri=%q) = %v, want ErrCredentialFormat", badURI, err)
		}
	}

	// Non-loopback URLs must be ignored by AllowCustomTokenEndpointForTest.
	cleanupIgnored := AllowCustomTokenEndpointForTest("https://evil.example/token")
	cleanupIgnored()
	if err := ValidateCredential(serviceAccountJSON(t, "https://evil.example/token")); !errors.Is(err, ErrCredentialFormat) {
		t.Fatalf("non-loopback test hook must be ignored, got err = %v", err)
	}

	// Azure Entra authority_host & scope allowlists.
	for _, okHost := range []string{
		"",
		"https://login.microsoftonline.com",
		"https://login.microsoftonline.com/",
		"https://login.microsoftonline.us",
		"https://login.partner.microsoftonline.cn",
		"https://login.microsoftonline.de",
	} {
		doc := `{"type":"azure_entra","tenant_id":"t","client_id":"c","client_secret":"s","authority_host":"` + okHost + `"}`
		if err := ValidateCredential(doc); err != nil {
			t.Fatalf("ValidateCredential(authority_host=%q) = %v, want nil", okHost, err)
		}
	}
	for _, badHost := range []string{
		"http://login.microsoftonline.com",
		"https://169.254.169.254",
		"https://evil.example",
		"https://login.microsoftonline.com.evil.example",
		"https://login.microsoftonline.com:8443",
		"https://login.microsoftonline.com/extra",
	} {
		doc := `{"type":"azure_entra","tenant_id":"t","client_id":"c","client_secret":"s","authority_host":"` + badHost + `"}`
		if err := ValidateCredential(doc); !errors.Is(err, ErrCredentialFormat) {
			t.Fatalf("ValidateCredential(bad authority_host=%q) = %v, want ErrCredentialFormat", badHost, err)
		}
	}
	for _, okScope := range []string{
		"",
		AzureEntraScope,
		AzureCognitiveServicesScope,
		AzureManagementScope,
	} {
		doc := `{"type":"azure_entra","tenant_id":"t","client_id":"c","client_secret":"s","scope":"` + okScope + `"}`
		if err := ValidateCredential(doc); err != nil {
			t.Fatalf("ValidateCredential(scope=%q) = %v, want nil", okScope, err)
		}
	}
	for _, badScope := range []string{
		"https://evil.example/.default",
		"http://ai.azure.com/.default",
		"https://cognitiveservices.azure.us/.default",
	} {
		doc := `{"type":"azure_entra","tenant_id":"t","client_id":"c","client_secret":"s","scope":"` + badScope + `"}`
		if err := ValidateCredential(doc); !errors.Is(err, ErrCredentialFormat) {
			t.Fatalf("ValidateCredential(bad scope=%q) = %v, want ErrCredentialFormat", badScope, err)
		}
	}
}

func TestAzureAPIKeyHeaderSelectionAndConflictStripping(t *testing.T) {
	ctx := context.Background()
	credJSON := `{"type":"azure_api_key","api_key":"azure-secret-1"}`

	cases := []struct {
		name       string
		endpointID string
		wantHeader string
	}{
		{"azure openai", "azure.conversation.chat_completions.create", "api-key"},
		{"azure inference", "azure_inference.conversation.chat_completions.create", "api-key"},
		{"azure foundry claude", "azure.conversation.anthropic_messages.create", "x-api-key"},
		{"azure content safety", "azure_content_safety.moderation.create", "Ocp-Apim-Subscription-Key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ep := MustEndpoint(tc.endpointID)
			headers := http.Header{
				"Authorization":             {"Bearer stale"},
				"Api-Key":                   {"stale-api-key"},
				"X-Api-Key":                 {"stale-x-api-key"},
				"Ocp-Apim-Subscription-Key": {"stale-ocp"},
			}
			if err := ApplyEndpointCredentialContext(ctx, headers, ep, credJSON, time.Now()); err != nil {
				t.Fatalf("ApplyEndpointCredentialContext: %v", err)
			}
			if got := headers.Get(tc.wantHeader); got != "azure-secret-1" {
				t.Fatalf("header %s = %q, want azure-secret-1 (all=%v)", tc.wantHeader, got, headers)
			}
			for _, other := range []string{"Authorization", "api-key", "x-api-key", "Ocp-Apim-Subscription-Key"} {
				if strings.EqualFold(other, tc.wantHeader) {
					continue
				}
				if got := headers.Get(other); got != "" {
					t.Fatalf("conflicting header %s was not stripped: %q", other, got)
				}
			}
		})
	}
}

func TestApplyCredentialPreventsMantleDuplicateAuthHeaders(t *testing.T) {
	// Applying Authorization Bearer must strip stale x-api-key (Bedrock Mantle returns 401 if both are present).
	headers := http.Header{"X-Api-Key": {"client-anthropic-key"}}
	mantleEp := MustEndpoint("amazon_bedrock.conversation.anthropic_messages.create~mantle")
	if err := ApplyEndpointCredentialContext(context.Background(), headers, mantleEp, "bedrock-token-1", time.Now()); err != nil {
		t.Fatalf("ApplyEndpointCredentialContext(mantle): %v", err)
	}
	if headers.Get("Authorization") != "Bearer bedrock-token-1" || headers.Get("x-api-key") != "" {
		t.Fatalf("mantle headers = %v, want only Authorization Bearer", headers)
	}

	// Applying x-api-key must strip stale Authorization.
	headers2 := http.Header{"Authorization": {"Bearer stale"}}
	azureClaude := MustEndpoint("azure.conversation.anthropic_messages.create")
	if err := ApplyEndpointCredentialContext(context.Background(), headers2, azureClaude, "azure-key-1", time.Now()); err != nil {
		t.Fatalf("ApplyEndpointCredentialContext(azure claude): %v", err)
	}
	if headers2.Get("x-api-key") != "azure-key-1" || headers2.Get("Authorization") != "" {
		t.Fatalf("azure claude headers = %v, want only x-api-key", headers2)
	}
}

func TestCredentialHTTPClientPropagationAndContextCancellation(t *testing.T) {
	var proxyHits atomic.Int64
	ts := &tokenServer{expires: 3600}
	ts.server = httptest.NewServer(http.HandlerFunc(ts.handle))
	t.Cleanup(ts.server.Close)
	t.Cleanup(allowCustomTokenEndpointForTest(ts.server.URL + "/token"))

	customClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			proxyHits.Add(1)
			return http.DefaultTransport.RoundTrip(req)
		}),
	}
	key := serviceAccountJSON(t, ts.server.URL+"/token")
	ctx := WithCredentialHTTPClient(context.Background(), customClient)
	headers := http.Header{}
	if err := ApplyCredentialContext(ctx, headers, bearer, key, time.Now()); err != nil {
		t.Fatalf("ApplyCredentialContext with custom client: %v", err)
	}
	if headers.Get("Authorization") != "Bearer token-1" || proxyHits.Load() != 1 {
		t.Fatalf("custom client hits=%d auth=%q", proxyHits.Load(), headers.Get("Authorization"))
	}

	// Verify cache keys are SHA-256 hex digests, never raw plaintext credential JSON.
	credentialTokens.mu.Lock()
	for k := range credentialTokens.tokens {
		if strings.Contains(k, "private_key") || strings.Contains(k, "svc@proj-1") || len(k) != 64 {
			credentialTokens.mu.Unlock()
			t.Fatalf("token cache key is not a SHA-256 digest: %q", k)
		}
	}
	credentialTokens.mu.Unlock()

	// Verify request ctx cancellation aborts hanging token exchange immediately.
	release := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(hanging.Close)
	t.Cleanup(func() { close(release) })
	t.Cleanup(allowCustomTokenEndpointForTest(hanging.URL + "/token"))

	cancelCtx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := ApplyCredentialContext(cancelCtx, http.Header{}, bearer, serviceAccountJSON(t, hanging.URL+"/token"), time.Now())
	if !errors.Is(err, ErrCredentialExchange) {
		t.Fatalf("canceled exchange err = %v, want ErrCredentialExchange", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("canceled exchange took %v, expected prompt cancellation", elapsed)
	}
}

func TestTokenCacheBoundedEviction(t *testing.T) {
	cache := &tokenCache{tokens: map[string]cachedTokenEntry{}, maxEntries: 3}
	now := time.Now()
	cache.put("k1", "t1", now.Add(time.Hour), now)
	cache.put("k2", "t2", now.Add(time.Hour), now.Add(time.Second))
	cache.put("k3", "t3", now.Add(time.Hour), now.Add(2*time.Second))
	// Touch k1 so k2 becomes least-recently-used.
	if tok, ok := cache.get("k1", now.Add(3*time.Second)); !ok || tok != "t1" {
		t.Fatalf("cache.get(k1) = (%q, %v)", tok, ok)
	}
	cache.put("k4", "t4", now.Add(time.Hour), now.Add(4*time.Second))
	if len(cache.tokens) != 3 {
		t.Fatalf("len(cache.tokens) = %d, want 3", len(cache.tokens))
	}
	if _, ok := cache.tokens["k2"]; ok {
		t.Fatalf("expected LRU entry k2 to be evicted, got %+v", cache.tokens)
	}
}

func TestCredentialFitsEndpointCloudMatrix(t *testing.T) {
	vertexEp := MustEndpoint("google.conversation.gemini_generate_content.create~vertex")
	aiStudioEp := MustEndpoint("google.conversation.gemini_generate_content.create")
	vertexExpressEp := MustEndpoint("google.conversation.gemini_generate_content.create~vertex_express")
	bedrockSigV4Ep := MustEndpoint("amazon_bedrock.conversation.converse.create~sigv4")
	bedrockBearerEp := MustEndpoint("amazon_bedrock.conversation.converse.create")
	azureOpenAIEp := MustEndpoint("azure.conversation.chat_completions.create")
	azureClaudeEp := MustEndpoint("azure.conversation.anthropic_messages.create")
	azureCSEp := MustEndpoint("azure_content_safety.moderation.create")

	cases := []struct {
		name     string
		ep       *catgen.Endpoint
		credType string
		want     bool
	}{
		{"service_account fits vertex", vertexEp, CredentialTypeGCPServiceAccount, true},
		{"service_account rejects ai studio x-goog-api-key", aiStudioEp, CredentialTypeGCPServiceAccount, false},
		{"service_account rejects vertex express x-goog-api-key", vertexExpressEp, CredentialTypeGCPServiceAccount, false},
		{"api_key fits vertex express", vertexExpressEp, CredentialTypeAPIKey, true},
		{"aws_sigv4 fits bedrock sigv4", bedrockSigV4Ep, CredentialTypeAWSSigV4, true},
		{"aws_sigv4 rejects bedrock bearer", bedrockBearerEp, CredentialTypeAWSSigV4, false},
		{"api_key rejects bedrock sigv4", bedrockSigV4Ep, CredentialTypeAPIKey, false},
		{"api_key fits bedrock bearer", bedrockBearerEp, CredentialTypeAPIKey, true},
		{"azure_api_key fits azure openai", azureOpenAIEp, CredentialTypeAzureAPIKey, true},
		{"azure_api_key fits azure claude", azureClaudeEp, CredentialTypeAzureAPIKey, true},
		{"azure_api_key fits azure content safety", azureCSEp, CredentialTypeAzureAPIKey, true},
		{"azure_api_key rejects ai studio", aiStudioEp, CredentialTypeAzureAPIKey, false},
		{"azure_entra fits azure openai", azureOpenAIEp, CredentialTypeAzureEntra, true},
		{"azure_entra fits azure claude", azureClaudeEp, CredentialTypeAzureEntra, true},
		{"azure_entra fits azure content safety", azureCSEp, CredentialTypeAzureEntra, true},
		{"azure_entra rejects ai studio", aiStudioEp, CredentialTypeAzureEntra, false},
		{"azure_entra rejects bedrock sigv4", bedrockSigV4Ep, CredentialTypeAzureEntra, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CredentialFitsEndpoint(tc.ep.Credential, tc.credType); got != tc.want {
				t.Fatalf("CredentialFitsEndpoint(%s, %q) = %v, want %v", tc.ep.Key, tc.credType, got, tc.want)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
