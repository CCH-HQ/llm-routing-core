// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type waitLog struct {
	mu    sync.Mutex
	calls int
	total time.Duration
}

func (l *waitLog) RecordCredentialExchangeWait(start, end time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	l.total += end.Sub(start)
}

func TestServiceAccountExchangeRegistersWait(t *testing.T) {
	ts := &tokenServer{expires: 3600}
	ts.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(120 * time.Millisecond)
		ts.handle(w, r)
	}))
	t.Cleanup(ts.server.Close)
	t.Cleanup(allowCustomTokenEndpointForTest(ts.server.URL + "/token"))

	key := serviceAccountJSON(t, ts.server.URL+"/token")
	log := &waitLog{}
	ctx := WithWaitRecorder(context.Background(), log)
	if err := ApplyCredentialContext(ctx, http.Header{}, bearer, key, time.Now()); err != nil {
		t.Fatal(err)
	}
	if log.calls != 1 || log.total < 100*time.Millisecond {
		t.Fatalf("waits = %d totalling %v, want 1 credential exchange >= 100ms", log.calls, log.total)
	}
}
