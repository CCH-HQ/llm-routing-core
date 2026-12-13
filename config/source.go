// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package config

import (
	"context"
	"sync"
)

// ScopeType identifies a hierarchical configuration scope level.
type ScopeType string

const (
	ScopeGlobal                   ScopeType = "global"
	ScopeOrganization             ScopeType = "organization"
	ScopeTeam                     ScopeType = "team"
	ScopeUser                     ScopeType = "user"
	ScopeUserKey                  ScopeType = "user_key"
	ScopeProviderGroup            ScopeType = "provider_group"
	ScopeModel                    ScopeType = "model"
	ScopeProvider                 ScopeType = "provider"
	ScopeProviderKey              ScopeType = "provider_key"
	ScopeProviderKeyWhitelistRule ScopeType = "provider_key_whitelist_rule"
	ScopeEndpoint                 ScopeType = "endpoint"
)

// Scope identifies a concrete configuration scope instance.
type Scope struct {
	Type ScopeType
	ID   string
}

// Source returns routing settings for a single deployment or tenant.
type Source interface {
	Settings(ctx context.Context) (Settings, error)
}

// ScopedResolver resolves routing settings across a hierarchy of request and
// candidate scopes (e.g. global -> organization -> user_key -> group -> key -> endpoint).
type ScopedResolver interface {
	Resolve(ctx context.Context, scopes []Scope) (Settings, error)
}

// Overlay Mutates a Settings snapshot in-place for a specific Scope.
type Overlay func(s *Settings)

// StaticResolver implements Source and ScopedResolver over an in-memory base
// Settings value plus optional per-Scope overlays applied in canonical order.
type StaticResolver struct {
	mu       sync.RWMutex
	base     Settings
	overlays map[Scope]Overlay
}

// NewStaticResolver creates an in-memory configuration resolver initialized with base.
func NewStaticResolver(base Settings) *StaticResolver {
	return &StaticResolver{
		base:     base.Clone(),
		overlays: make(map[Scope]Overlay),
	}
}

// SetBase updates the base settings atomically.
func (r *StaticResolver) SetBase(base Settings) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.base = base.Clone()
}

// SetOverlay registers an overlay function for scope.
func (r *StaticResolver) SetOverlay(scope Scope, fn Overlay) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fn == nil {
		delete(r.overlays, scope)
		return
	}
	r.overlays[scope] = fn
}

// Settings returns the base settings snapshot.
func (r *StaticResolver) Settings(_ context.Context) (Settings, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.base.Clone(), nil
}

var canonicalScopeOrder = []ScopeType{
	ScopeGlobal,
	ScopeOrganization,
	ScopeTeam,
	ScopeUser,
	ScopeUserKey,
	ScopeProviderGroup,
	ScopeModel,
	ScopeProvider,
	ScopeProviderKey,
	ScopeProviderKeyWhitelistRule,
	ScopeEndpoint,
}

// Resolve applies overlays matching scopes in canonical wide-to-narrow order.
func (r *StaticResolver) Resolve(_ context.Context, scopes []Scope) (Settings, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := r.base.Clone()
	if len(r.overlays) == 0 || len(scopes) == 0 {
		return out, nil
	}
	seen := make(map[Scope]struct{}, len(scopes))
	for _, st := range canonicalScopeOrder {
		for _, sc := range scopes {
			if sc.Type != st {
				continue
			}
			if _, dup := seen[sc]; dup {
				continue
			}
			seen[sc] = struct{}{}
			if fn, ok := r.overlays[sc]; ok && fn != nil {
				fn(&out)
			}
		}
	}
	return out, nil
}
