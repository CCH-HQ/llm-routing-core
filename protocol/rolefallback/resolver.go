// Package rolefallback provides rolefallback primitives.
package rolefallback

import (
	"fmt"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/fallbackcatalog"
)

const (
	RoleSystemInstruction = "system_instruction"
)

type Key struct {
	TargetSDK           string
	TargetRequestFormat string
	TargetEndpointType  string
	TargetOperationID   string
	SourceRole          string
}

type Decision struct {
	CapabilityID    string
	FallbackID      string
	SourceRole      string
	FallbackOrder   []string
	SelectedAction  string
	SelectedCarrier string
	WarningReason   string
}

type RuntimeTargetInput struct {
	AdapterName         string
	EndpointType        string
	OperationName       string
	OutboundOperationID string
}

type RuntimeTarget struct {
	SDK           string
	RequestFormat string
	EndpointType  string
	OperationID   string
}

type Resolver struct {
	capabilities map[targetKey]fallbackcatalog.RoleCapability
	fallbacks    map[fallbackKey]fallbackcatalog.RoleFallback
}

type targetKey struct {
	sdk           string
	requestFormat string
	endpointType  string
	operationID   string
}

type fallbackKey struct {
	targetKey
	sourceRole string
}

// NewResolver constructs and initializes a resolver.
func NewResolver(capabilities []fallbackcatalog.RoleCapability, fallbacks []fallbackcatalog.RoleFallback) (*Resolver, error) {
	resolver := &Resolver{
		capabilities: make(map[targetKey]fallbackcatalog.RoleCapability, len(capabilities)),
		fallbacks:    make(map[fallbackKey]fallbackcatalog.RoleFallback, len(fallbacks)),
	}
	for _, capability := range capabilities {
		key := targetKey{
			sdk:           normalize(capability.SDK),
			requestFormat: normalize(capability.RequestFormat),
			endpointType:  normalize(capability.EndpointType),
			operationID:   normalize(capability.OperationID),
		}
		if key.sdk == "" || key.requestFormat == "" || key.endpointType == "" || key.operationID == "" {
			return nil, fmt.Errorf("rolefallback: capability %q has incomplete lookup key", capability.ID)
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
			sourceRole: normalize(fallback.SourceRole),
		}
		if key.sdk == "" || key.requestFormat == "" || key.endpointType == "" || key.operationID == "" || key.sourceRole == "" {
			return nil, fmt.Errorf("rolefallback: fallback %q has incomplete lookup key", fallback.ID)
		}
		resolver.fallbacks[key] = fallback
	}
	return resolver, nil
}

// Resolve handles resolve.
func (r *Resolver) Resolve(key Key) (Decision, bool) {
	if r == nil {
		return Decision{}, false
	}
	tk := targetKey{
		sdk:           normalize(key.TargetSDK),
		requestFormat: normalize(key.TargetRequestFormat),
		endpointType:  normalize(key.TargetEndpointType),
		operationID:   normalize(key.TargetOperationID),
	}
	fallback, ok := r.fallbacks[fallbackKey{targetKey: tk, sourceRole: normalize(key.SourceRole)}]
	if !ok {
		return Decision{}, false
	}
	capability, ok := r.capabilities[tk]
	if !ok {
		return Decision{}, false
	}
	action, carrier := selectActionAndCarrier(fallback.FallbackOrder, capability)
	if action == "" {
		return Decision{}, false
	}
	return Decision{
		CapabilityID:    capability.ID,
		FallbackID:      fallback.ID,
		SourceRole:      fallback.SourceRole,
		FallbackOrder:   append([]string(nil), fallback.FallbackOrder...),
		SelectedAction:  action,
		SelectedCarrier: carrier,
		WarningReason:   fallback.WarningReason,
	}, true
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
	sourceRole := normalize(key.SourceRole)
	if contains(capability.SupportedRoles, sourceRole) {
		return capability.ID, true
	}
	return "", false
}

// ResolveRuntimeTarget resolves runtime target.
func ResolveRuntimeTarget(in RuntimeTargetInput) (RuntimeTarget, error) {
	adapterName := normalizeRuntimeName(in.AdapterName)
	endpointType := firstNonEmpty(in.EndpointType, "conversation")
	if endpointType == "conversation.chat_completion" ||
		endpointType == "conversation.responses" ||
		endpointType == "conversation.messages" ||
		endpointType == "conversation.gemini_generate_content" {
		endpointType = "conversation"
	}
	sdk, format, err := adapterCatalogIdentity(adapterName)
	if err != nil {
		return RuntimeTarget{}, err
	}
	if in.OutboundOperationID != "" {
		if strings.HasPrefix(in.OutboundOperationID, "conversation.") {
			return RuntimeTarget{
				SDK:           sdk,
				RequestFormat: format,
				EndpointType:  endpointType,
				OperationID:   in.OutboundOperationID,
			}, nil
		}
		if mapped, ok := catalogOperationIDFromRuntimeID(adapterName, in.OutboundOperationID); ok {
			return RuntimeTarget{
				SDK:           sdk,
				RequestFormat: format,
				EndpointType:  endpointType,
				OperationID:   mapped,
			}, nil
		}
	}
	operationID, err := catalogOperationID(adapterName)
	if err != nil {
		return RuntimeTarget{}, err
	}
	return RuntimeTarget{
		SDK:           sdk,
		RequestFormat: format,
		EndpointType:  endpointType,
		OperationID:   operationID,
	}, nil
}

func catalogOperationIDFromRuntimeID(adapterName, outboundOperationID string) (string, bool) {
	id := normalize(outboundOperationID)
	if id == "" {
		return "", false
	}
	if id == "generate" || id == "create" || strings.HasPrefix(id, "op-") {
		mapped, err := catalogOperationID(adapterName)
		return mapped, err == nil
	}
	return "", false
}

// SourceRole handles source role.
func SourceRole(role canonical.Role) string {
	switch role {
	case canonical.RoleSystemInstruction:
		return RoleSystemInstruction
	case canonical.RoleDeveloper:
		return "developer"
	case canonical.RoleSystem:
		return "system"
	case canonical.RoleAssistant:
		return "assistant"
	case canonical.RoleModel:
		return "model"
	case canonical.RoleTool:
		return "tool"
	case canonical.RoleToolResult:
		return "tool_result"
	case canonical.RoleFunction:
		return "function"
	case canonical.RoleUser:
		return "user"
	default:
		return string(role)
	}
}

func selectActionAndCarrier(order []string, capability fallbackcatalog.RoleCapability) (string, string) {
	for _, action := range order {
		switch action {
		case "drop_with_warn":
			continue
		case "native_instruction_carrier":
			if len(capability.NativeInstructionCarriers) > 0 {
				return action, capability.NativeInstructionCarriers[0]
			}
		case "native_system_or_developer_role":
			if carrier := firstMatchingRoleCarrier(capability.SupportedRoles, capability.NativeInstructionCarriers, "system", "developer"); carrier != "" {
				return action, carrier
			}
		case "system_instruction":
			if contains(capability.SupportedRoles, RoleSystemInstruction) {
				return action, firstNonEmpty(firstSliceValue(capability.NativeInstructionCarriers), "system_instruction")
			}
		case "developer_role":
			if carrier := firstMatchingRoleCarrier(capability.SupportedRoles, capability.NativeInstructionCarriers, "developer"); carrier != "" {
				return action, carrier
			}
		case "system_role", "native_role":
			if carrier := firstMatchingRoleCarrier(capability.SupportedRoles, capability.NativeInstructionCarriers, "system"); carrier != "" {
				return action, carrier
			}
		case "assistant_role":
			if contains(capability.SupportedRoles, "assistant") {
				return action, roleCarrier(capability, "assistant")
			}
		case "model_role":
			if contains(capability.SupportedRoles, "model") || normalize(capability.SDK) == "google" {
				return action, roleCarrier(capability, "model")
			}
		case "native_tool_carrier":
			if len(capability.ToolResultCarriers) > 0 {
				return action, capability.ToolResultCarriers[0]
			}
			if len(capability.ToolCallCarriers) > 0 {
				return action, capability.ToolCallCarriers[0]
			}
		case "tool_message":
			if contains(capability.SupportedRoles, "tool") {
				return action, roleCarrier(capability, "tool")
			}
		default:
			if strings.HasSuffix(action, "_role") {
				role := strings.TrimSuffix(action, "_role")
				if contains(capability.SupportedRoles, role) {
					return action, roleCarrier(capability, role)
				}
			}
		}
	}
	return "", ""
}

func firstMatchingRoleCarrier(roles, carriers []string, wanted ...string) string {
	for _, role := range wanted {
		if contains(roles, role) {
			return roleCarrierFromCarriers(carriers, role)
		}
	}
	return ""
}

func roleCarrier(capability fallbackcatalog.RoleCapability, role string) string {
	switch normalize(capability.SDK) {
	case "google":
		if role == "model" || role == "assistant" {
			return "contents[].role=model"
		}
		if role == RoleSystemInstruction {
			return firstNonEmpty(firstSliceValue(capability.NativeInstructionCarriers), "systemInstruction")
		}
		return "contents[].role=" + role
	case "amazon_bedrock":
		if role == RoleSystemInstruction || role == "system" || role == "developer" {
			return firstNonEmpty(firstSliceValue(capability.NativeInstructionCarriers), "system")
		}
		return "messages[].role=" + role
	case "anthropic":
		if role == RoleSystemInstruction || role == "system" || role == "developer" {
			return firstNonEmpty(firstSliceValue(capability.NativeInstructionCarriers), "top_level.system")
		}
		return "messages[].role=" + role
	case "openai":
		if capability.RequestFormat == "OpenAI Responses" {
			if role == RoleSystemInstruction {
				return firstNonEmpty(firstSliceValue(capability.NativeInstructionCarriers), "instructions")
			}
			return "input[].role=" + role
		}
		return roleCarrierFromCarriers(capability.NativeInstructionCarriers, role)
	default:
		return role
	}
}

func roleCarrierFromCarriers(carriers []string, role string) string {
	for _, carrier := range carriers {
		if strings.Contains(carrier, "role="+role) || (role == RoleSystemInstruction && !strings.Contains(carrier, "role=")) {
			return carrier
		}
	}
	if role == RoleSystemInstruction {
		return firstSliceValue(carriers)
	}
	return "messages[].role=" + role
}

func adapterCatalogIdentity(adapterName string) (string, string, error) {
	switch adapterName {
	case "openairesponses", "openairesponse":
		return "openai", "OpenAI Responses", nil
	case "openaicompat", "openaicompatible", "openai-compatible":
		return "openai", "OpenAI Compatible", nil
	case "anthropic", "anthropicclaude":
		return "anthropic", "Anthropic Messages", nil
	case "gemini", "googlegemini", "google-gemini":
		return "google", "Google Gemini", nil
	case "googleinteractions":
		return "google", "Google Interactions", nil
	case "bedrockconverse":
		return "amazon_bedrock", "Bedrock Converse", nil
	case "dashscopegeneration":
		return "dashscope", "DashScope Generation", nil
	case "hunyuanchat":
		return "hunyuan", "Hunyuan Chat", nil
	case "mistral":
		return "mistral", "Mistral Chat", nil
	case "cohere":
		return "cohere", "Cohere Chat", nil
	case "ollama":
		return "ollama", "Ollama Chat", nil
	default:
		return "", "", fmt.Errorf("rolefallback: unsupported runtime adapter/provider %q", adapterName)
	}
}

func catalogOperationID(adapterName string) (string, error) {
	switch adapterName {
	case "openairesponses", "openairesponse":
		return "conversation.responses.create", nil
	case "openaicompat", "openaicompatible", "openai-compatible":
		return "conversation.chat_completions.create", nil
	case "anthropic", "anthropicclaude":
		return "conversation.anthropic_messages.create", nil
	case "gemini", "googlegemini", "google-gemini":
		return "conversation.gemini_generate_content.create", nil
	case "googleinteractions":
		return "conversation.interactions.create", nil
	case "bedrockconverse":
		return "conversation.converse.create", nil
	case "dashscopegeneration", "hunyuanchat", "mistral":
		return "conversation.chat_completions.create", nil
	case "cohere":
		return "conversation.cohere_chat.create", nil
	case "ollama":
		return "conversation.ollama_chat.create", nil
	default:
		return "", fmt.Errorf("rolefallback: unsupported runtime adapter/provider %q", adapterName)
	}
}

func normalizeRuntimeName(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	value = strings.ReplaceAll(value, "_", "")
	value = strings.ReplaceAll(value, "-", "")
	return value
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

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func firstSliceValue(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
