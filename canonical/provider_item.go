package canonical

import (
	"encoding/json"
	"strings"
)

const (
	ContentTypeCompaction             ContentType = "compaction"
	ContentTypeCompactionTrigger      ContentType = "compaction_trigger"
	ContentTypeAgentMessage           ContentType = "agent_message"
	ContentTypeToolAddition           ContentType = "tool_addition"
	ContentTypeToolRemoval            ContentType = "tool_removal"
	ContentTypeAnthropicSystemOptions ContentType = "anthropic_system_options"
	ContentTypeConfigurationUpdate    ContentType = "configuration_update"
)

const (
	ProtocolOpenAIResponses = "openairesponses"
	ProtocolAnthropic       = "anthropic"
)

// NativeProtocol handles native protocol.
func (t ContentType) NativeProtocol() (string, bool) {
	switch t {
	case ContentTypeCompaction, ContentTypeCompactionTrigger, ContentTypeAgentMessage, ContentTypeToolAddition, ContentTypeConfigurationUpdate:
		return ProtocolOpenAIResponses, true
	case ContentTypeToolRemoval, ContentTypeAnthropicSystemOptions:
		return ProtocolAnthropic, true
	default:
		return "", false
	}
}

func (b ContentBlock) CarriedBy(protocol string) bool {
	if b.Type == ContentTypeToolAddition && b.ToolAddition == nil {
		if raw, _ := b.ProviderScopedFields["provider.anthropic.block.tool_change"].(string); raw != "" {
			return protocol == ProtocolAnthropic
		}
	}
	native, ok := b.Type.NativeProtocol()
	return !ok || native == protocol
}

func (b ContentBlock) IsResponsesGeneratedImage() bool {
	return b.Type == ContentTypeImage && b.ItemID != "" && b.Image != nil && b.Image.Data != ""
}

const AudioReferenceField = "provider.openai.message.audio_id"

// AudioReference handles audio reference.
func (b ContentBlock) AudioReference() string {
	id, _ := b.ProviderScopedFields[AudioReferenceField].(string)
	return id
}

const ToolReferenceField = "provider.anthropic.tool_result.tool_reference"

// ToolReference handles tool reference.
func (b ContentBlock) ToolReference() string {
	name, _ := b.ProviderScopedFields[ToolReferenceField].(string)
	return name
}

const GatewayCompactionPrefix = "cchpcmp"

func IsGatewayCompactionBlob(encryptedContent string) bool {
	return strings.HasPrefix(encryptedContent, GatewayCompactionPrefix)
}

type CompactionContent struct {
	EncryptedContent string
	Summary          string `json:",omitempty"`
}

type AgentMessageContent struct {
	Author string

	Recipient string

	AgentName string

	Parts []AgentMessagePart
}

type AgentMessagePartType string

const (
	AgentMessagePartText      AgentMessagePartType = "text"
	AgentMessagePartImage     AgentMessagePartType = "image"
	AgentMessagePartEncrypted AgentMessagePartType = "encrypted"
)

type AgentMessagePart struct {
	Type AgentMessagePartType

	Text string

	ImageURL string
	FileID   string
	Detail   string

	EncryptedContent string
}

type ToolAdditionContent struct {
	Role string

	Tools []Tool
}

type ConfigurationUpdateContent struct {
	Raw json.RawMessage
}
