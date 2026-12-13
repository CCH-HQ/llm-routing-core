// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package router implements standalone multi-strategy route selection, candidate
// admission filtering, provider-group layered scheduling, format tiering, outlier
// ejection capping, session affinity promotion, and extension hook integration.
package router

import (
	"cmp"
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/config"
	"github.com/CCH-HQ/llm-routing-core/override"
	"github.com/CCH-HQ/llm-routing-core/strategy"
)

// Rejection reasons emitted during candidate admission.
const (
	RejectHardDisabled          = "candidate_disabled"
	RejectMissingCapability     = "missing_required_capability"
	RejectCrossSDKDisabled      = "cross_sdk_disabled_by_config"
	RejectCrossEndpointDisabled = "cross_endpoint_disabled_by_config"
	RejectEndpointUnhealthy     = "endpoint_unhealthy"
	RejectKeyCooldown           = "provider_key_cooldown"
	RejectOutlierEjected        = "provider_key_outlier_ejected"
	RejectNotInAllowedGroups    = "not_in_allowed_groups"
)

// Group describes a provider-key routing group and its intra-group strategy.
type Group struct {
	ID                string
	Tag               string
	Name              string
	RoutingStrategy   string
	CostMultiplierPPM int64
	KeyMembers        map[string]struct{}
	AllowedModels     map[string]struct{}
}

// AllowsModel reports whether g permits routing modelID / modelName.
// Modelless operations (both modelID and modelName empty) are permitted by all groups.
func (g Group) AllowsModel(modelID, modelName string) bool {
	if len(g.AllowedModels) == 0 || (modelID == "" && modelName == "") {
		return true
	}
	_, okID := g.AllowedModels[modelID]
	_, okName := g.AllowedModels[modelName]
	return okID || okName
}

// Candidate represents an upstream (provider, key, endpoint, model) exit evaluated by Router.
type Candidate struct {
	ID                        string
	OrganizationID            string
	ProviderID                string
	ProviderName              string
	ProviderKeyID             string
	ProviderKeyName           string
	EndpointID                string
	EndpointName              string
	OutboundCatalogEndpointID string
	ModelID                   string
	ModelName                 string
	UpstreamModel             string

	InboundFormat        string
	InboundEndpointType  string
	InboundOperation     string
	OutboundFormat       string
	OutboundEndpointType string
	OutboundOperation    string
	Passthrough          bool
	Capabilities         catalog.Capabilities

	Enabled           bool
	Priority          int
	Weight            int
	MaxConcurrency    int64
	CostMultiplierPPM int64
	PriceRates        *strategy.ModelPriceRates
}

// StableKey returns a deterministic tie-breaking identifier for c.
func (c Candidate) StableKey() string {
	return c.ProviderID + "/" + c.ProviderKeyID + "/" + c.EndpointID + "/" + c.ID
}

// HealthSignal reports rolling endpoint and provider-key health state for a candidate.
type HealthSignal struct {
	HardUnhealthy    bool
	InCooldown       bool
	OutlierUntil     time.Time
	HealthMultiplier float64
	Latency          time.Duration
	Inflight         int64
	Capacity         int64
}

// HealthReader supplies rolling health and load observations for candidates.
type HealthReader interface {
	CandidateHealth(ctx context.Context, organizationID string, cand Candidate) (HealthSignal, error)
}

// StatsReader supplies unified statistical snapshots and local un-folded overlays
// for Bayesian/Kalman strategies (speed, success_rate, custom).
type StatsReader interface {
	Snapshot(organizationID string) *strategy.Snapshot
	Overlay(organizationID string, foldedAt time.Time) func(providerKeyID string, subject strategy.Subject, ua string) strategy.Moments
}

// AffinityTarget identifies a previously bound upstream exit for session/cache stickiness.
type AffinityTarget struct {
	ProviderKeyID string
	EndpointID    string
	Reason        string
}

// AffinityMatcher resolves optional session or prompt-cache affinity for an incoming request.
type AffinityMatcher interface {
	MatchAffinity(ctx context.Context, req Request) (AffinityTarget, bool)
}

// CandidateFilterHook allows host gateways to plug external admission checks
// (such as rate limits, spend/quota reservations, moderation filters, or plugin
// guards) without coupling llm-routing-core to those subsystems.
type CandidateFilterHook interface {
	AdmitCandidate(ctx context.Context, req Request, cand Candidate) (allow bool, reason string, err error)
}

// Request describes an inbound routing request submitted to Router.Select.
type Request struct {
	RequestID            string
	SeedHash             string
	OrganizationID       string
	Client               override.ClientIdentity
	RequestedModel       string
	InboundFormat        string
	InboundEndpointType  string
	InboundOperation     string
	Stream               bool
	UserAgent            string
	RequiredCapabilities []string
	Signals              override.Signals
	OrderedGroups        []Group
	Settings             *config.Settings
}

// Rejection records why a candidate was excluded during admission filtering.
type Rejection struct {
	CandidateID   string
	ProviderKeyID string
	EndpointID    string
	Reason        string
}

// Attempt represents one ordered execution target in the resulting Plan.
type Attempt struct {
	Candidate          Candidate
	UpstreamModel      string
	ModelOverride      override.RuleOrigin
	ForcedStreamMode   override.StreamMode
	FormatTier         FormatTier
	CrossEndpointType  bool
	GroupID            string
	GroupTag           string
	GroupStrategy      string
	GroupPosition      int
	RouteReason        string
	EffectivePriority  int
	EffectiveWeight    int
	Score              float64
	OrderKey           float64
	Price              strategy.PriceQuote
	SchedulingEvidence *strategy.Evidence
}

// Plan holds the ordered failover/hedge Attempt chain and admission diagnostics.
type Plan struct {
	RankingStrategy string
	Attempts        []Attempt
	Rejections      []Rejection
	Strategy        string
	Mode            config.SchedulingMode
}

// Options configures optional signal readers and extension hooks on Router.
type Options struct {
	Selection    SelectionSource
	ConfigSource config.Source
	Health       HealthReader
	Prices       strategy.PriceProvider
	Stats        StatsReader
	Affinity     AffinityMatcher
	Overrides    override.AttemptHook
	Filters      []CandidateFilterHook
	Now          func() time.Time
}

// Router selects and orders upstream candidate attempts across all four routing strategies.
type Router struct {
	opts Options
}

// New constructs a Router with the supplied Options.
func New(opts Options) *Router {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Router{opts: opts}
}

// ApplyOutlierCap enforces MaxEjectionPercent across candidates whose keys have
// active OutlierUntil timestamps: at most floor(total * maxPercent / 100) keys
// are ejected (preferring the most recently ejected keys), preventing cascading
// pool blackout during transient upstream brownouts.
func ApplyOutlierCap(outlierUntil []time.Time, maxPercent int, now time.Time) []bool {
	ejected := make([]bool, len(outlierUntil))
	if len(outlierUntil) == 0 || maxPercent <= 0 {
		return ejected
	}
	maxEject := (len(outlierUntil) * min(maxPercent, 100)) / 100
	if maxEject <= 0 {
		return ejected
	}
	var active []int
	for i, until := range outlierUntil {
		if until.After(now) {
			active = append(active, i)
		}
	}
	if len(active) <= maxEject {
		for _, i := range active {
			ejected[i] = true
		}
		return ejected
	}
	// Keep the earliest-expiring outliers in rotation and eject the freshest ones.
	slices.SortFunc(active, func(a, b int) int {
		return cmp.Or(outlierUntil[b].Compare(outlierUntil[a]), cmp.Compare(a, b))
	})
	for _, i := range active[:maxEject] {
		ejected[i] = true
	}
	return ejected
}

// Select filters candidates, applies outlier caps, assigns provider groups,
// evaluates the active routing strategy (manual, cost, speed, success_rate, or custom),
// applies format tiering and session affinity, and returns an ordered Plan.
func (r *Router) Select(ctx context.Context, req Request, candidates []Candidate) (Plan, error) {
	if r == nil {
		r = New(Options{})
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := r.resolveSettings(ctx, req)
	if err != nil {
		return Plan{}, err
	}
	now := r.opts.Now()
	plan := Plan{
		Strategy: string(cfg.Strategy),
		Mode:     cfg.SchedulingMode,
	}
	if len(candidates) == 0 || !cfg.Enabled {
		return plan, nil
	}

	type admitted struct {
		cand     Candidate
		health   HealthSignal
		groupIdx int
		group    Group
		hasGroup bool
	}
	var stage1 []admitted
	var outlierDeadlines []time.Time

	grouped := len(req.OrderedGroups) > 0
	for _, c := range candidates {
		if !c.Enabled {
			plan.Rejections = append(plan.Rejections, Rejection{CandidateID: c.ID, ProviderKeyID: c.ProviderKeyID, EndpointID: c.EndpointID, Reason: RejectHardDisabled})
			continue
		}
		missingCap := false
		for _, reqCap := range req.RequiredCapabilities {
			if catalog.IsDegradableCapability(reqCap) {
				continue
			}
			if catalog.IsStrippedByConversionCapability(reqCap) && !c.Passthrough {
				continue
			}
			if !c.Capabilities.Supports(reqCap) || !cfg.Capabilities.Enabled(reqCap) {
				missingCap = true
				break
			}
		}
		if missingCap {
			plan.Rejections = append(plan.Rejections, Rejection{CandidateID: c.ID, ProviderKeyID: c.ProviderKeyID, EndpointID: c.EndpointID, Reason: RejectMissingCapability})
			continue
		}
		crossType := req.InboundEndpointType != "" && c.OutboundEndpointType != "" && req.InboundEndpointType != c.OutboundEndpointType
		if crossType && !cfg.Transform.AllowCrossEndpointType {
			plan.Rejections = append(plan.Rejections, Rejection{CandidateID: c.ID, ProviderKeyID: c.ProviderKeyID, EndpointID: c.EndpointID, Reason: RejectCrossEndpointDisabled})
			continue
		}
		if !crossType && !c.Passthrough && !cfg.Transform.AllowCrossSDKSameEndpoint {
			plan.Rejections = append(plan.Rejections, Rejection{CandidateID: c.ID, ProviderKeyID: c.ProviderKeyID, EndpointID: c.EndpointID, Reason: RejectCrossSDKDisabled})
			continue
		}

		var gIdx int
		var g Group
		if grouped {
			matched := false
			for idx, grp := range req.OrderedGroups {
				if _, ok := grp.KeyMembers[c.ProviderKeyID]; ok && grp.AllowsModel(c.ModelID, c.ModelName) {
					gIdx, g, matched = idx, grp, true
					break
				}
			}
			if !matched {
				plan.Rejections = append(plan.Rejections, Rejection{CandidateID: c.ID, ProviderKeyID: c.ProviderKeyID, EndpointID: c.EndpointID, Reason: RejectNotInAllowedGroups})
				continue
			}
		}

		var hs HealthSignal
		if r.opts.Health != nil {
			if got, hErr := r.opts.Health.CandidateHealth(ctx, req.OrganizationID, c); hErr == nil {
				hs = got
			}
		}
		if hs.HardUnhealthy {
			plan.Rejections = append(plan.Rejections, Rejection{CandidateID: c.ID, ProviderKeyID: c.ProviderKeyID, EndpointID: c.EndpointID, Reason: RejectEndpointUnhealthy})
			continue
		}
		if hs.InCooldown {
			plan.Rejections = append(plan.Rejections, Rejection{CandidateID: c.ID, ProviderKeyID: c.ProviderKeyID, EndpointID: c.EndpointID, Reason: RejectKeyCooldown})
			continue
		}

		stage1 = append(stage1, admitted{cand: c, health: hs, groupIdx: gIdx, group: g, hasGroup: grouped})
		if cfg.Health.Outlier.Enabled {
			outlierDeadlines = append(outlierDeadlines, hs.OutlierUntil)
		} else {
			outlierDeadlines = append(outlierDeadlines, time.Time{})
		}
	}

	ejected := ApplyOutlierCap(outlierDeadlines, cfg.Health.Outlier.MaxEjectionPercent, now)
	var accepted []admitted
	for i, item := range stage1 {
		if ejected[i] {
			plan.Rejections = append(plan.Rejections, Rejection{CandidateID: item.cand.ID, ProviderKeyID: item.cand.ProviderKeyID, EndpointID: item.cand.EndpointID, Reason: RejectOutlierEjected})
			continue
		}
		denied := false
		for _, hook := range r.opts.Filters {
			allow, reason, fErr := hook.AdmitCandidate(ctx, req, item.cand)
			if fErr != nil {
				return Plan{}, fErr
			}
			if !allow {
				if reason == "" {
					reason = "filtered_by_hook"
				}
				plan.Rejections = append(plan.Rejections, Rejection{CandidateID: item.cand.ID, ProviderKeyID: item.cand.ProviderKeyID, EndpointID: item.cand.EndpointID, Reason: reason})
				denied = true
				break
			}
		}
		if !denied {
			accepted = append(accepted, item)
		}
	}
	if len(accepted) == 0 {
		return plan, nil
	}

	seedHash := req.SeedHash
	if seedHash == "" {
		seedHash = req.RequestID
	}
	ua := strategy.ClassifyUA(req.UserAgent)
	var snap *strategy.Snapshot
	var overlay func(string, strategy.Subject, string) strategy.Moments
	if r.opts.Stats != nil {
		snap = r.opts.Stats.Snapshot(req.OrganizationID)
		var foldedAt time.Time
		if snap != nil {
			foldedAt = snap.FoldedAt
		}
		overlay = r.opts.Stats.Overlay(req.OrganizationID, foldedAt)
	}

	type scheduled struct {
		attempt   Attempt
		groupIdx  int
		unified   bool
		spilled   bool
		stableKey string
	}
	items := make([]scheduled, 0, len(accepted))
	equalIfZero := cfg.WeightZeroBehavior == "equal_if_all_zero"
	for _, adm := range accepted {
		c := adm.cand
		prio := c.Priority
		if cfg.PriorityOverride != nil {
			prio = *cfg.PriorityOverride
		}
		weight := c.Weight
		if cfg.WeightOverride != nil {
			weight = *cfg.WeightOverride
		}
		healthMult := adm.health.HealthMultiplier
		if math.IsNaN(healthMult) || math.IsInf(healthMult, 0) {
			healthMult = 0
		}
		if healthMult <= 0 && snap != nil {
			var ov strategy.Moments
			subj := strategy.Subject{ModelID: c.ModelID, Operation: c.OutboundOperation}
			if overlay != nil {
				ov = overlay(c.ProviderKeyID, subj, ua)
			}
			healthMult = snap.ReliabilityOf(c.ProviderKeyID, subj, ua, ov).SuccessRatio()
		}
		capLimit := adm.health.Capacity
		if capLimit <= 0 {
			capLimit = c.MaxConcurrency
		}
		score := strategy.ManualScore(weight, equalIfZero, healthMult, adm.health.Inflight, capLimit)
		if math.IsNaN(score) || math.IsInf(score, 0) {
			score = 0
		}
		stableKey := c.StableKey()
		orderKey := strategy.ManualOrderKey(seedHash, stableKey, score)
		if math.IsNaN(orderKey) {
			orderKey = math.Inf(1)
		}
		quote := r.quotePrice(c)

		tier := FormatTierConversion
		if c.Passthrough {
			tier = FormatTierPassthrough
		}
		cross := req.InboundEndpointType != "" && c.OutboundEndpointType != "" && req.InboundEndpointType != c.OutboundEndpointType
		upstreamModel := c.UpstreamModel
		if upstreamModel == "" {
			upstreamModel = c.ModelName
		}
		var modelOrigin override.RuleOrigin
		var forcedStream override.StreamMode
		if r.opts.Overrides != nil {
			var groupIDs []string
			if adm.hasGroup {
				groupIDs = []string{adm.group.ID}
			}
			dec, oErr := r.opts.Overrides.PlanAttempt(ctx, req.Client, override.RouteTarget{
				ModelID:            c.ModelID,
				ProviderGroupIDs:   groupIDs,
				ProviderID:         c.ProviderID,
				ProviderKeyID:      c.ProviderKeyID,
				ProviderEndpointID: c.EndpointID,
				Protocol:           c.OutboundFormat,
			}, upstreamModel, req.Signals)
			if oErr != nil {
				return Plan{}, oErr
			}
			if dec.Model != "" {
				upstreamModel = dec.Model
				modelOrigin = dec.ModelRule
			}
			forcedStream = dec.StreamMode
		}

		att := Attempt{
			Candidate:         c,
			UpstreamModel:     upstreamModel,
			ModelOverride:     modelOrigin,
			ForcedStreamMode:  forcedStream,
			FormatTier:        tier,
			CrossEndpointType: cross,
			RouteReason:       "full_pool",
			EffectivePriority: prio,
			EffectiveWeight:   weight,
			Score:             score,
			OrderKey:          orderKey,
			Price:             quote,
		}
		if adm.hasGroup {
			g := adm.group
			strat := g.RoutingStrategy
			if strat == "" {
				strat = config.GroupStrategyManual
			}
			att.GroupID = g.ID
			att.GroupTag = g.Tag
			att.GroupStrategy = strat
			att.GroupPosition = adm.groupIdx + 1
			att.RouteReason = "group:" + g.Tag + ":" + strat
		}
		items = append(items, scheduled{
			attempt:   att,
			groupIdx:  adm.groupIdx,
			stableKey: stableKey,
		})
	}

	// Partition into choice sets for unified strategies (cost, speed, success_rate, custom).
	type setKey struct {
		cross bool
		tier  FormatTier
		group int
	}
	type choiceSet struct {
		strat   strategy.Strategy
		members []int
	}
	var sets []*choiceSet
	setIndex := make(map[setKey]int)
	for i, it := range items {
		var st strategy.Strategy
		var ok bool
		if grouped {
			st, ok = strategy.StrategyFromGroup(it.attempt.GroupStrategy)
		} else {
			st, ok = strategy.StrategyFromConfig(string(cfg.Strategy))
		}
		if !ok {
			continue
		}
		sk := setKey{cross: it.attempt.CrossEndpointType}
		if cfg.PassthroughFirst {
			sk.tier = it.attempt.FormatTier
		}
		if grouped {
			sk.group = it.groupIdx
		}
		pos, exists := setIndex[sk]
		if !exists {
			pos = len(sets)
			setIndex[sk] = pos
			sets = append(sets, &choiceSet{strat: st})
		}
		sets[pos].members = append(sets[pos].members, i)
	}

	if len(sets) > 0 {
		basis := strategy.TimingBasis(cfg.TPSTimingBasis)
		if !basis.Valid() {
			basis = strategy.DefaultTimingBasis
		}
		var snapVer int64
		if snap != nil {
			snapVer = snap.Version
		}
		for _, cs := range sets {
			scands := make([]strategy.Candidate, len(cs.members))
			for j, idx := range cs.members {
				att := items[idx].attempt
				scands[j] = strategy.Candidate{
					ProviderKeyID:       att.Candidate.ProviderKeyID,
					ModelID:             att.Candidate.ModelID,
					Operation:           att.Candidate.OutboundOperation,
					Price:               att.Price.USDPerMillion,
					PriceKnown:          att.Price.Known,
					PriceFromCache:      att.Price.FromCache,
					CacheCoefficient:    att.Price.CacheCoefficient,
					HasCacheCoefficient: att.Price.HasCacheCoefficient,
				}
			}
			var weights strategy.Weights
			if cs.strat == strategy.StrategyCustom {
				weights = strategy.Weights(cfg.PlannerWeights.Array())
			}
			res := strategy.Decide(strategy.Input{
				Strategy:    cs.strat,
				Weights:     weights,
				UAClass:     ua,
				Snapshot:    snap,
				TimingBasis: basis,
				Overlay:     overlay,
			}, scands)
			for j, idx := range cs.members {
				d := res.Decisions[j]
				ev := strategy.EvidenceFor(res, j, ua, snapVer)
				items[idx].unified = true
				items[idx].spilled = d.Spilled
				items[idx].attempt.SchedulingEvidence = &ev
				items[idx].attempt.OrderKey = strategy.OrderKey(strategy.UniformSample(seedHash, req.RequestID, items[idx].stableKey), d.Probability)
				if math.IsNaN(items[idx].attempt.OrderKey) {
					items[idx].attempt.OrderKey = math.Inf(1)
				}
			}
		}
	}

	strictManual := cfg.SchedulingMode == config.SchedulingModeStrictOrder
	slices.SortStableFunc(items, func(a, b scheduled) int {
		if a.attempt.CrossEndpointType != b.attempt.CrossEndpointType {
			if !a.attempt.CrossEndpointType {
				return -1
			}
			return 1
		}
		if grouped && a.groupIdx != b.groupIdx {
			return cmp.Compare(a.groupIdx, b.groupIdx)
		}
		if cfg.PassthroughFirst && a.attempt.FormatTier != b.attempt.FormatTier {
			return cmp.Compare(formatTierRank(a.attempt.FormatTier), formatTierRank(b.attempt.FormatTier))
		}
		if a.unified {
			if a.spilled != b.spilled {
				if !a.spilled {
					return -1
				}
				return 1
			}
			if a.attempt.OrderKey != b.attempt.OrderKey {
				return cmp.Compare(a.attempt.OrderKey, b.attempt.OrderKey)
			}
			return strings.Compare(a.stableKey, b.stableKey)
		}
		if a.attempt.EffectivePriority != b.attempt.EffectivePriority {
			return cmp.Compare(a.attempt.EffectivePriority, b.attempt.EffectivePriority)
		}
		if strictManual {
			if a.attempt.Score != b.attempt.Score {
				return cmp.Compare(b.attempt.Score, a.attempt.Score)
			}
			return strings.Compare(a.attempt.Candidate.EndpointID, b.attempt.Candidate.EndpointID)
		}
		if a.attempt.OrderKey != b.attempt.OrderKey {
			return cmp.Compare(a.attempt.OrderKey, b.attempt.OrderKey)
		}
		if a.attempt.Score != b.attempt.Score {
			return cmp.Compare(b.attempt.Score, a.attempt.Score)
		}
		return strings.Compare(a.stableKey, b.stableKey)
	})

	type keyPart struct {
		group int
		keyID string
		cross bool
	}
	PassthroughFirstWithinKey(items, func(it scheduled) (keyPart, bool) {
		return keyPart{group: it.groupIdx, keyID: it.attempt.Candidate.ProviderKeyID, cross: it.attempt.CrossEndpointType},
			it.attempt.FormatTier == FormatTierPassthrough
	})

	// Promote session/cache-affinity match when reuse is enabled.
	if cfg.Session.ReuseEnabled && r.opts.Affinity != nil {
		if aff, ok := r.opts.Affinity.MatchAffinity(ctx, req); ok && aff.ProviderKeyID != "" {
			hasSameType := slices.ContainsFunc(items, func(it scheduled) bool { return !it.attempt.CrossEndpointType })
			hasPassthrough := cfg.PassthroughFirst && slices.ContainsFunc(items, func(it scheduled) bool {
				return it.attempt.FormatTier == FormatTierPassthrough
			})
			for i, it := range items {
				c := it.attempt.Candidate
				if c.ProviderKeyID == aff.ProviderKeyID && (aff.EndpointID == "" || c.EndpointID == aff.EndpointID) {
					if (hasSameType && it.attempt.CrossEndpointType) || (hasPassthrough && it.attempt.FormatTier != FormatTierPassthrough) {
						continue
					}
					reason := aff.Reason
					if reason == "" {
						reason = "session_binding"
					}
					promoted := items[i]
					promoted.attempt.RouteReason = reason
					copy(items[1:i+1], items[0:i])
					items[0] = promoted
					break
				}
			}
		}
	}

	plan.RankingStrategy = string(cfg.Strategy)
	plan.Attempts = make([]Attempt, len(items))
	for i, it := range items {
		if math.IsNaN(it.attempt.Score) {
			it.attempt.Score = 0
		}
		plan.Attempts[i] = it.attempt
	}
	plan.Attempts = r.priceOrder(ctx, req, cfg, plan.Attempts)
	return plan, nil
}

func (r *Router) resolveSettings(ctx context.Context, req Request) (config.Settings, error) {
	if req.Settings != nil {
		return *req.Settings, nil
	}
	if r.opts.ConfigSource != nil {
		return r.opts.ConfigSource.Settings(ctx)
	}
	return config.Defaults(), nil
}

func (r *Router) quotePrice(c Candidate) strategy.PriceQuote {
	if r.opts.Prices != nil {
		if q := r.opts.Prices.QuoteCandidatePrice(c.ProviderKeyID, c.ModelID, c.OutboundOperation); q.Known || q.Source != "" {
			return q
		}
	}
	mult := c.CostMultiplierPPM
	if mult == 0 && c.PriceRates != nil {
		mult = strategy.PPM
	}
	return strategy.ResolvePriceQuote(c.PriceRates, mult, nil, false)
}
