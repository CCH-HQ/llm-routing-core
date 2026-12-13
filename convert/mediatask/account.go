// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"sync"

	"github.com/tidwall/gjson"
)

// AccountCallback defines the interface for account callback.
type AccountCallback interface {
	Name() string

	CallbackTaskID(header http.Header, body []byte) (string, bool)

	VerifyAccountCallback(ctx context.Context, in CallbackRequest, keys CallbackKeys) (CallbackVerification, error)
}

var (
	accountMu        sync.RWMutex
	accountCallbacks = map[string]AccountCallback{}
)

// RegisterAccount handles register account.
func RegisterAccount(c AccountCallback) {
	accountMu.Lock()
	defer accountMu.Unlock()
	if _, exists := accountCallbacks[c.Name()]; exists {
		panic(fmt.Sprintf("mediatask: account callback %s registered twice", c.Name()))
	}
	accountCallbacks[c.Name()] = c
}

// LookupAccount handles lookup account.
func LookupAccount(name string) (AccountCallback, bool) {
	accountMu.RLock()
	defer accountMu.RUnlock()
	c, ok := accountCallbacks[name]
	return c, ok
}

// AccountCallbackNames handles account callback names.
func AccountCallbackNames() []string {
	accountMu.RLock()
	defer accountMu.RUnlock()
	out := make([]string, 0, len(accountCallbacks))
	for name := range accountCallbacks {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

const (
	AccountCallbackTripo  = "tripo"
	AccountCallbackMeshy  = "meshy"
	AccountCallbackGemini = "gemini"
)

func init() {
	RegisterAccount(tripoAccount{})
	RegisterAccount(meshyAccount{})
	RegisterAccount(geminiAccount{})
}

func signingSecret(ctx context.Context, keys CallbackKeys, name string) (string, error) {
	secret, ok, err := keys.SigningSecret(ctx)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", rejected("%s account callbacks need the signing secret on the provider key", name)
	}
	return secret, nil
}

type tripoAccount struct{}

func (tripoAccount) Name() string { return AccountCallbackTripo }

func (tripoAccount) CallbackTaskID(_ http.Header, body []byte) (string, bool) {
	id := scalar(gjson.GetBytes(body, "data.task_id"))
	return id, id != ""
}

func (tripoAccount) VerifyAccountCallback(ctx context.Context, in CallbackRequest, keys CallbackKeys) (CallbackVerification, error) {
	secret, err := signingSecret(ctx, keys, AccountCallbackTripo)
	if err != nil {
		return "", err
	}
	if err := verifyTripo(secret, in); err != nil {
		return "", err
	}
	return CallbackSigned, nil
}

type meshyAccount struct{}

func (meshyAccount) Name() string { return AccountCallbackMeshy }

func (meshyAccount) CallbackTaskID(_ http.Header, body []byte) (string, bool) {
	id := scalar(gjson.GetBytes(body, "id"))
	return id, id != ""
}

func (meshyAccount) VerifyAccountCallback(context.Context, CallbackRequest, CallbackKeys) (CallbackVerification, error) {
	return CallbackUnsigned, nil
}

type geminiAccount struct{}

func (geminiAccount) Name() string { return AccountCallbackGemini }

func (geminiAccount) CallbackTaskID(_ http.Header, body []byte) (string, bool) {
	id := scalar(gjson.GetBytes(body, "data.id"))
	return id, id != ""
}

func (geminiAccount) VerifyAccountCallback(ctx context.Context, in CallbackRequest, keys CallbackKeys) (CallbackVerification, error) {
	secret, err := signingSecret(ctx, keys, AccountCallbackGemini)
	if err != nil {
		return "", err
	}
	if err := verifyStandardWebhooks(secret, in); err != nil {
		return "", err
	}
	return CallbackSigned, nil
}
