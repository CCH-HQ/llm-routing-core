// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	standardwebhooks "github.com/standard-webhooks/standard-webhooks/libraries/go"
)

type keyMaterial struct {
	byKid      map[string]crypto.PublicKey
	all        []crypto.PublicKey
	signing    string
	upstream   []string
	upstreamAt int
}

func (k *keyMaterial) PublicKey(_ context.Context, _, kid string) (crypto.PublicKey, error) {
	key, ok := k.byKid[kid]
	if !ok {
		return nil, rejected("unknown kid %s", kid)
	}
	return key, nil
}

func (k *keyMaterial) PublicKeys(context.Context, string) ([]crypto.PublicKey, error) {
	return k.all, nil
}

func (k *keyMaterial) SigningSecret(context.Context) (string, bool, error) {
	return k.signing, k.signing != "", nil
}

func (k *keyMaterial) UpstreamSecret(_ context.Context, refresh bool) (string, error) {
	if refresh && k.upstreamAt+1 < len(k.upstream) {
		k.upstreamAt++
	}
	return k.upstream[k.upstreamAt], nil
}

func newStandardSecret(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return "whsec_" + base64.StdEncoding.EncodeToString(raw)
}

func standardHeaders(t *testing.T, secret, id string, at time.Time, body []byte) http.Header {
	t.Helper()
	wh, err := standardwebhooks.NewWebhook(secret)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := wh.Sign(id, at, body)
	if err != nil {
		t.Fatal(err)
	}
	h := http.Header{}
	h.Set(standardwebhooks.HeaderWebhookID, id)
	h.Set(standardwebhooks.HeaderWebhookTimestamp, strconv.FormatInt(at.Unix(), 10))
	h.Set(standardwebhooks.HeaderWebhookSignature, sig)
	return h
}

func wantRejected(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrCallbackRejected) {
		t.Fatalf("err = %v, want a rejected callback", err)
	}
}

func TestStandardWebhooksCallbacks(t *testing.T) {
	now := time.Now()
	body := []byte(`{"task_id":"k-1","task_status":"succeed"}`)
	oldSecret, newSecret := newStandardSecret(t), newStandardSecret(t)
	kling := lookup(t, "kling.video.generate").(CallbackVerifier)
	keys := &keyMaterial{signing: newSecret}

	h := standardHeaders(t, newSecret, "msg_1", now, body)
	if v, err := kling.VerifyCallback(context.Background(), CallbackRequest{Header: h, Body: body, Now: now}, keys); err != nil || v != CallbackSigned {
		t.Fatalf("valid = %q %v", v, err)
	}
	_, err := kling.VerifyCallback(context.Background(), CallbackRequest{Header: h, Body: []byte(`{"task_id":"k-1","task_status":"failed"}`), Now: now}, keys)
	wantRejected(t, err)
	stale := standardHeaders(t, newSecret, "msg_2", now.Add(-10*time.Minute), body)
	_, err = kling.VerifyCallback(context.Background(), CallbackRequest{Header: stale, Body: body, Now: now}, keys)
	wantRejected(t, err)

	rotated := standardHeaders(t, oldSecret, "msg_3", now, body)
	both := standardHeaders(t, newSecret, "msg_3", now, body)
	rotated.Set(standardwebhooks.HeaderWebhookSignature, rotated.Get(standardwebhooks.HeaderWebhookSignature)+" "+both.Get(standardwebhooks.HeaderWebhookSignature))
	if _, err := kling.VerifyCallback(context.Background(), CallbackRequest{Header: rotated, Body: body, Now: now}, keys); err != nil {
		t.Fatalf("two signatures during rotation: %v", err)
	}

	if v, err := kling.VerifyCallback(context.Background(), CallbackRequest{Header: http.Header{}, Body: body, Now: now}, &keyMaterial{}); err != nil || v != CallbackUnsigned {
		t.Fatalf("unsigned = %q %v", v, err)
	}

	replicate := lookup(t, "replicate.video.generate").(CallbackVerifier)
	refreshed := &keyMaterial{upstream: []string{oldSecret, newSecret}}
	if _, err := replicate.VerifyCallback(context.Background(), CallbackRequest{Header: standardHeaders(t, newSecret, "msg_4", now, body), Body: body, Now: now}, refreshed); err != nil || refreshed.upstreamAt != 1 {
		t.Fatalf("replicate after secret rotation: %v (refreshed %d)", err, refreshed.upstreamAt)
	}
	_, err = replicate.VerifyCallback(context.Background(), CallbackRequest{Header: standardHeaders(t, newStandardSecret(t), "msg_5", now, body), Body: body, Now: now}, &keyMaterial{upstream: []string{newSecret}})
	wantRejected(t, err)
}

func TestGeminiCallbackJWT(t *testing.T) {
	now := time.Now()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	keys := &keyMaterial{byKid: map[string]crypto.PublicKey{"k1": &priv.PublicKey}}
	sign := func(key *rsa.PrivateKey, kid string, method jwt.SigningMethod, signer any) string {
		token := jwt.NewWithClaims(method, jwt.MapClaims{"iss": "https://generativelanguage.googleapis.com", "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()})
		token.Header["kid"] = kid
		raw, err := token.SignedString(signer)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	headers := func(token string, at time.Time) http.Header {
		h := http.Header{}
		h.Set("Webhook-Signature", token)
		h.Set(standardwebhooks.HeaderWebhookTimestamp, strconv.FormatInt(at.Unix(), 10))
		return h
	}
	veo := lookup(t, "google.video.generate").(CallbackVerifier)
	body := []byte(`{"type":"video.generated","data":{"id":"operations/abc"}}`)
	if v, err := veo.VerifyCallback(context.Background(), CallbackRequest{Header: headers(sign(priv, "k1", jwt.SigningMethodRS256, priv), now), Body: body, Now: now}, keys); err != nil || v != CallbackSigned {
		t.Fatalf("valid = %q %v", v, err)
	}
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{Header: headers(sign(other, "k1", jwt.SigningMethodRS256, other), now), Body: body, Now: now}, keys)
	wantRejected(t, err)
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{Header: headers(sign(priv, "k1", jwt.SigningMethodRS256, priv), now.Add(-6*time.Minute)), Body: body, Now: now}, keys)
	wantRejected(t, err)
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{Header: headers(sign(priv, "k1", jwt.SigningMethodHS256, []byte("secret")), now), Body: body, Now: now}, keys)
	wantRejected(t, err)
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{Header: http.Header{standardwebhooks.HeaderWebhookTimestamp: {strconv.FormatInt(now.Unix(), 10)}}, Body: body, Now: now}, keys)
	wantRejected(t, err)

	// BE-028: 强制校验 iss、exp、签名内的 iat 容差,以及(若携带)aud 与 sha256 请求体绑定。
	signClaims := func(claims jwt.MapClaims) string {
		token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		token.Header["kid"] = "k1"
		raw, signErr := token.SignedString(priv)
		if signErr != nil {
			t.Fatal(signErr)
		}
		return raw
	}
	// 错误的 iss
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{
		Header: headers(signClaims(jwt.MapClaims{"iss": "https://accounts.google.com", "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()}), now),
		Body:   body,
		Now:    now,
	}, keys)
	wantRejected(t, err)
	// 缺少 exp
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{
		Header: headers(signClaims(jwt.MapClaims{"iss": "https://generativelanguage.googleapis.com", "iat": now.Unix()}), now),
		Body:   body,
		Now:    now,
	}, keys)
	wantRejected(t, err)
	// 缺少 iat 或签名内的 iat 超过 5 分钟容差(即使未签名的 webhook-timestamp 头是新鲜的)
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{
		Header: headers(signClaims(jwt.MapClaims{"iss": "https://generativelanguage.googleapis.com", "exp": now.Add(5 * time.Minute).Unix()}), now),
		Body:   body,
		Now:    now,
	}, keys)
	wantRejected(t, err)
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{
		Header: headers(signClaims(jwt.MapClaims{"iss": "https://generativelanguage.googleapis.com", "iat": now.Add(-10 * time.Minute).Unix(), "exp": now.Add(5 * time.Minute).Unix()}), now),
		Body:   body,
		Now:    now,
	}, keys)
	wantRejected(t, err)
	// aud 与回调地址不符
	cbURI := "https://gw.example.com/v1/cchp/tasks/callbacks/google.video.generate/cchp_123?t=tok"
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{
		Header: headers(signClaims(jwt.MapClaims{"iss": "https://generativelanguage.googleapis.com", "aud": "https://other.example.com/cb", "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix()}), now),
		Body:   body,
		URI:    cbURI,
		Now:    now,
	}, keys)
	wantRejected(t, err)
	// sha256 摘要存在时请求体被篡改拒绝,一致时通过
	sum := sha256.Sum256(body)
	digestTok := signClaims(jwt.MapClaims{
		"iss":    "https://generativelanguage.googleapis.com",
		"aud":    cbURI,
		"iat":    now.Unix(),
		"exp":    now.Add(5 * time.Minute).Unix(),
		"sha256": hex.EncodeToString(sum[:]),
	})
	if v, verifyErr := veo.VerifyCallback(context.Background(), CallbackRequest{Header: headers(digestTok, now), Body: body, URI: cbURI, Now: now}, keys); verifyErr != nil || v != CallbackSigned {
		t.Fatalf("valid with aud+sha256 = %q %v", v, verifyErr)
	}
	_, err = veo.VerifyCallback(context.Background(), CallbackRequest{Header: headers(digestTok, now), Body: []byte(`{"type":"video.generated","data":{"id":"operations/evil"}}`), URI: cbURI, Now: now}, keys)
	wantRejected(t, err)
}

func TestFalCallbackED25519(t *testing.T) {
	now := time.Now()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keys := &keyMaterial{all: []crypto.PublicKey{otherPub, pub}}
	body := []byte(`{"request_id":"req-1","status":"OK","payload":{}}`)
	headers := func(requestID string, at time.Time, payload []byte) http.Header {
		ts := strconv.FormatInt(at.Unix(), 10)
		h := http.Header{}
		h.Set(falHeaderRequestID, requestID)
		h.Set(falHeaderUserID, "user-1")
		h.Set(falHeaderTimestamp, ts)
		h.Set(falHeaderSignature, hex.EncodeToString(ed25519.Sign(priv, FalSignedMessage(requestID, "user-1", ts, payload))))
		return h
	}
	fal := lookup(t, "fal.video.generate").(CallbackVerifier)
	b := Bound{UpstreamTaskID: "req-1"}
	if v, err := fal.VerifyCallback(context.Background(), CallbackRequest{Header: headers("req-1", now, body), Body: body, Bound: b, Now: now}, keys); err != nil || v != CallbackSigned {
		t.Fatalf("valid = %q %v", v, err)
	}
	_, err = fal.VerifyCallback(context.Background(), CallbackRequest{Header: headers("req-1", now, body), Body: []byte(`{"request_id":"req-1","status":"ERROR"}`), Bound: b, Now: now}, keys)
	wantRejected(t, err)
	_, err = fal.VerifyCallback(context.Background(), CallbackRequest{Header: headers("req-2", now, body), Body: body, Bound: b, Now: now}, keys)
	wantRejected(t, err)
	_, err = fal.VerifyCallback(context.Background(), CallbackRequest{Header: headers("req-1", now.Add(10*time.Minute), body), Body: body, Bound: b, Now: now}, keys)
	wantRejected(t, err)
}

func TestAccountCallbacks(t *testing.T) {
	now := time.Now()
	body := []byte(`{"id":"ev-1","type":"task.finished","data":{"task_id":"t-1","status":"success"}}`)
	tripo, ok := LookupAccount(AccountCallbackTripo)
	if !ok {
		t.Fatal("tripo account callback is not registered")
	}
	if id, ok := tripo.CallbackTaskID(nil, body); !ok || id != "t-1" {
		t.Fatalf("task id = %q", id)
	}
	ts := strconv.FormatInt(now.Unix(), 10)
	h := http.Header{}
	h.Set(TripoSignatureHeader, "t="+ts+",v1="+TripoSignature("tripo-secret", ts, body))
	keys := &keyMaterial{signing: "tripo-secret"}
	if v, err := tripo.VerifyAccountCallback(context.Background(), CallbackRequest{Header: h, Body: body, Now: now}, keys); err != nil || v != CallbackSigned {
		t.Fatalf("valid = %q %v", v, err)
	}
	_, err := tripo.VerifyAccountCallback(context.Background(), CallbackRequest{Header: h, Body: []byte(`{"data":{"task_id":"t-1","status":"failed"}}`), Now: now}, keys)
	wantRejected(t, err)
	_, err = tripo.VerifyAccountCallback(context.Background(), CallbackRequest{Header: h, Body: body, Now: now}, &keyMaterial{})
	wantRejected(t, err)

	gemini, _ := LookupAccount(AccountCallbackGemini)
	secret := newStandardSecret(t)
	gbody := []byte(`{"type":"video.generated","data":{"id":"models/veo/operations/op-1"}}`)
	if _, err := gemini.VerifyAccountCallback(context.Background(), CallbackRequest{Header: standardHeaders(t, secret, "msg_g", now, gbody), Body: gbody, Now: now}, &keyMaterial{signing: secret}); err != nil {
		t.Fatalf("gemini project webhook: %v", err)
	}

	meshy, _ := LookupAccount(AccountCallbackMeshy)
	if v, err := meshy.VerifyAccountCallback(context.Background(), CallbackRequest{Body: []byte(`{"id":"m-1","status":"SUCCEEDED"}`), Now: now}, &keyMaterial{}); err != nil || v != CallbackUnsigned {
		t.Fatalf("meshy = %q %v", v, err)
	}
}
