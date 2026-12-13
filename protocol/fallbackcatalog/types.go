// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package fallbackcatalog provides fallbackcatalog primitives.
package fallbackcatalog

type RoleCapability struct {
	ID                        string   `json:"id"`
	SDK                       string   `json:"sdk"`
	RequestFormat             string   `json:"request_format"`
	EndpointType              string   `json:"endpoint_type"`
	OperationID               string   `json:"operation_id"`
	SupportedRoles            []string `json:"supported_roles"`
	NativeInstructionCarriers []string `json:"native_instruction_carriers"`
	ToolCallCarriers          []string `json:"tool_call_carriers"`
	ToolResultCarriers        []string `json:"tool_result_carriers"`
	UnsupportedRolePolicy     string   `json:"unsupported_role_policy"`
}

type RoleFallback struct {
	ID                  string   `json:"id"`
	SourceRole          string   `json:"source_role"`
	TargetSDK           string   `json:"target_sdk"`
	TargetRequestFormat string   `json:"target_request_format"`
	TargetEndpointType  string   `json:"target_endpoint_type"`
	TargetOperationID   string   `json:"target_operation_id"`
	FallbackOrder       []string `json:"fallback_order"`
	WarningReason       string   `json:"warning_reason"`
}

type ReasoningCapability struct {
	ID                string   `json:"id"`
	SDK               string   `json:"sdk"`
	RequestFormat     string   `json:"request_format"`
	EndpointType      string   `json:"endpoint_type"`
	OperationID       string   `json:"operation_id"`
	ModelProfileKey   string   `json:"model_profile_key"`
	SupportedFields   []string `json:"supported_fields"`
	UnsupportedFields []string `json:"unsupported_fields"`
}

type ReasoningFallback struct {
	ID                  string   `json:"id"`
	SourceField         string   `json:"source_field"`
	TargetSDK           string   `json:"target_sdk"`
	TargetRequestFormat string   `json:"target_request_format"`
	TargetEndpointType  string   `json:"target_endpoint_type"`
	TargetOperationID   string   `json:"target_operation_id"`
	ProfileIDs          []string `json:"profile_ids"`
	FallbackOrder       []string `json:"fallback_order"`
	WarningReasons      []string `json:"warning_reasons"`
}

type ReasoningProfile struct {
	ID                      string            `json:"id"`
	Provider                string            `json:"provider"`
	ModelProfileKey         string            `json:"model_profile_key"`
	SupportsBudgetTokens    bool              `json:"supports_budget_tokens"`
	SupportsEffort          bool              `json:"supports_effort"`
	SupportsThinkingLevel   bool              `json:"supports_thinking_level"`
	EffortValues            []string          `json:"effort_values"`
	ThinkingLevelValues     []string          `json:"thinking_level_values"`
	EffortToBudgetTokens    map[string]int    `json:"effort_to_budget_tokens"`
	BudgetToEffortThreshold []BudgetThreshold `json:"budget_to_effort_threshold"`
	EffortToThinkingLevel   map[string]string `json:"effort_to_thinking_level"`
	ThinkingLevelToEffort   map[string]string `json:"thinking_level_to_effort"`
	DefaultEffort           string            `json:"default_effort,omitempty"`
	DefaultBudgetTokens     *int              `json:"default_budget_tokens,omitempty"`
	DefaultThinkingLevel    string            `json:"default_thinking_level,omitempty"`
}

type BudgetThreshold struct {
	MaxBudgetTokens int    `json:"max_budget_tokens"`
	Effort          string `json:"effort"`
}

type RoleCatalog struct {
	Capabilities []RoleCapability
	Fallbacks    []RoleFallback
}

type ReasoningCatalog struct {
	Capabilities []ReasoningCapability
	Fallbacks    []ReasoningFallback
	Profiles     []ReasoningProfile
}
