// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/cloud"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const (
	CredentialTypeAPIKey            = "api_key"
	CredentialTypeGCPServiceAccount = "service_account"
	CredentialTypeAzureAPIKey       = "azure_api_key" // #nosec G101 -- validated or intentional usage
	// CredentialTypeAzureEntra defines the credential type azure entra constant.
	// See https://ai.azure.com/.default
	CredentialTypeAzureEntra    = "azure_entra"
	CredentialTypeVolcSpeech    = "volc_speech"
	CredentialTypeBCEAKSK       = "bce_ak_sk"       // #nosec G101 -- validated or intentional usage
	CredentialTypeAWSSigV4      = "aws_sigv4"       // #nosec G101 -- validated or intentional usage
	CredentialTypeAliyunAKSK    = "aliyun_ak_sk"    // #nosec G101 -- validated or intentional usage
	CredentialTypeQianfanAPIKey = "qianfan_api_key" // #nosec G101 -- validated or intentional usage
)

const (
	AzureEntraScope             = "https://ai.azure.com/.default"
	AzureCognitiveServicesScope = "https://cognitiveservices.azure.com/.default"
	AzureManagementScope        = "https://management.azure.com/.default"
)

const (
	gcpScope                  = "https://www.googleapis.com/auth/cloud-platform"
	credentialExchangeTimeout = 15 * time.Second
	maxCachedTokens           = 2048
	tokenExpirySkew           = 10 * time.Second
)

var awsSigV4RegionRe = regexp.MustCompile(`^[a-z]{2,4}(-[a-z]+)+-[0-9]$`)

var allowedGCPTokenURIs = map[string]struct{}{
	"https://oauth2.googleapis.com/token":        {},
	"https://accounts.google.com/o/oauth2/token": {},
	"https://sts.googleapis.com/v1/token":        {},
}

var allowedAzureAuthorityHosts = map[string]struct{}{
	"login.microsoftonline.com":        {},
	"login.microsoftonline.us":         {},
	"login.partner.microsoftonline.cn": {},
	"login.microsoftonline.de":         {},
}

var allowedAzureEntraScopes = map[string]struct{}{
	AzureEntraScope:             {},
	AzureCognitiveServicesScope: {},
	AzureManagementScope:        {},
}

type structuredCredential struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id,omitempty"`
	ClientEmail  string `json:"client_email,omitempty"`
	PrivateKey   string `json:"private_key,omitempty"`
	TokenURI     string `json:"token_uri,omitempty"`
	APIKey       string `json:"api_key,omitempty"`
	TenantID     string `json:"tenant_id,omitempty"`
	ClientID     string `json:"client_id,omitempty"`
	ClientSecret string `json:"client_secret,omitempty"`
	AppKey       string `json:"app_key,omitempty"`
	AccessKey    string `json:"access_key,omitempty"`
	ResourceID   string `json:"resource_id,omitempty"`

	AuthorityHost string `json:"authority_host,omitempty"`

	Scope string `json:"scope,omitempty"`

	AppID string `json:"appid,omitempty"`

	AccessKeyID     string `json:"access_key_id,omitempty"`
	SecretAccessKey string `json:"secret_access_key,omitempty"`
	SessionToken    string `json:"session_token,omitempty"`
	SecurityToken   string `json:"security_token,omitempty"`
	Region          string `json:"region,omitempty"`
}

var azureTransport policy.Transporter

type credentialHTTPClientKey struct{}

// WithCredentialHTTPClient attaches an HTTP client (for example, an SSRF-pinned
// or proxy-aware transport) used when exchanging structured credentials such as
// Google Cloud service accounts and Microsoft Entra ID client credentials.
func WithCredentialHTTPClient(ctx context.Context, client *http.Client) context.Context {
	if client == nil {
		return ctx
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, credentialHTTPClientKey{}, client)
}

func credentialHTTPClient(ctx context.Context) *http.Client {
	if ctx == nil {
		return nil
	}
	client, _ := ctx.Value(credentialHTTPClientKey{}).(*http.Client)
	return client
}

var (
	testTokenEndpointsMu sync.RWMutex
	testTokenEndpoints   = map[string]int{}
)

// AllowCustomTokenEndpointForTest temporarily allowlists a loopback token URI or
// authority host URL for unit and integration tests. Non-loopback URLs are ignored.
// Call the returned cleanup function when the test finishes.
func AllowCustomTokenEndpointForTest(rawURL string) func() {
	return allowCustomTokenEndpointForTest(rawURL)
}

func allowCustomTokenEndpointForTest(rawURL string) func() {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return func() {}
	}
	if !isLoopbackHostname(u.Hostname()) {
		return func() {}
	}
	key := normalizeTestEndpointURL(u)
	testTokenEndpointsMu.Lock()
	testTokenEndpoints[key]++
	testTokenEndpointsMu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			testTokenEndpointsMu.Lock()
			if testTokenEndpoints[key] <= 1 {
				delete(testTokenEndpoints, key)
			} else {
				testTokenEndpoints[key]--
			}
			testTokenEndpointsMu.Unlock()
		})
	}
}

func isLoopbackHostname(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func normalizeTestEndpointURL(u *url.URL) string {
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + strings.TrimRight(u.Path, "/")
}

func isTestTokenEndpointAllowed(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	if !isLoopbackHostname(u.Hostname()) {
		return false
	}
	key := normalizeTestEndpointURL(u)
	testTokenEndpointsMu.RLock()
	allowed := testTokenEndpoints[key] > 0
	testTokenEndpointsMu.RUnlock()
	return allowed
}

func validateGCPTokenURI(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if isTestTokenEndpointAllowed(trimmed) {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" {
		const guidance = "service_account token_uri must be an allowlisted Google OAuth2 HTTPS endpoint (https://oauth2.googleapis.com/token). Correct or omit token_uri."
		return invalidCredential("api_key.token_uri", guidance, fmt.Sprintf("service_account token_uri %q is not an allowlisted Google OAuth2 HTTPS endpoint", trimmed))
	}
	canonical := "https://" + strings.ToLower(u.Hostname()) + u.Path
	if _, ok := allowedGCPTokenURIs[canonical]; !ok {
		const guidance = "service_account token_uri must be an allowlisted Google OAuth2 HTTPS endpoint (https://oauth2.googleapis.com/token). Correct or omit token_uri."
		return invalidCredential("api_key.token_uri", guidance, fmt.Sprintf("service_account token_uri %q is not in the allowlist", trimmed))
	}
	return nil
}

func validateAzureAuthorityHost(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if isTestTokenEndpointAllowed(trimmed) {
		return nil
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" || (u.Path != "" && u.Path != "/") {
		const guidance = "azure_entra authority_host must be an allowlisted Microsoft Entra HTTPS host (e.g. https://login.microsoftonline.com). Correct the URL or omit the field."
		return invalidCredential("api_key.authority_host", guidance, "azure_entra credential authority_host must be an allowlisted Microsoft Entra https URL")
	}
	if _, ok := allowedAzureAuthorityHosts[strings.ToLower(u.Hostname())]; !ok {
		const guidance = "azure_entra authority_host must be an allowlisted Microsoft Entra HTTPS host (e.g. https://login.microsoftonline.com). Correct the URL or omit the field."
		return invalidCredential("api_key.authority_host", guidance, fmt.Sprintf("azure_entra authority_host %q is not in the allowlist", trimmed))
	}
	return nil
}

func validateAzureEntraScope(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if _, ok := allowedAzureEntraScopes[trimmed]; !ok {
		const guidance = "azure_entra scope must be an allowlisted Azure HTTPS scope (https://ai.azure.com/.default, https://cognitiveservices.azure.com/.default, or https://management.azure.com/.default). Correct the scope or omit the field."
		return invalidCredential("api_key.scope", guidance, fmt.Sprintf("azure_entra scope %q is not in the allowlist", trimmed))
	}
	return nil
}

func validateAWSRegion(raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if !awsSigV4RegionRe.MatchString(trimmed) {
		const guidance = "aws_sigv4 region must match an AWS region identifier such as us-east-1 or ap-southeast-2. Correct the region or omit the field."
		return invalidCredential("api_key.region", guidance, fmt.Sprintf("aws_sigv4 region %q has invalid format", trimmed))
	}
	return nil
}

// CredentialType handles credential type.
func CredentialType(key string) string {
	doc, ok := parseStructured(key)
	if !ok {
		return CredentialTypeAPIKey
	}
	return doc.Type
}

// CredentialValidationError describes a public credential field and its expected format.
type CredentialValidationError struct {
	Field    string
	Guidance string
	cause    error
}

func (e *CredentialValidationError) Error() string { return e.cause.Error() }
func (e *CredentialValidationError) Unwrap() error { return e.cause }

func invalidCredential(field, guidance, diagnostic string) error {
	return &CredentialValidationError{
		Field: field, Guidance: guidance, cause: fmt.Errorf("%w: %s", ErrCredentialFormat, diagnostic),
	}
}

// ValidateCredential validates validate credential invariants.
func ValidateCredential(key string) error {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return invalidCredential("api_key", "Enter an API key or a structured credential.", "empty key")
	}
	doc, ok := parseStructured(key)
	if !ok {
		if strings.HasPrefix(trimmed, "{") {
			return invalidCredential("api_key", "Structured JSON credentials must be valid JSON with a supported \"type\" field.", "malformed structured credential JSON")
		}
		return nil
	}
	missing := func(fields ...string) error {
		required := strings.Join(fields, ", ")
		description := fmt.Sprintf("%s credential requires %s", doc.Type, required)
		return invalidCredential("api_key", description+". Fill in the required fields.", description)
	}
	switch doc.Type {
	case CredentialTypeGCPServiceAccount:
		if doc.ProjectID == "" || doc.ClientEmail == "" || doc.PrivateKey == "" {
			return missing("project_id", "client_email", "private_key")
		}
		if err := validateGCPTokenURI(doc.TokenURI); err != nil {
			return err
		}
		if _, err := google.CredentialsFromJSONWithType(context.Background(), []byte(key), google.ServiceAccount, gcpScope); err != nil {
			return invalidCredential("api_key", "Use a valid service account JSON credential.", fmt.Sprintf("service account: %v", err))
		}
	case CredentialTypeAzureAPIKey:
		if doc.APIKey == "" {
			return missing("api_key")
		}
	case CredentialTypeAzureEntra:
		if doc.TenantID == "" || doc.ClientID == "" || doc.ClientSecret == "" {
			return missing("tenant_id", "client_id", "client_secret")
		}
		if err := validateAzureAuthorityHost(doc.AuthorityHost); err != nil {
			return err
		}
		if err := validateAzureEntraScope(doc.Scope); err != nil {
			return err
		}
	case CredentialTypeVolcSpeech:
		if doc.ResourceID == "" || (doc.APIKey == "" && (doc.AppKey == "" || doc.AccessKey == "")) {
			return missing("resource_id and either api_key or both app_key and access_key")
		}
	case CredentialTypeAWSSigV4:
		if doc.AccessKeyID == "" || doc.SecretAccessKey == "" {
			return missing("access_key_id", "secret_access_key")
		}
		if err := validateAWSRegion(doc.Region); err != nil {
			return err
		}
	case CredentialTypeBCEAKSK, CredentialTypeAliyunAKSK:
		if doc.AccessKeyID == "" || doc.SecretAccessKey == "" {
			return missing("access_key_id", "secret_access_key")
		}
	default:
		return invalidCredential("api_key.type", "Choose a supported credential type from the provider key editor.",
			fmt.Sprintf("unknown credential type %q", doc.Type))
	}
	return nil
}

// CredentialIdentity handles credential identity.
func CredentialIdentity(key string) string {
	doc, ok := parseStructured(key)
	if !ok {
		return key
	}
	switch doc.Type {
	case CredentialTypeGCPServiceAccount:
		return doc.ClientEmail
	case CredentialTypeAzureAPIKey:
		return doc.APIKey
	case CredentialTypeAzureEntra:
		return doc.ClientID
	case CredentialTypeVolcSpeech:
		if doc.APIKey != "" {
			return doc.APIKey
		}
		return doc.AppKey
	case CredentialTypeBCEAKSK, CredentialTypeAWSSigV4, CredentialTypeAliyunAKSK:
		return doc.AccessKeyID
	}
	return ""
}

func CredentialFitsEndpoint(cred catgen.Credential, credentialType string) bool {
	if credentialType == "" {
		credentialType = CredentialTypeAPIKey
	}
	if (cred.Scheme == catgen.CredentialSchemeBceAuthV1) != (credentialType == CredentialTypeBCEAKSK) {
		return false
	}
	if (cred.Scheme == catgen.CredentialSchemeAwsSigv4) != (credentialType == CredentialTypeAWSSigV4) {
		return false
	}
	if (cred.Scheme == catgen.CredentialSchemeAcs3HmacSha256) != (credentialType == CredentialTypeAliyunAKSK) {
		return false
	}
	switch cred.Scheme {
	case catgen.CredentialSchemeTc3HmacSha256, catgen.CredentialSchemeJwtAkSk:
		return credentialType == CredentialTypeAPIKey
	}
	switch credentialType {
	case CredentialTypeGCPServiceAccount:
		return IsBearerCredential(cred)
	case CredentialTypeAzureAPIKey:
		return strings.EqualFold(cred.HeaderName, "api-key") ||
			strings.EqualFold(cred.HeaderName, "x-api-key") ||
			strings.EqualFold(cred.HeaderName, "Ocp-Apim-Subscription-Key")
	case CredentialTypeAzureEntra:
		return IsBearerCredential(cred) ||
			strings.EqualFold(cred.HeaderName, "api-key") ||
			strings.EqualFold(cred.HeaderName, "x-api-key") ||
			strings.EqualFold(cred.HeaderName, "Ocp-Apim-Subscription-Key")
	case CredentialTypeQianfanAPIKey:
		return IsBearerCredential(cred)
	}
	return true
}

// BCEKeyPair handles bce key pair.
func BCEKeyPair(key string) (accessKeyID, secretAccessKey string, err error) {
	doc, ok := parseStructured(key)
	if !ok || doc.Type != CredentialTypeBCEAKSK {
		return "", "", fmt.Errorf("%w: the endpoint signs requests with BCE AK/SK and needs a %s credential", ErrCredentialFormat, CredentialTypeBCEAKSK)
	}
	if doc.AccessKeyID == "" || doc.SecretAccessKey == "" {
		return "", "", fmt.Errorf("%w: %s credential requires access_key_id, secret_access_key", ErrCredentialFormat, CredentialTypeBCEAKSK)
	}
	return doc.AccessKeyID, doc.SecretAccessKey, nil
}

type AWSSigV4Credentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	Region          string
}

// AWSCredentials handles AWS credentials.
func AWSCredentials(key string) (AWSSigV4Credentials, error) {
	doc, ok := parseStructured(key)
	if !ok || doc.Type != CredentialTypeAWSSigV4 {
		return AWSSigV4Credentials{}, fmt.Errorf("%w: the endpoint signs requests with AWS SigV4 and needs an %s credential", ErrCredentialFormat, CredentialTypeAWSSigV4)
	}
	if doc.AccessKeyID == "" || doc.SecretAccessKey == "" {
		return AWSSigV4Credentials{}, fmt.Errorf("%w: %s credential requires access_key_id, secret_access_key", ErrCredentialFormat, CredentialTypeAWSSigV4)
	}
	region := strings.TrimSpace(doc.Region)
	if err := validateAWSRegion(region); err != nil {
		return AWSSigV4Credentials{}, err
	}
	return AWSSigV4Credentials{
		AccessKeyID:     doc.AccessKeyID,
		SecretAccessKey: doc.SecretAccessKey,
		SessionToken:    doc.SessionToken,
		Region:          region,
	}, nil
}

type AliyunAKSKCredentials struct {
	AccessKeyID     string
	SecretAccessKey string
	SecurityToken   string
}

// AliyunCredentials extracts Alibaba Cloud AK/SK (and optional STS SecurityToken) credentials.
func AliyunCredentials(key string) (AliyunAKSKCredentials, error) {
	doc, ok := parseStructured(key)
	if !ok || doc.Type != CredentialTypeAliyunAKSK {
		return AliyunAKSKCredentials{}, fmt.Errorf("%w: the endpoint signs requests with Alibaba Cloud ACS3-HMAC-SHA256 and needs an %s credential", ErrCredentialFormat, CredentialTypeAliyunAKSK)
	}
	if doc.AccessKeyID == "" || doc.SecretAccessKey == "" {
		return AliyunAKSKCredentials{}, fmt.Errorf("%w: %s credential requires access_key_id, secret_access_key", ErrCredentialFormat, CredentialTypeAliyunAKSK)
	}
	return AliyunAKSKCredentials{
		AccessKeyID:     doc.AccessKeyID,
		SecretAccessKey: doc.SecretAccessKey,
		SecurityToken:   strings.TrimSpace(doc.SecurityToken),
	}, nil
}

// CredentialProjectID handles credential project ID.
func CredentialProjectID(key string) string {
	doc, ok := parseStructured(key)
	if !ok || doc.Type != CredentialTypeGCPServiceAccount {
		return ""
	}
	return doc.ProjectID
}

func parseStructured(key string) (structuredCredential, bool) {
	trimmed := strings.TrimSpace(key)
	if !strings.HasPrefix(trimmed, "{") {
		return structuredCredential{}, false
	}
	var doc structuredCredential
	if err := json.Unmarshal([]byte(trimmed), &doc); err != nil || doc.Type == "" {
		return structuredCredential{}, false
	}
	return doc, true
}

// ApplyEndpointCredentialContext handles apply endpoint credential context.
func ApplyEndpointCredentialContext(ctx context.Context, headers http.Header, ep *catgen.Endpoint, key string, now time.Time) error {
	var cred catgen.Credential
	if ep != nil {
		cred = ep.Credential
	}
	return applyCredentialContext(ctx, headers, cred, ep, key, now)
}

// ApplyCredentialContext handles apply credential context.
func ApplyCredentialContext(ctx context.Context, headers http.Header, cred catgen.Credential, key string, now time.Time) error {
	return applyCredentialContext(ctx, headers, cred, nil, key, now)
}

func applyCredentialContext(ctx context.Context, headers http.Header, cred catgen.Credential, ep *catgen.Endpoint, key string, now time.Time) error {
	doc, ok := parseStructured(key)
	if !ok {
		if strings.HasPrefix(strings.TrimSpace(key), "{") {
			return fmt.Errorf("%w: malformed structured credential JSON", ErrCredentialFormat)
		}
		return ApplyCredential(headers, cred, key, now)
	}
	switch doc.Type {
	case CredentialTypeGCPServiceAccount:
		token, err := gcpToken(ctx, key, doc)
		if err != nil {
			return err
		}
		headers.Del("x-api-key")
		headers.Del("x-goog-api-key")
		headers.Set("Authorization", "Bearer "+token)
	case CredentialTypeAzureAPIKey:
		if strings.TrimSpace(doc.APIKey) == "" {
			return fmt.Errorf("%w: %s credential requires api_key", ErrCredentialFormat, CredentialTypeAzureAPIKey)
		}
		targetHeader := azureAPIKeyHeaderName(cred, ep)
		headers.Del("Authorization")
		headers.Del("api-key")
		headers.Del("x-api-key")
		headers.Del("Ocp-Apim-Subscription-Key")
		headers.Set(targetHeader, doc.APIKey)
	case CredentialTypeAzureEntra:
		token, err := azureToken(ctx, key, doc, ep)
		if err != nil {
			return err
		}
		headers.Del("Ocp-Apim-Subscription-Key")
		headers.Del("api-key")
		headers.Del("x-api-key")
		headers.Set("Authorization", "Bearer "+token)
	case CredentialTypeQianfanAPIKey:
		if strings.TrimSpace(doc.APIKey) == "" {
			return fmt.Errorf("%w: %s credential requires api_key", ErrCredentialFormat, CredentialTypeQianfanAPIKey)
		}
		headers.Del("x-api-key")
		headers.Set("Authorization", "Bearer "+strings.TrimSpace(doc.APIKey))
		headers.Del("appid")
		if appID := strings.TrimSpace(doc.AppID); appID != "" {
			headers.Set("appid", appID)
		}
	case CredentialTypeVolcSpeech:
		headers.Del("Authorization")
		if doc.APIKey != "" {
			headers.Set("X-Api-Key", doc.APIKey)
		} else {
			appHeader := "X-Api-App-Key"
			if volcSpeechUsesAppID(doc.ResourceID, ep) {
				appHeader = "X-Api-App-Id"
			}
			headers.Set(appHeader, doc.AppKey)
			headers.Set("X-Api-Access-Key", doc.AccessKey)
		}
		headers.Set("X-Api-Resource-Id", doc.ResourceID)

		if headers.Get("X-Api-Request-Id") == "" {
			headers.Set("X-Api-Request-Id", newRequestUUID())
		}
	case CredentialTypeBCEAKSK:

		return fmt.Errorf("%w: a %s credential only authorizes endpoints signed with %s", ErrCredentialFormat, CredentialTypeBCEAKSK, catgen.CredentialSchemeBceAuthV1)
	case CredentialTypeAWSSigV4:

		return fmt.Errorf("%w: an %s credential only authorizes endpoints signed with %s", ErrCredentialFormat, CredentialTypeAWSSigV4, catgen.CredentialSchemeAwsSigv4)
	case CredentialTypeAliyunAKSK:

		return fmt.Errorf("%w: an %s credential only authorizes endpoints signed with %s", ErrCredentialFormat, CredentialTypeAliyunAKSK, catgen.CredentialSchemeAcs3HmacSha256)
	default:
		return fmt.Errorf("%w: unknown credential type %q", ErrCredentialFormat, doc.Type)
	}
	return nil
}

func azureAPIKeyHeaderName(cred catgen.Credential, ep *catgen.Endpoint) string {
	if ep != nil {
		if h := strings.TrimSpace(ep.Credential.HeaderName); h != "" && !strings.EqualFold(h, "Authorization") {
			return h
		}
	}
	if h := strings.TrimSpace(cred.HeaderName); h != "" && !strings.EqualFold(h, "Authorization") {
		return h
	}
	return "api-key"
}

func volcSpeechUsesAppID(resourceID string, ep *catgen.Endpoint) bool {
	if ep != nil && ep.Provider == "volcspeech" {
		if ep.Operation == "audio.speech" || strings.HasPrefix(ep.Path, "/api/v3/tts/") {
			return true
		}
		if ep.Operation == "audio.transcribe" || ep.Operation == "audio.get" || strings.HasPrefix(ep.Path, "/api/v3/auc/") || strings.HasPrefix(ep.Path, "/api/v3/sauc/") {
			return false
		}
	}
	r := strings.ToLower(strings.TrimSpace(resourceID))
	return strings.HasPrefix(r, "seed-tts-") ||
		strings.HasPrefix(r, "seed-icl-") ||
		strings.HasPrefix(r, "volc.tts") ||
		strings.HasPrefix(r, "volc.megatts") ||
		r == "volc.service_type.10050" ||
		r == "volc.service_type.10053"
}

type cachedTokenEntry struct {
	accessToken string
	expiry      time.Time
	lastUsed    time.Time
}

type tokenCache struct {
	mu         sync.Mutex
	tokens     map[string]cachedTokenEntry
	maxEntries int
}

var credentialTokens = &tokenCache{
	tokens:     map[string]cachedTokenEntry{},
	maxEntries: maxCachedTokens,
}

func (c *tokenCache) get(cacheKey string, now time.Time) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.tokens[cacheKey]
	if !ok {
		return "", false
	}
	if entry.accessToken == "" || (!entry.expiry.IsZero() && !entry.expiry.After(now.Add(tokenExpirySkew))) {
		delete(c.tokens, cacheKey)
		return "", false
	}
	entry.lastUsed = now
	c.tokens[cacheKey] = entry
	return entry.accessToken, true
}

func (c *tokenCache) put(cacheKey, accessToken string, expiry, now time.Time) {
	if accessToken == "" {
		return
	}
	if !expiry.IsZero() && !expiry.After(now.Add(tokenExpirySkew)) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	limit := c.maxEntries
	if limit <= 0 {
		limit = maxCachedTokens
	}
	if _, exists := c.tokens[cacheKey]; !exists && len(c.tokens) >= limit {
		for k, v := range c.tokens {
			if !v.expiry.IsZero() && !v.expiry.After(now.Add(tokenExpirySkew)) {
				delete(c.tokens, k)
			}
		}
		for len(c.tokens) >= limit {
			var oldestKey string
			var oldestTime time.Time
			for k, v := range c.tokens {
				if oldestKey == "" || v.lastUsed.Before(oldestTime) {
					oldestKey = k
					oldestTime = v.lastUsed
				}
			}
			if oldestKey == "" {
				break
			}
			delete(c.tokens, oldestKey)
		}
	}
	c.tokens[cacheKey] = cachedTokenEntry{
		accessToken: accessToken,
		expiry:      expiry,
		lastUsed:    now,
	}
}

func credentialTokenCacheKey(kind, rawCred, scope string, transport any) string {
	h := sha256.New()
	_, _ = h.Write([]byte(kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(rawCred))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(scope))
	_, _ = h.Write([]byte{0})
	if transport != nil {
		_, _ = fmt.Fprintf(h, "%T:%p", transport, transport)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func transportIdentity(client *http.Client) any {
	if client == nil {
		return nil
	}
	rt := client.Transport
	for {
		u, ok := rt.(interface{ Unwrap() http.RoundTripper })
		if !ok {
			break
		}
		next := u.Unwrap()
		if next == nil {
			break
		}
		rt = next
	}
	if rt != nil {
		return rt
	}
	return client
}

func exchangeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, credentialExchangeTimeout)
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (fn roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func clientWithExchangeContext(exCtx context.Context, client *http.Client) *http.Client {
	var baseClient http.Client
	var baseRT http.RoundTripper = http.DefaultTransport
	if client != nil {
		baseClient = *client
		if client.Transport != nil {
			baseRT = client.Transport
		}
	}
	baseClient.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return baseRT.RoundTrip(req.Clone(exCtx))
	})
	return &baseClient
}

func gcpToken(ctx context.Context, key string, doc structuredCredential) (string, error) {
	if err := validateGCPTokenURI(doc.TokenURI); err != nil {
		return "", err
	}
	client := credentialHTTPClient(ctx)
	cacheKey := credentialTokenCacheKey(CredentialTypeGCPServiceAccount, key, gcpScope, transportIdentity(client))
	if tok, ok := credentialTokens.get(cacheKey, time.Now()); ok {
		return tok, nil
	}
	jwtCfg, err := google.JWTConfigFromJSON([]byte(key), gcpScope)
	if err != nil {
		return "", fmt.Errorf("%w: service account: %v", ErrCredentialFormat, err)
	}
	exCtx, cancel := exchangeContext(ctx)
	defer cancel()
	exCtx = context.WithValue(exCtx, oauth2.HTTPClient, clientWithExchangeContext(exCtx, client))

	endWait := beginCredentialExchangeWait(ctx)
	token, err := jwtCfg.TokenSource(exCtx).Token()
	endWait()
	if err != nil {
		return "", fmt.Errorf("%w: service account: %v", ErrCredentialExchange, err)
	}
	credentialTokens.put(cacheKey, token.AccessToken, token.Expiry, time.Now())
	return token.AccessToken, nil
}

func azureEntraScope(doc structuredCredential, ep *catgen.Endpoint) (string, error) {
	if s := strings.TrimSpace(doc.Scope); s != "" {
		if err := validateAzureEntraScope(s); err != nil {
			return "", err
		}
		return s, nil
	}
	if ep != nil && (ep.Provider == "azure_content_safety" || ep.Provider == "azure_inference" || (ep.Provider == "azure" && ep.Variant == "dated")) {
		return AzureCognitiveServicesScope, nil
	}
	return AzureEntraScope, nil
}

func azureToken(ctx context.Context, key string, doc structuredCredential, ep *catgen.Endpoint) (string, error) {
	if err := validateAzureAuthorityHost(doc.AuthorityHost); err != nil {
		return "", err
	}
	scope, err := azureEntraScope(doc, ep)
	if err != nil {
		return "", err
	}
	var transport policy.Transporter
	var transportID any
	if client := credentialHTTPClient(ctx); client != nil {
		transport = client
		transportID = transportIdentity(client)
	} else if azureTransport != nil {
		transport = azureTransport
		transportID = azureTransport
	}
	cacheKey := credentialTokenCacheKey(CredentialTypeAzureEntra, key, scope, transportID)
	if tok, ok := credentialTokens.get(cacheKey, time.Now()); ok {
		return tok, nil
	}

	options := &azidentity.ClientSecretCredentialOptions{}
	if authHost := strings.TrimSpace(doc.AuthorityHost); authHost != "" {
		options.Cloud = cloud.Configuration{ActiveDirectoryAuthorityHost: authHost}
		options.DisableInstanceDiscovery = true
	}
	if transport != nil {
		options.Transport = transport
	}
	cred, err := azidentity.NewClientSecretCredential(doc.TenantID, doc.ClientID, doc.ClientSecret, options)
	if err != nil {
		return "", fmt.Errorf("%w: azure entra: %v", ErrCredentialFormat, err)
	}

	exCtx, cancel := exchangeContext(ctx)
	defer cancel()

	endWait := beginCredentialExchangeWait(ctx)
	token, err := cred.GetToken(exCtx, policy.TokenRequestOptions{Scopes: []string{scope}})
	endWait()
	if err != nil {
		return "", fmt.Errorf("%w: azure entra: %v", ErrCredentialExchange, err)
	}
	credentialTokens.put(cacheKey, token.Token, token.ExpiresOn, time.Now())
	return token.Token, nil
}

func newRequestUUID() string {
	return uuid.NewString()
}

// ErrCredentialExchange indicates credential exchange.
var ErrCredentialExchange = errors.New("catalog: credential token exchange failed")
