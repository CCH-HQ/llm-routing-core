// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package override defines extension hooks, data structures, and zero-copy JSON
// body editing contracts for request and response overrides across all four
// gateway lifecycle stages:
//   - Inbound: client header, parameter, and early request mutations before routing.
//   - Model routing: pre-lookup model name redirection across base and provider-group scopes.
//   - Attempt: per-candidate upstream model, streaming mode, header, system-prompt,
//     reasoning effort/budget, service-tier, and JSON body overrides.
//   - Response: outbound-to-client response header and body overrides.
package override

import (
	"context"
	"net/http"
)

// StreamMode specifies whether an override rule forces upstream streaming or non-streaming.
type StreamMode string

const (
	StreamAuto     StreamMode = ""
	StreamForceOn  StreamMode = "stream"
	StreamForceOff StreamMode = "non_stream"
)

// RuleOrigin identifies the scope and rule that produced an override mutation.
type RuleOrigin struct {
	RuleID    string `json:"rule_id,omitempty"`
	ScopeType string `json:"scope_type,omitempty"`
	ScopeID   string `json:"scope_id,omitempty"`
}

func (o RuleOrigin) Empty() bool { return o.RuleID == "" }

// ClientIdentity carries caller-side scope identifiers for evaluating override chains.
type ClientIdentity struct {
	OrganizationID        string
	OrganizationAncestors []string
	TeamID                string
	TeamAncestors         []string
	UserID                string
	UserKeyID             string
}

// RouteTarget identifies candidate-side scopes for attempt and response overrides.
type RouteTarget struct {
	ModelID            string
	ProviderGroupIDs   []string
	ProviderID         string
	ProviderKeyID      string
	WhitelistRuleID    string
	ProviderEndpointID string
	Protocol           string
	Vendor             string
}

// RequestEnvelope bundles the mutable request fields exposed to InboundHook and AttemptHook.
type RequestEnvelope struct {
	Protocol string
	Model    string
	Stream   bool
	Headers  http.Header
	Body     Body
	Signals  Signals
}

// ResponseEnvelope bundles the mutable response fields exposed to ResponseHook.
type ResponseEnvelope struct {
	Protocol   string
	StatusCode int
	Headers    http.Header
	Body       Body
}

// AttemptPlanDecision captures planning-time override outputs for a candidate
// before wire encoding (upstream model rewrite and forced stream mode).
type AttemptPlanDecision struct {
	Model      string
	ModelRule  RuleOrigin
	StreamMode StreamMode
}

// InboundHook mutates an inbound request prior to route lookup.
type InboundHook interface {
	ApplyInbound(ctx context.Context, client ClientIdentity, req *RequestEnvelope) error
}

// ModelRouter evaluates model-name redirection rules prior to candidate lookup.
type ModelRouter interface {
	RouteModel(ctx context.Context, client ClientIdentity, seedModel, catalogModelID string, groupIDs []string, signals Signals) (*ModelRoute, error)
}

// AttemptHook evaluates planning-time and wire-time request overrides for a candidate attempt.
type AttemptHook interface {
	PlanAttempt(ctx context.Context, client ClientIdentity, target RouteTarget, upstreamModel string, signals Signals) (AttemptPlanDecision, error)
	ApplyAttemptRequest(ctx context.Context, client ClientIdentity, target RouteTarget, req *RequestEnvelope) error
}

// ResponseHook mutates a non-streaming response before client delivery.
type ResponseHook interface {
	ApplyResponse(ctx context.Context, client ClientIdentity, target RouteTarget, resp *ResponseEnvelope) error
}

// Engine combines all four override extension hooks into a single pluggable contract.
type Engine interface {
	InboundHook
	ModelRouter
	AttemptHook
	ResponseHook
}
