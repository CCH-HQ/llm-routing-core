// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package config defines typed configuration contracts, canonical option values,
// defaults, and validation rules for all routing, strategy, session-affinity,
// health/outlier, fallback, and cross-protocol conversion settings consumed by
// llm-routing-core.
//
// Host applications (both full CCHP and lightweight deployments such as cchp-lite)
// implement Source or ScopedResolver to feed configuration from databases,
// environment variables, YAML/JSON files, or in-memory overlays without coupling
// the routing core to any persistence or control-plane framework.
package config

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// StrategyName identifies one of the routing strategies for candidate selection.
type StrategyName string

const (
	// StrategyManual orders candidates by explicit priority tiers and weighted
	// sampling (or deterministic strict order when SchedulingMode is StrictOrder).
	StrategyManual StrategyName = "manual"
	// StrategyCost is the configured token-price strategy.
	StrategyCost StrategyName = "cost"
	// StrategySpeed prioritizes expected end-to-end completion latency (TTFB/TTFT
	// plus generation throughput), followed by reliability, cache hit ratio, and cost.
	StrategySpeed StrategyName = "speed"
	// StrategySuccessRate prioritizes candidate reliability (lowest posterior
	// failure rate), followed by cache hit ratio, latency, and cost.
	StrategySuccessRate StrategyName = "success_rate"
	// StrategyCustom evaluates the unified posterior utility model using explicit
	// caller-supplied CriterionWeights summing to 1.
	StrategyCustom StrategyName = "custom"
)

// Provider-group routing strategy values stored on group definitions.
const (
	GroupStrategyManual      = "manual"
	GroupStrategyCost        = "cost_priority"
	GroupStrategyTTFT        = "ttft_priority"
	GroupStrategySuccessRate = "success_rate_priority"
)

// SchedulingMode controls how ordered candidate attempts are dispatched.
type SchedulingMode string

const (
	SchedulingModePriorityWeighted SchedulingMode = "priority_weighted"
	SchedulingModeStrictOrder      SchedulingMode = "strict_order"
	SchedulingModeHedge            SchedulingMode = "hedge"
	SchedulingModeDispatchQueue    SchedulingMode = "dispatch_queue"
)

// TimingBasis selects the boundary between initial wait time and token generation speed (TPS).
type TimingBasis string

const (
	TimingBasisTTFB TimingBasis = "ttfb"
	TimingBasisTTFT TimingBasis = "ttft"
)

// Valid reports whether b is a supported TPS timing basis.
func (b TimingBasis) Valid() bool {
	return b == TimingBasisTTFB || b == TimingBasisTTFT
}

// SessionTTLMode controls how session-to-provider stickiness TTL is computed.
type SessionTTLMode string

const (
	SessionTTLFixed                   SessionTTLMode = "fixed"
	SessionTTLFollowConversationCache SessionTTLMode = "follow_conversation_cache"
)

// AffinityMatchScope scopes conversation prefix cache-affinity bindings.
type AffinityMatchScope string

const (
	AffinityScopeUserKey AffinityMatchScope = "user_key"
	AffinityScopeUser    AffinityMatchScope = "user"
	AffinityScopeGlobal  AffinityMatchScope = "global"
)

// UnknownFieldPolicy governs how request re-encoding handles wire fields unknown
// to the target outbound schema.
type UnknownFieldPolicy string

const (
	UnknownFieldAuditDrop UnknownFieldPolicy = "audit_drop_on_recompose"
	UnknownFieldPreserve  UnknownFieldPolicy = "preserve_in_extras"
	UnknownFieldReject    UnknownFieldPolicy = "reject"
)

// CrossEndpointResponsePolicy governs client response synthesis when a request
// is projected across endpoint types (e.g. conversation -> image generation).
type CrossEndpointResponsePolicy string

const (
	CrossEndpointResponseInboundCompat    CrossEndpointResponsePolicy = "inbound_compat"
	CrossEndpointResponseOutboundSemantic CrossEndpointResponsePolicy = "outbound_semantic"
)

// ServiceTierMode controls outbound service_tier rewriting.
type ServiceTierMode string

const (
	ServiceTierOff      ServiceTierMode = "off"
	ServiceTierFallback ServiceTierMode = "fallback"
	ServiceTierOverride ServiceTierMode = "override"
	ServiceTierRemove                   = "remove"
)

// RetryTransportPolicy controls whether transport-layer dial/reset/TLS failures
// rotate immediately to the next candidate or retry on the same candidate first.
type RetryTransportPolicy string

const (
	RetryTransportRotate RetryTransportPolicy = "rotate"
	RetryTransportSticky RetryTransportPolicy = "sticky"
)

// CriterionWeights holds custom weights for [Reliability, Time, Cache, Money].
type CriterionWeights struct {
	Reliability float64 `json:"reliability" yaml:"reliability"`
	Time        float64 `json:"time" yaml:"time"`
	Cache       float64 `json:"cache" yaml:"cache"`
	Money       float64 `json:"money" yaml:"money"`
}

// Array returns weights in canonical [Reliability, Time, Cache, Money] order.
func (w CriterionWeights) Array() [4]float64 {
	return [4]float64{w.Reliability, w.Time, w.Cache, w.Money}
}

// Validate checks that all weights are finite, non-negative, and sum to 1 within tolerance.
func (w CriterionWeights) Validate() error {
	arr := w.Array()
	sum := 0.0
	for _, v := range arr {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
			return fmt.Errorf("config: criterion weight %v must be finite and >= 0", v)
		}
		sum += v
	}
	if math.Abs(sum-1.0) > 1e-6 {
		return fmt.Errorf("config: criterion weights must sum to 1, got %v", sum)
	}
	return nil
}

// DefaultCriterionWeights returns equal 0.25 weights across all four criteria.
func DefaultCriterionWeights() CriterionWeights {
	return CriterionWeights{Reliability: 0.25, Time: 0.25, Cache: 0.25, Money: 0.25}
}

// Settings aggregates all typed routing, scheduling, session, health, fallback,
// retry, and conversion policies for a resolved scope chain.
type Settings struct {
	Enabled                          bool
	Strategy                         StrategyName
	PlannerWeights                   CriterionWeights
	SchedulingMode                   SchedulingMode
	RespectPriority                  bool
	PriorityOverride                 *int
	WeightOverride                   *int
	WeightZeroBehavior               string
	PassthroughFirst                 bool
	ModelNameIgnoreCaseAndSeparators bool
	TPSTimingBasis                   TimingBasis
	HedgeMaxConcurrentUpstreams      int
	PreviewCandidatePoolSize         int

	Session          SessionSettings
	Fallback         FallbackSettings
	Retry            RetrySettings
	Health           HealthSettings
	Transform        TransformSettings
	Capabilities     CapabilitySettings
	ServiceTier      ServiceTierSettings
	WebSearch        WebSearchSettings
	UpstreamErrors   UpstreamErrorSettings
	CacheCoefficient CacheCoefficientSettings
	Graph            GraphScaleSettings

	ThinkingSignatureCompatOrdering bool
}

// SessionSettings configures session stickiness and conversation-prefix cache affinity.
type SessionSettings struct {
	ReuseEnabled    bool
	TTLMode         SessionTTLMode
	TTL             time.Duration
	MinTTL          time.Duration
	MaxTTL          time.Duration
	AffinityEnabled bool
	MatchScope      AffinityMatchScope
	IgnoreSessionID bool
	WindowW         int
	SystemOnlyMatch bool
}

// FallbackModelRef configures a general failover target model.
type FallbackModelRef struct {
	Model    string `json:"model" yaml:"model"`
	Priority int    `json:"priority,omitempty" yaml:"priority,omitempty"`
	Weight   int    `json:"weight,omitempty" yaml:"weight,omitempty"`
}

// ContextFallbackModelRef configures a reactive context-exceeded failover model
// eligible when estimated input tokens fall within [MinInputTokens, MaxInputTokens].
type ContextFallbackModelRef struct {
	Model          string `json:"model" yaml:"model"`
	MinInputTokens int64  `json:"min_input_tokens,omitempty" yaml:"min_input_tokens,omitempty"`
	MaxInputTokens int64  `json:"max_input_tokens,omitempty" yaml:"max_input_tokens,omitempty"`
	Priority       int    `json:"priority,omitempty" yaml:"priority,omitempty"`
	Weight         int    `json:"weight,omitempty" yaml:"weight,omitempty"`
}

// FallbackSettings configures general and context-exceeded model fallback chains
// along with candidate-chain total attempt and wall-clock budgets.
type FallbackSettings struct {
	MaxSwitches             int
	MaxTotalAttempts        int
	MaxTotalDuration        time.Duration
	GeneralEnabled          bool
	GeneralModels           []FallbackModelRef
	ContextEnabled          bool
	ContextModels           []ContextFallbackModelRef
	EstimateSafetyMarginPPM int64
}

// RetrySettings configures per-candidate retry backoff and organization retry budgets.
type RetrySettings struct {
	MaxAttempts         int
	InitialBackoff      time.Duration
	MaxBackoff          time.Duration
	BackoffFactor       float64
	MaxRateLimitRetries int
	TransportPolicy     RetryTransportPolicy
	BudgetRatioPercent  int
	MinRetryConcurrency int
}

// OutlierSettings configures consecutive-failure outlier ejection and pool caps.
type OutlierSettings struct {
	Enabled              bool
	ConsecutiveFailures  int
	BaseEjectionDuration time.Duration
	MaxEjectionDuration  time.Duration
	MaxEjectionPercent   int
}

// HealthSettings configures provider-key cooldown ladders and outlier ejection.
type HealthSettings struct {
	Mode                 string
	ScoreBias            int
	SkipWarmTier         bool
	BaseConcurrency      int64
	ForbiddenPolicy      string
	CooldownUnauthorized time.Duration
	CooldownPayment      time.Duration
	CooldownRateLimit    time.Duration
	Outlier              OutlierSettings
}

// OutboundToolSanitize controls stripping unsupported hosted tools before encoding.
type OutboundToolSanitize struct {
	DropHostedWebSearch       bool
	DropHostedFileSearch      bool
	DropHostedCodeInterpreter bool
	DropHostedComputerUse     bool
	DropHostedImageGeneration bool
}

// AnthropicReasoningSettings configures Anthropic outbound thinking compatibility.
type AnthropicReasoningSettings struct {
	ForceAdaptive                     bool
	ThinkingSignatureRectifierEnabled bool
}

// TransformSettings configures protocol detection, passthrough vs re-encoding,
// cross-SDK and cross-endpoint conversion gates, lossy-field budgets, and sanitization.
type TransformSettings struct {
	PassthroughPreferred        bool
	AllowCrossSDKSameEndpoint   bool
	AllowCrossEndpointType      bool
	CrossEndpointResponsePolicy CrossEndpointResponsePolicy
	CrossEndpointMediaWait      time.Duration
	AllowRealtimeBridge         bool
	AutoAcceptMappableInbound   bool
	UnknownFieldPolicy          UnknownFieldPolicy
	MaxLossyFields              int
	RejectOnHighImpactLossy     bool
	PreferUpstreamStreaming     bool
	MediaMaxInlineBytes         int64
	MediaMaxBodyRefBytes        int64
	StrictPathBodyMatch         bool
	EndpointAutocorrect         bool
	EnabledProtocolFamilies     []string
	VendorProfile               string
	GeminiThoughtSignatures     string
	OutboundToolSanitize        OutboundToolSanitize
	DropContextManagement       bool
	AnthropicReasoning          AnthropicReasoningSettings
}

// CapabilitySettings maps admin-configurable capability names to enabled states.
type CapabilitySettings struct {
	Toggles map[string]bool
}

// Enabled reports whether capability is enabled (defaulting to true when unset).
func (s CapabilitySettings) Enabled(capability string) bool {
	if s.Toggles == nil {
		return true
	}
	v, ok := s.Toggles[capability]
	return !ok || v
}

// ServiceTierSettings configures outbound service_tier override and fallback maps.
type ServiceTierSettings struct {
	Mode           ServiceTierMode
	Override       map[string]string
	Fallback       map[string]string
	UnsupportedTTL time.Duration
}

// WebSearchSettings configures hosted web_search / web_fetch routing preferences.
type WebSearchSettings struct {
	Enabled            bool
	Mode               string
	ProviderKeys       []string
	SearchProviders    []string
	MaxUses            int
	MaxResults         int
	FetchEnabled       bool
	ResultBudgetTokens int
}

// UpstreamErrorSettings configures whether upstream error bodies are forwarded and sanitized.
type UpstreamErrorSettings struct {
	Passthrough bool
	Filter      bool
}

// CacheCoefficientSettings configures prompt-cache coefficient observation windows.
type CacheCoefficientSettings struct {
	PrefixWindow time.Duration
	Window       time.Duration
	Freshness    time.Duration
}

// GraphScaleSettings configures on-demand routing graph memory, candidate pool, and read limits.
type GraphScaleSettings struct {
	MemoryPercent          int
	ViewCachePercent       int
	CatalogCachePercent    int
	CandidatePoolSize      int
	MaxCandidatesPerLookup int
	PoolRotation           time.Duration
	PrewarmWindow          time.Duration
	PoolFillPages          int
	ReadPageRows           int
	ReadTimeout            time.Duration
	ChangePollInterval     time.Duration
	ChangeRetention        time.Duration
}

// Defaults returns canonical production defaults for all routing settings.
func Defaults() Settings {
	return Settings{
		Enabled:                          true,
		Strategy:                         StrategyCost,
		PlannerWeights:                   DefaultCriterionWeights(),
		SchedulingMode:                   SchedulingModeHedge,
		RespectPriority:                  true,
		WeightZeroBehavior:               "exclude",
		PassthroughFirst:                 false,
		ModelNameIgnoreCaseAndSeparators: true,
		TPSTimingBasis:                   TimingBasisTTFB,
		HedgeMaxConcurrentUpstreams:      0,
		PreviewCandidatePoolSize:         50,
		Session: SessionSettings{
			ReuseEnabled:    true,
			TTLMode:         SessionTTLFollowConversationCache,
			TTL:             30 * time.Minute,
			MinTTL:          time.Minute,
			MaxTTL:          time.Hour,
			AffinityEnabled: true,
			MatchScope:      AffinityScopeUserKey,
			IgnoreSessionID: true,
			WindowW:         16,
			SystemOnlyMatch: false,
		},
		Fallback: FallbackSettings{
			MaxSwitches:             2,
			MaxTotalAttempts:        0,
			MaxTotalDuration:        0,
			EstimateSafetyMarginPPM: 1_200_000,
		},
		Retry: RetrySettings{
			MaxAttempts:         2,
			InitialBackoff:      200 * time.Millisecond,
			MaxBackoff:          2 * time.Second,
			BackoffFactor:       2.0,
			MaxRateLimitRetries: 1,
			TransportPolicy:     RetryTransportRotate,
			BudgetRatioPercent:  10,
			MinRetryConcurrency: 3,
		},
		Health: HealthSettings{
			CooldownUnauthorized: 5 * time.Minute,
			CooldownPayment:      5 * time.Minute,
			CooldownRateLimit:    15 * time.Second,
			Outlier: OutlierSettings{
				Enabled:              true,
				ConsecutiveFailures:  5,
				BaseEjectionDuration: 30 * time.Second,
				MaxEjectionDuration:  5 * time.Minute,
				MaxEjectionPercent:   50,
			},
		},
		Transform: TransformSettings{
			PassthroughPreferred:        true,
			AllowCrossSDKSameEndpoint:   true,
			AllowCrossEndpointType:      true,
			CrossEndpointResponsePolicy: CrossEndpointResponseInboundCompat,
			CrossEndpointMediaWait:      10 * time.Minute,
			AllowRealtimeBridge:         true,
			AutoAcceptMappableInbound:   true,
			UnknownFieldPolicy:          UnknownFieldAuditDrop,
			MaxLossyFields:              32,
			RejectOnHighImpactLossy:     true,
			PreferUpstreamStreaming:     true,
			MediaMaxInlineBytes:         64 * 1024,
			MediaMaxBodyRefBytes:        32 * 1024 * 1024,
			StrictPathBodyMatch:         false,
			EndpointAutocorrect:         true,
			VendorProfile:               "auto",
			GeminiThoughtSignatures:     "loss_warning",
			AnthropicReasoning: AnthropicReasoningSettings{
				ForceAdaptive:                     false,
				ThinkingSignatureRectifierEnabled: true,
			},
		},
		Capabilities: CapabilitySettings{},
		ServiceTier: ServiceTierSettings{
			Mode:           ServiceTierFallback,
			Override:       map[string]string{},
			Fallback:       map[string]string{},
			UnsupportedTTL: 24 * time.Hour,
		},
		WebSearch: WebSearchSettings{
			Enabled:            true,
			Mode:               "auto",
			MaxUses:            5,
			MaxResults:         5,
			FetchEnabled:       true,
			ResultBudgetTokens: 8192,
		},
		UpstreamErrors: UpstreamErrorSettings{
			Passthrough: true,
			Filter:      true,
		},
		CacheCoefficient: CacheCoefficientSettings{
			PrefixWindow: 5 * time.Minute,
			Window:       24 * time.Hour,
			Freshness:    15 * time.Minute,
		},
		Graph: GraphScaleSettings{
			MemoryPercent:          10,
			ViewCachePercent:       60,
			CatalogCachePercent:    20,
			CandidatePoolSize:      128,
			MaxCandidatesPerLookup: 32,
			PoolRotation:           5 * time.Minute,
			PrewarmWindow:          24 * time.Hour,
			PoolFillPages:          4,
			ReadPageRows:           512,
			ReadTimeout:            5 * time.Second,
			ChangePollInterval:     time.Second,
			ChangeRetention:        time.Hour,
		},
	}
}

// Validate verifies structural invariants on s.
func (s Settings) Validate() error {
	switch s.Strategy {
	case StrategyManual, StrategyCost, StrategySpeed, StrategySuccessRate:
	case StrategyCustom:
		if err := s.PlannerWeights.Validate(); err != nil {
			return err
		}
	default:
		return fmt.Errorf("config: unknown routing strategy %q", s.Strategy)
	}
	switch s.SchedulingMode {
	case SchedulingModePriorityWeighted, SchedulingModeStrictOrder, SchedulingModeHedge, SchedulingModeDispatchQueue:
	default:
		return fmt.Errorf("config: unknown scheduling mode %q", s.SchedulingMode)
	}
	if !s.TPSTimingBasis.Valid() {
		return fmt.Errorf("config: unknown tps timing basis %q", s.TPSTimingBasis)
	}
	if s.Retry.BudgetRatioPercent < 0 || s.Retry.BudgetRatioPercent > 100 {
		return fmt.Errorf("config: retry budget ratio %d outside [0, 100]", s.Retry.BudgetRatioPercent)
	}
	if s.Health.Outlier.MaxEjectionPercent < 0 || s.Health.Outlier.MaxEjectionPercent > 100 {
		return fmt.Errorf("config: outlier max ejection percent %d outside [0, 100]", s.Health.Outlier.MaxEjectionPercent)
	}
	return nil
}

// Clone returns a deep copy of s so callers can mutate overlays safely.
func (s Settings) Clone() Settings {
	out := s
	if s.PriorityOverride != nil {
		v := *s.PriorityOverride
		out.PriorityOverride = &v
	}
	if s.WeightOverride != nil {
		v := *s.WeightOverride
		out.WeightOverride = &v
	}
	out.Fallback.GeneralModels = slices.Clone(s.Fallback.GeneralModels)
	out.Fallback.ContextModels = slices.Clone(s.Fallback.ContextModels)
	out.Transform.EnabledProtocolFamilies = slices.Clone(s.Transform.EnabledProtocolFamilies)
	if s.Capabilities.Toggles != nil {
		out.Capabilities.Toggles = make(map[string]bool, len(s.Capabilities.Toggles))
		for k, v := range s.Capabilities.Toggles {
			out.Capabilities.Toggles[k] = v
		}
	}
	if s.ServiceTier.Override != nil {
		out.ServiceTier.Override = make(map[string]string, len(s.ServiceTier.Override))
		for k, v := range s.ServiceTier.Override {
			out.ServiceTier.Override[k] = v
		}
	}
	if s.ServiceTier.Fallback != nil {
		out.ServiceTier.Fallback = make(map[string]string, len(s.ServiceTier.Fallback))
		for k, v := range s.ServiceTier.Fallback {
			out.ServiceTier.Fallback[k] = v
		}
	}
	out.WebSearch.ProviderKeys = slices.Clone(s.WebSearch.ProviderKeys)
	out.WebSearch.SearchProviders = slices.Clone(s.WebSearch.SearchProviders)
	return out
}
