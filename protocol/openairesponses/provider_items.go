package openairesponses

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

const (
	itemTypeAdditionalTools     = "additional_tools"
	itemTypeAgentMessage        = "agent_message"
	itemTypeCompaction          = "compaction"
	itemTypeCompactionSummary   = "compaction_summary"
	itemTypeContextCompaction   = "context_compaction"
	itemTypeCompactionTrigger   = "compaction_trigger"
	itemTypeConfigurationUpdate = "configuration_update"
)

var (
	itemCommonScopedKeys = []string{"internal_chat_message_metadata_passthrough", "metadata"}
	itemTypeScopedKeys   = map[string][]string{
		"message":                 {"phase", "status", "encrypted_content"},
		"reasoning":               {"status"},
		"function_call":           {"status", "async", "caller", "encrypted_content", "encrypted_function_args"},
		"custom_tool_call":        {"status", "async", "caller", "encrypted_content", "encrypted_function_args"},
		"function_call_output":    {"name", "namespace", "status", "caller", "encrypted_content"},
		"custom_tool_call_output": {"name", "namespace", "status", "caller", "encrypted_content"},
	}
)

func itemScopedMappingName(key string) string {
	return "provider.openai.item." + key
}

func itemScopedKeys(itemType string) []string {
	return append(append([]string(nil), itemCommonScopedKeys...), itemTypeScopedKeys[itemType]...)
}

// ItemProviderScopedMappings handles item provider scoped mappings.
func ItemProviderScopedMappings() map[string]string {
	out := map[string]string{}
	for _, key := range itemCommonScopedKeys {
		out[key] = itemScopedMappingName(key)
	}
	for _, keys := range itemTypeScopedKeys {
		for _, key := range keys {
			out[key] = itemScopedMappingName(key)
		}
	}
	return out
}

// OutputItemProviderScopedKeys handles output item provider scoped keys.
func OutputItemProviderScopedKeys(itemType string) map[string]string {
	out := map[string]string{}
	for _, key := range itemCommonScopedKeys {
		out[key] = itemScopedMappingName(key)
	}
	switch itemType {
	case "message":
		out["phase"] = itemScopedMappingName("phase")
		out["encrypted_content"] = itemScopedMappingName("encrypted_content")
	case "function_call", "custom_tool_call":
		out["encrypted_content"] = itemScopedMappingName("encrypted_content")
		out["encrypted_function_args"] = itemScopedMappingName("encrypted_function_args")
	}
	return out
}

// ItemProviderScopedKeys handles item provider scoped keys.
func ItemProviderScopedKeys(itemType string) map[string]string {
	out := map[string]string{}
	for _, key := range itemScopedKeys(itemType) {
		out[key] = itemScopedMappingName(key)
	}
	return out
}

func isCompactionItemType(itemType string) bool {
	return itemType == itemTypeCompaction || itemType == itemTypeCompactionSummary || itemType == itemTypeContextCompaction
}

func isResponsesProviderItemType(itemType string) bool {
	switch itemType {
	case itemTypeAdditionalTools, itemTypeAgentMessage, itemTypeCompaction, itemTypeCompactionSummary, itemTypeContextCompaction, itemTypeCompactionTrigger, itemTypeConfigurationUpdate:
		return true
	default:
		return false
	}
}

func isResponsesStructuredToolType(toolType string) bool {
	return toolType == "custom" || toolType == "namespace"
}

func itemProviderScopedFields(itemType string, probe map[string]json.RawMessage) map[string]any {
	var out map[string]any
	for _, key := range itemScopedKeys(itemType) {
		raw, ok := probe[key]
		if !ok {
			continue
		}
		if out == nil {
			out = make(map[string]any, 1)
		}
		out[itemScopedMappingName(key)] = jsonfacts.DecodeRawValue(raw)
	}
	return out
}

func writeItemProviderScopedFields(itemType string, item map[string]any, fields map[string]any) {
	for _, key := range itemScopedKeys(itemType) {
		if value, ok := fields[itemScopedMappingName(key)]; ok {
			item[key] = value
		}
	}
}

func attachItemProviderScopedFields(messages []canonical.Message, itemType string, probe map[string]json.RawMessage) {
	fields := itemProviderScopedFields(itemType, probe)
	if fields == nil {
		return
	}
	for i := range messages {
		for j := range messages[i].Content {
			messages[i].Content[j].ProviderScopedFields = fields
		}
	}
}

func hasItemProviderScopedFields(itemType string, blocks []canonical.ContentBlock) bool {
	keys := itemScopedKeys(itemType)
	for _, block := range blocks {
		if len(block.ProviderScopedFields) == 0 {
			continue
		}
		for _, key := range keys {
			if _, ok := block.ProviderScopedFields[itemScopedMappingName(key)]; ok {
				return true
			}
		}
	}
	return false
}

func withItemProviderScopedFields(itemType string, item any, fields map[string]any) (any, error) {
	relevant := false
	for _, key := range itemScopedKeys(itemType) {
		if _, ok := fields[itemScopedMappingName(key)]; ok {
			relevant = true
			break
		}
	}
	if !relevant {
		return item, nil
	}

	raw, err := jsonfacts.Encode.Marshal(item)
	if err != nil {
		return nil, fmt.Errorf("encode %s item: %w", itemType, err)
	}
	if !gjson.ParseBytes(raw).IsObject() {
		return nil, fmt.Errorf("encode %s item: item is not an object", itemType)
	}
	for _, key := range itemScopedKeys(itemType) {
		value, ok := fields[itemScopedMappingName(key)]
		if !ok {
			continue
		}
		encoded, err := jsonfacts.Encode.Marshal(value)
		if err != nil {
			return nil, fmt.Errorf("encode %s item %s: %w", itemType, key, err)
		}
		if raw, err = sjson.SetRawBytes(raw, key, encoded); err != nil {
			return nil, fmt.Errorf("encode %s item %s: %w", itemType, key, err)
		}
	}
	return json.RawMessage(raw), nil
}

type responseAgentMessageItem struct {
	ID        string                     `json:"id"`
	Author    string                     `json:"author"`
	Recipient string                     `json:"recipient"`
	Content   []responseAgentMessagePart `json:"content"`
	Agent     *struct {
		AgentName string `json:"agent_name"`
	} `json:"agent"`
}

type responseAgentMessagePart struct {
	Type             string `json:"type"`
	Text             string `json:"text"`
	ImageURL         string `json:"image_url"`
	FileID           string `json:"file_id"`
	Detail           string `json:"detail"`
	EncryptedContent string `json:"encrypted_content"`
}

type responseCompactionItem struct {
	ID               string `json:"id"`
	EncryptedContent string `json:"encrypted_content"`
}

type responseAdditionalToolsItem struct {
	ID    string            `json:"id"`
	Role  string            `json:"role"`
	Tools []json.RawMessage `json:"tools"`
}

func decodeResponsesProviderItem(itemType string, raw json.RawMessage, probe map[string]json.RawMessage) ([]canonical.Message, error) {
	block := canonical.ContentBlock{ProviderScopedFields: itemProviderScopedFields(itemType, probe)}
	role := canonical.RoleUser
	switch itemType {
	case itemTypeAdditionalTools:
		var item responseAdditionalToolsItem
		if err := sonic.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("decode additional_tools item: %w", err)
		}
		tools, err := DecodeToolDefinitions(item.Tools)
		if err != nil {
			return nil, err
		}
		block.Type = canonical.ContentTypeToolAddition
		block.ItemID = item.ID
		block.ToolAddition = &canonical.ToolAdditionContent{Role: item.Role, Tools: tools}
	case itemTypeAgentMessage:
		var item responseAgentMessageItem
		if err := sonic.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("decode agent_message item: %w", err)
		}
		content := &canonical.AgentMessageContent{Author: item.Author, Recipient: item.Recipient}
		if item.Agent != nil {
			content.AgentName = item.Agent.AgentName
		}
		for _, part := range item.Content {
			decoded, err := decodeAgentMessagePart(part)
			if err != nil {
				return nil, err
			}
			content.Parts = append(content.Parts, decoded)
		}
		block.Type = canonical.ContentTypeAgentMessage
		block.ItemID = item.ID
		block.AgentMessage = content
	case itemTypeCompaction, itemTypeCompactionSummary, itemTypeContextCompaction:
		var item responseCompactionItem
		if err := sonic.Unmarshal(raw, &item); err != nil {
			return nil, fmt.Errorf("decode compaction item: %w", err)
		}
		role = canonical.RoleAssistant
		block.Type = canonical.ContentTypeCompaction
		block.ItemID = item.ID
		block.Compaction = &canonical.CompactionContent{
			EncryptedContent: item.EncryptedContent,
			Summary:          ExtractCompactionPlaintext(gjson.ParseBytes(raw)),
		}
	case itemTypeCompactionTrigger:
		block.Type = canonical.ContentTypeCompactionTrigger
	case itemTypeConfigurationUpdate:
		block.Type = canonical.ContentTypeConfigurationUpdate
		if id, ok := rawString(probe["id"]); ok {
			block.ItemID = id
		}
		block.ConfigurationUpdate = &canonical.ConfigurationUpdateContent{Raw: append(json.RawMessage(nil), raw...)}
	default:
		return nil, fmt.Errorf("decode provider item: unsupported item type %q", itemType)
	}
	return []canonical.Message{{Role: role, Content: []canonical.ContentBlock{block}}}, nil
}

func decodeAgentMessagePart(part responseAgentMessagePart) (canonical.AgentMessagePart, error) {
	switch part.Type {
	case "input_text":
		return canonical.AgentMessagePart{Type: canonical.AgentMessagePartText, Text: part.Text}, nil
	case "input_image":
		return canonical.AgentMessagePart{Type: canonical.AgentMessagePartImage, ImageURL: part.ImageURL, FileID: part.FileID, Detail: part.Detail}, nil
	case "encrypted_content":
		return canonical.AgentMessagePart{Type: canonical.AgentMessagePartEncrypted, EncryptedContent: part.EncryptedContent}, nil
	default:
		return canonical.AgentMessagePart{}, fmt.Errorf("decode agent_message content: unsupported part type %q", part.Type)
	}
}

func encodeResponsesProviderItem(block canonical.ContentBlock) (map[string]any, error) {
	item := map[string]any{}
	switch block.Type {
	case canonical.ContentTypeToolAddition:
		if block.ToolAddition == nil {
			return nil, fmt.Errorf("encode additional_tools item: missing tool addition payload")
		}
		tools := make([]any, 0, len(block.ToolAddition.Tools))
		for _, tool := range block.ToolAddition.Tools {
			tools = append(tools, EncodeToolDefinition(tool))
		}
		item["type"] = itemTypeAdditionalTools
		item["tools"] = tools
		if block.ToolAddition.Role != "" {
			item["role"] = block.ToolAddition.Role
		}
	case canonical.ContentTypeAgentMessage:
		if block.AgentMessage == nil {
			return nil, fmt.Errorf("encode agent_message item: missing agent message payload")
		}
		parts := make([]any, 0, len(block.AgentMessage.Parts))
		for _, part := range block.AgentMessage.Parts {
			encoded, err := encodeAgentMessagePart(part)
			if err != nil {
				return nil, err
			}
			parts = append(parts, encoded)
		}
		item["type"] = itemTypeAgentMessage
		item["author"] = block.AgentMessage.Author
		item["recipient"] = block.AgentMessage.Recipient
		item["content"] = parts
		if block.AgentMessage.AgentName != "" {
			item["agent"] = map[string]any{"agent_name": block.AgentMessage.AgentName}
		}
	case canonical.ContentTypeCompaction:
		if block.Compaction == nil {
			return nil, fmt.Errorf("encode compaction item: missing compaction payload")
		}
		item["type"] = itemTypeCompaction
		item["encrypted_content"] = block.Compaction.EncryptedContent
	case canonical.ContentTypeCompactionTrigger:
		item["type"] = itemTypeCompactionTrigger
	case canonical.ContentTypeConfigurationUpdate:
		if block.ConfigurationUpdate != nil && len(block.ConfigurationUpdate.Raw) > 0 {
			if err := sonic.Unmarshal(block.ConfigurationUpdate.Raw, &item); err != nil {
				return nil, fmt.Errorf("encode configuration_update item: %w", err)
			}
		}
		item["type"] = itemTypeConfigurationUpdate
	default:
		return nil, fmt.Errorf("encode provider item: unsupported content type %q", block.Type)
	}
	if block.ItemID != "" {
		item["id"] = block.ItemID
	}
	writeItemProviderScopedFields(itemTypeOf(block.Type), item, block.ProviderScopedFields)
	return item, nil
}

func itemTypeOf(contentType canonical.ContentType) string {
	switch contentType {
	case canonical.ContentTypeToolAddition:
		return itemTypeAdditionalTools
	case canonical.ContentTypeAgentMessage:
		return itemTypeAgentMessage
	case canonical.ContentTypeCompaction:
		return itemTypeCompaction
	case canonical.ContentTypeConfigurationUpdate:
		return itemTypeConfigurationUpdate
	default:
		return itemTypeCompactionTrigger
	}
}

func outputItemProviderScopedFields(item responseOutputItem) map[string]any {
	probe := map[string]json.RawMessage{}
	if len(item.Metadata) > 0 {
		probe["metadata"] = item.Metadata
	}
	if len(item.InternalChatMessageMetadataPassthrough) > 0 {
		probe["internal_chat_message_metadata_passthrough"] = item.InternalChatMessageMetadataPassthrough
	}
	if len(item.Phase) > 0 {
		probe["phase"] = item.Phase
	}
	if item.EncryptedContent != "" && item.Type != "reasoning" && !isCompactionItemType(item.Type) {
		if raw, err := sonic.Marshal(item.EncryptedContent); err == nil {
			probe["encrypted_content"] = raw
		}
	}
	if len(item.EncryptedFunctionArgs) > 0 {
		probe["encrypted_function_args"] = item.EncryptedFunctionArgs
	}
	return itemProviderScopedFields(item.Type, probe)
}

func applyOutputItemProviderScopedFields(item *responseOutputItem, fields map[string]any) error {
	for key, target := range map[string]*json.RawMessage{
		"metadata": &item.Metadata,
		"internal_chat_message_metadata_passthrough": &item.InternalChatMessageMetadataPassthrough,
		"phase":                   &item.Phase,
		"encrypted_function_args": &item.EncryptedFunctionArgs,
	} {
		value, ok := fields[itemScopedMappingName(key)]
		if !ok {
			continue
		}
		encoded, err := sonic.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode %s output item %s: %w", item.Type, key, err)
		}
		*target = encoded
	}
	if item.Type != "reasoning" && !isCompactionItemType(item.Type) {
		if value, ok := fields[itemScopedMappingName("encrypted_content")]; ok {
			if s, ok := value.(string); ok {
				item.EncryptedContent = s
			}
		}
	}
	return nil
}

func compactionOutputBlock(item responseOutputItem) canonical.ContentBlock {
	return canonical.ContentBlock{
		Type:                 canonical.ContentTypeCompaction,
		ItemID:               item.ID,
		Compaction:           &canonical.CompactionContent{EncryptedContent: item.EncryptedContent},
		ProviderScopedFields: outputItemProviderScopedFields(item),
	}
}

// ExtractCompactionPlaintext extracts any non-empty plaintext summary/content/text
// from an upstream Responses compaction item, deduplicating identical fragments
// and ignoring encrypted_content objects.
func ExtractCompactionPlaintext(item gjson.Result) string {
	var parts []string
	seen := map[string]struct{}{}
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if _, dup := seen[s]; dup {
			return
		}
		seen[s] = struct{}{}
		parts = append(parts, s)
	}
	for _, field := range []string{"summary", "content", "text"} {
		v := item.Get(field)
		switch {
		case v.Type == gjson.String:
			add(v.Str)
		case v.IsArray():
			v.ForEach(func(_, elem gjson.Result) bool {
				switch {
				case elem.Type == gjson.String:
					add(elem.Str)
				case elem.IsObject() && elem.Get("type").String() != "encrypted_content":
					if t := elem.Get("text"); t.Type == gjson.String {
						add(t.Str)
					}
				}
				return true
			})
		case v.IsObject() && v.Get("type").String() != "encrypted_content":
			if t := v.Get("text"); t.Type == gjson.String {
				add(t.Str)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

func compactionOutputItem(block canonical.ContentBlock) (responseOutputItem, error) {
	if block.Compaction == nil {
		return responseOutputItem{}, fmt.Errorf("encode compaction output item: missing compaction payload")
	}
	item := responseOutputItem{ID: block.ItemID, Type: itemTypeCompaction, EncryptedContent: block.Compaction.EncryptedContent}
	if err := applyOutputItemProviderScopedFields(&item, block.ProviderScopedFields); err != nil {
		return responseOutputItem{}, err
	}
	return item, nil
}

func encodeAgentMessagePart(part canonical.AgentMessagePart) (map[string]any, error) {
	switch part.Type {
	case canonical.AgentMessagePartText:
		return map[string]any{"type": "input_text", "text": part.Text}, nil
	case canonical.AgentMessagePartImage:
		out := map[string]any{"type": "input_image"}
		if part.ImageURL != "" {
			out["image_url"] = part.ImageURL
		}
		if part.FileID != "" {
			out["file_id"] = part.FileID
		}
		if part.Detail != "" {
			out["detail"] = part.Detail
		}
		return out, nil
	case canonical.AgentMessagePartEncrypted:
		return map[string]any{"type": "encrypted_content", "encrypted_content": part.EncryptedContent}, nil
	default:
		return nil, fmt.Errorf("encode agent_message content: unsupported part type %q", part.Type)
	}
}

// DecodeToolDefinitions decodes tool definitions from wire format.
func DecodeToolDefinitions(raws []json.RawMessage) ([]canonical.Tool, error) {
	tools := make([]canonical.Tool, 0, len(raws))
	for _, raw := range raws {
		var obj map[string]json.RawMessage
		if err := sonic.Unmarshal(raw, &obj); err != nil {
			return nil, fmt.Errorf("decode tool definition: %w", err)
		}
		tool := canonical.Tool{}
		for key, value := range obj {
			switch key {
			case "type", "name", "description":
				var text string
				if err := sonic.Unmarshal(value, &text); err != nil {
					return nil, fmt.Errorf("decode tool definition %s: %w", key, err)
				}
				switch key {
				case "type":
					tool.Type = text
				case "name":
					tool.Name = text
				default:
					tool.Description = text
				}
			case "parameters":
				if string(value) == "null" {

					setToolConfig(&tool, key, nil)
					continue
				}
				if err := sonic.Unmarshal(value, &tool.Parameters); err != nil {
					return nil, fmt.Errorf("decode tool definition parameters: %w", err)
				}
			case "tools":
				var children []json.RawMessage
				if err := sonic.Unmarshal(value, &children); err != nil {
					return nil, fmt.Errorf("decode namespace tools: %w", err)
				}
				decoded, err := DecodeToolDefinitions(children)
				if err != nil {
					return nil, err
				}
				tool.Tools = decoded
			default:
				setToolConfig(&tool, key, jsonfacts.DecodeRawValue(value))
			}
		}
		tools = append(tools, tool)
	}
	return tools, nil
}

func setToolConfig(tool *canonical.Tool, key string, value any) {
	if tool.Config == nil {
		tool.Config = map[string]any{}
	}
	tool.Config[key] = value
}

// EncodeToolDefinition encodes tool definition into wire format.
func EncodeToolDefinition(tool canonical.Tool) map[string]any {
	out := make(map[string]any, len(tool.Config)+5)
	for key, value := range tool.Config {
		out[key] = value
	}
	out["type"] = tool.Type
	if tool.Name != "" {
		out["name"] = tool.Name
	}
	if tool.Description != "" || strings.EqualFold(tool.Type, "namespace") {
		out["description"] = tool.Description
	}
	if tool.Parameters != nil {
		out["parameters"] = tool.Parameters
	}
	if tool.Tools != nil {
		children := make([]any, 0, len(tool.Tools))
		for _, child := range tool.Tools {
			children = append(children, EncodeToolDefinition(child))
		}
		out["tools"] = children
	}
	return out
}

func inputItemType(probe map[string]json.RawMessage) string {
	itemType, _ := rawString(probe["type"])
	if itemType == "" {
		if _, ok := probe["role"]; ok {
			return "message"
		}
	}
	return itemType
}

func recordResponsesItemFieldFacts(req *canonical.Request, input json.RawMessage, inputKey string) {
	var items []map[string]json.RawMessage
	if sonic.Unmarshal(input, &items) != nil {
		return
	}
	for index, item := range items {
		itemType := inputItemType(item)
		for _, key := range itemScopedKeys(itemType) {
			name := itemScopedMappingName(key)
			value, ok := item[key]
			if !ok {
				continue
			}
			req.AddFieldAudit(canonical.FieldAuditEntry{
				Direction:      "request",
				SDKType:        req.InboundSDKType,
				RequestFormat:  req.InboundRequestFormat,
				EndpointType:   req.InboundEndpointType,
				Operation:      req.InboundOperation,
				WireLocation:   "json_body",
				WirePath:       fmt.Sprintf("$.%s[%d].%s", inputKey, index, key),
				WireName:       key,
				MappingName:    name,
				ProviderScoped: true,
				FieldClass:     canonical.FieldClassProviderScoped,
				Reason:         "provider_scoped",
				Extracted:      true,
				PresenceKind:   canonical.PresenceKindFromValue(jsonfacts.DecodeRawValue(value)),
			})
		}
	}
}
