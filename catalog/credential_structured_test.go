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
