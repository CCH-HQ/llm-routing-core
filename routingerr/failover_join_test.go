// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package routingerr

import (
	"errors"
	"fmt"
	"testing"
)

func TestFailoverAllowedWalksJoinedAndMultiWrappedErrors(t *testing.T) {
	veto := Build(KindInvalidParam, "client payload invalid").WithAllowFailover(false).Err()
	allow := Build(KindUpstreamError, "upstream unavailable").WithAllowFailover(true).Err()

	joined := errors.Join(errors.New("attempt context"), allow, veto)
	if FailoverAllowed(joined) {
		t.Fatal("FailoverAllowed(errors.Join(..., veto)) = true, want false")
	}

	multiFmt := fmt.Errorf("outer: %w + %w", errors.New("aux"), veto)
	if FailoverAllowed(multiFmt) {
		t.Fatal("FailoverAllowed(multi-%%w fmt.Errorf) = true, want false")
	}

	joinedAllowOnly := errors.Join(errors.New("aux"), allow)
	if !FailoverAllowed(joinedAllowOnly) {
		t.Fatal("FailoverAllowed(errors.Join(..., allow)) = false, want true")
	}
}
