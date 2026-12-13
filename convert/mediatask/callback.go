// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

type CallbackVerification string

const (
	CallbackSigned   CallbackVerification = "signature"
	CallbackUnsigned CallbackVerification = "unsigned"
)

const (
	JWKSGemini = "gemini"
	JWKSFal    = "fal"
)

var DefaultJWKSURLs = map[string]string{
	JWKSGemini: "https://generativelanguage.googleapis.com/.well-known/jwks.json",
	JWKSFal:    "https://rest.fal.ai/.well-known/jwks.json",
}

const CallbackTolerance = 5 * time.Minute

// ErrCallbackRejected indicates callback rejected.
var ErrCallbackRejected = errors.New("mediatask: the upstream callback failed verification")

type CallbackRequest struct {
	Header http.Header
	Body   []byte
	URI    string
	Bound  Bound
	Now    time.Time
}

// CallbackKeys defines the interface for callback keys.
type CallbackKeys interface {
	PublicKey(ctx context.Context, jwks, kid string) (crypto.PublicKey, error)

	PublicKeys(ctx context.Context, jwks string) ([]crypto.PublicKey, error)

	SigningSecret(ctx context.Context) (secret string, ok bool, err error)

	UpstreamSecret(ctx context.Context, refresh bool) (string, error)
}

// UpstreamSecretSource defines the interface for upstream secret source.
type UpstreamSecretSource interface {
	SecretPath() string

	DecodeSecret(resp Response) (string, error)
}

func rejected(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrCallbackRejected, fmt.Sprintf(format, args...))
}

func verifyStandardWebhooks(secret string, in CallbackRequest) error {
	wh, err := standardwebhooks.NewWebhook(secret)
	if err != nil {
		return fmt.Errorf("mediatask: the callback signing secret is not a Standard Webhooks secret: %w", err)
	}
	if err := wh.Verify(in.Body, in.Header); err != nil {
		return rejected("standard webhooks: %v", err)
	}
	return nil
}

const geminiWebhookIssuer = "https://generativelanguage.googleapis.com"

func verifyGeminiJWT(ctx context.Context, in CallbackRequest, keys CallbackKeys) error {
	if err := checkUnixTimestamp(in.Header.Get(standardwebhooks.HeaderWebhookTimestamp), in.Now); err != nil {
		return err
	}
	raw := strings.TrimSpace(in.Header.Get("Webhook-Signature"))
	if raw == "" {
		return rejected("the Webhook-Signature header is missing")
	}
	var lookupErr error
	claims := jwt.MapClaims{}
	_, err := jwt.ParseWithClaims(raw, claims, func(token *jwt.Token) (any, error) {
		kid, _ := token.Header["kid"].(string)
		if kid == "" {
			return nil, errors.New("the token has no kid")
		}
		key, err := keys.PublicKey(ctx, JWKSGemini, kid)
		if err != nil {
			lookupErr = err
			return nil, err
		}
		return key, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodRS256.Alg()}),
		jwt.WithIssuer(geminiWebhookIssuer),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(func() time.Time { return in.Now }),
		jwt.WithLeeway(CallbackTolerance),
	)
	if lookupErr != nil && !errors.Is(lookupErr, ErrCallbackRejected) {
		return fmt.Errorf("mediatask: gemini webhook public key: %w", lookupErr)
	}
	if err != nil {
		return rejected("gemini webhook token: %v", err)
	}
	iat, err := claims.GetIssuedAt()
	if err != nil || iat == nil {
		return rejected("gemini webhook token is missing iat")
	}
	if diff := in.Now.Sub(iat.Time); diff > CallbackTolerance || diff < -CallbackTolerance {
		return rejected("gemini webhook token iat is outside the tolerance window")
	}
	aud, err := claims.GetAudience()
	if err != nil {
		return rejected("gemini webhook token has malformed aud: %v", err)
	}
	if len(aud) > 0 && in.URI != "" {
		matched := false
		for _, a := range aud {
			if a == in.URI {
				matched = true
				break
			}
		}
		if !matched {
			return rejected("gemini webhook token aud does not match callback URI")
		}
	}
	if jti, ok := claims["jti"].(string); ok && jti != "" {
		if whID := strings.TrimSpace(in.Header.Get(standardwebhooks.HeaderWebhookID)); whID != "" && jti != whID {
			return rejected("gemini webhook token jti does not match webhook-id")
		}
	}
	for _, field := range []string{"sha256", "body_sha256", "content_sha256"} {
		v, ok := claims[field]
		if !ok || v == nil {
			continue
		}
		digest, ok := v.(string)
		if !ok || strings.TrimSpace(digest) == "" {
			return rejected("gemini webhook token has malformed %s claim", field)
		}
		sum := sha256.Sum256(in.Body)
		expectHex := hex.EncodeToString(sum[:])
		if !hmac.Equal([]byte(strings.ToLower(strings.TrimSpace(digest))), []byte(expectHex)) {
			return rejected("gemini webhook token %s does not match callback body", field)
		}
	}
	return nil
}

const (
	falHeaderRequestID = "X-Fal-Webhook-Request-Id"
	falHeaderUserID    = "X-Fal-Webhook-User-Id"
	falHeaderTimestamp = "X-Fal-Webhook-Timestamp"
	falHeaderSignature = "X-Fal-Webhook-Signature"
)

// FalSignedMessage handles fal signed message.
func FalSignedMessage(requestID, userID, timestamp string, body []byte) []byte {
	sum := sha256.Sum256(body)
	return []byte(strings.Join([]string{requestID, userID, timestamp, hex.EncodeToString(sum[:])}, "\n"))
}

func verifyFal(ctx context.Context, in CallbackRequest, keys CallbackKeys) error {
	requestID := in.Header.Get(falHeaderRequestID)
	userID := in.Header.Get(falHeaderUserID)
	timestamp := in.Header.Get(falHeaderTimestamp)
	signature := in.Header.Get(falHeaderSignature)
	if requestID == "" || userID == "" || timestamp == "" || signature == "" {
		return rejected("fal webhook headers are missing")
	}
	if err := checkUnixTimestamp(timestamp, in.Now); err != nil {
		return err
	}
	if in.Bound.UpstreamTaskID != "" && requestID != in.Bound.UpstreamTaskID {
		return rejected("fal webhook request id does not match the bound request")
	}
	sig, err := hex.DecodeString(signature)
	if err != nil {
		return rejected("fal webhook signature is not hex")
	}
	pub, err := keys.PublicKeys(ctx, JWKSFal)
	if err != nil {
		return fmt.Errorf("mediatask: fal webhook public keys: %w", err)
	}
	message := FalSignedMessage(requestID, userID, timestamp, in.Body)
	for _, key := range pub {
		if k, ok := key.(ed25519.PublicKey); ok && ed25519.Verify(k, message, sig) {
			return nil
		}
	}
	return rejected("fal webhook signature does not match any published key")
}

// TripoSignature handles tripo signature.
func TripoSignature(secret, timestamp string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(timestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

const TripoSignatureHeader = "Tripo-Webhook-Signature"

func verifyTripo(secret string, in CallbackRequest) error {
	var timestamp string
	var signatures []string
	for _, part := range strings.Split(in.Header.Get(TripoSignatureHeader), ",") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch name {
		case "t":
			timestamp = value
		case "v1":
			signatures = append(signatures, value)
		}
	}
	if timestamp == "" || len(signatures) == 0 {
		return rejected("the Tripo-Webhook-Signature header is missing or malformed")
	}
	if err := checkUnixTimestamp(timestamp, in.Now); err != nil {
		return err
	}
	expected := TripoSignature(secret, timestamp, in.Body)
	for _, sig := range signatures {
		if hmac.Equal([]byte(strings.ToLower(sig)), []byte(expected)) {
			return nil
		}
	}
	return rejected("the Tripo webhook signature does not match")
}

func checkUnixTimestamp(raw string, now time.Time) error {
	if raw == "" {
		return rejected("the callback timestamp is missing")
	}
	sec, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return rejected("the callback timestamp is not a Unix time")
	}
	at := time.Unix(sec, 0)
	if now.Sub(at) > CallbackTolerance || at.Sub(now) > CallbackTolerance {
		return rejected("the callback timestamp is outside the %s tolerance", CallbackTolerance)
	}
	return nil
}

func takeCallback(body []byte, path, wireField string) ([]byte, *ext.ClientCallback, error) {
	if !gjson.ValidBytes(body) || !gjson.ParseBytes(body).IsObject() {
		return nil, nil, fmt.Errorf("mediatask: the submit body is not a JSON object")
	}
	value := gjson.GetBytes(body, path)
	if !value.Exists() {
		return body, nil, nil
	}
	target := value.String()
	if value.IsArray() {
		target = value.Get("0").String()
	}
	out, err := sjson.DeleteBytes(body, path)
	if err != nil {
		return nil, nil, fmt.Errorf("mediatask: remove %s from the submit body: %w", path, err)
	}
	target = strings.TrimSpace(target)
	if target == "" {
		return out, nil, nil
	}
	field := wireField
	return out, &ext.ClientCallback{URL: target, WireField: &field}, nil
}

func replaceCallback(body []byte, path, wireField, callbackURL string, value func(string) any) ([]byte, *ext.ClientCallback, error) {
	out, client, err := takeCallback(body, path, wireField)
	if err != nil {
		return nil, nil, err
	}
	if callbackURL == "" {
		return out, client, nil
	}
	out, err = setJSON(out, path, value(callbackURL))
	if err != nil {
		return nil, nil, err
	}
	return out, client, nil
}

func asString(u string) any { return u }
