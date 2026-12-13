// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// WaitRecorder records time spent waiting on an external credential exchange
// (such as GCP OAuth2 token exchange or Azure Entra ID token acquisition).
type WaitRecorder interface {
	RecordCredentialExchangeWait(start, end time.Time)
}

type waitRecorderKey struct{}

// WithWaitRecorder attaches r to ctx so credential exchanges performed with ctx
// report their external wait intervals to r.
func WithWaitRecorder(ctx context.Context, r WaitRecorder) context.Context {
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, waitRecorderKey{}, r)
}

// CredentialWaitHook begins timing an external credential exchange on ctx and
// returns an idempotent completion callback.
type CredentialWaitHook func(ctx context.Context) func()

var credentialWaitHook atomic.Pointer[CredentialWaitHook]

// SetCredentialWaitHook installs or clears (when nil) a host-level wait hook
// invoked around OAuth/OIDC credential token exchanges.
func SetCredentialWaitHook(hook CredentialWaitHook) {
	if hook == nil {
		credentialWaitHook.Store(nil)
		return
	}
	credentialWaitHook.Store(&hook)
}

func beginCredentialExchangeWait(ctx context.Context) func() {
	var hostDone func()
	if p := credentialWaitHook.Load(); p != nil && *p != nil {
		hostDone = (*p)(ctx)
	}
	var ctxRecorder WaitRecorder
	if ctx != nil {
		ctxRecorder, _ = ctx.Value(waitRecorderKey{}).(WaitRecorder)
	}
	if hostDone == nil && ctxRecorder == nil {
		return func() {}
	}
	start := time.Now()
	var once sync.Once
	return func() {
		once.Do(func() {
			if hostDone != nil {
				hostDone()
			}
			if ctxRecorder != nil {
				ctxRecorder.RecordCredentialExchangeWait(start, time.Now())
			}
		})
	}
}
