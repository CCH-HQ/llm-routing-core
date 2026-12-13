// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package routingerr

import (
	"errors"
	"net/http"
	"testing"
)

func TestErrorClassificationAndFailover(t *testing.T) {
	sentinel := errors.New("bad json")
	err := BuildWrap(KindInvalidParam, "decode request", sentinel).WithAllowFailover(false).Err()
	if !errors.Is(err, sentinel) {
		t.Fatalf("expected wrapped sentinel in unwrap chain, got %v", err)
	}
	got, ok := As(err)
	if !ok {
		t.Fatalf("expected routingerr.As match, got %T", err)
	}
	if got.Kind != KindInvalidParam || got.Kind.HTTPStatus() != http.StatusBadRequest {
		t.Fatalf("unexpected kind/status: %+v", got)
	}
	if FailoverAllowed(err) {
		t.Fatal("expected AllowFailover=false to veto failover")
	}
	if !FailoverAllowed(New(KindUnprocessable, "unsupported field")) {
		t.Fatal("expected default error to allow failover")
	}
}
