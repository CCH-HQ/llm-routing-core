// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestsign

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const (
	// ACS3Algorithm is the Alibaba Cloud OpenAPI V3 request signing algorithm.
	ACS3Algorithm = "ACS3-HMAC-SHA256"

	// HeaderACSAction names the RPC action header for Alibaba Cloud OpenAPI V3.
	HeaderACSAction = "x-acs-action"
	// HeaderACSVersion names the API version header for Alibaba Cloud OpenAPI V3.
	HeaderACSVersion = "x-acs-version"
	// HeaderACSDate names the UTC ISO-8601 signing timestamp header.
	HeaderACSDate = "x-acs-date"
	// HeaderACSSignatureNonce names the per-request unique nonce header.
	HeaderACSSignatureNonce = "x-acs-signature-nonce"
	// HeaderACSContentSHA256 names the lowercase hex SHA-256 body hash header.
	HeaderACSContentSHA256 = "x-acs-content-sha256"
	// HeaderACSSecurityToken names the optional STS security token header.
	HeaderACSSecurityToken = "x-acs-security-token"
)

const (
	acs3DateLayout       = "2006-01-02T15:04:05Z"
	acs3MaxClockSkew     = 15 * time.Minute
	acs3EmptyPayloadHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

var (
	errACS3Authorization = errors.New("requestsign: the ACS3 authorization does not match the request")
	acs3NonceGenerator   = generateACS3Nonce
)

func generateACS3Nonce() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func signACS3(ep *catgen.Endpoint, key, method, target string, header http.Header, payload io.WriterTo, now time.Time) error {
	creds, err := catalog.AliyunCredentials(key)
	if err != nil {
		return err
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return fmt.Errorf("requestsign: endpoint %s request address is not an absolute URL", ep.Key)
	}

	// Clear stale signing headers before re-signing on retries/failovers.
	header.Del("Authorization")
	if ep.Credential.HeaderName != "" && !strings.EqualFold(ep.Credential.HeaderName, "Authorization") {
		header.Del(ep.Credential.HeaderName)
	}
	header.Del(HeaderACSDate)
	header.Del(HeaderACSSignatureNonce)
	header.Del(HeaderACSContentSHA256)
	header.Del(HeaderACSSecurityToken)

	for _, name := range []string{HeaderACSAction, HeaderACSVersion} {
		if header.Get(name) != "" {
			continue
		}
		if def, ok := acs3HeaderDefault(ep, name); ok {
			header.Set(name, def)
		}
	}
	if header.Get(HeaderACSAction) == "" {
		return fmt.Errorf("requestsign: endpoint %s has no %s for ACS3 request signing", ep.Key, HeaderACSAction)
	}
	if header.Get(HeaderACSVersion) == "" {
		return fmt.Errorf("requestsign: endpoint %s has no %s for ACS3 request signing", ep.Key, HeaderACSVersion)
	}

	payloadHash := acs3EmptyPayloadHash
	if payload != nil {
		digest := sha256.New()
		if _, err := payload.WriteTo(digest); err != nil {
			return fmt.Errorf("requestsign: hash request payload for ACS3 signing: %w", err)
		}
		payloadHash = hex.EncodeToString(digest.Sum(nil))
	}

	nonce, err := acs3NonceGenerator()
	if err != nil {
		return fmt.Errorf("requestsign: generate ACS3 signature nonce: %w", err)
	}
	header.Set(HeaderACSDate, now.UTC().Format(acs3DateLayout))
	header.Set(HeaderACSSignatureNonce, nonce)
	header.Set(HeaderACSContentSHA256, payloadHash)
	if creds.SecurityToken != "" {
		header.Set(HeaderACSSecurityToken, creds.SecurityToken)
	}

	signHeaders := acs3CollectHeaders(u.Host, header)
	authHeader := ACS3Authorization(creds.AccessKeyID, creds.SecretAccessKey, method, u.EscapedPath(), u.Query(), signHeaders, payloadHash)
	header.Set(ep.Credential.HeaderName, ep.Credential.ValuePrefix+authHeader)
	return nil
}

func acs3HeaderDefault(ep *catgen.Endpoint, name string) (string, bool) {
	for _, p := range ep.Parameters {
		if p.In == catgen.ParameterInHeader && p.HasDefault && strings.EqualFold(p.Name, name) {
			return p.Default, true
		}
	}
	return "", false
}

func acs3CollectHeaders(host string, header http.Header) http.Header {
	out := http.Header{}
	if host != "" {
		out["host"] = []string{host}
	}
	for name, values := range header {
		lower := strings.ToLower(name)
		if lower == "host" {
			continue
		}
		if acs3ShouldSignHeader(lower) {
			out[lower] = append(out[lower], values...)
		}
	}
	return out
}

func acs3ShouldSignHeader(lowerName string) bool {
	return lowerName == "host" || lowerName == "content-type" || strings.HasPrefix(lowerName, "x-acs-")
}

// ACS3Authorization computes the Alibaba Cloud OpenAPI V3 ACS3-HMAC-SHA256 Authorization header value.
// It matches github.com/alibabacloud-go/openapi-util/service.GetAuthorization byte-for-byte.
func ACS3Authorization(accessKeyID, secretAccessKey, method, pathname string, query url.Values, headers http.Header, payloadSHA256 string) string {
	canonicalURI := acs3CanonicalURI(pathname)
	canonicalQuery := acs3CanonicalQuery(query)
	canonicalHeaders, signedHeaders := acs3CanonicalHeaders(headers)

	canonicalRequest := strings.ToUpper(method) + "\n" +
		canonicalURI + "\n" +
		canonicalQuery + "\n" +
		canonicalHeaders + "\n" +
		signedHeaders + "\n" +
		payloadSHA256

	hashedCanonicalRequest := acs3SHA256Hex([]byte(canonicalRequest))
	stringToSign := ACS3Algorithm + "\n" + hashedCanonicalRequest
	signature := hex.EncodeToString(acs3HMACSHA256([]byte(secretAccessKey), []byte(stringToSign)))

	return fmt.Sprintf("%s Credential=%s,SignedHeaders=%s,Signature=%s",
		ACS3Algorithm, accessKeyID, signedHeaders, signature)
}

func acs3CanonicalURI(escapedPath string) string {
	if escapedPath == "" {
		return "/"
	}
	// escapedPath comes from url.URL.EscapedPath(), where spaces are already %20
	// and '+' is a literal plus sign; only '*' and '%7E' need RFC 3986 normalization.
	r := strings.NewReplacer("*", "%2A", "%7E", "~")
	return r.Replace(escapedPath)
}

func acs3CanonicalQuery(query url.Values) string {
	if len(query) == 0 {
		return ""
	}
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var parts []string
	for _, k := range keys {
		encKey := acs3PercentEncode(k)
		vals := query[k]
		if len(vals) == 0 {
			parts = append(parts, encKey+"=")
			continue
		}
		sortedVals := slices.Clone(vals)
		sort.Strings(sortedVals)
		for _, v := range sortedVals {
			parts = append(parts, encKey+"="+acs3PercentEncode(v))
		}
	}
	return strings.Join(parts, "&")
}

func acs3PercentEncode(s string) string {
	escaped := url.QueryEscape(s)
	r := strings.NewReplacer("+", "%20", "*", "%2A", "%7E", "~")
	return r.Replace(escaped)
}

func acs3CanonicalHeaders(headers http.Header) (canonicalHeaders, signedHeaders string) {
	grouped := make(map[string][]string, len(headers))
	for name, values := range headers {
		lower := strings.ToLower(name)
		if !acs3ShouldSignHeader(lower) {
			continue
		}
		for _, v := range values {
			grouped[lower] = append(grouped[lower], strings.TrimSpace(v))
		}
	}
	names := make([]string, 0, len(grouped))
	for name := range grouped {
		names = append(names, name)
	}
	sort.Strings(names)

	var b strings.Builder
	for _, name := range names {
		vals := grouped[name]
		sort.Strings(vals)
		b.WriteString(name)
		b.WriteByte(':')
		b.WriteString(strings.Join(vals, ","))
		b.WriteByte('\n')
	}
	return b.String(), strings.Join(names, ";")
}

func acs3SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func acs3HMACSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

// ACS3AuthorizationParts holds parsed components of an ACS3-HMAC-SHA256 Authorization header.
type ACS3AuthorizationParts struct {
	Algorithm     string
	AccessKeyID   string
	SignedHeaders []string
	Signature     string
}

// ParseACS3Authorization parses an ACS3-HMAC-SHA256 Authorization header value.
func ParseACS3Authorization(value string) (ACS3AuthorizationParts, error) {
	trimmed := strings.TrimSpace(value)
	rest, ok := strings.CutPrefix(trimmed, ACS3Algorithm+" ")
	if !ok {
		return ACS3AuthorizationParts{}, fmt.Errorf("%w: must start with %s", errACS3Authorization, ACS3Algorithm)
	}
	var out ACS3AuthorizationParts
	out.Algorithm = ACS3Algorithm
	for _, part := range strings.Split(rest, ",") {
		k, v, found := strings.Cut(strings.TrimSpace(part), "=")
		if !found {
			return ACS3AuthorizationParts{}, fmt.Errorf("%w: malformed field %q", errACS3Authorization, part)
		}
		switch k {
		case "Credential":
			out.AccessKeyID = v
		case "SignedHeaders":
			if v != "" {
				out.SignedHeaders = strings.Split(v, ";")
			}
		case "Signature":
			out.Signature = v
		default:
			return ACS3AuthorizationParts{}, fmt.Errorf("%w: unexpected field %q", errACS3Authorization, k)
		}
	}
	if out.AccessKeyID == "" || len(out.SignedHeaders) == 0 || out.Signature == "" {
		return ACS3AuthorizationParts{}, fmt.Errorf("%w: missing Credential, SignedHeaders or Signature", errACS3Authorization)
	}
	return out, nil
}

// VerifyACS3Request verifies an incoming HTTP request signed with ACS3-HMAC-SHA256.
func VerifyACS3Request(r *http.Request, body []byte, creds catalog.AliyunAKSKCredentials, now time.Time) error {
	parts, err := ParseACS3Authorization(r.Header.Get("Authorization"))
	if err != nil {
		return err
	}
	if parts.AccessKeyID != creds.AccessKeyID {
		return fmt.Errorf("%w: access key id %q", errACS3Authorization, parts.AccessKeyID)
	}

	dateStr := r.Header.Get(HeaderACSDate)
	at, err := time.Parse(acs3DateLayout, dateStr)
	if err != nil {
		return fmt.Errorf("%w: invalid %s %q", errACS3Authorization, HeaderACSDate, dateStr)
	}
	if now.UTC().Before(at.Add(-acs3MaxClockSkew)) || now.UTC().After(at.Add(acs3MaxClockSkew)) {
		return fmt.Errorf("%w: %s %s is outside the allowed skew window", errACS3Authorization, HeaderACSDate, dateStr)
	}
	if strings.TrimSpace(r.Header.Get(HeaderACSSignatureNonce)) == "" {
		return fmt.Errorf("%w: missing %s", errACS3Authorization, HeaderACSSignatureNonce)
	}
	if strings.TrimSpace(r.Header.Get(HeaderACSAction)) == "" {
		return fmt.Errorf("%w: missing %s", errACS3Authorization, HeaderACSAction)
	}
	if strings.TrimSpace(r.Header.Get(HeaderACSVersion)) == "" {
		return fmt.Errorf("%w: missing %s", errACS3Authorization, HeaderACSVersion)
	}

	wantHash := acs3SHA256Hex(body)
	gotHash := strings.TrimSpace(r.Header.Get(HeaderACSContentSHA256))
	if !strings.EqualFold(wantHash, gotHash) {
		return fmt.Errorf("%w: %s %q does not match payload hash %q", errACS3Authorization, HeaderACSContentSHA256, gotHash, wantHash)
	}

	gotToken := strings.TrimSpace(r.Header.Get(HeaderACSSecurityToken))
	if creds.SecurityToken != gotToken {
		return fmt.Errorf("%w: %s mismatch", errACS3Authorization, HeaderACSSecurityToken)
	}

	for _, required := range []string{"host", HeaderACSAction, HeaderACSVersion, HeaderACSDate, HeaderACSSignatureNonce, HeaderACSContentSHA256} {
		if !slices.Contains(parts.SignedHeaders, required) {
			return fmt.Errorf("%w: SignedHeaders missing %s", errACS3Authorization, required)
		}
	}
	if creds.SecurityToken != "" && !slices.Contains(parts.SignedHeaders, HeaderACSSecurityToken) {
		return fmt.Errorf("%w: SignedHeaders missing %s", errACS3Authorization, HeaderACSSecurityToken)
	}

	signed := http.Header{}
	for _, name := range parts.SignedHeaders {
		if name == "host" {
			host := r.Host
			if host == "" {
				host = r.URL.Host
			}
			signed["host"] = []string{host}
			continue
		}
		vals := r.Header.Values(name)
		if len(vals) == 0 {
			return fmt.Errorf("%w: signed header %s missing from request", errACS3Authorization, name)
		}
		signed[name] = append([]string(nil), vals...)
	}

	wantAuth := ACS3Authorization(creds.AccessKeyID, creds.SecretAccessKey, r.Method, r.URL.EscapedPath(), r.URL.Query(), signed, wantHash)
	gotAuth := strings.TrimSpace(r.Header.Get("Authorization"))
	if !hmac.Equal([]byte(wantAuth), []byte(gotAuth)) {
		return fmt.Errorf("%w: signature mismatch", errACS3Authorization)
	}
	return nil
}
