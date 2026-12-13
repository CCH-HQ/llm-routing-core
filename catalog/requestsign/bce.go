// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestsign

import (
	"crypto/hmac"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/baidubce/bce-sdk-go/auth"
	bcehttp "github.com/baidubce/bce-sdk-go/http"
	"github.com/baidubce/bce-sdk-go/util"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const HeaderBCEDate = "x-bce-date"

const bceExpireSeconds = 1800

const bceAuthPrefix = "bce-auth-v1"

var bceSignedHeaders = map[string]struct{}{"host": {}, "content-type": {}}

var errBCEAuthorization = errors.New("requestsign: the BCE authorization does not match the request")

func signBCE(ep *catgen.Endpoint, key, method, target string, header http.Header, now time.Time) error {
	accessKeyID, secretAccessKey, err := catalog.BCEKeyPair(key)
	if err != nil {
		return err
	}
	u, err := url.Parse(target)
	if err != nil || u.Host == "" {
		return fmt.Errorf("requestsign: endpoint %s request address is not an absolute URL", ep.Key)
	}
	at := now.UTC().Truncate(time.Second)
	header.Set(HeaderBCEDate, util.FormatISO8601Date(at.Unix()))
	headers, err := bceHeaders(u.Host, header, bceSignedHeaders)
	if err != nil {
		return fmt.Errorf("requestsign: endpoint %s: %w", ep.Key, err)
	}
	authorization, err := BCEAuthorization(accessKeyID, secretAccessKey, method, u.Path, u.Query(), headers, bceSignedHeaders, at)
	if err != nil {
		return fmt.Errorf("requestsign: endpoint %s: %w", ep.Key, err)
	}
	header.Set(ep.Credential.HeaderName, ep.Credential.ValuePrefix+authorization)
	return nil
}

func bceHeaders(host string, header http.Header, signed map[string]struct{}) (map[string]string, error) {
	out := map[string]string{bcehttp.HOST: host}
	for name, values := range header {
		lower := strings.ToLower(name)
		if lower == "host" {
			continue
		}
		if _, ok := signed[lower]; !ok && !strings.HasPrefix(lower, bcehttp.BCE_PREFIX) {
			continue
		}
		if len(values) != 1 {
			return nil, fmt.Errorf("the signed request header %s has %d values", name, len(values))
		}
		out[name] = values[0]
	}
	return out, nil
}

// BCEAuthorization handles bce authorization.
func BCEAuthorization(accessKeyID, secretAccessKey, method, path string, query url.Values, headers map[string]string, signed map[string]struct{}, at time.Time) (string, error) {
	cred, err := auth.NewBceCredentials(accessKeyID, secretAccessKey)
	if err != nil {
		return "", fmt.Errorf("%w: %v", catalog.ErrCredentialFormat, err)
	}
	params := make(map[string]string, len(query))
	for name, values := range query {
		if len(values) != 1 {
			return "", fmt.Errorf("the query parameter %s has %d values", name, len(values))
		}
		params[name] = values[0]
	}
	req := &bcehttp.Request{}
	req.SetMethod(strings.ToUpper(method))
	req.SetUri(path)
	req.SetParams(params)
	req.SetHeaders(headers)
	signer := auth.BceV1Signer{}
	signer.Sign(req, cred, &auth.SignOptions{HeadersToSign: signed, Timestamp: at.Unix(), ExpireSeconds: bceExpireSeconds})
	authorization := req.Header(bcehttp.AUTHORIZATION)
	if authorization == "" {
		return "", errors.New("the BCE signer produced no authorization")
	}
	return authorization, nil
}

type BCEAuthorizationParts struct {
	AccessKeyID   string
	Timestamp     time.Time
	ExpireSeconds int
	SignedHeaders []string
	Signature     string
}

// ParseBCEAuthorization parses bce authorization from its wire or text representation.
func ParseBCEAuthorization(value string) (BCEAuthorizationParts, error) {
	parts := strings.Split(strings.TrimSpace(value), "/")
	if len(parts) != 6 || parts[0] != bceAuthPrefix {
		return BCEAuthorizationParts{}, fmt.Errorf("%w: want %s/{accessKeyId}/{timestamp}/{expiration}/{signedHeaders}/{signature}", errBCEAuthorization, bceAuthPrefix)
	}
	at, err := util.ParseISO8601Date(parts[2])
	if err != nil {
		return BCEAuthorizationParts{}, fmt.Errorf("%w: timestamp %q: %v", errBCEAuthorization, parts[2], err)
	}
	expire, err := strconv.Atoi(parts[3])
	if err != nil || expire <= 0 {
		return BCEAuthorizationParts{}, fmt.Errorf("%w: expiration %q", errBCEAuthorization, parts[3])
	}
	var signed []string
	if parts[4] != "" {
		signed = strings.Split(parts[4], ";")
	}
	return BCEAuthorizationParts{AccessKeyID: parts[1], Timestamp: at, ExpireSeconds: expire, SignedHeaders: signed, Signature: parts[5]}, nil
}

// VerifyBCERequest handles verify bce request.
func VerifyBCERequest(r *http.Request, accessKeyID, secretAccessKey string, now time.Time) error {
	parts, err := ParseBCEAuthorization(r.Header.Get("Authorization"))
	if err != nil {
		return err
	}
	if parts.AccessKeyID != accessKeyID {
		return fmt.Errorf("%w: access key id %q", errBCEAuthorization, parts.AccessKeyID)
	}
	window := time.Duration(parts.ExpireSeconds) * time.Second
	if now.Before(parts.Timestamp.Add(-window)) || now.After(parts.Timestamp.Add(window)) {
		return fmt.Errorf("%w: the signature time %s is outside the validity window", errBCEAuthorization, parts.Timestamp.Format(time.RFC3339))
	}
	if date := r.Header.Get(HeaderBCEDate); date != util.FormatISO8601Date(parts.Timestamp.Unix()) {
		return fmt.Errorf("%w: x-bce-date %q differs from the signature time", errBCEAuthorization, date)
	}
	signed := make(map[string]struct{}, len(parts.SignedHeaders))
	headers := map[string]string{}
	for _, name := range parts.SignedHeaders {
		signed[name] = struct{}{}
		if name == "host" {
			headers[bcehttp.HOST] = r.Host
			continue
		}
		values := r.Header.Values(name)
		if len(values) != 1 {
			return fmt.Errorf("%w: signed header %s has %d values", errBCEAuthorization, name, len(values))
		}
		headers[name] = values[0]
	}
	want, err := BCEAuthorization(accessKeyID, secretAccessKey, r.Method, r.URL.Path, r.URL.Query(), headers, signed, parts.Timestamp)
	if err != nil {
		return err
	}
	got := r.Header.Get("Authorization")
	if !hmac.Equal([]byte(want), []byte(got)) {
		return fmt.Errorf("%w: signature mismatch", errBCEAuthorization)
	}
	return nil
}
