// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

const (
	jwtNotBeforeSkew = 5 * time.Second
	jwtLifetime      = 30 * time.Minute
)

// ErrCredentialFormat indicates credential format.
var ErrCredentialFormat = errors.New("catalog: provider key does not match the endpoint credential scheme")

func IsBearerCredential(cred catgen.Credential) bool {
	return strings.EqualFold(strings.TrimSpace(cred.HeaderName), "Authorization") && strings.EqualFold(strings.TrimSpace(cred.ValuePrefix), "Bearer")
}

// CredentialValue handles credential value.
func CredentialValue(cred catgen.Credential, key string, now time.Time) (string, error) {
	switch cred.Scheme {
	case catgen.CredentialSchemeAPIKey:
		return cred.ValuePrefix + key, nil
	case catgen.CredentialSchemeJwtAkSk:
		accessKey, secretKey, hasColon := strings.Cut(key, ":")
		if !hasColon {

			return cred.ValuePrefix + key, nil
		}
		if accessKey == "" || secretKey == "" {
			return "", fmt.Errorf("%w: want <AccessKey>:<SecretKey>", ErrCredentialFormat)
		}
		token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
			"iss": accessKey,
			"nbf": now.Add(-jwtNotBeforeSkew).Unix(),
			"exp": now.Add(jwtLifetime).Unix(),
		})
		signed, err := token.SignedString([]byte(secretKey))
		if err != nil {
			return "", fmt.Errorf("catalog: sign credential JWT: %w", err)
		}
		return cred.ValuePrefix + signed, nil
	case catgen.CredentialSchemeTc3HmacSha256, catgen.CredentialSchemeBceAuthV1, catgen.CredentialSchemeAwsSigv4, catgen.CredentialSchemeAcs3HmacSha256:
		return "", fmt.Errorf("%w (header %q)", ErrRequestSigning, cred.HeaderName)
	}

	return "", fmt.Errorf("catalog: the credential scheme of header %q is not supported", cred.HeaderName)
}

// ApplyCredential handles apply credential.
func ApplyCredential(headers http.Header, cred catgen.Credential, key string, now time.Time) error {
	if key == "" || cred.HeaderName == "" {
		return nil
	}
	value, err := CredentialValue(cred, key, now)
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(cred.HeaderName)) {
	case "authorization":
		headers.Del("x-api-key")
	case "x-api-key":
		headers.Del("Authorization")
	}
	headers.Set(cred.HeaderName, value)
	return nil
}
