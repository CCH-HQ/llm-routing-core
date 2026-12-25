// Package openairesponses provides openairesponses primitives.
package openairesponses

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/google/uuid"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/effortlevel"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

type Adapter struct{}

func NewAdapter() *Adapter      { return &Adapter{} }
func (a *Adapter) Name() string { return "openairesponses" }
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true, Streaming: true}
}

type responseRequest struct {
	Model                string              `json:"model"`
	Input                json.RawMessage     `json:"input"`
	Instructions         string              `json:"instructions,omitempty"`
	MaxOutputTokens      *int                `json:"max_output_tokens,omitempty"`
	Metadata             map[string]string   `json:"metadata,omitempty"`
	Conversation         json.RawMessage     `json:"conversation,omitempty"`
	PreviousResponseID   string              `json:"previous_response_id,omitempty"`
	PromptCacheKey       string              `json:"prompt_cache_key,omitempty"`
	PromptCacheRetention string              `json:"prompt_cache_retention,omitempty"`
	ServiceTier          string              `json:"service_tier,omitempty"`
	Store                *bool               `json:"store,omitempty"`
	Reasoning            *responseReasoning  `json:"reasoning,omitempty"`
	Stream               bool                `json:"stream,omitempty"`
	Temperature          *float64            `json:"temperature,omitempty"`
	TopP                 *float64            `json:"top_p,omitempty"`
	ToolChoice           any                 `json:"tool_choice,omitempty"`
	Tools                []responseTool      `json:"tools,omitempty"`
	Text                 *responseTextConfig `json:"text,omitempty"`
}

type responseReasoning struct {
	Effort  string `json:"effort,omitempty"`
	Summary string `json:"summary,omitempty"`
}

type responseTextConfig struct {
	Format json.RawMessage `json:"format,omitempty"`
}

type responseTool struct {
	Type               string         `json:"type"`
	Name               string         `json:"name,omitempty"`
	Description        string         `json:"description,omitempty"`
	Parameters         map[string]any `json:"parameters,omitempty"`
	SearchContextSize  string         `json:"search_context_size,omitempty"`
	SearchContentTypes []string       `json:"search_content_types,omitempty"`
	UserLocation       map[string]any `json:"user_location,omitempty"`
	Filters            map[string]any `json:"filters,omitempty"`

	Function *responseToolFunction `json:"function,omitempty"`
}

type responseToolFunction struct {
	Name        string         `json:"name"`
	Description string         `json:"description,omitempty"`
	Parameters  map[string]any `json:"parameters,omitempty"`
}

type responseMessageInput struct {
	ID      string          `json:"id,omitempty"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type responseToolOutputsInput struct {
	Type    string               `json:"type"`
	Outputs []responseToolOutput `json:"outputs"`
}

type responseToolOutput struct {
	CallID string `json:"call_id"`
	Output string `json:"output"`
}

type responseContentItem struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Refusal  string `json:"refusal,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	Detail   string `json:"detail,omitempty"`
	FileData string `json:"file_data,omitempty"`
	FileID   string `json:"file_id,omitempty"`
	Filename string `json:"filename,omitempty"`

	InputAudio *responseInputAudio `json:"input_audio,omitempty"`
}

type responseInputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type responseObject struct {
	ID     string `json:"id"`
	Object string `json:"object"`
	Model  string `json:"model"`
	Status string `json:"status"`

	PreviousResponseID string               `json:"previous_response_id,omitempty"`
	Output             []responseOutputItem `json:"output"`
	Usage              responseUsage        `json:"usage"`

	IncompleteDetails *struct {
		Reason string `json:"reason,omitempty"`
	} `json:"incomplete_details,omitempty"`
}

type responseUsage struct {
	InputTokens         int                          `json:"input_tokens"`
	OutputTokens        int                          `json:"output_tokens"`
	TotalTokens         int                          `json:"total_tokens"`
	InputTokensDetails  *responseInputTokensDetails  `json:"input_tokens_details,omitempty"`
	OutputTokensDetails *responseOutputTokensDetails `json:"output_tokens_details,omitempty"`
}

type responseInputTokensDetails struct {
	CachedTokens int `json:"cached_tokens"`
	ImageTokens  int `json:"image_tokens,omitempty"`
	AudioTokens  int `json:"audio_tokens,omitempty"`
}

type responseOutputTokensDetails struct {
	ReasoningTokens int `json:"reasoning_tokens"`
	AudioTokens     int `json:"audio_tokens,omitempty"`
}

type responseOutputItem struct {
	ID        string                   `json:"id"`
	Type      string                   `json:"type"`
	Role      string                   `json:"role,omitempty"`
	Status    string                   `json:"status,omitempty"`
	Content   []responseOutputContent  `json:"content,omitempty"`
	ToolCalls []responseOutputToolCall `json:"tool_calls,omitempty"`
	Result    string                   `json:"result,omitempty"`

	CallID    string            `json:"call_id,omitempty"`
	Name      string            `json:"name,omitempty"`
	Arguments toolCallArguments `json:"arguments,omitempty"`

	Summary               json.RawMessage `json:"summary,omitempty"`
	EncryptedContent      string          `json:"encrypted_content,omitempty"`
	EncryptedFunctionArgs json.RawMessage `json:"encrypted_function_args,omitempty"`

	Metadata                               json.RawMessage `json:"metadata,omitempty"`
	InternalChatMessageMetadataPassthrough json.RawMessage `json:"internal_chat_message_metadata_passthrough,omitempty"`
	Phase                                  json.RawMessage `json:"phase,omitempty"`

	Input     toolCallArguments `json:"input,omitempty"`
	Namespace string            `json:"namespace,omitempty"`

	Action        json.RawMessage `json:"action,omitempty"`
	OutputFormat  string          `json:"output_format,omitempty"`
	Background    string          `json:"background,omitempty"`
	Quality       string          `json:"quality,omitempty"`
	Size          string          `json:"size,omitempty"`
	RevisedPrompt string          `json:"revised_prompt,omitempty"`
}

type responseReasoningSummaryPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type responseReasoningItem struct {
	Type string `json:"type"`
	ID   string `json:"id,omitempty"`

	Summary          []responseReasoningSummaryPart `json:"summary"`
	Content          []responseOutputContent        `json:"content,omitempty"`
	EncryptedContent string                         `json:"encrypted_content,omitempty"`
}

type responseItemReferenceInput struct {
	Type string `json:"type"`
	ID   string `json:"id"`
}

type responseFunctionCallOutput struct {
	Type   string          `json:"type"` // "function_call_output" / "custom_tool_call_output"
	ID     string          `json:"id,omitempty"`
	CallID string          `json:"call_id,omitempty"`
	Output json.RawMessage `json:"output"`
}

type responseCustomToolCallInput struct {
	Type      string `json:"type"`
	ID        string `json:"id,omitempty"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
	Input     string `json:"input"`
}

type responseFunctionCallInput struct {
	Type      string `json:"type"`
	ID        string `json:"id,omitempty"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Namespace string `json:"namespace,omitempty"`
	Arguments string `json:"arguments"`
}

type responseOutputContent struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`

	Annotations []json.RawMessage `json:"annotations,omitempty"`
}

type responseOutputToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func (a *Adapter) DecodeRequest(body []byte, _ http.Header) (*canonical.Request, error) {
	var raw responseRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode openai responses request: %w", err)
	}
	var probe map[string]json.RawMessage
	_ = sonic.Unmarshal(body, &probe)

	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          "conversation.responses.create",
		InboundSDKType:       "openai",
		InboundRequestFormat: "OpenAI Responses",
		InboundEndpointType:  "conversation",
		InboundOperation:     "conversation.responses.create",
		Transport:            "http",
		ClientFormat:         canonical.FormatOpenAIResponses,
		Model:                raw.Model,
		Stream:               raw.Stream,
		Temperature:          raw.Temperature,
		TopP:                 raw.TopP,
		SystemPrompt:         raw.Instructions,
		Metadata:             raw.Metadata,
		ServiceTier:          raw.ServiceTier,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, body)
	if raw.MaxOutputTokens != nil {
		req.MaxTokens = *raw.MaxOutputTokens
	}

	if rawMax, ok := probe["max_completion_tokens"]; ok && raw.MaxOutputTokens == nil {
		var maxTokens *int
		if err := sonic.Unmarshal(rawMax, &maxTokens); err != nil {
			return nil, fmt.Errorf("decode openai responses max_completion_tokens: %w", err)
		}
		if maxTokens != nil {
			req.MaxTokens = *maxTokens
			req.MarkExtracted("generation.max_output_tokens", "$.max_completion_tokens")
		}
	}
	if raw.Reasoning != nil {
		req.Reasoning = &canonical.ReasoningConfig{
			Effort:  canonical.NormalizeEffort(raw.Reasoning.Effort),
			Summary: raw.Reasoning.Summary,
		}
	}
	if len(raw.Conversation) > 0 {
		req.Session.ConversationID = parseOpenAIResponsesConversationID(raw.Conversation)
	}
	if strings.TrimSpace(raw.PromptCacheKey) != "" || hasKey(probe, "prompt_cache_key") {
		req.Cache.PromptCacheKey = raw.PromptCacheKey
	}
	if strings.TrimSpace(raw.PreviousResponseID) != "" || hasKey(probe, "previous_response_id") {
		req.Session.PreviousResponseID = raw.PreviousResponseID
	}
	if strings.TrimSpace(raw.PromptCacheRetention) != "" || hasKey(probe, "prompt_cache_retention") {
		req.Cache.PromptCacheRetention = raw.PromptCacheRetention
	}
	if raw.Store != nil {
		store := *raw.Store
		req.Session.Store = &store
	}
	if raw.Instructions != "" || hasKey(probe, "instructions") {
		req.SystemInstruction = canonical.SystemInstruction{
			Blocks:         []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: raw.Instructions}},
			NativeCarrier:  "instructions",
			SourceLocation: "$.instructions",
		}
	}

	inputRaw, inputKey := raw.Input, "input"

	if rawMessages, ok := probe["messages"]; ok && len(raw.Input) == 0 {
		inputRaw, inputKey = rawMessages, "messages"
		req.MarkExtracted("conversation.messages", "$.messages")
	}
	messages, err := decodeInputItems(inputRaw)
	if err != nil {
		return nil, err
	}
	req.Messages = messages

	var rawTools []json.RawMessage
	if len(raw.Tools) > 0 {
		if err := sonic.Unmarshal(probe["tools"], &rawTools); err != nil {
			return nil, fmt.Errorf("decode openai responses tools: %w", err)
		}
	}
	for index, tool := range raw.Tools {
		if isOpenAIResponsesWebSearchTool(tool.Type) {
			req.Tools = append(req.Tools, canonical.Tool{
				Type:   "web_search_20250305",
				Name:   "web_search",
				Config: emptyMapAsNil(decodeOpenAIResponsesWebSearchTool(tool)),
			})
			continue
		}

		if isResponsesStructuredToolType(tool.Type) {
			if index >= len(rawTools) {
				return nil, fmt.Errorf("decode openai responses tools: tool %d missing from raw tools", index)
			}
			decoded, err := DecodeToolDefinitions([]json.RawMessage{rawTools[index]})
			if err != nil {
				return nil, err
			}
			req.Tools = append(req.Tools, decoded...)
			continue
		}
		if tool.Type != "function" {
			continue
		}
		fn := responseToolFunction{}
		if tool.Function != nil {
			fn = *tool.Function
		}
		req.Tools = append(req.Tools, canonical.Tool{
			Name:        firstString(tool.Name, fn.Name),
			Description: firstString(tool.Description, fn.Description),
			Parameters:  firstNonNilMap(tool.Parameters, fn.Parameters),
		})
	}

	if raw.ToolChoice != nil {
		switch v := raw.ToolChoice.(type) {
		case string:
			req.ToolChoice = &canonical.ToolChoice{Type: v}
		case map[string]any:
			choice := &canonical.ToolChoice{}
			if t, ok := v["type"].(string); ok {
				choice.Type = t
			}

			if name, ok := v["name"].(string); ok {
				choice.Name = name
			} else if fn, ok := v["function"].(map[string]any); ok {
				if name, ok := fn["name"].(string); ok {
					choice.Name = name
				}
			}
			if ns, ok := v["namespace"].(string); ok {
				choice.Namespace = ns
			}
			if choice.Type == "function" {
				choice.Type = "tool"
			}
			req.ToolChoice = choice
		}
	}

	if raw.Text != nil {
		req.ResponseFormat = protocol.ParseOpenAIResponseFormat(raw.Text.Format)
	}
	jsonfacts.MarkRequestMappings(req, probe, "$", []jsonfacts.RequestMapping{
		{Key: "model", Mapping: "request.model.name"},
		{Key: "input", Mapping: "conversation.messages"},
		{Key: "instructions", Mapping: "conversation.system_instruction"},
		{Key: "stream", Mapping: "stream.enabled"},
		{Key: "temperature", Mapping: "generation.temperature"},
		{Key: "top_p", Mapping: "generation.top_p"},
		{Key: "max_output_tokens", Mapping: "generation.max_output_tokens"},
		{Key: "metadata", Mapping: "request.metadata"},
		{Key: "tools", Mapping: "tool.definitions"},
		{Key: "tool_choice", Mapping: "tool.choice"},
		{Key: "text", Mapping: "response.format"},
		{Key: "prompt_cache_key", Mapping: "cache.prompt_cache_key"},
		{Key: "previous_response_id", Mapping: "session.previous_response_id"},
		{Key: "prompt_cache_retention", Mapping: "cache.prompt_cache_retention"},
		{Key: "service_tier", Mapping: "request.service_tier"},
		{Key: "store", Mapping: "session.store"},
	})
	if rawConversation, ok := probe["conversation"]; ok {
		markOpenAIResponsesConversationPresence(req, rawConversation)
	}
	if rawText, ok := probe["text"]; ok {
		var text map[string]json.RawMessage
		if sonic.Unmarshal(rawText, &text) == nil {
			jsonfacts.MarkRequestMappings(req, text, "$.text", []jsonfacts.RequestMapping{
				{Key: "format", Mapping: "response.format"},
			})
		}
	}
	if rawReasoning, ok := probe["reasoning"]; ok {
		var reasoning map[string]json.RawMessage
		if sonic.Unmarshal(rawReasoning, &reasoning) == nil {
			jsonfacts.MarkRequestMappings(req, reasoning, "$.reasoning", []jsonfacts.RequestMapping{
				{Key: "effort", Mapping: "reasoning.effort"},
				{Key: "summary", Mapping: "reasoning.summary"},
			})
		}
	}
	jsonfacts.AddProviderScopedFields(req, jsonfacts.ProviderScopedSpecsFromProbe(probe, openAIResponsesProviderScopedMappings()))
	jsonfacts.AddUnknownFields(req, jsonfacts.UnknownSpecsFromProbe(probe, func(key string) bool {

		return knownResponsesRequestKey(key) || (key == "messages" && len(raw.Input) == 0)
	}))
	recordResponsesItemFieldFacts(req, inputRaw, inputKey)
	req.ProjectSystemInstruction()

	return req, nil
}

func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if req != nil && (req.TokenCount != nil || req.Operation == canonical.OperationCountTokens) {
		return a.encodeCountTokensRequest(req)
	}
	raw := responseRequest{
		Model:        req.Model,
		Instructions: strings.TrimSpace(req.SystemPrompt),
		Metadata:     req.Metadata,
		Stream:       req.Stream,
		Store:        req.Session.Store,
		Temperature:  req.Temperature,
		TopP:         req.TopP,
	}
	if req.MaxTokens > 0 {
		raw.MaxOutputTokens = &req.MaxTokens
	}
	if req.Reasoning != nil {
		effort := encodeOpenAIResponsesEffort(req.Reasoning.Effort, req.ModelReasoningEfforts)
		req.AuditReasoningEffortResolved("reasoning.effort", canonical.NormalizeEffort(req.Reasoning.Effort), effort)
		summary := strings.TrimSpace(req.Reasoning.Summary)
		if effort != "" || summary != "" {
			raw.Reasoning = &responseReasoning{
				Effort:  effort,
				Summary: summary,
			}
		}
	}

	if strings.TrimSpace(req.Session.ConversationID) != "" {
		raw.Conversation = encodeOpenAIResponsesConversationID(strings.TrimSpace(req.Session.ConversationID))
	}
	if strings.TrimSpace(req.Cache.PromptCacheKey) != "" {
		raw.PromptCacheKey = strings.TrimSpace(req.Cache.PromptCacheKey)
	}
	if strings.TrimSpace(req.Session.PreviousResponseID) != "" {
		raw.PreviousResponseID = strings.TrimSpace(req.Session.PreviousResponseID)
	}
	if strings.TrimSpace(req.Cache.PromptCacheRetention) != "" {
		raw.PromptCacheRetention = strings.TrimSpace(req.Cache.PromptCacheRetention)
	}
	if strings.TrimSpace(req.ServiceTier) != "" {
		raw.ServiceTier = strings.TrimSpace(req.ServiceTier)
	}

	var inputItems []any
	var systemParts []string
	if req.SystemPrompt != "" {
		systemParts = append(systemParts, req.SystemPrompt)
	}

	for _, msg := range req.Messages {
		if msg.Role == canonical.RoleSystem || msg.Role == canonical.RoleSystemInstruction {

			if msg.Synthetic && msg.Role == canonical.RoleSystemInstruction && req.SystemPrompt != "" {
				continue
			}
			// Preserve system/developer messages that carry Responses item-level
			// provider-scoped metadata (e.g. Codex's internal_chat_message_metadata_passthrough
			// with content_item_kinds) as input[] developer message items instead of
			// hoisting them into top-level instructions and losing the metadata.
			if !hasItemProviderScopedFields("message", msg.Content) {
				systemParts = append(systemParts, collectText(msg.Content))
				continue
			}
		}

		topLevelItems := 0

		isAssistantRole := msg.Role == canonical.RoleAssistant || msg.Role == canonical.RoleModel

		var hasToolResult bool
		for _, block := range msg.Content {
			if block.Type == canonical.ContentTypeToolResult {
				hasToolResult = true
				break
			}
		}
		var runContent []responseContentItem
		runID := ""

		var runFields map[string]any
		emitted := false
		flushRun := func() error {
			if len(runContent) == 0 {
				return nil
			}
			encoded, err := encodeInputContent(runContent)
			if err != nil {
				return err
			}
			item, err := withItemProviderScopedFields("message", responseMessageInput{
				ID:      runID,
				Role:    encodeRole(msg.Role),
				Content: encoded,
			}, runFields)
			if err != nil {
				return err
			}
			inputItems = append(inputItems, item)
			runContent = nil
			runID = ""
			runFields = nil
			emitted = true
			return nil
		}

		enterRun := func(block canonical.ContentBlock) error {
			id := responsesWireItemID(block.ItemID, "msg_")
			if id != "" && runID != "" && id != runID {
				if err := flushRun(); err != nil {
					return err
				}
			}
			if id != "" && runID == "" {
				runID = id
			}
			if runFields == nil {
				runFields = block.ProviderScopedFields
			}
			return nil
		}
		for _, block := range msg.Content {
			switch block.Type {
			case canonical.ContentTypeText:

				textType := "input_text"
				if isAssistantRole {
					textType = "output_text"
				}
				if err := enterRun(block); err != nil {
					return nil, err
				}
				runContent = append(runContent, responseContentItem{Type: textType, Text: block.Text})
			case canonical.ContentTypeImage:
				if block.Image != nil {
					if err := enterRun(block); err != nil {
						return nil, err
					}
					imageURL, err := responsesInputImageURL(block.Image)
					if err != nil {
						return nil, err
					}
					runContent = append(runContent, responseContentItem{
						Type:     "input_image",
						ImageURL: imageURL,
						FileID:   block.Image.FileID,
						Detail:   block.Image.Detail,
					})
				}
			case canonical.ContentTypeDocument:
				if block.Document != nil && canonical.IsAudioMediaType(block.Document.MediaType) {
					if err := enterRun(block); err != nil {
						return nil, err
					}
					audio, err := responsesInputAudio(block.Document)
					if err != nil {
						return nil, err
					}
					runContent = append(runContent, audio)
					continue
				}
				if block.Document != nil {
					if err := enterRun(block); err != nil {
						return nil, err
					}
					runContent = append(runContent, responseContentItem{
						Type:     "input_file",
						FileData: responsesDocumentDataURL(block.Document),
						FileID:   block.Document.FileID,
						Filename: block.Document.Name,
					})
				}
			case canonical.ContentTypeToolCall:

				if block.ToolCall != nil {
					if err := flushRun(); err != nil {
						return nil, err
					}
					callID := block.ToolCall.ID
					if callID == "" {
						callID = "call_" + uuid.New().String()
					}
					var item any
					itemType := "function_call"
					if block.ToolCall.Freeform {

						itemType = "custom_tool_call"
						item = responseCustomToolCallInput{
							Type:      itemType,
							ID:        block.ItemID,
							CallID:    callID,
							Name:      block.ToolCall.Name,
							Namespace: block.ToolCall.Namespace,
							Input:     block.ToolCall.Input,
						}
					} else {
						item = responseFunctionCallInput{
							Type:      itemType,
							ID:        responsesWireItemID(block.ItemID, "fc_"),
							CallID:    callID,
							Name:      block.ToolCall.Name,
							Namespace: block.ToolCall.Namespace,
							Arguments: block.ToolCall.Arguments,
						}
					}
					item, err := withItemProviderScopedFields(itemType, item, block.ProviderScopedFields)
					if err != nil {
						return nil, err
					}
					inputItems = append(inputItems, item)
					emitted = true
				}
			case canonical.ContentTypeToolResult:

				if block.ToolResult != nil {
					if err := flushRun(); err != nil {
						return nil, err
					}
					outputRaw, err := encodeFunctionCallOutput(block.ToolResult)
					if err != nil {
						return nil, err
					}
					itemType := "function_call_output"
					if block.ToolResult.Freeform {
						itemType = "custom_tool_call_output"
					}
					callID := block.ToolResult.ToolCallID
					if strings.TrimSpace(callID) == "" {
						callID = ""
					}
					item, err := withItemProviderScopedFields(itemType, responseFunctionCallOutput{
						Type:   itemType,
						ID:     block.ItemID,
						CallID: callID,
						Output: json.RawMessage(outputRaw),
					}, block.ProviderScopedFields)
					if err != nil {
						return nil, err
					}
					inputItems = append(inputItems, item)
					emitted = true
				}
			case canonical.ContentTypeReasoning:

				if raw, ok := nativeReasoningItem(block); ok {
					if err := flushRun(); err != nil {
						return nil, err
					}
					inputItems = append(inputItems, raw)
					topLevelItems++
				} else if reasoningItem, ok := encodeResponsesReasoningInputItem(block); ok {
					if err := flushRun(); err != nil {
						return nil, err
					}
					item, err := withItemProviderScopedFields("reasoning", reasoningItem, block.ProviderScopedFields)
					if err != nil {
						return nil, err
					}
					inputItems = append(inputItems, item)
					topLevelItems++
				}
			case canonical.ContentTypeItemReference:

				if id := strings.TrimSpace(block.ItemID); id != "" {
					if err := flushRun(); err != nil {
						return nil, err
					}
					inputItems = append(inputItems, responseItemReferenceInput{Type: "item_reference", ID: id})
					topLevelItems++
				}
			case canonical.ContentTypeServerToolCall:

				if item, ok := nativeWebSearchCallItem(block); ok {
					if err := flushRun(); err != nil {
						return nil, err
					}
					inputItems = append(inputItems, item)
					topLevelItems++
				}
			case canonical.ContentTypeToolAddition, canonical.ContentTypeAgentMessage,
				canonical.ContentTypeCompaction, canonical.ContentTypeCompactionTrigger,
				canonical.ContentTypeConfigurationUpdate:

				item, err := encodeResponsesProviderItem(block)
				if err != nil {
					return nil, err
				}
				if err := flushRun(); err != nil {
					return nil, err
				}
				inputItems = append(inputItems, item)
				topLevelItems++
			}
		}
		if err := flushRun(); err != nil {
			return nil, err
		}

		if !emitted && topLevelItems == 0 && !hasToolResult {
			encoded, err := encodeInputContent(nil)
			if err != nil {
				return nil, err
			}
			inputItems = append(inputItems, responseMessageInput{
				ID:      responsesMessageItemID(msg.Content),
				Role:    encodeRole(msg.Role),
				Content: encoded,
			})
		}
	}

	if len(systemParts) > 0 {
		raw.Instructions = strings.Join(filterNonEmpty(systemParts), "\n\n")
	}

	var tools []any
	for _, tool := range req.Tools {
		switch canonical.HostedToolKind(tool) {
		case canonical.ServerToolWebSearch:
			tools = append(tools, encodeOpenAIResponsesWebSearchTool(tool))
			continue
		case canonical.ServerToolWebFetch:

			continue
		}
		if isResponsesStructuredToolType(tool.Type) {
			tools = append(tools, EncodeToolDefinition(tool))
			continue
		}
		tools = append(tools, responseTool{
			Type:        "function",
			Name:        tool.Name,
			Description: tool.Description,
			Parameters:  tool.Parameters,
		})
	}
	if req.Image != nil && !hasResponsesImageGenerationTool(req.Tools) {
		tools = append(tools, synthesizeResponsesImageGenerationTool(req, req.Image))
	}
	if req.ToolChoice != nil {
		switch req.ToolChoice.Type {
		case "tool":
			raw.ToolChoice = struct {
				Type      string `json:"type"`
				Name      string `json:"name"`
				Namespace string `json:"namespace,omitempty"`
			}{"function", req.ToolChoice.Name, req.ToolChoice.Namespace}
		case "any":

			raw.ToolChoice = "required"
		default:
			raw.ToolChoice = req.ToolChoice.Type
		}
	}
	if encoded := protocol.EncodeOpenAIResponsesTextFormat(req.ResponseFormat); encoded != nil {
		formatJSON, err := jsonfacts.Encode.Marshal(encoded)
		if err != nil {
			return nil, fmt.Errorf("encode openai responses text.format: %w", err)
		}
		raw.Text = &responseTextConfig{Format: formatJSON}
	}

	if len(inputItems) == 0 {
		emptyContent, err := encodeInputContent([]responseContentItem{{Type: "input_text", Text: ""}})
		if err != nil {
			return nil, err
		}
		inputItems = append(inputItems, responseMessageInput{
			Role:    "user",
			Content: emptyContent,
		})
	}

	data, err := jsonfacts.Encode.Marshal(inputItems)
	if err != nil {
		return nil, err
	}
	raw.Input = data

	data, err = jsonfacts.Encode.Marshal(raw)
	if err != nil {
		return nil, err
	}
	if len(tools) > 0 {
		encodedTools, err := jsonfacts.Encode.Marshal(tools)
		if err != nil {
			return nil, err
		}
		if data, err = sjson.SetRawBytes(data, "tools", encodedTools); err != nil {
			return nil, fmt.Errorf("encode openai responses request: %w", err)
		}
	}
	return applyOpenAIResponsesPresence(req, data)
}

func hasResponsesImageGenerationTool(tools []canonical.Tool) bool {
	for _, t := range tools {
		if t.Type == canonical.ImageGenerationToolType {
			return true
		}
	}
	return false
}

func addResponsesImageToolLossy(req *canonical.Request, name, reason string) {
	if req == nil {
		return
	}
	req.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:     "request",
		SDKType:       "openai",
		RequestFormat: "OpenAI Responses",
		EndpointType:  "responses",
		WireLocation:  "json_body",
		WirePath:      "$.tools[type=image_generation]." + name,
		WireName:      name,
		Kind:          "lossy",
		Reason:        reason,
	})
}

func synthesizeResponsesImageGenerationTool(req *canonical.Request, img *canonical.ImageRequest) map[string]any {
	tool := map[string]any{"type": canonical.ImageGenerationToolType}
	if img == nil {
		return tool
	}
	outFmt := strings.ToLower(strings.TrimSpace(img.OutputFormat))
	isGIF := outFmt == "gif"
	isSVG := outFmt == "svg"

	if sz := strings.TrimSpace(img.Size); sz != "" {
		tool["size"] = sz
	} else if w, h := canonical.ImageRequestDimensions(img); w > 0 && h > 0 {
		switch canonical.NearestAspectRatio(w, h, []string{"1:1", "3:2", "2:3"}) {
		case "3:2":
			tool["size"] = "1536x1024"
		case "2:3":
			tool["size"] = "1024x1536"
		default:
			tool["size"] = "1024x1024"
		}
	}
	if q := strings.TrimSpace(img.Quality); q != "" {
		tool["quality"] = q
	}
	if bg := strings.TrimSpace(img.Background); bg != "" {
		if strings.EqualFold(bg, "transparent") && (outFmt == "jpeg" || outFmt == "jpg" || outFmt == "gif") {
			addResponsesImageToolLossy(req, "background", "openai image_generation tool only supports background=transparent with png or webp output_format")
		} else {
			tool["background"] = bg
		}
	}
	if of := strings.TrimSpace(img.OutputFormat); of != "" {
		tool["output_format"] = of
	}
	if img.OutputCompression != nil {
		if isGIF || isSVG {
			addResponsesImageToolLossy(req, "output_compression", "openai image_generation tool does not support output_compression with output_format="+outFmt)
		} else {
			tool["output_compression"] = *img.OutputCompression
		}
	}
	if mod := strings.TrimSpace(img.Moderation); mod != "" {
		tool["moderation"] = mod
	}
	if inf := strings.TrimSpace(img.InputFidelity); inf != "" {
		tool["input_fidelity"] = inf
	}
	if c := strings.TrimSpace(img.Complexity); c != "" {
		tool["complexity"] = c
	}
	if img.PartialImages != nil {
		if isGIF || isSVG {
			addResponsesImageToolLossy(req, "partial_images", "openai image_generation tool does not support partial_images with output_format="+outFmt)
		} else {
			tool["partial_images"] = *img.PartialImages
		}
	}
	if isGIF {
		if img.FrameCount != nil {
			fc := *img.FrameCount
			if fc < 2 {
				fc = 2
				addResponsesImageToolLossy(req, "frame_count", "openai gif frame_count clamped to 2..16")
			} else if fc > 16 {
				fc = 16
				addResponsesImageToolLossy(req, "frame_count", "openai gif frame_count clamped to 2..16")
			}
			tool["frame_count"] = fc
		}
		if img.FrameDurationMs != nil {
			ms := *img.FrameDurationMs
			clamped := ms
			if clamped < 20 {
				clamped = 20
			} else if clamped > 2000 {
				clamped = 2000
			}
			rounded := ((clamped + 5) / 10) * 10
			if rounded < 20 {
				rounded = 20
			} else if rounded > 2000 {
				rounded = 2000
			}
			if rounded != ms {
				addResponsesImageToolLossy(req, "frame_duration_ms", "openai gif frame_duration_ms clamped to 20..2000 and rounded to 10ms increments")
			}
			tool["frame_duration_ms"] = rounded
		}
	} else {
		if img.FrameCount != nil {
			addResponsesImageToolLossy(req, "frame_count", "openai image_generation frame_count applies only when output_format=gif")
		}
		if img.FrameDurationMs != nil {
			addResponsesImageToolLossy(req, "frame_duration_ms", "openai image_generation frame_duration_ms applies only when output_format=gif")
		}
	}
	if isSVG {
		if m := strings.TrimSpace(img.SVGModel); m != "" {
			tool["svg"] = map[string]any{"model": m}
		}
	} else if strings.TrimSpace(img.SVGModel) != "" {
		addResponsesImageToolLossy(req, "svg", "openai image_generation svg.model applies only when output_format=svg")
	}
	if img.Mask != nil {
		if isGIF {
			addResponsesImageToolLossy(req, "input_image_mask", "openai image_generation tool does not support input_image_mask with output_format=gif")
		} else if len(img.Mask.Inline) > 0 {
			mimeType := strings.TrimSpace(img.Mask.MIMEType)
			if mimeType == "" {
				mimeType = "image/png"
			}
			tool["input_image_mask"] = map[string]any{
				"image_url": "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(img.Mask.Inline),
			}
		} else if src := strings.TrimSpace(img.Mask.SourcePath); src != "" {
			if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") || strings.HasPrefix(src, "data:") {
				tool["input_image_mask"] = map[string]any{"image_url": src}
			} else if !strings.Contains(src, "://") {
				tool["input_image_mask"] = map[string]any{"file_id": src}
			}
		}
	}
	return tool
}

func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp != nil && resp.Resource.OperationID == operationTokenCountCreate {
		return encodeOpenAIResponsesCountTokensResponse(resp)
	}
	raw := responseObject{
		ID:     resp.ID,
		Object: "response",
		Model:  resp.Model,
		Status: "completed",

		PreviousResponseID: strings.TrimSpace(resp.Session.PreviousResponseID),
	}

	if resp.StopReason == canonical.StopReasonMaxTokens {
		raw.Status = "incomplete"
		raw.IncompleteDetails = &struct {
			Reason string `json:"reason,omitempty"`
		}{Reason: "max_output_tokens"}
	}
	if raw.ID == "" {
		raw.ID = "resp_" + uuid.New().String()
	}
	raw.Usage.InputTokens = int(resp.Usage.InputTokens)
	raw.Usage.OutputTokens = int(resp.Usage.OutputTokens)
	raw.Usage.TotalTokens = totalResponseUsage(resp.Usage)

	raw.Usage.InputTokensDetails = &responseInputTokensDetails{CachedTokens: int(resp.Usage.CacheReadTokens)}
	raw.Usage.OutputTokensDetails = &responseOutputTokensDetails{ReasoningTokens: int(resp.Usage.ReasoningTokens)}

	StampCanonicalOutputItemIDs(resp, raw.ID)

	var message *responseOutputItem
	flushMessage := func() {
		if message != nil && len(message.Content) > 0 {
			raw.Output = append(raw.Output, *message)
		}
		message = nil
	}

	for _, choice := range resp.Choices {
		for _, block := range choice.Message.Content {
			switch block.Type {
			case canonical.ContentTypeText:
				if message == nil || (block.ItemID != "" && message.ID != block.ItemID) {
					flushMessage()
					message = &responseOutputItem{
						ID:     block.ItemID,
						Type:   "message",
						Role:   "assistant",
						Status: "completed",
					}
					if err := applyOutputItemProviderScopedFields(message, block.ProviderScopedFields); err != nil {
						return nil, err
					}
				}
				annotations, err := responsesAnnotationsForBlock(block)
				if err != nil {
					return nil, err
				}
				message.Content = append(message.Content, responseOutputContent{Type: "output_text", Text: block.Text, Annotations: annotations})
			case canonical.ContentTypeReasoning:
				item, ok := encodeResponsesReasoningOutputItem(block)
				if !ok {
					continue
				}
				if err := applyOutputItemProviderScopedFields(&item, block.ProviderScopedFields); err != nil {
					return nil, err
				}
				flushMessage()

				if n := len(raw.Output); n > 0 && block.ItemID != "" && raw.Output[n-1].Type == "reasoning" && raw.Output[n-1].ID == block.ItemID {
					if err := mergeResponsesReasoningOutputItem(&raw.Output[n-1], item); err != nil {
						return nil, err
					}
					continue
				}
				raw.Output = append(raw.Output, item)
			case canonical.ContentTypeImage:
				if block.Image != nil {
					flushMessage()
					item := responseOutputItem{
						ID:            block.ItemID,
						Type:          "image_generation_call",
						Status:        "completed",
						Result:        stripResponseImageDataURL(firstString(block.Image.Data, block.Image.URL)),
						OutputFormat:  firstString(block.Image.OutputFormat, canonical.ImageFormatOf(block.Image.MediaType)),
						Background:    block.Image.Background,
						Quality:       block.Image.Quality,
						Size:          block.Image.Size,
						RevisedPrompt: block.Image.RevisedPrompt,
					}
					if strings.TrimSpace(block.Image.Action) != "" {
						if encodedAction, err := json.Marshal(strings.TrimSpace(block.Image.Action)); err == nil {
							item.Action = encodedAction
						}
					}
					raw.Output = append(raw.Output, item)
				}
			case canonical.ContentTypeCompaction:
				item, err := compactionOutputItem(block)
				if err != nil {
					return nil, err
				}
				flushMessage()
				raw.Output = append(raw.Output, item)
			case canonical.ContentTypeServerToolCall:

				if block.ServerToolCall != nil {
					items, err := serverToolOutputItems(block.ServerToolCall)
					if err != nil {
						return nil, err
					}
					flushMessage()
					raw.Output = append(raw.Output, items...)
				}
			case canonical.ContentTypeToolCall:
				if block.ToolCall != nil {
					flushMessage()

					callID := block.ToolCall.ID
					if callID == "" {
						callID = deriveResponsesItemID("call", raw.ID, len(raw.Output))
					}
					item := responseOutputItem{
						ID:        block.ItemID,
						Type:      "function_call",
						Status:    "completed",
						CallID:    callID,
						Name:      block.ToolCall.Name,
						Namespace: block.ToolCall.Namespace,
						Arguments: toolCallArguments(block.ToolCall.Arguments),
					}
					if block.ToolCall.Freeform {

						item.Type = "custom_tool_call"
						item.Arguments = ""
						item.Input = toolCallArguments(block.ToolCall.Input)
					}
					if err := applyOutputItemProviderScopedFields(&item, block.ProviderScopedFields); err != nil {
						return nil, err
					}
					raw.Output = append(raw.Output, item)
				}
			}
		}

		flushMessage()
	}

	for i := range raw.Output {
		if raw.Output[i].ID == "" {
			raw.Output[i].ID = deriveResponsesItemID(responsesOutputItemIDPrefix(raw.Output[i].Type), raw.ID, i)
		}
	}

	if raw.Status == "incomplete" && len(raw.Output) > 0 {
		raw.Output[len(raw.Output)-1].Status = "incomplete"
	}

	return sonic.Marshal(raw)
}

func (a *Adapter) DecodeResponse(body []byte, _ http.Header) (*canonical.Response, error) {
	var raw responseObject
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("decode openai responses response: %w", err)
	}
	usage, err := canonicalUsageFromResponseBody(body)
	if err != nil {
		return nil, fmt.Errorf("decode openai responses usage: %w", err)
	}

	resp := &canonical.Response{
		ID:                 raw.ID,
		Model:              raw.Model,
		FinalModel:         raw.Model,
		ProviderResponseID: raw.ID,
		Usage:              usage,
	}

	if prev := strings.TrimSpace(raw.PreviousResponseID); prev != "" {
		resp.Session.PreviousResponseID = prev
		resp.MarkExtracted("session.previous_response_id", "$.previous_response_id")
	}
	resp.MarkExtracted("provider.response.id", "$.id")
	resp.MarkExtracted("response.model.name", "$.model")
	resp.MarkExtracted("usage.input_tokens", "$.usage.input_tokens")
	resp.MarkExtracted("usage.output_tokens", "$.usage.output_tokens")
	resp.MarkExtracted("usage.total_tokens", "$.usage.total_tokens")
	resp.MarkExtracted("usage.cache_tokens", "$.usage.input_tokens_details.cached_tokens")
	resp.MarkExtracted("usage.reasoning_tokens", "$.usage.output_tokens_details.reasoning_tokens")

	message := canonical.Message{Role: canonical.RoleAssistant}
	for _, item := range raw.Output {

		itemStart := len(message.Content)
		switch item.Type {
		case "message", "":
			for _, content := range item.Content {
				if content.Type == "output_text" {
					citations, err := canonicalCitationsFromResponses(content.Annotations)
					if err != nil {
						return nil, err
					}
					message.Content = append(message.Content, canonical.ContentBlock{
						Type:      canonical.ContentTypeText,
						ItemID:    item.ID,
						Text:      content.Text,
						Citations: citations,
					})
				}
			}
		case "reasoning":

			var summary []responseReasoningSummaryPart
			if len(item.Summary) > 0 {
				_ = sonic.Unmarshal(item.Summary, &summary)
			}
			block, ok := buildResponsesReasoningBlock(item.ID, summary, item.Content, item.EncryptedContent)
			if !ok {
				continue
			}
			message.Content = append(message.Content, block)
			resp.MarkExtracted("reasoning.item", "$.output[].summary")
		case "image_generation_call":
			if strings.TrimSpace(item.Result) != "" {
				action := ""
				if len(item.Action) > 0 {
					var s string
					if err := sonic.Unmarshal(item.Action, &s); err == nil {
						action = s
					}
				}
				message.Content = append(message.Content, canonical.ContentBlock{
					Type:   canonical.ContentTypeImage,
					ItemID: item.ID,
					Image: &canonical.ImageContent{
						Data:          item.Result,
						MediaType:     canonical.ImageMediaType(item.OutputFormat, item.Result),
						OutputFormat:  item.OutputFormat,
						Background:    item.Background,
						Quality:       item.Quality,
						Size:          item.Size,
						RevisedPrompt: item.RevisedPrompt,
						Action:        action,
					},
				})
			}
		case itemTypeCompaction, itemTypeCompactionSummary, itemTypeContextCompaction:
			message.Content = append(message.Content, compactionOutputBlock(item))
			resp.MarkExtracted("conversation.compaction", "$.output[].encrypted_content")
		case "function_call":

			message.Content = append(message.Content, canonical.ContentBlock{
				Type:   canonical.ContentTypeToolCall,
				ItemID: item.ID,
				ToolCall: &canonical.ToolCall{
					ID:        item.CallID,
					Name:      item.Name,
					Namespace: item.Namespace,
					Arguments: string(item.Arguments),
				},
			})
		case "custom_tool_call":

			message.Content = append(message.Content, canonical.ContentBlock{
				Type:     canonical.ContentTypeToolCall,
				ItemID:   item.ID,
				ToolCall: canonical.NewFreeformToolCall(item.CallID, item.Name, item.Namespace, string(item.Input)),
			})
		case "tool_calls":

			for _, toolCall := range item.ToolCalls {
				message.Content = append(message.Content, canonical.ContentBlock{
					Type:   canonical.ContentTypeToolCall,
					ItemID: item.ID,
					ToolCall: &canonical.ToolCall{
						ID:        toolCall.ID,
						Name:      toolCall.Function.Name,
						Arguments: toolCall.Function.Arguments,
					},
				})
			}
		}
		if fields := outputItemProviderScopedFields(item); fields != nil {
			for i := itemStart; i < len(message.Content); i++ {
				message.Content[i].ProviderScopedFields = fields
			}
		}
	}
	if len(message.Content) > 0 {
		resp.Choices = []canonical.Choice{{Index: 0, Message: message}}
	}

	resp.StopReason = inferResponsesStopReason(raw)

	return resp, nil
}

func inferResponsesStopReason(raw responseObject) canonical.StopReason {
	incompleteReason := ""
	if raw.IncompleteDetails != nil {
		incompleteReason = raw.IncompleteDetails.Reason
	}
	outputTypes := make([]string, 0, len(raw.Output))
	for _, item := range raw.Output {
		outputTypes = append(outputTypes, item.Type)
	}
	return responsesStopReason(raw.Status, incompleteReason, outputTypes)
}

func responsesStopReason(status, incompleteReason string, outputTypes []string) canonical.StopReason {
	if status == "incomplete" {
		if incompleteReason == "max_output_tokens" {
			return canonical.StopReasonMaxTokens
		}
		return canonical.StopReasonEnd
	}
	for _, typ := range outputTypes {
		if responsesClientToolCallItem(typ) {
			return canonical.StopReasonToolUse
		}
	}
	return canonical.StopReasonEnd
}

func responsesClientToolCallItem(itemType string) bool {
	switch itemType {
	case "function_call", "custom_tool_call", "tool_calls":
		return true
	default:
		return false
	}
}

func (a *Adapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	if isResponsesDoneSentinel(data) {
		return nil, nil
	}
	rawType, probe, err := parseResponsesStreamFrame(eventType, data)
	if err != nil {
		return nil, err
	}
	return a.decodeStreamEvent(rawType, data, probe)
}

func isResponsesDoneSentinel(data []byte) bool {
	return string(bytes.TrimSpace(data)) == "[DONE]"
}

func parseResponsesStreamFrame(eventType string, data []byte) (string, map[string]json.RawMessage, error) {
	var probe map[string]json.RawMessage
	if err := sonic.Unmarshal(data, &probe); err != nil {
		return "", nil, fmt.Errorf("decode responses stream event: %w", err)
	}

	rawType := eventType
	if rawType == "" {
		rawType, _ = rawString(probe["type"])
	}
	return rawType, probe, nil
}

func (a *Adapter) decodeStreamEvent(
	rawType string,
	data []byte,
	probe map[string]json.RawMessage,
) ([]*canonical.StreamEvent, error) {
	evt := &canonical.StreamEvent{
		RawEventType: rawType,
		RawData:      data,
	}
	populateResponsesStreamMetadata(evt, probe)

	switch rawType {
	case "response.created", "response.in_progress":
		evt.Type = canonical.StreamEventStart
		return []*canonical.StreamEvent{evt}, nil

	case "response.output_item.added":
		evt.Type = canonical.StreamEventStart
		if toolCall := parseResponsesToolCallFromProbe(probe["item"]); toolCall != nil {
			evt.Delta = &canonical.StreamDelta{ToolCall: toolCall}
		}
		if evt.ItemID == "" {
			evt.ItemID = responsesProbeItemID(probe["item"])
		}
		return []*canonical.StreamEvent{evt}, nil

	case "response.output_item.done":

		evt.Type = canonical.StreamEventPing
		applyResponsesOutputItemDone(evt, probe["item"])
		return []*canonical.StreamEvent{evt}, nil

	case "response.output_text.delta", "response.refusal.delta", "response.audio.transcript.delta":
		evt.Type = canonical.StreamEventDelta
		evt.Delta = &canonical.StreamDelta{Text: rawStringValue(probe["delta"])}
		evt.ContentDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: rawStringValue(probe["delta"])}}
		evt.MarkExtracted("stream.event", "$.type")
		evt.MarkExtracted("content.text", "$.delta")
		return []*canonical.StreamEvent{evt}, nil

	case "response.reasoning.delta", "response.reasoning_text.delta", "response.reasoning_summary_text.delta":
		evt.Type = canonical.StreamEventDelta
		text := firstContent(rawStringValue(probe["delta"]), rawStringValue(probe["text"]))
		evt.ReasoningDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: text}}
		evt.SubEvents = append(evt.SubEvents, canonical.StreamSubEvent{Type: "reasoning_delta", Index: evt.Index})
		evt.MarkExtracted("stream.event", "$.type")
		evt.MarkExtracted("reasoning.delta", "$.delta")
		return []*canonical.StreamEvent{evt}, nil

	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta", "response.mcp_call_arguments.delta":
		evt.Type = canonical.StreamEventDelta
		evt.Delta = &canonical.StreamDelta{
			ToolCall: &canonical.ToolCallDelta{
				ID:        firstString(rawStringValue(probe["call_id"]), rawStringValue(probe["item_id"])),
				Name:      firstString(rawStringValue(probe["name"]), responsesToolName(rawType)),
				Arguments: firstContent(rawStringValue(probe["delta"]), rawStringValue(probe["arguments_delta"])),
				Freeform:  rawType == "response.custom_tool_call_input.delta",
			},
		}
		evt.ToolCallDelta = []canonical.ToolCallDelta{*evt.Delta.ToolCall}
		evt.MarkExtracted("stream.event", "$.type")
		evt.MarkExtracted("tool.call.delta", "$.delta")
		return []*canonical.StreamEvent{evt}, nil

	case "response.code_interpreter_call_code.delta":
		return responsesTextStreamEvent(evt, rawStringValue(probe["delta"]), "$.delta"), nil

	case "response.audio.delta":
		return responsesBinaryDataURLStreamEvent(evt, responsesDataURL("audio/octet-stream", rawStringValue(probe["delta"])), "$.delta"), nil

	case "response.image_generation_call.partial_image":
		b64 := rawStringValue(probe["partial_image_b64"])
		mt := canonical.ImageMediaType(rawStringValue(probe["output_format"]), b64)
		return responsesBinaryDataURLStreamEvent(evt, responsesDataURL(mt, b64), "$.partial_image_b64"), nil

	case "response.output_text.done", "response.refusal.done", "response.audio.transcript.done":
		text := firstContent(
			rawStringValue(probe["text"]),
			rawStringValue(probe["refusal"]),
			rawStringValue(probe["transcript"]),
		)
		return responsesTextStreamEvent(evt, text, responsesCompletedTextPath(rawType)), nil

	case "response.reasoning_text.done", "response.reasoning_summary_text.done":
		evt.Type = canonical.StreamEventDelta
		text := rawStringValue(probe["text"])
		evt.ReasoningDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: text}}
		evt.SubEvents = append(evt.SubEvents, canonical.StreamSubEvent{Type: "reasoning_delta", Index: evt.Index})
		evt.MarkExtracted("stream.event", "$.type")
		evt.MarkExtracted("reasoning.delta", "$.text")
		return []*canonical.StreamEvent{evt}, nil

	case "response.function_call_arguments.done", "response.custom_tool_call_input.done", "response.mcp_call_arguments.done":
		rawArguments, err := decodeToolArguments(probe["arguments"])
		if err != nil {
			return nil, fmt.Errorf("decode %s arguments: %w", rawType, err)
		}
		rawInput, err := decodeToolArguments(probe["input"])
		if err != nil {
			return nil, fmt.Errorf("decode %s input: %w", rawType, err)
		}
		arguments := firstContent(rawArguments, rawInput)
		toolCall := &canonical.ToolCallDelta{
			ID:        firstString(rawStringValue(probe["call_id"]), rawStringValue(probe["item_id"])),
			Name:      firstString(rawStringValue(probe["name"]), responsesToolName(rawType)),
			Arguments: arguments,

			Complete: true,
			Freeform: rawType == "response.custom_tool_call_input.done",
		}
		evt.Type = canonical.StreamEventDelta
		evt.Delta = &canonical.StreamDelta{ToolCall: toolCall}
		evt.ToolCallDelta = []canonical.ToolCallDelta{*toolCall}
		evt.MarkExtracted("stream.event", "$.type")
		evt.MarkExtracted("tool.call.delta", responsesCompletedToolPath(rawType))
		return []*canonical.StreamEvent{evt}, nil

	case "response.code_interpreter_call_code.done":
		return responsesTextStreamEvent(evt, rawStringValue(probe["code"]), "$.code"), nil

	case "response.completed":
		evt.Type = canonical.StreamEventDone
		stopReason, err := terminalResponseStopReason(probe)
		if err != nil {
			return nil, err
		}
		evt.Delta = &canonical.StreamDelta{StopReason: stopReason}
		evt.FinishReason = string(evt.Delta.StopReason)
		if usage := parseResponsesUsageFromResponse(probe["response"]); usage != nil {
			evt.Usage = usage
		}
		evt.MarkExtracted("stream.event", "$.type")
		evt.MarkExtracted("usage.input_tokens", "$.response.usage.input_tokens")
		return []*canonical.StreamEvent{evt}, nil

	case "response.incomplete":

		evt.Type = canonical.StreamEventDone
		evt.Delta = &canonical.StreamDelta{StopReason: incompleteResponseStopReason(probe["response"])}
		evt.FinishReason = string(evt.Delta.StopReason)
		if usage := parseResponsesUsageFromResponse(probe["response"]); usage != nil {
			evt.Usage = usage
		}
		evt.MarkExtracted("stream.event", "$.type")
		evt.MarkExtracted("usage.input_tokens", "$.response.usage.input_tokens")
		return []*canonical.StreamEvent{evt}, nil

	case "response.failed", "error":
		evt.Type = canonical.StreamEventError
		evt.Error = parseResponsesStreamError(probe)
		return []*canonical.StreamEvent{evt}, nil

	case "response.output_text.annotation.added":

		evt.Type = canonical.StreamEventPing
		if annotation := probe["annotation"]; len(annotation) > 0 {
			citation, err := canonicalCitationFromResponses(annotation)
			if err != nil {
				return nil, err
			}
			evt.Citations = []canonical.Citation{citation}
		}
		return []*canonical.StreamEvent{evt}, nil

	default:
		evt.Type = canonical.StreamEventPing
		return []*canonical.StreamEvent{evt}, nil
	}
}

type responsesStreamContentKey struct {
	family       string
	itemID       string
	outputIndex  int
	contentIndex int
	summaryIndex int
}

type responsesStreamDecoder struct {
	adapter    *Adapter
	seenDeltas map[responsesStreamContentKey]struct{}
	tools      map[string]canonical.ToolCallDelta

	sawClientToolCall bool

	contentItems map[string]bool

	contentOutputs map[int]string

	contentCalls map[string]bool

	anyContent bool
}

func (a *Adapter) NewStreamDecoder() protocol.StreamEventDecoder {
	return &responsesStreamDecoder{
		adapter:        a,
		seenDeltas:     make(map[responsesStreamContentKey]struct{}),
		tools:          make(map[string]canonical.ToolCallDelta),
		contentItems:   make(map[string]bool),
		contentOutputs: make(map[int]string),
		contentCalls:   make(map[string]bool),
	}
}

const (
	responsesContentReasoning = "reasoning"
	responsesContentMessage   = "message"
	responsesContentTool      = "tool"
)

func responsesItemContentKind(itemType string) string {
	switch itemType {
	case "reasoning":
		return responsesContentReasoning
	case "message":
		return responsesContentMessage
	case "function_call", "custom_tool_call":
		return responsesContentTool
	default:
		return ""
	}
}

func responsesEventsContentKind(events []*canonical.StreamEvent) string {
	for _, evt := range events {
		if evt == nil {
			continue
		}
		for _, block := range evt.ReasoningDelta {
			if block.Text != "" {
				return responsesContentReasoning
			}
		}
		if evt.Delta != nil && evt.Delta.ToolCall != nil && evt.Delta.ToolCall.Arguments != "" {
			return responsesContentTool
		}
		if evt.Delta != nil && evt.Delta.Text != "" {
			return responsesContentMessage
		}
	}
	return ""
}

func (d *responsesStreamDecoder) rememberContent(probe map[string]json.RawMessage, events []*canonical.StreamEvent) {
	if raw, ok := probe["output_index"]; ok && len(raw) > 0 {
		if kind := responsesEventsContentKind(events); kind != "" {
			d.contentOutputs[rawIntValue(raw)] = kind
		}
	}
	for _, evt := range events {
		if evt == nil || evt.Delta == nil || evt.Delta.ToolCall == nil {
			continue
		}
		if tc := evt.Delta.ToolCall; tc.ID != "" && tc.Arguments != "" {
			d.contentCalls[tc.ID] = true
		}
	}
}

func (d *responsesStreamDecoder) itemHasContent(item responsesFinalItem, outputIndex int) bool {
	if item.ID != "" && d.contentItems[item.ID] {
		return true
	}
	kind := responsesItemContentKind(item.Type)
	if kind == "" {
		return false
	}
	if outputIndex >= 0 && d.contentOutputs[outputIndex] == kind {
		return true
	}
	return kind == responsesContentTool && item.CallID != "" && d.contentCalls[item.CallID]
}

type responsesFinalItem struct {
	ID        string                         `json:"id"`
	Type      string                         `json:"type"`
	CallID    string                         `json:"call_id"`
	Name      string                         `json:"name"`
	Arguments toolCallArguments              `json:"arguments"`
	Input     toolCallArguments              `json:"input"`
	Content   []responsesFinalItemContent    `json:"content"`
	Summary   []responseReasoningSummaryPart `json:"summary"`
}

type responsesFinalItemContent struct {
	Type    string `json:"type"`
	Text    string `json:"text"`
	Refusal string `json:"refusal"`
}

func (d *responsesStreamDecoder) contentFromFinalItem(rawItem json.RawMessage, outputIndex int, rawType string, data []byte, events []*canonical.StreamEvent) ([]*canonical.StreamEvent, error) {
	if len(rawItem) == 0 {
		return nil, nil
	}
	var item responsesFinalItem
	if err := sonic.Unmarshal(rawItem, &item); err != nil {
		return nil, fmt.Errorf("decode responses output_item.done item: %w", err)
	}
	if item.ID == "" || d.itemHasContent(item, outputIndex) {
		return nil, nil
	}
	return d.synthesizeItemContent(item, rawType, data, events), nil
}

func (d *responsesStreamDecoder) contentFromCompletedOutput(rawResponse json.RawMessage, rawType string, data []byte, events []*canonical.StreamEvent) ([]*canonical.StreamEvent, error) {
	if len(rawResponse) == 0 {
		return nil, nil
	}
	var response struct {
		Output []responsesFinalItem `json:"output"`
	}
	if err := sonic.Unmarshal(rawResponse, &response); err != nil {
		return nil, fmt.Errorf("decode responses response.completed output: %w", err)
	}
	var out []*canonical.StreamEvent
	for i, item := range response.Output {
		if d.itemHasContent(item, i) {
			continue
		}
		if item.ID == "" && d.anyContent {
			continue
		}
		out = append(out, d.synthesizeItemContent(item, rawType, data, events)...)
	}
	return out, nil
}

func (d *responsesStreamDecoder) synthesizeItemContent(item responsesFinalItem, rawType string, data []byte, events []*canonical.StreamEvent) []*canonical.StreamEvent {
	newEvent := func() *canonical.StreamEvent {
		e := &canonical.StreamEvent{
			RawEventType: rawType,
			RawData:      data,
			Type:         canonical.StreamEventDelta,
			ItemID:       item.ID,
		}
		if len(events) > 0 && events[0] != nil {
			e.ResponseID = events[0].ResponseID
			e.ProviderResponseID = events[0].ProviderResponseID
			e.Model = events[0].Model
		}
		return e
	}
	var out []*canonical.StreamEvent
	switch item.Type {
	case "message", "":
		var text strings.Builder
		for _, part := range item.Content {
			text.WriteString(part.Text)
			text.WriteString(part.Refusal)
		}
		if text.Len() > 0 {
			e := newEvent()
			e.Delta = &canonical.StreamDelta{Text: text.String()}
			e.ContentDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: text.String()}}
			e.MarkExtracted("content.text", "$.item.content")
			out = append(out, e)
		}
	case "reasoning":
		content := make([]responseOutputContent, 0, len(item.Content))
		for _, part := range item.Content {
			content = append(content, responseOutputContent{Type: part.Type, Text: part.Text})
		}
		block, ok := buildResponsesReasoningBlock(item.ID, item.Summary, content, "")
		if ok && block.Text != "" {
			e := newEvent()
			e.ReasoningDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeReasoning, Text: block.Text}}
			e.SubEvents = append(e.SubEvents, canonical.StreamSubEvent{Type: "reasoning_delta"})
			e.MarkExtracted("reasoning.delta", "$.item")
			out = append(out, e)
		}
	case "function_call", "custom_tool_call":
		args := firstContent(string(item.Arguments), string(item.Input))
		if item.Name != "" {
			tc := canonical.ToolCallDelta{ID: firstString(item.CallID, item.ID), Name: item.Name, Arguments: args, Complete: true, Freeform: item.Type == "custom_tool_call"}
			e := newEvent()
			e.Delta = &canonical.StreamDelta{ToolCall: &tc}
			e.ToolCallDelta = []canonical.ToolCallDelta{tc}
			e.MarkExtracted("tool.call.delta", "$.item")
			out = append(out, e)
			d.sawClientToolCall = true
		}
	}
	if len(out) > 0 && item.ID != "" {
		d.contentItems[item.ID] = true
	}
	return out
}

func (d *responsesStreamDecoder) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	if isResponsesDoneSentinel(data) {
		return nil, nil
	}
	rawType, probe, err := parseResponsesStreamFrame(eventType, data)
	if err != nil {
		return nil, err
	}
	events, err := d.adapter.decodeStreamEvent(rawType, data, probe)
	if err != nil {
		return nil, err
	}

	switch rawType {
	case "response.output_item.added":
		d.rememberTool(probe, events)
	case "response.output_item.done":

		outputIndex := -1
		if raw, ok := probe["output_index"]; ok && len(raw) > 0 {
			outputIndex = rawIntValue(raw)
		}
		synthesized, err := d.contentFromFinalItem(probe["item"], outputIndex, rawType, data, events)
		if err != nil {
			return nil, err
		}
		events = append(synthesized, events...)
	case "response.completed":

		synthesized, err := d.contentFromCompletedOutput(probe["response"], rawType, data, events)
		if err != nil {
			return nil, err
		}
		events = append(synthesized, events...)
	}
	d.enrichTool(probe, events)
	d.rememberContent(probe, events)
	if itemID := rawStringValue(probe["item_id"]); itemID != "" && responsesEventsContainContent(events) {
		d.contentItems[itemID] = true
	}
	if responsesEventsContainContent(events) {
		d.anyContent = true
	}

	canonical.MarkRawFrameSiblings(events)
	if rawType == "response.completed" && d.sawClientToolCall {

		for _, evt := range events {
			if evt != nil && evt.Type == canonical.StreamEventDone && evt.Delta != nil && evt.Delta.StopReason == canonical.StopReasonEnd {
				evt.Delta.StopReason = canonical.StopReasonToolUse
				evt.FinishReason = string(canonical.StopReasonToolUse)
			}
		}
	}

	key, isDelta, isSnapshot := responsesStreamSnapshotKey(rawType, probe)
	if key.family == "" {
		return events, nil
	}
	if isSnapshot {
		if _, seen := d.seenDeltas[key]; seen {
			neutralizeResponsesSnapshot(events)
		}
		return events, nil
	}
	if isDelta && responsesEventsContainContent(events) {
		d.seenDeltas[key] = struct{}{}
	}
	return events, nil
}

func (d *responsesStreamDecoder) rememberTool(
	probe map[string]json.RawMessage,
	events []*canonical.StreamEvent,
) {
	if d == nil || len(probe["item"]) == 0 {
		return
	}
	var item map[string]json.RawMessage
	if sonic.Unmarshal(probe["item"], &item) != nil {
		return
	}
	if responsesClientToolCallItem(rawStringValue(item["type"])) {
		d.sawClientToolCall = true
	}
	itemID := rawStringValue(item["id"])
	if itemID == "" {
		return
	}
	for _, evt := range events {
		if evt == nil || evt.Delta == nil || evt.Delta.ToolCall == nil {
			continue
		}
		d.tools[itemID] = *evt.Delta.ToolCall
		return
	}
}

func (d *responsesStreamDecoder) enrichTool(
	probe map[string]json.RawMessage,
	events []*canonical.StreamEvent,
) {
	if d == nil {
		return
	}
	itemID := rawStringValue(probe["item_id"])
	tool, ok := d.tools[itemID]
	if !ok {
		return
	}
	for _, evt := range events {
		if evt == nil || evt.Delta == nil || evt.Delta.ToolCall == nil {
			continue
		}
		if tool.ID != "" {
			evt.Delta.ToolCall.ID = tool.ID
		}
		if tool.Name != "" {
			evt.Delta.ToolCall.Name = tool.Name
		}
		if len(evt.ToolCallDelta) > 0 {
			evt.ToolCallDelta[0] = *evt.Delta.ToolCall
		}
	}
}

func responsesStreamSnapshotKey(
	eventType string,
	probe map[string]json.RawMessage,
) (responsesStreamContentKey, bool, bool) {
	key := responsesStreamContentKey{
		itemID:       rawStringValue(probe["item_id"]),
		outputIndex:  rawIntValue(probe["output_index"]),
		contentIndex: rawIntValue(probe["content_index"]),
		summaryIndex: rawIntValue(probe["summary_index"]),
	}
	switch eventType {
	case "response.output_text.delta":
		key.family = "output_text"
		return key, true, false
	case "response.output_text.done":
		key.family = "output_text"
		return key, false, true
	case "response.refusal.delta":
		key.family = "refusal"
		return key, true, false
	case "response.refusal.done":
		key.family = "refusal"
		return key, false, true
	case "response.reasoning_text.delta", "response.reasoning.delta":
		key.family = "reasoning_text"
		return key, true, false
	case "response.reasoning_text.done":
		key.family = "reasoning_text"
		return key, false, true
	case "response.reasoning_summary_text.delta":
		key.family = "reasoning_summary"
		return key, true, false
	case "response.reasoning_summary_text.done":
		key.family = "reasoning_summary"
		return key, false, true
	case "response.audio.transcript.delta":
		key.family = "audio_transcript"
		return key, true, false
	case "response.audio.transcript.done":
		key.family = "audio_transcript"
		return key, false, true
	case "response.function_call_arguments.delta":
		key.family = "function_arguments"
		return key, true, false
	case "response.function_call_arguments.done":
		key.family = "function_arguments"
		return key, false, true
	case "response.custom_tool_call_input.delta":
		key.family = "custom_tool_input"
		return key, true, false
	case "response.custom_tool_call_input.done":
		key.family = "custom_tool_input"
		return key, false, true
	case "response.code_interpreter_call_code.delta":
		key.family = "code_interpreter_code"
		return key, true, false
	case "response.code_interpreter_call_code.done":
		key.family = "code_interpreter_code"
		return key, false, true
	case "response.mcp_call_arguments.delta":
		key.family = "mcp_arguments"
		return key, true, false
	case "response.mcp_call_arguments.done":
		key.family = "mcp_arguments"
		return key, false, true
	default:
		return responsesStreamContentKey{}, false, false
	}
}

func responsesEventsContainContent(events []*canonical.StreamEvent) bool {
	for _, evt := range events {
		if evt == nil {
			continue
		}
		if evt.Delta != nil && (evt.Delta.Text != "" ||
			(evt.Delta.ToolCall != nil && evt.Delta.ToolCall.Arguments != "")) {
			return true
		}
		for _, block := range evt.ReasoningDelta {
			if block.Text != "" {
				return true
			}
		}
		for _, block := range evt.ContentDelta {
			if block.Text != "" || (block.Image != nil && (block.Image.Data != "" || block.Image.URL != "")) {
				return true
			}
		}
		for _, tool := range evt.ToolCallDelta {
			if tool.Arguments != "" {
				return true
			}
		}
	}
	return false
}

func neutralizeResponsesSnapshot(events []*canonical.StreamEvent) {
	for _, evt := range events {
		if evt == nil {
			continue
		}
		evt.Type = canonical.StreamEventPing
		evt.Delta = nil
		evt.ContentDelta = nil
		evt.ReasoningDelta = nil
		evt.ToolCallDelta = nil
	}
}

var _ protocol.StreamDecoderFactory = (*Adapter)(nil)
var _ protocol.StreamEventDecoder = (*responsesStreamDecoder)(nil)

func (a *Adapter) EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error) {
	if evt.RawDataPassthroughAllowed(a.Name()) && (strings.HasPrefix(evt.RawEventType, "response.") || evt.RawEventType == "error") {
		return evt.RawEventType, evt.RawData, nil
	}

	switch evt.Type {
	case canonical.StreamEventStart:
		if evt.Delta != nil && evt.Delta.ToolCall != nil {
			data, _ := sonic.Marshal(map[string]any{
				"type": "response.output_item.added",
				"item": map[string]any{
					"type": "function_call",
					"id":   evt.Delta.ToolCall.ID,
					"name": evt.Delta.ToolCall.Name,
				},
			})
			return "response.output_item.added", data, nil
		}
		data, _ := sonic.Marshal(map[string]any{"type": "response.created"})
		return "response.created", data, nil

	case canonical.StreamEventDelta:
		if evt.Delta != nil && evt.Delta.StopReason != "" && evt.Delta.Text == "" && evt.Delta.ToolCall == nil && len(evt.ReasoningDelta) == 0 {
			return "", nil, nil
		}
		if len(evt.ReasoningDelta) > 0 {
			data, _ := sonic.Marshal(map[string]any{
				"type":  "response.reasoning.delta",
				"delta": collectText(evt.ReasoningDelta),
			})
			return "response.reasoning.delta", data, nil
		}
		if evt.Delta != nil && evt.Delta.ToolCall != nil {
			data, _ := sonic.Marshal(map[string]any{
				"type":            "response.function_call_arguments.delta",
				"call_id":         evt.Delta.ToolCall.ID,
				"name":            evt.Delta.ToolCall.Name,
				"arguments_delta": evt.Delta.ToolCall.Arguments,
			})
			return "response.function_call_arguments.delta", data, nil
		}
		if evt.Delta != nil {
			data, _ := sonic.Marshal(map[string]any{
				"type":  "response.output_text.delta",
				"delta": evt.Delta.Text,
			})
			return "response.output_text.delta", data, nil
		}
		return "", nil, nil

	case canonical.StreamEventDone:
		payload := map[string]any{"type": "response.completed"}
		if evt.ResponseID != "" {
			payload["response_id"] = evt.ResponseID
		}
		if evt.ItemID != "" {
			payload["item_id"] = evt.ItemID
		}
		if evt.OutputIndex != 0 {
			payload["output_index"] = evt.OutputIndex
		}
		if evt.ContentIndex != 0 {
			payload["content_index"] = evt.ContentIndex
		}
		if evt.SequenceNumber != 0 {
			payload["sequence_number"] = evt.SequenceNumber
		}
		if stopReason := responsesTerminalStopReason(evt); stopReason != "" {
			payload["finish_reason"] = stopReason
		}
		if evt.Usage != nil {
			payload["response"] = map[string]any{"usage": ResponseUsageObject(*evt.Usage)}
		}
		data, _ := sonic.Marshal(payload)
		return "response.completed", data, nil

	case canonical.StreamEventError:
		encoder := newStreamEncoder()
		encoder.SetResponseID(evt.ResponseID)
		encoder.model = evt.Model
		events, err := encoder.handleError(evt)
		if err != nil {
			return "", nil, err
		}
		terminal := events[0]
		return terminal.EventName, terminal.Data, nil

	case canonical.StreamEventPing:
		return "", nil, nil

	default:
		return "", nil, routingerr.New(routingerr.KindNotImplemented, "unsupported responses stream event")
	}
}

var openAIResponsesPresenceEdits = []jsonfacts.PresenceEdit{
	{Presence: "conversation.messages", Kind: canonical.PresenceKindEmptyArray, Path: "input"},
	{Presence: "conversation.messages", Kind: canonical.PresenceKindEmptyString, Path: "input"},
	{Presence: "conversation.system_instruction", Kind: canonical.PresenceKindEmptyString, Path: "instructions"},
	{Presence: "stream.enabled", Kind: canonical.PresenceKindFalse, Path: "stream"},
	{Presence: "generation.max_output_tokens", Kind: canonical.PresenceKindZero, Path: "max_output_tokens"},
	{Presence: "request.metadata", Kind: canonical.PresenceKindEmptyObject, Path: "metadata"},
	{Presence: "session.id", Kind: canonical.PresenceKindEmptyString, Path: "conversation", Raw: `{"id":""}`},
	{Presence: "cache.prompt_cache_key", Kind: canonical.PresenceKindEmptyString, Path: "prompt_cache_key"},
	{Presence: "session.previous_response_id", Kind: canonical.PresenceKindEmptyString, Path: "previous_response_id"},
	{Presence: "cache.prompt_cache_retention", Kind: canonical.PresenceKindEmptyString, Path: "prompt_cache_retention"},
	{Presence: "request.service_tier", Kind: canonical.PresenceKindEmptyString, Path: "service_tier"},
	{Presence: "tool.definitions", Kind: canonical.PresenceKindEmptyArray, Path: "tools"},
	{Presence: "reasoning.effort", Kind: canonical.PresenceKindEmptyString, Path: "reasoning.effort"},
	{Presence: "reasoning.summary", Kind: canonical.PresenceKindEmptyString, Path: "reasoning.summary"},
	{Presence: "response.format", Kind: canonical.PresenceKindEmptyObject, Path: "text.format"},
}

func applyOpenAIResponsesPresence(req *canonical.Request, body []byte) ([]byte, error) {
	return jsonfacts.ApplyPresence(req, body, openAIResponsesPresenceEdits)
}

func hasKey(probe map[string]json.RawMessage, key string) bool {
	if probe == nil {
		return false
	}
	_, ok := probe[key]
	return ok
}

func parseOpenAIResponsesConversationID(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var direct string
	if sonic.Unmarshal(raw, &direct) == nil {
		return strings.TrimSpace(direct)
	}
	var obj struct {
		ID string `json:"id"`
	}
	if sonic.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.ID)
	}
	return ""
}

func markOpenAIResponsesConversationPresence(req *canonical.Request, raw json.RawMessage) {
	if req == nil || len(raw) == 0 || string(raw) == "null" {
		return
	}
	var direct string
	if sonic.Unmarshal(raw, &direct) == nil {
		req.MarkPresentRaw("session.id", "$.conversation", raw)
		return
	}
	var obj map[string]json.RawMessage
	if sonic.Unmarshal(raw, &obj) == nil {
		if idRaw, ok := obj["id"]; ok {
			req.MarkPresentRaw("session.id", "$.conversation.id", idRaw)
			return
		}
	}
	req.MarkPresentRaw("session.id", "$.conversation", raw)
}

func encodeOpenAIResponsesConversationID(id string) json.RawMessage {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	data, _ := sonic.Marshal(map[string]any{"id": id})
	return data
}

var responsesInputField = jsonfacts.Names("input")

// UnknownRequestMembers handles unknown request members.
func (a *Adapter) UnknownRequestMembers(body []byte) []string {
	return a.UnknownRequestDocMembers(protocol.DocRoot(body))
}

var _ protocol.OnDemandRequestReader = (*Adapter)(nil)

func (a *Adapter) ReadsDocOnDemand(jsondoc.Value) bool { return true }

func knownResponsesRequestKey(key string) bool {
	switch key {
	case "model", "input", "instructions", "max_output_tokens", "metadata", "reasoning", "stream", "temperature", "top_p", "tool_choice", "tools", "text", "prompt_cache_key", "previous_response_id", "prompt_cache_retention", "prompt_cache_options",
		"background", "context_management", "conversation", "include", "max_tool_calls", "parallel_tool_calls", "prompt", "safety_identifier", "service_tier", "store", "stream_options", "top_logprobs", "truncation", "user",
		"max_completion_tokens", "client_metadata":
		return true
	default:
		return false
	}
}

// ProviderScopedMappingNames handles provider scoped mapping names.
func (a *Adapter) ProviderScopedMappingNames() []string {
	return jsonfacts.MappingNames(openAIResponsesProviderScopedMappings(), ItemProviderScopedMappings())
}

func openAIResponsesProviderScopedMappings() map[string]string {
	return map[string]string{

		"client_metadata":      "provider.openai.client_metadata",
		"background":           "provider.openai.background",
		"context_management":   "provider.openai.context_management",
		"include":              "provider.openai.include",
		"max_tool_calls":       "provider.openai.max_tool_calls",
		"parallel_tool_calls":  "provider.openai.parallel_tool_calls",
		"prompt":               "provider.openai.prompt",
		"prompt_cache_options": "provider.openai.prompt_cache_options",
		"safety_identifier":    "provider.openai.safety_identifier",
		"stream_options":       "provider.openai.stream_options",
		"top_logprobs":         "provider.openai.top_logprobs",
		"truncation":           "provider.openai.truncation",
		"user":                 "provider.openai.user",
	}
}

func (a *Adapter) OutboundPath(_ canonical.Operation) string        { return "/v1/responses" }
func (a *Adapter) OutboundHeaders(_ *canonical.Request) http.Header { return http.Header{} }

// DecodeInputItems decodes an OpenAI Responses "input" JSON value (string, item array, or single item)
// into canonical messages without decoding the rest of the request payload.
func DecodeInputItems(raw json.RawMessage) ([]canonical.Message, error) {
	return decodeInputItems(raw)
}

func decodeInputItems(raw json.RawMessage) ([]canonical.Message, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}

	var asString string
	if err := sonic.Unmarshal(raw, &asString); err == nil {
		return []canonical.Message{{
			Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{
				Type: canonical.ContentTypeText,
				Text: asString,
			}},
		}}, nil
	}

	var items []json.RawMessage
	if err := sonic.Unmarshal(raw, &items); err == nil {
		var out []canonical.Message
		for _, item := range items {
			decoded, err := decodeInputItem(item)
			if err != nil {
				return nil, err
			}
			out = append(out, decoded...)
		}
		return out, nil
	}

	return decodeInputItem(raw)
}

func decodeInputItem(raw json.RawMessage) ([]canonical.Message, error) {
	var probe map[string]json.RawMessage
	if err := sonic.Unmarshal(raw, &probe); err != nil {
		return nil, fmt.Errorf("decode input item: %w", err)
	}

	if itemType := inputItemType(probe); isResponsesProviderItemType(itemType) {
		return decodeResponsesProviderItem(itemType, raw, probe)
	}
	messages, err := decodeStandardInputItem(raw, probe)
	if err != nil {
		return nil, err
	}

	attachItemProviderScopedFields(messages, inputItemType(probe), probe)
	return messages, nil
}

func decodeStandardInputItem(raw json.RawMessage, probe map[string]json.RawMessage) ([]canonical.Message, error) {
	itemType, _ := rawString(probe["type"])

	if itemType == "tool_outputs" {
		var item responseToolOutputsInput
		if err := sonic.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		msg := canonical.Message{Role: canonical.RoleTool}
		for _, output := range item.Outputs {
			msg.Content = append(msg.Content, canonical.ContentBlock{
				Type: canonical.ContentTypeToolResult,
				ToolResult: &canonical.ToolResult{
					ToolCallID: output.CallID,
					Content:    output.Output,
				},
			})
		}
		return []canonical.Message{msg}, nil
	}

	if itemType == "function_call_output" || itemType == "custom_tool_call_output" {
		var item responseFunctionCallOutput
		if err := sonic.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		if strings.TrimSpace(item.CallID) == "" {
			item.CallID = ""
		}
		result, err := decodeFunctionCallOutput(item.CallID, item.Output)
		if err != nil {
			return nil, err
		}
		result.Freeform = itemType == "custom_tool_call_output"
		msg := canonical.Message{Role: canonical.RoleTool}
		msg.Content = append(msg.Content, canonical.ContentBlock{
			Type:       canonical.ContentTypeToolResult,
			ItemID:     item.ID,
			ToolResult: result,
		})
		return []canonical.Message{msg}, nil
	}

	if itemType == "custom_tool_call" {
		var item responseCustomToolCallInput
		if err := sonic.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		return []canonical.Message{{
			Role: canonical.RoleAssistant,
			Content: []canonical.ContentBlock{{
				Type:     canonical.ContentTypeToolCall,
				ItemID:   item.ID,
				ToolCall: canonical.NewFreeformToolCall(item.CallID, item.Name, item.Namespace, item.Input),
			}},
		}}, nil
	}

	if itemType == "function_call" {
		var item responseFunctionCallInput
		if err := sonic.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		msg := canonical.Message{Role: canonical.RoleAssistant}
		msg.Content = append(msg.Content, canonical.ContentBlock{
			Type:   canonical.ContentTypeToolCall,
			ItemID: item.ID,
			ToolCall: &canonical.ToolCall{
				ID:        item.CallID,
				Name:      item.Name,
				Namespace: item.Namespace,
				Arguments: item.Arguments,
			},
		})
		return []canonical.Message{msg}, nil
	}

	if itemType == "reasoning" {
		var item responseReasoningItem
		if err := sonic.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		block, ok := buildResponsesReasoningBlock(item.ID, item.Summary, item.Content, item.EncryptedContent)
		if !ok {

			return []canonical.Message{{Role: canonical.RoleAssistant}}, nil
		}
		return []canonical.Message{{
			Role:    canonical.RoleAssistant,
			Content: []canonical.ContentBlock{block},
		}}, nil
	}

	if itemType == webSearchCallItemType {
		return []canonical.Message{{Role: canonical.RoleAssistant, Content: []canonical.ContentBlock{DecodeWebSearchCallInput(raw)}}}, nil
	}

	if itemType == "item_reference" {
		var item responseItemReferenceInput
		if err := sonic.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		return []canonical.Message{{
			Role: canonical.RoleUser,
			Content: []canonical.ContentBlock{{
				Type:   canonical.ContentTypeItemReference,
				ItemID: strings.TrimSpace(item.ID),
			}},
		}}, nil
	}

	var item responseMessageInput
	if err := sonic.Unmarshal(raw, &item); err != nil {
		return nil, err
	}

	msg := canonical.Message{Role: decodeRole(item.Role)}
	contentItems, err := decodeInputContent(item.Content)
	if err != nil {
		return nil, err
	}
	for _, content := range contentItems {
		switch content.Type {
		case "input_text", "output_text", "text":
			msg.Content = append(msg.Content, canonical.ContentBlock{
				Type:   canonical.ContentTypeText,
				ItemID: item.ID,
				Text:   content.Text,
			})
		case "refusal":
			text := content.Refusal
			if text == "" {
				text = content.Text
			}
			msg.Content = append(msg.Content, canonical.ContentBlock{
				Type:   canonical.ContentTypeText,
				ItemID: item.ID,
				Text:   text,
			})
		case "input_image":
			msg.Content = append(msg.Content, canonical.ContentBlock{
				Type:   canonical.ContentTypeImage,
				ItemID: item.ID,
				Image: &canonical.ImageContent{
					URL:    content.ImageURL,
					FileID: content.FileID,
					Detail: content.Detail,
				},
			})
		case "input_file":
			msg.Content = append(msg.Content, canonical.ContentBlock{
				Type:   canonical.ContentTypeDocument,
				ItemID: item.ID,
				Document: &canonical.DocumentContent{
					Data:      content.FileData,
					FileID:    content.FileID,
					Name:      content.Filename,
					MediaType: responsesMediaTypeFromDataURL(content.FileData),
				},
			})
		case "input_audio":
			if content.InputAudio != nil {
				msg.Content = append(msg.Content, canonical.ContentBlock{
					Type:     canonical.ContentTypeDocument,
					ItemID:   item.ID,
					Document: &canonical.DocumentContent{Data: content.InputAudio.Data, MediaType: responsesInputAudioMediaType(content.InputAudio.Format)},
				})
			}
		}
	}
	return []canonical.Message{msg}, nil
}

func responsesInputAudioMediaType(format string) string {
	if format == "mp3" {
		return "audio/mpeg"
	}
	return "audio/wav"
}

func responsesInputAudio(doc *canonical.DocumentContent) (responseContentItem, error) {
	var format string
	switch strings.ToLower(strings.TrimSpace(doc.MediaType)) {
	case "audio/wav", "audio/x-wav", "audio/wave":
		format = "wav"
	case "audio/mpeg", "audio/mp3":
		format = "mp3"
	default:
		return responseContentItem{}, fmt.Errorf("openai responses encode: input_audio accepts wav and mp3, not %s", doc.MediaType)
	}
	data := doc.Data
	if strings.HasPrefix(strings.TrimSpace(data), "data:") {
		if _, payload, ok := strings.Cut(data, ","); ok {
			data = payload
		}
	}
	return responseContentItem{Type: "input_audio", InputAudio: &responseInputAudio{Data: data, Format: format}}, nil
}

func encodeInputContent(items []responseContentItem) (json.RawMessage, error) {
	if items == nil {
		items = []responseContentItem{}
	}
	return sonic.Marshal(items)
}

func decodeInputContent(raw json.RawMessage) ([]responseContentItem, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var asString string
	if err := sonic.Unmarshal(raw, &asString); err == nil {
		if asString == "" {
			return nil, nil
		}
		return []responseContentItem{{Type: "input_text", Text: asString}}, nil
	}
	var items []responseContentItem
	if err := sonic.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("decode input content: %w", err)
	}
	return items, nil
}

func decodeFunctionCallOutput(callID string, raw json.RawMessage) (*canonical.ToolResult, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return canonical.NewToolResult(callID, nil, "", false), nil
	}
	var asString string
	if err := sonic.Unmarshal(raw, &asString); err == nil {
		return canonical.NewToolResult(callID, []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: asString}}, "", false), nil
	}
	var items []responseContentItem
	if err := sonic.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("decode function_call_output output: %w", err)
	}
	parts := make([]canonical.ContentBlock, 0, len(items))
	encrypted := false
	for _, item := range items {
		switch item.Type {
		case "input_text", "output_text":
			parts = append(parts, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: item.Text})
		case "input_image":
			parts = append(parts, canonical.ContentBlock{
				Type: canonical.ContentTypeImage,
				Image: &canonical.ImageContent{
					URL:    item.ImageURL,
					FileID: item.FileID,
					Detail: item.Detail,
				},
			})
		case "input_file":
			parts = append(parts, canonical.ContentBlock{
				Type: canonical.ContentTypeDocument,
				Document: &canonical.DocumentContent{
					Data:      item.FileData,
					FileID:    item.FileID,
					Name:      item.Filename,
					MediaType: responsesMediaTypeFromDataURL(item.FileData),
				},
			})
		case "input_audio":
			if item.InputAudio != nil {
				parts = append(parts, canonical.ContentBlock{
					Type: canonical.ContentTypeDocument,
					Document: &canonical.DocumentContent{
						Data:      item.InputAudio.Data,
						MediaType: responsesInputAudioMediaType(item.InputAudio.Format),
					},
				})
			}
		case "encrypted_content":
			encrypted = true
		default:
			return nil, fmt.Errorf("decode function_call_output output: unsupported part type %q", item.Type)
		}
	}
	if encrypted && len(parts) == 0 {
		parts = append(parts, canonical.ContentBlock{Type: canonical.ContentTypeText, Text: canonical.UnavailableToolOutputText})
	}
	return canonical.NewToolResult(callID, parts, "", false), nil
}

func buildResponsesReasoningBlock(
	id string,
	summary []responseReasoningSummaryPart,
	content []responseOutputContent,
	encrypted string,
) (canonical.ContentBlock, bool) {
	reasoning := &canonical.ReasoningContent{EncryptedContent: encrypted}
	if len(summary) > 0 {
		reasoning.Summary = make([]string, 0, len(summary))
		for _, part := range summary {
			reasoning.Summary = append(reasoning.Summary, part.Text)
		}
	}
	var text strings.Builder
	for _, part := range content {
		if part.Text == "" {
			continue
		}
		switch part.Type {
		case "reasoning_text", "text":
			text.WriteString(part.Text)
		}
	}
	reasoning.Text = text.String()
	if reasoning.Text == "" && len(reasoning.Summary) == 0 && reasoning.EncryptedContent == "" {
		return canonical.ContentBlock{}, false
	}
	return canonical.ContentBlock{
		Type:      canonical.ContentTypeReasoning,
		ItemID:    id,
		Text:      reasoning.VisibleText(),
		Reasoning: reasoning,
	}, true
}

func isResponsesNativeReasoningBlock(block canonical.ContentBlock) bool {
	if block.Type != canonical.ContentTypeReasoning || block.Reasoning == nil {
		return false
	}
	r := block.Reasoning
	if r.Signature != "" || r.RedactedData != "" {
		return false
	}
	if r.EncryptedContent != "" || len(r.Summary) > 0 {
		return true
	}

	return strings.HasPrefix(block.ItemID, "rs_")
}

func encodeResponsesReasoningSummaryParts(summary []string) []responseReasoningSummaryPart {
	parts := make([]responseReasoningSummaryPart, 0, len(summary))
	for _, text := range summary {
		parts = append(parts, responseReasoningSummaryPart{Type: "summary_text", Text: text})
	}
	return parts
}

func nativeReasoningItem(block canonical.ContentBlock) (json.RawMessage, bool) {
	raw, ok := block.ProviderScopedFields[canonical.ReasoningNativeItemField].(string)
	if !ok || block.ProviderScopedFields[canonical.ReasoningBoundProtocolField] != protocolName {
		return nil, false
	}
	return json.RawMessage(raw), true
}

func encodeResponsesReasoningInputItem(block canonical.ContentBlock) (responseReasoningItem, bool) {
	if !isResponsesNativeReasoningBlock(block) {
		return responseReasoningItem{}, false
	}
	item := responseReasoningItem{
		Type:             "reasoning",
		ID:               block.ItemID,
		Summary:          encodeResponsesReasoningSummaryParts(block.Reasoning.Summary),
		EncryptedContent: block.Reasoning.EncryptedContent,
	}
	if block.Reasoning.Text != "" {
		item.Content = []responseOutputContent{{Type: "reasoning_text", Text: block.Reasoning.Text}}
	}
	return item, true
}

func encodeResponsesReasoningOutputItem(block canonical.ContentBlock) (responseOutputItem, bool) {
	text := block.Text
	var summary []string
	encrypted := ""
	if r := block.Reasoning; r != nil {
		summary = r.Summary
		encrypted = r.EncryptedContent

		text = r.Text
	}
	if text == "" && len(summary) == 0 && encrypted == "" {
		return responseOutputItem{}, false
	}
	summaryRaw, err := sonic.Marshal(encodeResponsesReasoningSummaryParts(summary))
	if err != nil {
		return responseOutputItem{}, false
	}
	item := responseOutputItem{
		ID:               block.ItemID,
		Type:             "reasoning",
		Summary:          summaryRaw,
		EncryptedContent: encrypted,
	}
	if text != "" {
		item.Content = []responseOutputContent{{Type: "reasoning_text", Text: text}}
	}
	return item, true
}

func mergeResponsesReasoningOutputItem(dst *responseOutputItem, next responseOutputItem) error {
	for _, part := range next.Content {
		if n := len(dst.Content); n > 0 && dst.Content[n-1].Type == part.Type {
			dst.Content[n-1].Text += part.Text
			continue
		}
		dst.Content = append(dst.Content, part)
	}
	var summary, more []json.RawMessage
	if len(dst.Summary) > 0 {
		if err := sonic.Unmarshal(dst.Summary, &summary); err != nil {
			return fmt.Errorf("merge reasoning summary: %w", err)
		}
	}
	if len(next.Summary) > 0 {
		if err := sonic.Unmarshal(next.Summary, &more); err != nil {
			return fmt.Errorf("merge reasoning summary: %w", err)
		}
	}
	merged, err := sonic.Marshal(append(summary, more...))
	if err != nil {
		return fmt.Errorf("merge reasoning summary: %w", err)
	}
	dst.Summary = merged
	if dst.EncryptedContent == "" {
		dst.EncryptedContent = next.EncryptedContent
	}
	return nil
}

func deriveResponsesItemID(prefix, responseID string, index int) string {
	h := sha256.Sum256([]byte("respitem\x00" + responseID + "\x00" + strconv.Itoa(index)))
	return prefix + "_" + hex.EncodeToString(h[:12])
}

func responsesOutputItemIDPrefix(itemType string) string {
	switch itemType {
	case "message":
		return "msg"
	case "reasoning":
		return "rs"
	case "function_call":
		return "fc"
	case "image_generation_call":
		return "ig"
	default:
		return "item"
	}
}

func responsesWireItemID(id, prefix string) string {
	if strings.HasPrefix(id, prefix) {
		return id
	}
	return ""
}

func responsesMessageItemID(blocks []canonical.ContentBlock) string {
	for _, block := range blocks {
		switch block.Type {
		case canonical.ContentTypeText, canonical.ContentTypeImage, canonical.ContentTypeDocument:
			if id := responsesWireItemID(block.ItemID, "msg_"); id != "" {
				return id
			}
		}
	}
	return ""
}

// StampCanonicalOutputItemIDs handles stamp canonical output item i ds.
func StampCanonicalOutputItemIDs(resp *canonical.Response, responseID string) {
	if resp == nil || responseID == "" {
		return
	}
	itemIndex := 0
	var messageBlocks []*canonical.ContentBlock
	messageItemID := ""
	flushMessage := func() {
		if len(messageBlocks) == 0 {
			return
		}
		id := messageItemID
		if id == "" {
			id = deriveResponsesItemID("msg", responseID, itemIndex)
		}
		for _, block := range messageBlocks {
			if block.ItemID == "" {
				block.ItemID = id
			}
		}
		messageBlocks = nil
		messageItemID = ""
		itemIndex++
	}

	lastReasoningID := ""
	stampSingle := func(block *canonical.ContentBlock, prefix string) {
		flushMessage()
		lastReasoningID = ""
		if block.ItemID == "" {
			block.ItemID = deriveResponsesItemID(prefix, responseID, itemIndex)
		}
		itemIndex++
	}
	for ci := range resp.Choices {
		content := resp.Choices[ci].Message.Content
		lastReasoningID = ""
		for bi := range content {
			block := &content[bi]
			switch block.Type {
			case canonical.ContentTypeText:
				lastReasoningID = ""
				if len(messageBlocks) > 0 && block.ItemID != "" && messageItemID != "" && block.ItemID != messageItemID {
					flushMessage()
				}
				if block.ItemID != "" && messageItemID == "" {
					messageItemID = block.ItemID
				}
				messageBlocks = append(messageBlocks, block)
			case canonical.ContentTypeReasoning:
				if _, ok := encodeResponsesReasoningOutputItem(*block); !ok {
					continue
				}
				if block.ItemID != "" && block.ItemID == lastReasoningID && len(messageBlocks) == 0 {
					continue
				}
				stampSingle(block, "rs")
				lastReasoningID = block.ItemID
			case canonical.ContentTypeImage:
				if block.Image == nil {
					continue
				}
				stampSingle(block, "ig")
			case canonical.ContentTypeToolCall:
				if block.ToolCall == nil {
					continue
				}

				flushMessage()
				if block.ToolCall.ID == "" {
					block.ToolCall.ID = deriveResponsesItemID("call", responseID, itemIndex)
				}
				stampSingle(block, "fc")
			}
		}

		flushMessage()
	}
}

func responsesDocumentDataURL(doc *canonical.DocumentContent) string {
	if doc == nil {
		return ""
	}
	if strings.HasPrefix(strings.TrimSpace(doc.Data), "data:") {
		return doc.Data
	}
	if strings.TrimSpace(doc.Data) == "" {
		return ""
	}
	mediaType := doc.MediaType
	if strings.TrimSpace(mediaType) == "" {
		mediaType = "application/pdf"
	}
	return "data:" + mediaType + ";base64," + doc.Data
}

func encodeFunctionCallOutput(result *canonical.ToolResult) (json.RawMessage, error) {
	if len(result.Parts) == 0 {
		raw, err := sonic.Marshal(result.Content)
		if err != nil {
			return nil, fmt.Errorf("encode function_call_output output: %w", err)
		}
		return raw, nil
	}
	items := make([]responseContentItem, 0, len(result.Parts))
	for _, part := range result.Parts {
		switch part.Type {
		case canonical.ContentTypeText:
			items = append(items, responseContentItem{Type: "input_text", Text: part.Text})
		case canonical.ContentTypeImage:
			if part.Image == nil {
				return nil, fmt.Errorf("encode function_call_output: image part without image")
			}
			imageURL, err := responsesInputImageURL(part.Image)
			if err != nil {
				return nil, err
			}
			items = append(items, responseContentItem{
				Type:     "input_image",
				ImageURL: imageURL,
				FileID:   part.Image.FileID,
				Detail:   part.Image.Detail,
			})
		case canonical.ContentTypeDocument:
			if part.Document == nil {
				return nil, fmt.Errorf("encode function_call_output: document part without document")
			}
			if canonical.IsAudioMediaType(part.Document.MediaType) {
				audio, err := responsesInputAudio(part.Document)
				if err != nil {
					return nil, err
				}
				items = append(items, audio)
				continue
			}
			items = append(items, responseContentItem{
				Type:     "input_file",
				FileData: responsesDocumentDataURL(part.Document),
				FileID:   part.Document.FileID,
				Filename: part.Document.Name,
			})
		default:
			return nil, fmt.Errorf("encode function_call_output: unsupported tool result part %q", part.Type)
		}
	}
	raw, err := sonic.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("encode function_call_output output: %w", err)
	}
	return raw, nil
}

func responsesInputImageURL(img *canonical.ImageContent) (string, error) {
	if url := strings.TrimSpace(img.URL); url != "" {
		return url, nil
	}
	data := strings.TrimSpace(img.Data)
	if data == "" || strings.HasPrefix(data, "data:") {
		return data, nil
	}
	mediaType := strings.TrimSpace(img.MediaType)
	if mediaType == "" && img.Ref != nil {
		// §6.5：外置图片的 Data 是标记，不对标记嗅探；用外置时对真实字节按同一规则(http.DetectContentType)
		// 得到的类型，与未外置时的结果相同。
		mediaType = img.Ref.ContentType
		if mediaType == "" {
			return "", errors.New("encode inline image data: externalized image carries no content type")
		}
	}
	if mediaType == "" {
		prefix := data
		if len(prefix) > 684 {
			prefix = prefix[:684]
		}
		decoded, err := base64.StdEncoding.DecodeString(prefix[:len(prefix)/4*4])
		if err != nil {
			return "", fmt.Errorf("decode inline image data: %w", err)
		}
		mediaType = http.DetectContentType(decoded)
	}
	return "data:" + mediaType + ";base64," + data, nil
}

func stripResponseImageDataURL(value string) string {
	value = strings.TrimSpace(value)
	if mediaType, data, ok := strings.Cut(strings.TrimPrefix(value, "data:"), ","); ok && strings.Contains(mediaType, ";base64") {
		return data
	}
	return value
}

func responsesMediaTypeFromDataURL(value string) string {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "data:") {
		return ""
	}
	head, _, ok := strings.Cut(strings.TrimPrefix(value, "data:"), ",")
	if !ok {
		return ""
	}
	mediaType, _, _ := strings.Cut(head, ";")
	return mediaType
}

func decodeRole(role string) canonical.Role {
	switch role {
	case "assistant":
		return canonical.RoleAssistant
	case "developer":
		return canonical.RoleDeveloper
	case "system":
		return canonical.RoleSystem
	case "tool":
		return canonical.RoleTool
	default:
		return canonical.RoleUser
	}
}

func encodeRole(role canonical.Role) string {
	switch role {
	case canonical.RoleSystem:
		return "developer"
	case canonical.RoleTool:
		return "assistant"
	default:
		return string(role)
	}
}

func totalResponseUsage(usage canonical.Usage) int {
	if usage.TotalTokens > 0 {
		return int(usage.TotalTokens)
	}
	return int(usage.InputTokens + usage.OutputTokens)
}

func responseCachedTokens(details *responseInputTokensDetails) int {
	if details == nil {
		return 0
	}
	return details.CachedTokens
}

func responseReasoningTokens(details *responseOutputTokensDetails) int {
	if details == nil {
		return 0
	}
	return details.ReasoningTokens
}

func rawStringValue(raw json.RawMessage) string {
	value, _ := rawString(raw)
	return value
}

func firstString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func firstContent(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func firstNonNilMap(values ...map[string]any) map[string]any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func decodeOpenAIResponsesWebSearchTool(tool responseTool) map[string]any {
	config := map[string]any{"source_type": tool.Type}
	if strings.TrimSpace(tool.SearchContextSize) != "" {
		config["search_context_size"] = tool.SearchContextSize
	}
	if len(tool.SearchContentTypes) > 0 {
		config["search_content_types"] = append([]string(nil), tool.SearchContentTypes...)
	}
	if len(tool.UserLocation) > 0 {
		config["user_location"] = cloneMap(tool.UserLocation)
	}
	if allowed := stringSliceFromMap(tool.Filters, "allowed_domains"); len(allowed) > 0 {
		config["allowed_domains"] = allowed
	}
	return config
}

func encodeOpenAIResponsesWebSearchTool(tool canonical.Tool) responseTool {
	rt := responseTool{
		Type:              openAIResponsesWebSearchToolType(tool),
		SearchContextSize: stringFromConfig(tool.Config, "search_context_size", ""),
		UserLocation:      mapFromConfig(tool.Config, "user_location"),
	}
	if values := stringSliceFromConfig(tool.Config, "search_content_types"); len(values) > 0 {
		rt.SearchContentTypes = values
	}
	if allowed := stringSliceFromConfig(tool.Config, "allowed_domains"); len(allowed) > 0 {
		rt.Filters = map[string]any{"allowed_domains": allowed}
	}
	return rt
}

func isOpenAIResponsesWebSearchTool(toolType string) bool {
	switch strings.TrimSpace(toolType) {
	case "web_search", "web_search_2025_08_26", "web_search_preview", "web_search_preview_2025_03_11":
		return true
	default:
		return false
	}
}

func openAIResponsesWebSearchToolType(tool canonical.Tool) string {
	if sourceType := strings.TrimSpace(stringFromConfig(tool.Config, "source_type", "")); isOpenAIResponsesWebSearchTool(sourceType) {
		return sourceType
	}
	return "web_search"
}

func emptyMapAsNil(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	return in
}

func cloneMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any)
	for key, value := range in {
		out[key] = value
	}
	return out
}

func mapFromConfig(config map[string]any, key string) map[string]any {
	if value, ok := config[key].(map[string]any); ok {
		return cloneMap(value)
	}
	return nil
}

func stringFromConfig(config map[string]any, key string, fallback string) string {
	if value, ok := config[key].(string); ok && strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func stringSliceFromConfig(config map[string]any, key string) []string {
	if config == nil {
		return nil
	}
	switch value := config[key].(type) {
	case []string:
		return append([]string(nil), value...)
	case []any:
		var out []string
		for _, item := range value {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func stringSliceFromMap(in map[string]any, key string) []string {
	if in == nil {
		return nil
	}
	switch value := in[key].(type) {
	case []string:
		return append([]string(nil), value...)
	case []any:
		var out []string
		for _, item := range value {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func parseResponsesToolCallFromProbe(raw json.RawMessage) *canonical.ToolCallDelta {
	if len(raw) == 0 {
		return nil
	}
	var item map[string]json.RawMessage
	if sonic.Unmarshal(raw, &item) != nil {
		return nil
	}
	id, _ := rawString(item["id"])
	callID, _ := rawString(item["call_id"])
	name, _ := rawString(item["name"])
	if name == "" {
		var fn struct {
			Name string `json:"name"`
		}
		if sonic.Unmarshal(item["function"], &fn) == nil {
			name = fn.Name
		}
	}
	if strings.TrimSpace(name) == "" {
		return nil
	}
	itemType, _ := rawString(item["type"])
	namespace, _ := rawString(item["namespace"])
	return &canonical.ToolCallDelta{ID: firstString(callID, id), Name: name, Namespace: namespace, Freeform: itemType == "custom_tool_call"}
}

func responsesProbeItemID(rawItem json.RawMessage) string {
	if len(rawItem) == 0 {
		return ""
	}
	var item struct {
		ID string `json:"id"`
	}
	if sonic.Unmarshal(rawItem, &item) != nil {
		return ""
	}
	return item.ID
}

func applyResponsesOutputItemDone(evt *canonical.StreamEvent, rawItem json.RawMessage) {
	if evt == nil || len(rawItem) == 0 {
		return
	}
	var item struct {
		ID               string                         `json:"id"`
		Type             string                         `json:"type"`
		Summary          []responseReasoningSummaryPart `json:"summary"`
		Content          []responseOutputContent        `json:"content"`
		EncryptedContent string                         `json:"encrypted_content"`
	}
	if sonic.Unmarshal(rawItem, &item) != nil {
		return
	}
	if evt.ItemID == "" {
		evt.ItemID = item.ID
	}
	if isCompactionItemType(item.Type) {
		var output responseOutputItem
		if sonic.Unmarshal(rawItem, &output) != nil {
			return
		}
		evt.ProviderItems = []canonical.ContentBlock{compactionOutputBlock(output)}
		evt.MarkExtracted("conversation.compaction", "$.item")
		return
	}
	if item.Type != "reasoning" {
		return
	}
	block, ok := buildResponsesReasoningBlock(item.ID, item.Summary, item.Content, item.EncryptedContent)
	if !ok {
		return
	}
	block.Text = ""
	evt.ReasoningDelta = []canonical.ContentBlock{block}
	evt.SubEvents = append(evt.SubEvents, canonical.StreamSubEvent{
		Type:  canonical.SubEventReasoningItemSnapshot,
		Index: evt.OutputIndex,
	})
	evt.MarkExtracted("reasoning.item", "$.item")
}

func responsesTextStreamEvent(evt *canonical.StreamEvent, text, wirePath string) []*canonical.StreamEvent {
	if evt == nil {
		return nil
	}
	evt.Type = canonical.StreamEventDelta
	evt.Delta = &canonical.StreamDelta{Text: text}
	evt.ContentDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: text}}
	evt.MarkExtracted("stream.event", "$.type")
	evt.MarkExtracted("content.text", wirePath)
	return []*canonical.StreamEvent{evt}
}

func responsesBinaryDataURLStreamEvent(evt *canonical.StreamEvent, text, wirePath string) []*canonical.StreamEvent {
	events := responsesTextStreamEvent(evt, text, wirePath)
	for _, e := range events {
		e.SubEvents = append(e.SubEvents, canonical.StreamSubEvent{
			Type:  canonical.SubEventBinaryDataURLText,
			Index: e.Index,
		})
	}
	return events
}

func responsesDataURL(mediaType, data string) string {
	if strings.TrimSpace(data) == "" {
		return ""
	}

	return "data:" + mediaType + ";base64," + data
}

func responsesToolName(eventType string) string {
	switch eventType {
	case "response.function_call_arguments.delta", "response.function_call_arguments.done":
		return "function"
	case "response.custom_tool_call_input.delta", "response.custom_tool_call_input.done":
		return "custom_tool"
	case "response.mcp_call_arguments.delta", "response.mcp_call_arguments.done":
		return "mcp"
	default:
		return "tool"
	}
}

func responsesCompletedTextPath(eventType string) string {
	switch eventType {
	case "response.refusal.done":
		return "$.refusal"
	case "response.audio.transcript.done":
		return "$.transcript"
	default:
		return "$.text"
	}
}

func responsesCompletedToolPath(eventType string) string {
	if eventType == "response.custom_tool_call_input.done" {
		return "$.input"
	}
	return "$.arguments"
}

func populateResponsesStreamMetadata(evt *canonical.StreamEvent, probe map[string]json.RawMessage) {
	if evt == nil || probe == nil {
		return
	}
	responseID := ""
	responseModel := ""
	if raw := probe["response"]; len(raw) > 0 {
		var response map[string]json.RawMessage
		if sonic.Unmarshal(raw, &response) == nil {
			responseID = firstString(rawStringValue(response["id"]), rawStringValue(response["response_id"]))
			responseModel = rawStringValue(response["model"])
		}
	}
	evt.ResponseID = firstString(rawStringValue(probe["response_id"]), rawStringValue(probe["id"]), responseID)
	evt.ProviderResponseID = evt.ResponseID
	evt.Model = firstString(rawStringValue(probe["model"]), responseModel)
	evt.ItemID = firstString(rawStringValue(probe["item_id"]), rawStringValue(probe["output_item_id"]))
	evt.OutputIndex = rawIntValue(probe["output_index"])
	evt.ContentIndex = rawIntValue(probe["content_index"])
	evt.SequenceNumber = int64(rawIntValue(firstPresentRaw(probe, "sequence_number", "sequence")))
}

func rawIntValue(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var n int
	if sonic.Unmarshal(raw, &n) == nil {
		return n
	}
	var f float64
	if sonic.Unmarshal(raw, &f) == nil {
		return int(f)
	}
	return 0
}

func firstPresentRaw(probe map[string]json.RawMessage, keys ...string) json.RawMessage {
	for _, key := range keys {
		if raw, ok := probe[key]; ok {
			return raw
		}
	}
	return nil
}

func responsesTerminalStopReason(evt *canonical.StreamEvent) string {
	if evt == nil {
		return ""
	}
	if evt.Delta != nil && evt.Delta.StopReason != "" {
		return reverseResponsesStopReason(evt.Delta.StopReason)
	}
	if strings.TrimSpace(evt.FinishReason) != "" {
		return reverseResponsesStopReason(canonical.StopReason(evt.FinishReason))
	}
	return ""
}

func terminalResponseStopReason(probe map[string]json.RawMessage) (canonical.StopReason, error) {
	reason := rawStringValue(probe["finish_reason"])
	if reason == "" {
		reason = rawStringValue(probe["stop_reason"])
	}
	if reason != "" {
		return mapResponsesStopReason(reason), nil
	}
	var response struct {
		Status            string `json:"status"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Output []struct {
			Type string `json:"type"`
		} `json:"output"`
	}
	raw := probe["response"]
	if len(raw) == 0 {
		return canonical.StopReasonEnd, nil
	}
	if err := sonic.Unmarshal(raw, &response); err != nil {
		return "", fmt.Errorf("decode response.completed response: %w", err)
	}
	incompleteReason := ""
	if response.IncompleteDetails != nil {
		incompleteReason = response.IncompleteDetails.Reason
	}
	outputTypes := make([]string, 0, len(response.Output))
	for _, item := range response.Output {
		outputTypes = append(outputTypes, item.Type)
	}
	return responsesStopReason(response.Status, incompleteReason, outputTypes), nil
}

func mapResponsesStopReason(reason string) canonical.StopReason {
	switch reason {
	case "stop", "end_turn":
		return canonical.StopReasonEnd
	case "length", "max_tokens":
		return canonical.StopReasonMaxTokens
	case "tool_calls", "tool_use":
		return canonical.StopReasonToolUse
	default:
		return canonical.StopReason(reason)
	}
}

func incompleteResponseStopReason(raw json.RawMessage) canonical.StopReason {
	if len(raw) == 0 {
		return canonical.StopReasonEnd
	}
	var response struct {
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
	}
	if err := sonic.Unmarshal(raw, &response); err != nil {
		return canonical.StopReasonEnd
	}
	if response.IncompleteDetails != nil && response.IncompleteDetails.Reason == "max_output_tokens" {
		return canonical.StopReasonMaxTokens
	}
	return canonical.StopReasonEnd
}

func reverseResponsesStopReason(reason canonical.StopReason) string {
	switch reason {
	case canonical.StopReasonEnd:
		return "stop"
	case canonical.StopReasonMaxTokens:
		return "length"
	case canonical.StopReasonToolUse:
		return "tool_calls"
	case canonical.StopReasonStop:
		return "stop"
	default:
		return string(reason)
	}
}

func parseResponsesUsageFromResponse(raw json.RawMessage) *canonical.Usage {
	if len(raw) == 0 {
		return nil
	}
	usage, err := canonicalUsageFromResponseBody(raw)
	if err != nil {
		return nil
	}
	return &usage
}

func parseResponsesStreamError(probe map[string]json.RawMessage) *canonical.StreamError {

	if rawResp, ok := probe["response"]; ok {
		var resp struct {
			Error *struct {
				Type    string `json:"type"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if sonic.Unmarshal(rawResp, &resp) == nil && resp.Error != nil {
			return &canonical.StreamError{Type: firstString(resp.Error.Type, resp.Error.Code), Code: resp.Error.Code, Message: resp.Error.Message}
		}
	}
	if rawErr, ok := probe["error"]; ok {
		var errData struct {
			Type    string `json:"type"`
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		if sonic.Unmarshal(rawErr, &errData) == nil {
			return &canonical.StreamError{Type: errData.Type, Code: errData.Code, Message: errData.Message}
		}
	}

	return &canonical.StreamError{
		Code:    rawStringValue(probe["code"]),
		Message: firstString(rawStringValue(probe["message"]), "responses stream failed"),
	}
}

func collectText(blocks []canonical.ContentBlock) string {
	var parts []string
	for _, block := range blocks {
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func filterNonEmpty(parts []string) []string {
	out := parts[:0]
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			out = append(out, part)
		}
	}
	return out
}

func rawString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if err := sonic.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

func encodeOpenAIResponsesEffort(raw string, modelEfforts []string) string {
	effort, _ := effortlevel.Resolve(canonical.NormalizeEffort(raw), modelEfforts)
	return effort
}

var _ = time.Now
