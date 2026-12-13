// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

type hostedToolFormat struct {
	id string

	restrictions map[string]bool

	args func(HostedTool) map[string]any
}

var hostedToolFormats = map[string]map[canonical.ServerToolKind]hostedToolFormat{
	"anthropic_messages": {
		canonical.ServerToolWebSearch: {
			id:           "anthropic.web_search_20250305",
			restrictions: allRestrictions,
			args: func(t HostedTool) map[string]any {
				args := anthropicRestrictionArgs(t)
				putLocation(args, t.Location)
				return args
			},
		},
		canonical.ServerToolWebFetch: {
			id:           "anthropic.web_fetch_20250910",
			restrictions: allRestrictions,
			args: func(t HostedTool) map[string]any {
				args := anthropicRestrictionArgs(t)
				if t.Citations != nil {
					args["citations"] = map[string]any{"enabled": *t.Citations}
				}
				if t.MaxContentTokens != nil {
					args["max_content_tokens"] = *t.MaxContentTokens
				}
				return args
			},
		},
	},
	"openai_responses": {
		canonical.ServerToolWebSearch: {
			id:           "openai.web_search",
			restrictions: map[string]bool{RestrictionAllowedDomains: true},
			args: func(t HostedTool) map[string]any {
				args := map[string]any{}
				putContextSize(args, t.ContextSize)
				if len(t.Domains.Allowed) > 0 {
					args["filters"] = map[string]any{"allowed_domains": t.Domains.Allowed}
				}
				putLocation(args, t.Location)
				return args
			},
		},
	},
	"openai_chat": {
		canonical.ServerToolWebSearch: {
			id:           "openai.web_search",
			restrictions: map[string]bool{},
			args: func(t HostedTool) map[string]any {
				args := map[string]any{}
				putContextSize(args, t.ContextSize)
				putLocation(args, t.Location)
				return args
			},
		},
	},
	"google_generate_content": {
		canonical.ServerToolWebSearch: {
			id:           "google.google_search",
			restrictions: map[string]bool{RestrictionBlockedDomains: true},
			args: func(t HostedTool) map[string]any {
				args := map[string]any{}
				if len(t.Domains.Blocked) > 0 {
					args["excludeDomains"] = t.Domains.Blocked
				}
				return args
			},
		},
		canonical.ServerToolWebFetch: {id: "google.url_context", restrictions: map[string]bool{}, args: noArgs},
	},
	"google_interactions": {
		canonical.ServerToolWebSearch: {id: "google.google_search", restrictions: map[string]bool{}, args: noArgs},
		canonical.ServerToolWebFetch:  {id: "google.url_context", restrictions: map[string]bool{}, args: noArgs},
	},
	"xai_responses": {
		canonical.ServerToolWebSearch: {
			id:           "xai.web_search",
			restrictions: map[string]bool{RestrictionAllowedDomains: true, RestrictionBlockedDomains: true},
			args: func(t HostedTool) map[string]any {
				args := map[string]any{}
				if len(t.Domains.Allowed) > 0 {
					args["allowed_domains"] = t.Domains.Allowed
				}
				if len(t.Domains.Blocked) > 0 {
					args["excluded_domains"] = t.Domains.Blocked
				}
				return args
			},
		},
	},
}

var namedHostedToolFormats = map[string]bool{"anthropic_messages": true}

var allRestrictions = map[string]bool{
	RestrictionAllowedDomains: true,
	RestrictionBlockedDomains: true,
	RestrictionMaxUses:        true,
}

// HostedToolSupport handles hosted tool support.
func HostedToolSupport(codecID string, kind canonical.ServerToolKind) (restrictions map[string]bool, ok bool) {
	format, ok := hostedToolFormats[codecID][kind]
	return format.restrictions, ok
}

func NamesHostedTools(codecID string) bool { return namedHostedToolFormats[codecID] }

func noArgs(HostedTool) map[string]any { return map[string]any{} }

func anthropicRestrictionArgs(t HostedTool) map[string]any {
	args := map[string]any{}
	if t.MaxUses != nil {
		args["max_uses"] = *t.MaxUses
	}
	if len(t.Domains.Allowed) > 0 {
		args["allowed_domains"] = t.Domains.Allowed
	}
	if len(t.Domains.Blocked) > 0 {
		args["blocked_domains"] = t.Domains.Blocked
	}
	return args
}

func putContextSize(args map[string]any, size string) {
	if size != "" {
		args["search_context_size"] = size
	}
}

func putLocation(args map[string]any, loc *HostedToolLocation) {
	if loc == nil {
		return
	}
	out := map[string]any{"type": "approximate"}
	for key, value := range map[string]string{"city": loc.City, "region": loc.Region, "country": loc.Country, "timezone": loc.Timezone} {
		if value != "" {
			out[key] = value
		}
	}
	args["user_location"] = out
}

func hostedProviderTool(codecID string, t canonical.Tool, providerOptions map[string]json.RawMessage) (v4.LanguageModelCallOptionsTools, error) {
	hosted, _ := ReadHostedTool(t)
	format, ok := hostedToolFormats[codecID][hosted.Kind]
	if !ok {
		return v4.LanguageModelCallOptionsTools{}, fmt.Errorf("convertbridge: format %s has no hosted %s tool", codecID, hosted.Kind)
	}
	_, name, _ := strings.Cut(format.id, ".")
	if namedHostedToolFormats[codecID] {
		name = hosted.Name
	}
	return v4.LanguageModelCallOptionsTools{
		Type:            v4.LanguageModelCallOptionsToolsTypeProvider,
		ID:              ptr(format.id),
		Name:            name,
		Args:            mustRaw(format.args(hosted)),
		ProviderOptions: providerOptions,
	}, nil
}
