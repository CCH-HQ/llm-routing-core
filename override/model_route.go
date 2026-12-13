// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package override

import "slices"

// RoutedModel holds the model name resolved for one scope context along with
// provenance of any override rule that rewrote it.
type RoutedModel struct {
	Model     string
	UserModel string
	Origin    RuleOrigin
}

// Redirected reports whether a routing-phase override rule rewrote the model name.
func (m RoutedModel) Redirected() bool { return !m.Origin.Empty() }

// ModelRoute holds pre-lookup model routing outcomes across the base (ungrouped)
// context and any provider groups whose override rules produce a distinct model.
type ModelRoute struct {
	Seed          string
	ModelID       string
	ResolvedModel string
	Base          RoutedModel
	Groups        map[string]RoutedModel
	Primary       string
}

// For returns the RoutedModel for groupID, falling back to Base when groupID is
// empty or shares Base's outcome.
func (r *ModelRoute) For(groupID string) RoutedModel {
	if r == nil {
		return RoutedModel{}
	}
	if m, ok := r.Groups[groupID]; ok && groupID != "" {
		return m
	}
	return r.Base
}

// Model returns the routed model name for the primary scheduling context.
func (r *ModelRoute) Model() string {
	if r == nil {
		return ""
	}
	return r.For(r.Primary).Model
}

// Models returns all distinct routed model names in deterministic order: Base
// first, followed by sorted group IDs.
func (r *ModelRoute) Models() []string {
	if r == nil {
		return nil
	}
	out := []string{r.Base.Model}
	ids := make([]string, 0, len(r.Groups))
	for id := range r.Groups {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		if m := r.Groups[id].Model; !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// Redirected reports whether Base or any group context rewrote the seed model.
func (r *ModelRoute) Redirected() bool {
	if r == nil {
		return false
	}
	if r.Base.Redirected() {
		return true
	}
	for _, m := range r.Groups {
		if m.Redirected() {
			return true
		}
	}
	return false
}
