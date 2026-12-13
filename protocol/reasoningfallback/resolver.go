// Package reasoningfallback provides reasoningfallback primitives.
package reasoningfallback

import (
	"fmt"
	"math"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/protocol/fallbackcatalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/rolefallback"
)

const (
	FieldBudgetTokens    = "reasoning.budget_tokens"
	FieldEffort          = "reasoning.effort"
	FieldThinkingLevel   = "reasoning.thinking_level"
	FieldEnabled         = "reasoning.enabled"
	FieldIncludeThoughts = "reasoning.include_thoughts"
	FieldSummary         = "reasoning.summary"

	EffortNone = "none"

	WarningMissingProfile   = "reasoning_mapping_missing_profile"
	WarningBudgetClamped    = "reasoning_budget_clamped"
	WarningCapabilityGap    = "reasoning_capability_gap"
	WarningEffortDowngraded = "reasoning_effort_downgraded"
)

type Key struct {
	TargetSDK           string
	TargetRequestFormat string
	TargetEndpointType  string
	TargetOperationID   string
	SourceField         string
}

type FieldValue struct {
	Int    *int
	String string
	Bool   *bool
}

type Decision struct {
	CapabilityID      string
	FallbackID        string
	SourceField       string
	TargetField       string
	FallbackOrder     []string
	SelectedAction    string
	SelectedProfileID string
	TargetValue       FieldValue
	WarningReason     string
	WarningReasons    []string
}

type RuntimeTargetInput = rolefallback.RuntimeTargetInput

type RuntimeTarget = rolefallback.RuntimeTarget

type Resolver struct {
	capabilities map[targetKey]fallbackcatalog.ReasoningCapability
	fallbacks    map[fallbackKey]fallbackcatalog.ReasoningFallback
	profiles     map[string]fallbackcatalog.ReasoningProfile
}

type targetKey struct {
	sdk           string
	requestFormat string
	endpointType  string
	operationID   string
}

type fallbackKey struct {
	targetKey
	sourceField string
}

// NewResolver constructs and initializes a resolver.
func NewResolver(capabilities []fallbackcatalog.ReasoningCapability, fallbacks []fallbackcatalog.ReasoningFallback, profiles []fallbackcatalog.ReasoningProfile) (*Resolver, error) {
	resolver := &Resolver{
		capabilities: make(map[targetKey]fallbackcatalog.ReasoningCapability, len(capabilities)),
		fallbacks:    make(map[fallbackKey]fallbackcatalog.ReasoningFallback, len(fallbacks)),
		profiles:     make(map[string]fallbackcatalog.ReasoningProfile, len(profiles)),
	}
	for _, capability := range capabilities {
		key := targetKey{
			sdk:           normalize(capability.SDK),
			requestFormat: normalize(capability.RequestFormat),
			endpointType:  normalize(capability.EndpointType),
			operationID:   normalize(capability.OperationID),
		}
		if key.sdk == "" || key.requestFormat == "" || key.endpointType == "" || key.operationID == "" {
			return nil, fmt.Errorf("reasoningfallback: capability %q has incomplete lookup key", capability.ID)
		}
		resolver.capabilities[key] = capability
	}
	for _, fallback := range fallbacks {
		key := fallbackKey{
			targetKey: targetKey{
				sdk:           normalize(fallback.TargetSDK),
				requestFormat: normalize(fallback.TargetRequestFormat),
				endpointType:  normalize(fallback.TargetEndpointType),
				operationID:   normalize(fallback.TargetOperationID),
			},
			sourceField: normalize(fallback.SourceField),
		}
		if key.sdk == "" || key.requestFormat == "" || key.endpointType == "" || key.operationID == "" || key.sourceField == "" {
			return nil, fmt.Errorf("reasoningfallback: fallback %q has incomplete lookup key", fallback.ID)
		}
		resolver.fallbacks[key] = fallback
	}
	for _, profile := range profiles {
		if strings.TrimSpace(profile.ID) == "" {
			return nil, fmt.Errorf("reasoningfallback: profile id required")
		}
		resolver.profiles[normalize(profile.ID)] = profile
	}
	return resolver, nil
}

// Resolve handles resolve.
func (r *Resolver) Resolve(key Key, value FieldValue) (Decision, bool) {
	if r == nil {
		return Decision{}, false
	}
	tk := targetKey{
		sdk:           normalize(key.TargetSDK),
		requestFormat: normalize(key.TargetRequestFormat),
		endpointType:  normalize(key.TargetEndpointType),
		operationID:   normalize(key.TargetOperationID),
	}
	sourceField := normalize(key.SourceField)
	fallback, ok := r.fallbacks[fallbackKey{targetKey: tk, sourceField: sourceField}]
	if !ok {
		return Decision{}, false
	}
	capability, ok := r.capabilities[tk]
	if !ok {
		return Decision{}, false
	}
	decision := Decision{
		CapabilityID:   capability.ID,
		FallbackID:     fallback.ID,
		SourceField:    fallback.SourceField,
		FallbackOrder:  append([]string(nil), fallback.FallbackOrder...),
		WarningReasons: append([]string(nil), fallback.WarningReasons...),
	}
	for _, action := range fallback.FallbackOrder {
		if action == "exact_native_field" && contains(capability.SupportedFields, sourceField) {
			decision.SelectedAction = action
			decision.TargetField = fallback.SourceField
			decision.TargetValue = value
			decision.SelectedProfileID = capability.ModelProfileKey
			return decision, true
		}
		if converted, ok := r.convertWithProfiles(action, sourceField, value, capability, fallback); ok {
			decision.SelectedAction = action
			if converted.WarningReason == WarningMissingProfile && converted.Value.Int == nil && converted.Value.String == "" && converted.Value.Bool == nil {
				decision.SelectedAction = "drop_with_warn"
			}
			decision.TargetField = converted.TargetField
			decision.TargetValue = converted.Value
			decision.SelectedProfileID = converted.ProfileID
			decision.WarningReason = converted.WarningReason
			return decision, true
		}
		if action == "drop_with_warn" {
			decision.SelectedAction = action
			decision.WarningReason = warningFromList(fallback.WarningReasons, WarningCapabilityGap)
			return decision, true
		}
	}
	return Decision{}, false
}

// SupportsNative handles supports native.
func (r *Resolver) SupportsNative(key Key) (string, bool) {
	if r == nil {
		return "", false
	}
	tk := targetKey{
		sdk:           normalize(key.TargetSDK),
		requestFormat: normalize(key.TargetRequestFormat),
		endpointType:  normalize(key.TargetEndpointType),
		operationID:   normalize(key.TargetOperationID),
	}
	capability, ok := r.capabilities[tk]
	if !ok {
		return "", false
	}
	if contains(capability.SupportedFields, key.SourceField) {
		return capability.ID, true
	}
	return "", false
}

// FieldSupport handles field support.
func (r *Resolver) FieldSupport(key Key) (capabilityID string, native bool, knownCapability bool) {
	if r == nil {
		return "", false, false
	}
	tk := targetKey{
		sdk:           normalize(key.TargetSDK),
		requestFormat: normalize(key.TargetRequestFormat),
		endpointType:  normalize(key.TargetEndpointType),
		operationID:   normalize(key.TargetOperationID),
	}
	capability, ok := r.capabilities[tk]
	if !ok {
		return "", false, false
	}
	return capability.ID, contains(capability.SupportedFields, key.SourceField), true
}

// BudgetEffort handles budget effort.
func (r *Resolver) BudgetEffort(target RuntimeTarget, budget int) (effort string, clamped bool, ok bool) {
	if r == nil {
		return "", false, false
	}
	tk := targetKey{
		sdk:           normalize(target.SDK),
		requestFormat: normalize(target.RequestFormat),
		endpointType:  normalize(target.EndpointType),
		operationID:   normalize(target.OperationID),
	}
	capability, ok := r.capabilities[tk]
	if !ok {
		return "", false, false
	}
	fallback, ok := r.fallbacks[fallbackKey{targetKey: tk, sourceField: normalize(FieldBudgetTokens)}]
	if !ok {
		return "", false, false
	}
	profile, ok := r.profileForCapability(capability, fallback, func(p fallbackcatalog.ReasoningProfile) bool {
		return len(p.BudgetToEffortThreshold) > 0
	})
	if !ok {
		return "", false, false
	}
	effort, clamped = budgetToEffort(budget, profile.BudgetToEffortThreshold)
	return effort, clamped, true
}

// ResolveRuntimeTarget resolves runtime target.
func ResolveRuntimeTarget(in RuntimeTargetInput) (RuntimeTarget, error) {
	return rolefallback.ResolveRuntimeTarget(in)
}

type convertedValue struct {
	TargetField   string
	Value         FieldValue
	ProfileID     string
	WarningReason string
}

func (r *Resolver) convertWithProfiles(action, sourceField string, value FieldValue, capability fallbackcatalog.ReasoningCapability, fallback fallbackcatalog.ReasoningFallback) (convertedValue, bool) {
	switch action {
	case "enabled_to_effort":

		if sourceField == FieldEnabled && value.Bool != nil && !*value.Bool && contains(capability.SupportedFields, FieldEffort) {
			return convertedValue{TargetField: FieldEffort, Value: FieldValue{String: EffortNone}, ProfileID: capability.ModelProfileKey}, true
		}
	case "budget_to_effort":
		if sourceField == FieldBudgetTokens && value.Int != nil && contains(capability.SupportedFields, FieldEffort) {
			profile, ok := r.profileForCapability(capability, fallback, func(p fallbackcatalog.ReasoningProfile) bool {
				return len(p.BudgetToEffortThreshold) > 0
			})
			if !ok {
				return missingProfileDecision(FieldEffort), true
			}
			effort, clamped := budgetToEffort(*value.Int, profile.BudgetToEffortThreshold)
			warn := ""
			if clamped {
				warn = WarningBudgetClamped
			}
			return convertedValue{TargetField: FieldEffort, Value: FieldValue{String: effort}, ProfileID: profile.ID, WarningReason: warn}, true
		}
		if sourceField == FieldBudgetTokens && value.Int != nil && contains(capability.SupportedFields, FieldThinkingLevel) {
			budgetProfile, ok := r.profileForFallback(fallback, func(p fallbackcatalog.ReasoningProfile) bool {
				return len(p.BudgetToEffortThreshold) > 0
			})
			if !ok {
				return missingProfileDecision(FieldThinkingLevel), true
			}
			effort, clamped := budgetToEffort(*value.Int, budgetProfile.BudgetToEffortThreshold)
			thinkingProfile, ok := r.profileForCapability(capability, fallback, func(p fallbackcatalog.ReasoningProfile) bool {
				return p.EffortToThinkingLevel != nil
			})
			if !ok {
				return missingProfileDecision(FieldThinkingLevel), true
			}
			level, ok := thinkingProfile.EffortToThinkingLevel[normalize(effort)]
			if !ok {
				level = nearestString(effort, thinkingProfile.ThinkingLevelValues)
			}
			warn := ""
			if clamped {
				warn = WarningBudgetClamped
			}
			return convertedValue{TargetField: FieldThinkingLevel, Value: FieldValue{String: level}, ProfileID: thinkingProfile.ID, WarningReason: warn}, true
		}
	case "effort_to_budget":
		if sourceField == FieldEffort && value.String != "" && contains(capability.SupportedFields, FieldBudgetTokens) {
			if contains(capability.SupportedFields, FieldThinkingLevel) && contains(fallback.FallbackOrder, "effort_to_thinking_level") {
				return convertedValue{}, false
			}
			profile, ok := r.profileForCapability(capability, fallback, func(p fallbackcatalog.ReasoningProfile) bool {
				return p.EffortToBudgetTokens != nil
			})
			if !ok {
				return missingProfileDecision(FieldBudgetTokens), true
			}
			budget, downgraded, ok := effortToBudget(value.String, profile)
			if !ok {
				return convertedValue{TargetField: FieldBudgetTokens, WarningReason: WarningCapabilityGap}, false
			}
			warn := ""
			if downgraded {
				warn = WarningEffortDowngraded
			}
			return convertedValue{TargetField: FieldBudgetTokens, Value: FieldValue{Int: &budget}, ProfileID: profile.ID, WarningReason: warn}, true
		}
		if sourceField == FieldThinkingLevel && value.String != "" && contains(capability.SupportedFields, FieldBudgetTokens) {
			thinkingProfile, ok := r.profileForFallback(fallback, func(p fallbackcatalog.ReasoningProfile) bool {
				return p.ThinkingLevelToEffort != nil
			})
			if !ok {
				return missingProfileDecision(FieldBudgetTokens), true
			}
			effort, ok := thinkingProfile.ThinkingLevelToEffort[normalize(value.String)]
			if !ok {
				effort = nearestString(value.String, thinkingProfile.ThinkingLevelValues)
			}
			budgetProfile, ok := r.profileForCapability(capability, fallback, func(p fallbackcatalog.ReasoningProfile) bool {
				return p.EffortToBudgetTokens != nil
			})
			if !ok {
				return missingProfileDecision(FieldBudgetTokens), true
			}
			budget, downgraded, ok := effortToBudget(effort, budgetProfile)
			if !ok {
				return convertedValue{}, false
			}
			warn := ""
			if downgraded {
				warn = WarningEffortDowngraded
			}
			return convertedValue{TargetField: FieldBudgetTokens, Value: FieldValue{Int: &budget}, ProfileID: budgetProfile.ID, WarningReason: warn}, true
		}
	case "effort_to_thinking_level":
		if sourceField == FieldEffort && value.String != "" && contains(capability.SupportedFields, FieldThinkingLevel) {
			profile, ok := r.profileForCapability(capability, fallback, func(p fallbackcatalog.ReasoningProfile) bool {
				return p.EffortToThinkingLevel != nil || len(p.ThinkingLevelValues) > 0
			})
			if !ok {
				return missingProfileDecision(FieldThinkingLevel), true
			}
			level, downgraded, ok := effortToThinkingLevel(value.String, profile)
			if !ok {
				return convertedValue{}, false
			}
			warn := ""
			if downgraded {
				warn = WarningEffortDowngraded
			}
			return convertedValue{TargetField: FieldThinkingLevel, Value: FieldValue{String: level}, ProfileID: profile.ID, WarningReason: warn}, true
		}
		if sourceField == FieldThinkingLevel && value.String != "" && contains(capability.SupportedFields, FieldEffort) {
			profile, ok := r.profileForFallback(fallback, func(p fallbackcatalog.ReasoningProfile) bool {
				return p.ThinkingLevelToEffort != nil
			})
			if !ok {
				return missingProfileDecision(FieldEffort), true
			}
			effort, ok := profile.ThinkingLevelToEffort[normalize(value.String)]
			downgraded := false
			if !ok {
				effort = nearestString(value.String, profile.ThinkingLevelValues)
				downgraded = true
			}
			warn := ""
			if downgraded {
				warn = WarningEffortDowngraded
			}
			return convertedValue{TargetField: FieldEffort, Value: FieldValue{String: effort}, ProfileID: profile.ID, WarningReason: warn}, true
		}
	}
	return convertedValue{}, false
}

func (r *Resolver) profileForCapability(capability fallbackcatalog.ReasoningCapability, fallback fallbackcatalog.ReasoningFallback, accepts func(fallbackcatalog.ReasoningProfile) bool) (fallbackcatalog.ReasoningProfile, bool) {
	if capability.ModelProfileKey != "" {
		if profile, ok := r.profiles[normalize(capability.ModelProfileKey)]; ok && accepts(profile) {
			return profile, true
		}
	}
	return r.profileForFallback(fallback, accepts)
}

func (r *Resolver) profileForFallback(fallback fallbackcatalog.ReasoningFallback, accepts func(fallbackcatalog.ReasoningProfile) bool) (fallbackcatalog.ReasoningProfile, bool) {
	for _, profileID := range fallback.ProfileIDs {
		profile, ok := r.profiles[normalize(profileID)]
		if ok && accepts(profile) {
			return profile, true
		}
	}
	return fallbackcatalog.ReasoningProfile{}, false
}

func missingProfileDecision(targetField string) convertedValue {
	return convertedValue{
		TargetField:   targetField,
		WarningReason: WarningMissingProfile,
	}
}

func budgetToEffort(budget int, thresholds []fallbackcatalog.BudgetThreshold) (string, bool) {
	if len(thresholds) == 0 {
		return "", false
	}
	if budget <= thresholds[0].MaxBudgetTokens {
		return thresholds[0].Effort, budget < 0
	}
	for _, threshold := range thresholds {
		if budget <= threshold.MaxBudgetTokens {
			return threshold.Effort, false
		}
	}
	return thresholds[len(thresholds)-1].Effort, true
}

func effortToBudget(effort string, profile fallbackcatalog.ReasoningProfile) (int, bool, bool) {
	effort = normalize(effort)
	if budget, ok := profile.EffortToBudgetTokens[effort]; ok {
		return budget, false, true
	}
	nearest := nearestEffort(effort, profile.EffortValues, keys(profile.EffortToBudgetTokens))
	if nearest == "" {
		return 0, false, false
	}
	return profile.EffortToBudgetTokens[nearest], true, true
}

func effortToThinkingLevel(effort string, profile fallbackcatalog.ReasoningProfile) (string, bool, bool) {
	effort = normalize(effort)
	if level, ok := profile.EffortToThinkingLevel[effort]; ok {
		return level, false, true
	}
	nearest := nearestString(effort, profile.ThinkingLevelValues)
	if nearest == "" {
		return "", false, false
	}
	return nearest, true, true
}

func nearestEffort(value string, preferred []string, available []string) string {
	value = normalize(value)
	candidates := preferred
	if len(candidates) == 0 {
		candidates = available
	}
	if len(candidates) == 0 {
		return ""
	}
	best := ""
	bestDist := math.MaxInt
	for _, candidate := range candidates {
		candidate = normalize(candidate)
		if !contains(available, candidate) {
			continue
		}
		dist := abs(effortRank(value) - effortRank(candidate))
		if best == "" || dist < bestDist || (dist == bestDist && effortRank(candidate) < effortRank(best)) {
			best = candidate
			bestDist = dist
		}
	}
	if best != "" {
		return best
	}
	for _, candidate := range available {
		return normalize(candidate)
	}
	return ""
}

func nearestString(value string, values []string) string {
	value = normalize(value)
	if contains(values, value) {
		return value
	}
	if len(values) == 0 {
		return ""
	}
	if strings.TrimSpace(value) == "" {
		return values[0]
	}
	best := values[0]
	bestDist := math.MaxInt
	for _, candidate := range values {
		dist := abs(effortRank(value) - effortRank(candidate))
		if dist < bestDist {
			best = candidate
			bestDist = dist
		}
	}
	return normalize(best)
}

func effortRank(value string) int {
	switch normalize(value) {
	case "minimal":
		return 0
	case "low":
		return 1
	case "medium":
		return 2
	case "high":
		return 3
	default:
		return 2
	}
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func keys(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	return out
}

func warningFromList(values []string, want string) string {
	for _, value := range values {
		if normalize(value) == normalize(want) {
			return value
		}
	}
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return want
}

func normalize(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func contains(values []string, want string) bool {
	want = normalize(want)
	for _, value := range values {
		if normalize(value) == want {
			return true
		}
	}
	return false
}
