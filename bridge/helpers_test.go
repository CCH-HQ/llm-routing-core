// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

// bindTo wraps inner with a conversion-bridge Adapter bound to endpoint.
func bindTo(t testing.TB, inner protocol.Adapter, endpoint string) *Adapter {
	t.Helper()
	bound, err := NewAdapter(inner).(*Adapter).ForEndpoint(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	return bound.(*Adapter)
}

func compact(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}
