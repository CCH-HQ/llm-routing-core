// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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

const AzureEntraScope = "https://ai.azure.com/.default"

const AzureCognitiveServicesScope = "https://cognitiveservices.azure.com/.default"

const gcpScope = "https://www.googleapis.com/auth/cloud-platform"

type structuredCredential struct {
	Type         string `json:"type"`
	ProjectID    string `json:"project_id,omitempty"`
	ClientEmail  string `json:"client_email,omitempty"`
	PrivateKey   string `json:"private_key,omitempty"`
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
	doc, ok := parseStructured(key)
	if !ok {
		if strings.TrimSpace(key) == "" {
			return invalidCredential("api_key", "Enter an API key or a structured credential.", "empty key")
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
		if doc.AuthorityHost != "" {
			host, err := url.Parse(doc.AuthorityHost)
			if err != nil || host.Scheme != "https" || host.Host == "" {
				const guidance = "azure_entra authority_host must be an HTTPS URL with a host. Correct the URL or omit the field."
				return invalidCredential("api_key.authority_host", guidance, "azure_entra credential authority_host must be an https URL")
			}
		}
	case CredentialTypeVolcSpeech:
		if doc.ResourceID == "" || (doc.APIKey == "" && (doc.AppKey == "" || doc.AccessKey == "")) {
			return missing("resource_id and either api_key or both app_key and access_key")
		}
	case CredentialTypeBCEAKSK, CredentialTypeAWSSigV4, CredentialTypeAliyunAKSK:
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
	if (cred.Scheme == catgen.CredentialSchemeBceAuthV1) != (credentialType == CredentialTypeBCEAKSK) {
		return false
	}
	if (cred.Scheme == catgen.CredentialSchemeAwsSigv4) != (credentialType == CredentialTypeAWSSigV4) {
		return false
	}
	if (cred.Scheme == catgen.CredentialSchemeAcs3HmacSha256) != (credentialType == CredentialTypeAliyunAKSK) {
		return false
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
	return AWSSigV4Credentials{
		AccessKeyID:     doc.AccessKeyID,
		SecretAccessKey: doc.SecretAccessKey,
		SessionToken:    doc.SessionToken,
		Region:          strings.TrimSpace(doc.Region),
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
		return ApplyCredential(headers, cred, key, now)
	}
	switch doc.Type {
	case CredentialTypeGCPServiceAccount:
		token, err := gcpToken(ctx, key)
		if err != nil {
			return err
		}
		headers.Set("Authorization", "Bearer "+token)
	case CredentialTypeAzureAPIKey:
		headers.Del("Authorization")
		headers.Set("api-key", doc.APIKey)
	case CredentialTypeAzureEntra:
		token, err := azureToken(ctx, key, doc, ep)
		if err != nil {
			return err
		}
		headers.Del("Ocp-Apim-Subscription-Key")
		headers.Del("api-key")
		headers.Set("Authorization", "Bearer "+token)
	case CredentialTypeQianfanAPIKey:
		if strings.TrimSpace(doc.APIKey) == "" {
			return fmt.Errorf("%w: %s credential requires api_key", ErrCredentialFormat, CredentialTypeQianfanAPIKey)
		}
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

type tokenCache struct {
	mu      sync.Mutex
	sources map[string]oauth2.TokenSource
	azure   map[string]*azidentity.ClientSecretCredential
}

var credentialTokens = &tokenCache{
	sources: map[string]oauth2.TokenSource{},
	azure:   map[string]*azidentity.ClientSecretCredential{},
}

func gcpToken(ctx context.Context, key string) (string, error) {
	credentialTokens.mu.Lock()
	source, ok := credentialTokens.sources[key]
	if !ok {
		creds, err := google.CredentialsFromJSONWithType(context.WithoutCancel(ctx), []byte(key), google.ServiceAccount, gcpScope)
		if err != nil {
			credentialTokens.mu.Unlock()
			return "", fmt.Errorf("%w: service account: %v", ErrCredentialFormat, err)
		}
		source = oauth2.ReuseTokenSource(nil, creds.TokenSource)
		credentialTokens.sources[key] = source
	}
	credentialTokens.mu.Unlock()

	endWait := beginCredentialExchangeWait(ctx)
	token, err := source.Token()
	endWait()
	if err != nil {
		return "", fmt.Errorf("%w: service account: %v", ErrCredentialExchange, err)
	}
	return token.AccessToken, nil
}

func azureEntraScope(doc structuredCredential, ep *catgen.Endpoint) (string, error) {
	if s := strings.TrimSpace(doc.Scope); s != "" {
		u, err := url.Parse(s)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return "", fmt.Errorf("%w: azure entra scope %q must be an https:// URI", ErrCredentialFormat, doc.Scope)
		}
		return s, nil
	}
	if ep != nil && (ep.Provider == "azure_content_safety" || ep.Provider == "azure_inference") {
		return AzureCognitiveServicesScope, nil
	}
	return AzureEntraScope, nil
}

func azureToken(ctx context.Context, key string, doc structuredCredential, ep *catgen.Endpoint) (string, error) {
	scope, err := azureEntraScope(doc, ep)
	if err != nil {
		return "", err
	}
	credentialTokens.mu.Lock()
	cred, ok := credentialTokens.azure[key]
	if !ok {
		options := &azidentity.ClientSecretCredentialOptions{}
		if doc.AuthorityHost != "" {
			options.Cloud = cloud.Configuration{ActiveDirectoryAuthorityHost: doc.AuthorityHost}
			options.DisableInstanceDiscovery = true
		}
		if azureTransport != nil {
			options.Transport = azureTransport
		}
		created, err := azidentity.NewClientSecretCredential(doc.TenantID, doc.ClientID, doc.ClientSecret, options)
		if err != nil {
			credentialTokens.mu.Unlock()
			return "", fmt.Errorf("%w: azure entra: %v", ErrCredentialFormat, err)
		}
		cred = created
		credentialTokens.azure[key] = cred
	}
	credentialTokens.mu.Unlock()

	endWait := beginCredentialExchangeWait(ctx)
	token, err := cred.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{scope}})
	endWait()
	if err != nil {
		return "", fmt.Errorf("%w: azure entra: %v", ErrCredentialExchange, err)
	}
	return token.Token, nil
}

func newRequestUUID() string {
	return uuid.NewString()
}

// ErrCredentialExchange indicates credential exchange.
var ErrCredentialExchange = errors.New("catalog: credential token exchange failed")
