package router

import (
	"context"
	"slices"

	"github.com/CCH-HQ/llm-routing-core/config"
	"github.com/CCH-HQ/llm-routing-core/selection"
)

// SelectionSource supplies the engine and the request data for one ordering.
type SelectionSource interface {
	Prepare(context.Context, Request, []Attempt) (*selection.Engine, selection.HotInput, error)
}

func (r *Router) priceOrder(ctx context.Context, req Request, cfg config.Settings, attempts []Attempt) (ordered []Attempt) {
	ordered = attempts
	if r.opts.Selection == nil || len(attempts) < 2 {
		return ordered
	}
	first := attempts[0]
	if first.GroupStrategy != config.GroupStrategyCost && (first.GroupStrategy != "" || cfg.Strategy != config.StrategyCost) {
		return ordered
	}
	defer func() {
		if recover() != nil {
			ordered = attempts
		}
	}()
	count := 1
	for _, a := range attempts[1:] {
		if a.GroupID != first.GroupID || a.UpstreamModel != first.UpstreamModel || a.Candidate.OutboundOperation != first.Candidate.OutboundOperation || a.CrossEndpointType != first.CrossEndpointType || cfg.PassthroughFirst && a.FormatTier != first.FormatTier {
			break
		}
		count++
	}
	if count < 2 {
		return ordered
	}
	engine, input, err := r.opts.Selection.Prepare(ctx, req, slices.Clone(attempts[:count]))
	if err != nil || engine == nil || len(input.Candidates) != count || input.Request.OrganizationID != req.OrganizationID || input.Request.GroupID != first.GroupID {
		return ordered
	}
	for i, c := range input.Candidates {
		if c.KeyID != attempts[i].Candidate.ProviderKeyID || c.UpstreamModel != attempts[i].UpstreamModel {
			return ordered
		}
	}
	d := engine.Decide(ctx, input)
	ordered = make([]Attempt, 0, len(attempts))
	used := make([]bool, count)
	for _, i := range d.Order {
		ordered = append(ordered, attempts[i])
		used[i] = true
	}
	for i, a := range attempts[:count] {
		if !used[i] {
			ordered = append(ordered, a)
		}
	}
	return append(ordered, attempts[count:]...)
}
