// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package override

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestModelRouteAndSignalsAndBytesBody(t *testing.T) {
	route := &ModelRoute{
		Seed:          "claude-sonnet-4-5",
		ModelID:       "m-1",
		ResolvedModel: "claude-sonnet-4-5",
		Base:          RoutedModel{Model: "claude-sonnet-4-5"},
		Groups: map[string]RoutedModel{
			"g-bedrock": {Model: "us.anthropic.claude-sonnet-4-5-v1:0", Origin: RuleOrigin{RuleID: "r-1"}},
		},
		Primary: "g-bedrock",
	}
	if !route.Redirected() || route.Model() != "us.anthropic.claude-sonnet-4-5-v1:0" {
		t.Fatalf("unexpected route outcome: %+v", route)
	}
	if got := route.For("g-other").Model; got != "claude-sonnet-4-5" {
		t.Fatalf("expected base fallback, got %q", got)
	}

	sig := SignalsFromBody("anthropic", []byte(`{"model":"claude-opus-4-6","speed":"fast","thinking":{"type":"enabled","budget_tokens":4096},"output_config":{"effort":"high"}}`))
	if !sig.HasBudget || sig.Budget != 4096 || sig.Speed != "fast" || sig.Effort.Level != canonical.EffortHigh {
		t.Fatalf("unexpected signals: %+v", sig)
	}
	sigDisabled := SignalsFromBody("anthropic", []byte(`{"model":"claude-opus-4-6","thinking":{"type":"disabled","budget_tokens":8000}}`))
	if sigDisabled.HasBudget || sigDisabled.Budget != 0 || sigDisabled.Effort.Level != canonical.EffortNone {
		t.Fatalf("disabled thinking must not report active budget: %+v", sigDisabled)
	}

	orig := []byte(`{"model":"old","stream":false}`)
	body := NewBytesBody(orig)
	next, err := body.Apply([]Edit{{Start: 10, End: 13, Data: []byte("new")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(next.(*BytesBody).Bytes()); got != `{"model":"new","stream":false}` {
		t.Fatalf("got %q", got)
	}
	if string(orig) != `{"model":"old","stream":false}` {
		t.Fatal("original slice must not be mutated in place")
	}
}
