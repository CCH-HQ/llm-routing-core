// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const (
	HeaderTCAction    = "X-TC-Action"
	HeaderTCVersion   = "X-TC-Version"
	HeaderTCRegion    = "X-TC-Region"
	HeaderTCTimestamp = "X-TC-Timestamp"
)

const (
	tc3Algorithm  = "TC3-HMAC-SHA256"
	tc3Terminator = "tc3_request"
)

var tc3SignedHeaders = []string{"content-type", "host", "x-tc-action"}

// ErrRequestSigning indicates request signing.
var ErrRequestSigning = errors.New("catalog: the endpoint credential scheme signs the whole request")

func SignsRequest(cred catgen.Credential) bool {
	return cred.Scheme == catgen.CredentialSchemeTc3HmacSha256 ||
		cred.Scheme == catgen.CredentialSchemeBceAuthV1 ||
		cred.Scheme == catgen.CredentialSchemeAwsSigv4 ||
		cred.Scheme == catgen.CredentialSchemeAcs3HmacSha256
}

// SignTC3 handles sign tc3.
func SignTC3(ep *catgen.Endpoint, key, method, target string, header http.Header, payload io.WriterTo, now time.Time) error {
	cred := ep.Credential
	secretID, secretKey, ok := strings.Cut(key, ":")
	if !ok || secretID == "" || secretKey == "" {
		return fmt.Errorf("%w: want <SecretId>:<SecretKey>", ErrCredentialFormat)
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return fmt.Errorf("catalog: endpoint %s request address is not an absolute URL", ep.Key)
	}
	for _, name := range []string{HeaderTCAction, HeaderTCVersion, HeaderTCRegion} {
		if header.Get(name) != "" {
			continue
		}
		if value, ok := headerDefault(ep, name); ok {
			header.Set(name, value)
		}
	}
	if header.Get(HeaderTCAction) == "" {
		return fmt.Errorf("catalog: endpoint %s has no %s for request signing", ep.Key, HeaderTCAction)
	}
	digest := sha256.New()
	if _, err := payload.WriteTo(digest); err != nil {
		return fmt.Errorf("catalog: hash the request body for signing: %w", err)
	}
	timestamp := now.Unix()
	header.Set(HeaderTCTimestamp, strconv.FormatInt(timestamp, 10))
	authorization := tc3Authorization(secretID, secretKey, cred.Service, tc3Request{
		Method:        method,
		Path:          u.EscapedPath(),
		Query:         u.RawQuery,
		Headers:       map[string]string{"content-type": header.Get("Content-Type"), "host": u.Host, "x-tc-action": header.Get(HeaderTCAction)},
		Signed:        tc3SignedHeaders,
		PayloadSHA256: hex.EncodeToString(digest.Sum(nil)),
		At:            timestamp,
	})
	header.Set(cred.HeaderName, cred.ValuePrefix+authorization)
	return nil
}

func headerDefault(ep *catgen.Endpoint, name string) (string, bool) {
	for _, p := range ep.Parameters {
		if p.In == catgen.ParameterInHeader && p.HasDefault && strings.EqualFold(p.Name, name) {
			return p.Default, true
		}
	}
	return "", false
}

type tc3Request struct {
	Method        string
	Path          string
	Query         string
	Headers       map[string]string
	Signed        []string
	PayloadSHA256 string
	At            int64
}

func tc3Authorization(secretID, secretKey, service string, r tc3Request) string {
	date := time.Unix(r.At, 0).UTC().Format("2006-01-02")
	scope := date + "/" + service + "/" + tc3Terminator
	signature := hex.EncodeToString(hmacSHA256(tc3SigningKey(secretKey, date, service), tc3StringToSign(r, scope)))
	return tc3Algorithm + " Credential=" + secretID + "/" + scope + ", SignedHeaders=" + strings.Join(r.Signed, ";") + ", Signature=" + signature
}

func tc3CanonicalRequest(r tc3Request) string {
	path := r.Path
	if path == "" {
		path = "/"
	}
	var headers strings.Builder
	for _, name := range r.Signed {
		headers.WriteString(name)
		headers.WriteByte(':')
		headers.WriteString(strings.ToLower(strings.TrimSpace(r.Headers[name])))
		headers.WriteByte('\n')
	}
	return strings.Join([]string{
		strings.ToUpper(r.Method),
		path,
		r.Query,
		headers.String(),
		strings.Join(r.Signed, ";"),
		r.PayloadSHA256,
	}, "\n")
}

func tc3StringToSign(r tc3Request, scope string) []byte {
	return []byte(tc3Algorithm + "\n" + strconv.FormatInt(r.At, 10) + "\n" + scope + "\n" + sha256Hex([]byte(tc3CanonicalRequest(r))))
}

func tc3SigningKey(secretKey, date, service string) []byte {
	secretDate := hmacSHA256([]byte("TC3"+secretKey), []byte(date))
	secretService := hmacSHA256(secretDate, []byte(service))
	return hmacSHA256(secretService, []byte(tc3Terminator))
}

func hmacSHA256(key, data []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(data)
	return mac.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
