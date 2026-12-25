// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestsign

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const (
	HeaderAMZDate          = "X-Amz-Date"
	HeaderAMZContentSHA256 = "X-Amz-Content-Sha256"
	HeaderAMZSecurityToken = "X-Amz-Security-Token"

	SigV4Algorithm = "AWS4-HMAC-SHA256"

	sigV4TimeLayout = "20060102T150405Z"

	sigV4DateLayout = "20060102"

	sigV4SkewWindow = 15 * time.Minute
)

var errSigV4Authorization = errors.New("requestsign: the AWS SigV4 authorization does not match the request")

var awsV4Signer = v4.NewSigner()

var sigV4UnsignedHeaders = map[string]struct{}{
	"authorization":       {},
	"connection":          {},
	"content-length":      {},
	"expect":              {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"transfer-encoding":   {},
	"upgrade":             {},
	"user-agent":          {},
	"x-amzn-trace-id":     {},
}

var sigV4StaleAuthHeaders = map[string]struct{}{
	"authorization":        {},
	"x-api-key":            {},
	"x-amz-content-sha256": {},
	"x-amz-date":           {},
	"x-amz-security-token": {},
}

var awsRegionPattern = regexp.MustCompile(`^[a-z]{2,4}(?:-[a-z0-9]+)+-[0-9]+$`)

var awsDomainSuffixes = []string{
	".amazonaws.com.cn",
	".amazonaws.com",
	".api.aws",
	".c2s.ic.gov",
	".sc2s.sgov.gov",
	".cloud.adc-e.uk",
	".csp.hci.ic.gov",
}

// ExtractAWSRegion handles extract AWS region.
func ExtractAWSRegion(hostport string) (string, bool) {
	host := strings.TrimSpace(hostport)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return "", false
	}
	for _, suffix := range awsDomainSuffixes {
		prefix, ok := strings.CutSuffix(host, suffix)
		if !ok || prefix == "" {
			continue
		}
		parts := strings.Split(prefix, ".")
		if len(parts) < 2 {

			return "", false
		}

		for i := len(parts) - 1; i >= 1; i-- {
			cand := parts[i]
			if cand == "dualstack" {
				continue
			}
			if awsRegionPattern.MatchString(cand) {
				return cand, true
			}
		}

		last := parts[len(parts)-1]
		if last != "" && last != "dualstack" && isRegionToken(last) {
			return last, true
		}
		return "", false
	}
	return "", false
}

func isRegionToken(s string) bool {
	for i := range len(s) {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return len(s) > 0 && s[0] != '-' && s[len(s)-1] != '-'
}

func payloadSHA256(payload io.WriterTo) (string, error) {
	h := sha256.New()
	if payload != nil {
		if _, err := payload.WriteTo(h); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func deleteHeadersFold(h http.Header, lowerNames map[string]struct{}, extra string) {
	extraLower := strings.ToLower(strings.TrimSpace(extra))
	for k := range h {
		lk := strings.ToLower(k)
		if _, ok := lowerNames[lk]; ok || (extraLower != "" && lk == extraLower) {
			delete(h, k)
		}
	}
}

func signAWSSigV4(ep *catgen.Endpoint, key, method, target string, header http.Header, payload io.WriterTo, now time.Time) error {
	creds, err := catalog.AWSCredentials(key)
	if err != nil {
		return err
	}
	service := strings.TrimSpace(ep.Credential.Service)
	if service == "" {
		return fmt.Errorf("requestsign: endpoint %s has aws_sigv4 scheme without service name", ep.Key)
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return fmt.Errorf("requestsign: endpoint %s request address is not an absolute URL", ep.Key)
	}
	region := creds.Region
	if region == "" {
		var ok bool
		region, ok = ExtractAWSRegion(u.Host)
		if !ok {
			return fmt.Errorf("%w: endpoint %s host %q has no AWS region; set region in the %s credential",
				catalog.ErrCredentialFormat, ep.Key, u.Host, catalog.CredentialTypeAWSSigV4)
		}
	}
	payloadHash, err := payloadSHA256(payload)
	if err != nil {
		return fmt.Errorf("requestsign: endpoint %s hash payload: %w", ep.Key, err)
	}
	if method == "" {
		method = http.MethodPost
	} else {
		method = strings.ToUpper(method)
	}

	deleteHeadersFold(header, sigV4StaleAuthHeaders, ep.Credential.HeaderName)
	header.Set(HeaderAMZContentSHA256, payloadHash)

	signHeaders := make(http.Header, len(header))
	for k, vals := range header {
		lk := strings.ToLower(k)
		if _, skip := sigV4UnsignedHeaders[lk]; skip || strings.EqualFold(k, "Host") {
			continue
		}
		ck := http.CanonicalHeaderKey(k)
		signHeaders[ck] = append(signHeaders[ck], vals...)
	}

	signURL := *u
	signReq := &http.Request{
		Method: method,
		URL:    &signURL,
		Host:   u.Host,
		Header: signHeaders,
	}
	awsCreds := aws.Credentials{
		AccessKeyID:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		SessionToken:    creds.SessionToken,
	}
	if err := awsV4Signer.SignHTTP(context.Background(), awsCreds, signReq, payloadHash, service, region, now.UTC()); err != nil {
		return fmt.Errorf("requestsign: endpoint %s sign aws_sigv4: %w", ep.Key, err)
	}

	header.Set(HeaderAMZDate, signReq.Header.Get(HeaderAMZDate))
	if tok := signReq.Header.Get(HeaderAMZSecurityToken); tok != "" {
		header.Set(HeaderAMZSecurityToken, tok)
	}
	authHeader := ep.Credential.HeaderName
	if authHeader == "" {
		authHeader = "Authorization"
	}
	header.Set(authHeader, ep.Credential.ValuePrefix+signReq.Header.Get("Authorization"))
	return nil
}

type SigV4AuthorizationParts struct {
	AccessKeyID   string
	Date          string
	Region        string
	Service       string
	SignedHeaders []string
	Signature     string
}

// ParseSigV4Authorization parses sig v4authorization from its wire or text representation.
func ParseSigV4Authorization(value string) (SigV4AuthorizationParts, error) {
	trimmed := strings.TrimSpace(value)
	rest, ok := strings.CutPrefix(trimmed, SigV4Algorithm+" ")
	if !ok {
		return SigV4AuthorizationParts{}, fmt.Errorf("%w: missing %s prefix", errSigV4Authorization, SigV4Algorithm)
	}
	fields := map[string]string{}
	for _, seg := range strings.Split(rest, ",") {
		seg = strings.TrimSpace(seg)
		k, v, found := strings.Cut(seg, "=")
		if !found || k == "" || v == "" {
			return SigV4AuthorizationParts{}, fmt.Errorf("%w: malformed parameter %q", errSigV4Authorization, seg)
		}
		if _, dup := fields[k]; dup {
			return SigV4AuthorizationParts{}, fmt.Errorf("%w: duplicate parameter %q", errSigV4Authorization, k)
		}
		fields[k] = v
	}
	credParts := strings.Split(fields["Credential"], "/")
	if len(credParts) != 5 || credParts[4] != "aws4_request" || credParts[0] == "" || credParts[1] == "" || credParts[2] == "" || credParts[3] == "" {
		return SigV4AuthorizationParts{}, fmt.Errorf("%w: malformed Credential %q", errSigV4Authorization, fields["Credential"])
	}
	signedRaw := fields["SignedHeaders"]
	sig := fields["Signature"]
	if signedRaw == "" || len(sig) != 64 {
		return SigV4AuthorizationParts{}, fmt.Errorf("%w: missing SignedHeaders or Signature", errSigV4Authorization)
	}
	if _, err := hex.DecodeString(sig); err != nil {
		return SigV4AuthorizationParts{}, fmt.Errorf("%w: invalid Signature hex", errSigV4Authorization)
	}
	return SigV4AuthorizationParts{
		AccessKeyID:   credParts[0],
		Date:          credParts[1],
		Region:        credParts[2],
		Service:       credParts[3],
		SignedHeaders: strings.Split(signedRaw, ";"),
		Signature:     strings.ToLower(sig),
	}, nil
}

// VerifySigV4Request handles verify sig v4request.
func VerifySigV4Request(r *http.Request, body []byte, creds catalog.AWSSigV4Credentials, wantService, wantRegion string, now time.Time) error {
	authVal := r.Header.Get("Authorization")
	parts, err := ParseSigV4Authorization(authVal)
	if err != nil {
		return err
	}
	if parts.AccessKeyID != creds.AccessKeyID {
		return fmt.Errorf("%w: access key id %q != %q", errSigV4Authorization, parts.AccessKeyID, creds.AccessKeyID)
	}
	if wantService != "" && parts.Service != wantService {
		return fmt.Errorf("%w: service %q != %q", errSigV4Authorization, parts.Service, wantService)
	}
	if wantRegion != "" && parts.Region != wantRegion {
		return fmt.Errorf("%w: region %q != %q", errSigV4Authorization, parts.Region, wantRegion)
	}
	amzDate := r.Header.Get(HeaderAMZDate)
	at, err := time.Parse(sigV4TimeLayout, amzDate)
	if err != nil {
		return fmt.Errorf("%w: invalid X-Amz-Date %q: %v", errSigV4Authorization, amzDate, err)
	}
	if at.Format(sigV4DateLayout) != parts.Date {
		return fmt.Errorf("%w: credential date %q != X-Amz-Date %q", errSigV4Authorization, parts.Date, amzDate)
	}
	if !now.IsZero() && (now.Before(at.Add(-sigV4SkewWindow)) || now.After(at.Add(sigV4SkewWindow))) {
		return fmt.Errorf("%w: signature timestamp %s outside skew window around %s", errSigV4Authorization, amzDate, now.UTC().Format(sigV4TimeLayout))
	}
	sum := sha256.Sum256(body)
	wantHash := hex.EncodeToString(sum[:])
	if gotHash := r.Header.Get(HeaderAMZContentSHA256); gotHash != "" && !strings.EqualFold(gotHash, wantHash) {
		return fmt.Errorf("%w: X-Amz-Content-Sha256 %q != body sha256 %q", errSigV4Authorization, gotHash, wantHash)
	}
	if gotTok := r.Header.Get(HeaderAMZSecurityToken); gotTok != creds.SessionToken {
		return fmt.Errorf("%w: session token mismatch", errSigV4Authorization)
	}

	verifyHeaders := make(http.Header, len(parts.SignedHeaders))
	hasHost := false
	for _, name := range parts.SignedHeaders {
		if name == "host" {
			hasHost = true
			continue
		}
		var matched []string
		for hk, hv := range r.Header {
			if strings.ToLower(hk) == name {
				matched = append(matched, hv...)
			}
		}
		if len(matched) == 0 {
			return fmt.Errorf("%w: signed header %q missing from request", errSigV4Authorization, name)
		}
		verifyHeaders[http.CanonicalHeaderKey(name)] = matched
	}
	if !hasHost {
		return fmt.Errorf("%w: host must be in SignedHeaders", errSigV4Authorization)
	}
	host := r.Host
	if host == "" && r.URL != nil {
		host = r.URL.Host
	}
	u := *r.URL
	if u.Scheme == "" {
		u.Scheme = "https"
	}
	if u.Host == "" {
		u.Host = host
	}
	verifyReq := &http.Request{
		Method: r.Method,
		URL:    &u,
		Host:   host,
		Header: verifyHeaders,
	}
	awsCreds := aws.Credentials{
		AccessKeyID:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		SessionToken:    creds.SessionToken,
	}
	if err := awsV4Signer.SignHTTP(context.Background(), awsCreds, verifyReq, wantHash, parts.Service, parts.Region, at); err != nil {
		return fmt.Errorf("%w: recompute signature: %v", errSigV4Authorization, err)
	}
	wantParts, err := ParseSigV4Authorization(verifyReq.Header.Get("Authorization"))
	if err != nil {
		return err
	}
	if !bytes.Equal(bytes.ToLower([]byte(strings.Join(wantParts.SignedHeaders, ";"))), []byte(strings.Join(parts.SignedHeaders, ";"))) ||
		!hmac.Equal([]byte(wantParts.Signature), []byte(parts.Signature)) {
		return fmt.Errorf("%w: signature mismatch", errSigV4Authorization)
	}
	return nil
}
