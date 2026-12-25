// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package structure

import (
	"slices"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/convert/effortlevel"
)

const FeatureReasoningEffortResolved = "reasoning.effort.resolved"

// ResolveReasoningEffort resolves reasoning effort.
func (x *Exchange) ResolveReasoningEffort(wirePath, effort string, protocol []string) (string, bool) {
	modelEfforts := x.Call.ReasoningEfforts
	if protocol == nil {
		protocol = effortlevel.Scale()
	}
	if !x.HasReasoningEfforts(protocol) {
		return effort, false
	}
	requested := strings.ToLower(strings.TrimSpace(effort))
	resolved, ok := effortlevel.Resolve(requested, effortlevel.Available(protocol, modelEfforts))
	if !ok {
		return effort, false
	}
	if resolved != requested {
		x.Warn(Warning{Type: "compatibility", Feature: FeatureReasoningEffortResolved, Details: wirePath, Message: requested + ">" + resolved})
	}
	return resolved, true
}

func (x *Exchange) HasReasoningEfforts(protocol []string) bool {
	if protocol == nil {
		protocol = effortlevel.Scale()
	}
	return slices.ContainsFunc(protocol, func(v string) bool { return slices.Contains(x.Call.ReasoningEfforts, v) })
}

// HasReasoningEfforts reports whether the call declares at least one effort on the canonical scale.
func (c Call) HasReasoningEfforts() bool {
	return slices.ContainsFunc(effortlevel.Scale(), func(v string) bool { return slices.Contains(c.ReasoningEfforts, v) })
}
