// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/json"
	"math"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

// Gemini thought-signature bridging modes.
const (
	GeminiThoughtSignaturesStrict      = "strict_passthrough"
	GeminiThoughtSignaturesLossWarning = "loss_warning"
	GeminiThoughtSignaturesStrip       = "strip"
)

// Hosted tool restriction keys across wire formats.
const (
	RestrictionAllowedDomains = "allowed_domains"
	RestrictionBlockedDomains = "blocked_domains"
	RestrictionMaxUses        = "max_uses"
)

// HostedToolDomainFilter lists allowed and blocked domains on a hosted web tool.
type HostedToolDomainFilter struct {
	Allowed []string
	Blocked []string
}

// HostedToolLocation describes an approximate user location passed to hosted web search.
type HostedToolLocation struct {
	Country  string
	Region   string
	City     string
	Timezone string
}

// HostedTool captures normalized configuration across hosted web_search and
// web_fetch tools so cross-protocol conversion can emit the target provider's tool.
type HostedTool struct {
	Kind             canonical.ServerToolKind
	Name             string
	Domains          HostedToolDomainFilter
	MaxUses          *int
	Location         *HostedToolLocation
	ContextSize      string
	Citations        *bool
	MaxContentTokens *int
}

// Restrictions returns the active restriction keys on t in canonical order.
func (t HostedTool) Restrictions() []string {
	var out []string
	if len(t.Domains.Allowed) > 0 {
		out = append(out, RestrictionAllowedDomains)
	}
	if len(t.Domains.Blocked) > 0 {
		out = append(out, RestrictionBlockedDomains)
	}
	if t.MaxUses != nil {
		out = append(out, RestrictionMaxUses)
	}
	return out
}

// ReadHostedTool extracts normalized hosted web_search or web_fetch parameters
// from tool, returning ok=false when tool is not a hosted web tool.
func ReadHostedTool(tool canonical.Tool) (HostedTool, bool) {
	kind := canonical.HostedToolKind(tool)
	if kind == "" {
		return HostedTool{}, false
	}
	out := HostedTool{
		Kind:    kind,
		Name:    strings.TrimSpace(tool.Name),
		MaxUses: hostedConfigInt(tool.Config, "max_uses"),
	}
	switch kind {
	case canonical.ServerToolWebSearch:
		if out.Name == "" {
			out.Name = "web_search"
		}
		out.Domains = hostedSearchDomains(tool.Config)
		out.Location = hostedConfigLocation(tool.Config)
		out.ContextSize = hostedConfigString(tool.Config, "search_context_size")
	case canonical.ServerToolWebFetch:
		if out.Name == "" {
			out.Name = "web_fetch"
		}
		out.Domains = HostedToolDomainFilter{
			Allowed: hostedConfigStrings(tool.Config, "allowed_domains"),
			Blocked: hostedConfigStrings(tool.Config, "blocked_domains"),
		}
		out.MaxContentTokens = hostedConfigInt(tool.Config, "max_content_tokens")
		if citations, ok := tool.Config["citations"].(map[string]any); ok {
			if enabled, ok := citations["enabled"].(bool); ok {
				out.Citations = &enabled
			}
		}
	}
	return out, true
}

func hostedConfigString(config map[string]any, key string) string {
	value, _ := config[key].(string)
	return strings.TrimSpace(value)
}

func hostedSearchDomains(config map[string]any) HostedToolDomainFilter {
	allowed := hostedConfigStrings(config, "allowed_domains")
	if filters, ok := config["filters"].(map[string]any); ok && allowed == nil {
		allowed = hostedConfigStrings(filters, "allowed_domains")
	}
	blocked := hostedConfigStrings(config, "blocked_domains")
	for _, key := range []string{"excludeDomains", "exclude_domains"} {
		if blocked == nil {
			blocked = hostedConfigStrings(config, key)
		}
	}
	return HostedToolDomainFilter{Allowed: allowed, Blocked: blocked}
}

func hostedConfigStrings(config map[string]any, key string) []string {
	switch values := config[key].(type) {
	case []string:
		return normalizeHostedStrings(values)
	case []any:
		out := make([]string, 0, len(values))
		for _, value := range values {
			if text, ok := value.(string); ok {
				out = append(out, text)
			}
		}
		return normalizeHostedStrings(out)
	default:
		return nil
	}
}

func normalizeHostedStrings(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func hostedConfigInt(config map[string]any, key string) *int {
	var value int
	switch raw := config[key].(type) {
	case int:
		value = raw
	case int64:
		value = int(raw)
	case float64:
		if raw != math.Trunc(raw) {
			return nil
		}
		value = int(raw)
	case json.Number:
		parsed, err := raw.Int64()
		if err != nil {
			return nil
		}
		value = int(parsed)
	default:
		return nil
	}
	if value <= 0 {
		return nil
	}
	return &value
}

func hostedConfigLocation(config map[string]any) *HostedToolLocation {
	raw, ok := config["user_location"].(map[string]any)
	if !ok {
		return nil
	}
	if approximate, nested := raw["approximate"].(map[string]any); nested {
		raw = approximate
	}
	loc := HostedToolLocation{
		Country:  hostedConfigString(raw, "country"),
		Region:   hostedConfigString(raw, "region"),
		City:     hostedConfigString(raw, "city"),
		Timezone: hostedConfigString(raw, "timezone"),
	}
	if loc == (HostedToolLocation{}) {
		return nil
	}
	return &loc
}
