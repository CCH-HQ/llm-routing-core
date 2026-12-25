// Package anthropic provides anthropic primitives.
package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	"github.com/CCH-HQ/llm-routing-core/convert/effortlevel"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
	"github.com/CCH-HQ/llm-routing-core/protocol/schemautil"
)

type Adapter struct {
	endpoint string
}

func NewAdapter() *Adapter { return &Adapter{} }

func (a *Adapter) Name() string { return "anthropic" }
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true, Streaming: true}
}

// ForEndpoint handles for endpoint.
func (a *Adapter) ForEndpoint(key string) (protocol.Adapter, error) {
	return &Adapter{endpoint: strings.TrimSpace(key)}, nil
}

func (a *Adapter) isVertexMessages() bool {
	return a != nil && a.endpoint == anthropicmessages.VertexAnthropicMessagesEndpoint
}

func (a *Adapter) isVertexCountTokens() bool {
	return a != nil && a.endpoint == anthropicmessages.VertexAnthropicCountTokensEndpoint
}

type anthropicRequest struct {
	AnthropicVersion string             `json:"anthropic_version,omitempty"`
	Model            string             `json:"model,omitempty"`
	Messages         []anthropicMessage `json:"messages"`
	System           json.RawMessage    `json:"system,omitempty"`
	Stream           bool               `json:"stream,omitempty"`
	MaxTokens        int                `json:"max_tokens"`
	Temperature      *float64           `json:"temperature,omitempty"`
	TopP             *float64           `json:"top_p,omitempty"`
	StopSequences    []string           `json:"stop_sequences,omitempty"`

	Container    json.RawMessage        `json:"container,omitempty"`
	CacheControl *anthropicCacheControl `json:"cache_control,omitempty"`
	Thinking     *anthropicThinking     `json:"thinking,omitempty"`
	Tools        []anthropicTool        `json:"tools,omitempty"`
	ToolChoice   json.RawMessage        `json:"tool_choice,omitempty"`
	Metadata     map[string]string      `json:"metadata,omitempty"`
	OutputConfig *anthropicOutputConfig `json:"output_config,omitempty"`
	ServiceTier  string                 `json:"service_tier,omitempty"`
}

type anthropicThinking struct {
	Type         string `json:"type,omitempty"`
	Display      string `json:"display,omitempty"`
	BudgetTokens int    `json:"budget_tokens,omitempty"`
}

type anthropicOutputConfig struct {
	Effort string          `json:"effort,omitempty"`
	Format json.RawMessage `json:"format,omitempty"`
}

const anthropicLegacyMinBudgetTokens = 1024

var anthropicLegacyEffortBudgetTable = map[string]int{
	canonical.EffortNone:    0,
	canonical.EffortMinimal: 1024,
	canonical.EffortLow:     1024,
	canonical.EffortMedium:  4096,
	canonical.EffortHigh:    8192,
	canonical.EffortXHigh:   16384,
	canonical.EffortMax:     24000,
}

var anthropicOutputEfforts = effortlevel.AnthropicOutput()

type anthropicCacheControl struct {
	Type string `json:"type,omitempty"`
	TTL  string `json:"ttl,omitempty"`
}

type anthropicMessage struct {
	Role         string                 `json:"role"`
	Content      json.RawMessage        `json:"content"`
	ClearAt      string                 `json:"clear_at,omitempty"`
	OutputConfig *anthropicOutputConfig `json:"output_config,omitempty"`
}

type anthropicContentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`

	Thinking  *string          `json:"thinking,omitempty"`
	Signature string           `json:"signature,omitempty"`
	Data      string           `json:"data,omitempty"`
	Source    *anthropicSource `json:"source,omitempty"`
	ID        string           `json:"id,omitempty"`
	Name      string           `json:"name,omitempty"`
	Input     json.RawMessage  `json:"input,omitempty"`
	ToolUseID string           `json:"tool_use_id,omitempty"`
	Content   json.RawMessage  `json:"content,omitempty"`
	IsError   bool             `json:"is_error,omitempty"`
	Tool      json.RawMessage  `json:"tool,omitempty"`

	Citations json.RawMessage `json:"citations,omitempty"`

	CacheControl compactJSON `json:"cache_control,omitempty"`
}

type compactJSON json.RawMessage

// UnmarshalJSON handles unmarshal JSON.
func (c *compactJSON) UnmarshalJSON(data []byte) error {
	var buf bytes.Buffer
	if err := json.Compact(&buf, data); err != nil {
		return fmt.Errorf("anthropic: compact cache_control: %w", err)
	}
	*c = buf.Bytes()
	return nil
}

// MarshalJSON handles marshal JSON.
func (c compactJSON) MarshalJSON() ([]byte, error) {
	return json.RawMessage(c).MarshalJSON()
}

const BlockCacheControlField = "provider.anthropic.block.cache_control"

const BlockContainerUploadField = "provider.anthropic.block.container_upload"

const BlockToolChangeField = "provider.anthropic.block.tool_change"

const MessageClearAtField = "provider.anthropic.message.clear_at"

const MessageOutputEffortField = "provider.anthropic.message.output_effort"

const ContentTypeSystemOptions = canonical.ContentTypeAnthropicSystemOptions

func withBlockCacheControl(cb canonical.ContentBlock, cacheControl compactJSON) canonical.ContentBlock {
	if len(cacheControl) == 0 {
		return cb
	}
	fields := make(map[string]any, len(cb.ProviderScopedFields)+1)
	maps.Copy(fields, cb.ProviderScopedFields)
	fields[BlockCacheControlField] = string(cacheControl)
	cb.ProviderScopedFields = fields
	return cb
}

func blockCacheControl(cb canonical.ContentBlock) compactJSON {
	raw, _ := cb.ProviderScopedFields[BlockCacheControlField].(string)
	if raw == "" {
		return nil
	}
	return compactJSON(raw)
}

type anthropicSource struct {
	Type      string `json:"type,omitempty"`
	MediaType string `json:"media_type,omitempty"`
	Data      string `json:"data,omitempty"`
	URL       string `json:"url,omitempty"`
	FileID    string `json:"file_id,omitempty"`
}

type anthropicTool struct {
	Type           string         `json:"type,omitempty"`
	Name           string         `json:"name"`
	Description    string         `json:"description,omitempty"`
	InputSchema    map[string]any `json:"input_schema,omitempty"`
	MaxUses        *int           `json:"max_uses,omitempty"`
	AllowedDomains []string       `json:"allowed_domains,omitempty"`
	BlockedDomains []string       `json:"blocked_domains,omitempty"`
	AllowedCallers []string       `json:"allowed_callers,omitempty"`
	UserLocation   map[string]any `json:"user_location,omitempty"`
	DeferLoading   *bool          `json:"defer_loading,omitempty"`
	Strict         *bool          `json:"strict,omitempty"`

	CacheControl compactJSON `json:"cache_control,omitempty"`
}

type anthropicResponse struct {
	ID           string                  `json:"id"`
	Type         string                  `json:"type"`
	Role         string                  `json:"role"`
	Content      []anthropicContentBlock `json:"content"`
	Model        string                  `json:"model"`
	StopReason   string                  `json:"stop_reason"`
	StopSequence *string                 `json:"stop_sequence,omitempty"`
	Usage        anthropicUsage          `json:"usage"`

	Diagnostics json.RawMessage `json:"diagnostics,omitempty"`
}

const DiagnosticsField = "provider.anthropic.diagnostics"

type anthropicUsage struct {
	InputTokens              int                     `json:"input_tokens"`
	OutputTokens             int                     `json:"output_tokens"`
	TotalTokens              *int                    `json:"total_tokens,omitempty"`
	CacheCreationInputTokens int                     `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     int                     `json:"cache_read_input_tokens,omitempty"`
	CacheCreation            *anthropicCacheCreation `json:"cache_creation,omitempty"`
	ServerToolUse            *anthropicServerToolUse `json:"server_tool_use,omitempty"`

	OutputTokensDetails *anthropicOutputTokensDetails `json:"output_tokens_details,omitempty"`

	Iterations []anthropicUsageIteration `json:"iterations,omitempty"`
}

type anthropicUsageIteration struct {
	Type                     string `json:"type"`
	Model                    string `json:"model,omitempty"`
	InputTokens              int    `json:"input_tokens"`
	OutputTokens             int    `json:"output_tokens"`
	CacheCreationInputTokens int    `json:"cache_creation_input_tokens,omitempty"`
	CacheReadInputTokens     int    `json:"cache_read_input_tokens,omitempty"`
}

const anthropicIterationAdvisor = "advisor_message"

func addAdvisorIterations(out *canonical.Usage, iterations []anthropicUsageIteration) {
	for _, it := range iterations {
		if it.Type != anthropicIterationAdvisor {
			continue
		}
		read := int64(it.CacheReadInputTokens)
		write := int64(it.CacheCreationInputTokens)
		out.AdvisorInputTokens += int64(it.InputTokens) + read + write
		out.AdvisorOutputTokens += int64(it.OutputTokens)
		out.AdvisorCacheReadTokens += read
		out.AdvisorCacheWriteTokens += write
	}
}

type anthropicOutputTokensDetails struct {
	ThinkingTokens int `json:"thinking_tokens"`
}

type anthropicCacheCreation struct {
	Ephemeral5mInputTokens int `json:"ephemeral_5m_input_tokens"`
	Ephemeral1hInputTokens int `json:"ephemeral_1h_input_tokens"`
}

type anthropicServerToolUse struct {
	WebSearchRequests int `json:"web_search_requests,omitempty"`
	WebFetchRequests  int `json:"web_fetch_requests,omitempty"`
}

func canonicalUsageOf(usage anthropicUsage) canonical.Usage {
	write := int64(usage.CacheCreationInputTokens)
	var write5m, write1h int64
	if usage.CacheCreation != nil {
		write1h = int64(usage.CacheCreation.Ephemeral1hInputTokens)
		write = max(write, int64(usage.CacheCreation.Ephemeral5mInputTokens)+write1h)
		write5m = write - write1h
	}
	read := int64(usage.CacheReadInputTokens)
	out := canonical.Usage{
		InputTokens:        int64(usage.InputTokens) + read + write,
		OutputTokens:       int64(usage.OutputTokens),
		CacheReadTokens:    read,
		CacheWriteTokens:   write,
		CacheWriteTokens5m: write5m,
		CacheWriteTokens1h: write1h,
	}
	if usage.OutputTokensDetails != nil {
		out.ReasoningTokens = int64(usage.OutputTokensDetails.ThinkingTokens)
	}
	if usage.ServerToolUse != nil {
		out.WebSearchCalls = int64(usage.ServerToolUse.WebSearchRequests)
		out.WebFetchCalls = int64(usage.ServerToolUse.WebFetchRequests)
	}
	if usage.TotalTokens != nil {
		out.TotalTokens = int64(*usage.TotalTokens)
	}
	addAdvisorIterations(&out, usage.Iterations)
	return out
}

func anthropicUsageOf(usage canonical.Usage) anthropicUsage {
	read := usage.CacheReadTokens
	if read == 0 {
		read = usage.CachedInputTokens
	}
	write := max(usage.CacheWriteTokens, usage.CacheWriteTokens5m+usage.CacheWriteTokens1h)
	out := anthropicUsage{
		InputTokens:              int(max(usage.InputTokens-read-write, 0)),
		OutputTokens:             int(usage.OutputTokens),
		CacheCreationInputTokens: int(write),
		CacheReadInputTokens:     int(read),
	}
	if usage.CacheWriteTokens5m > 0 || usage.CacheWriteTokens1h > 0 {
		out.CacheCreation = &anthropicCacheCreation{
			Ephemeral5mInputTokens: int(usage.CacheWriteTokens5m),
			Ephemeral1hInputTokens: int(usage.CacheWriteTokens1h),
		}
	}
	if usage.WebSearchCalls > 0 || usage.WebFetchCalls > 0 {
		out.ServerToolUse = &anthropicServerToolUse{
			WebSearchRequests: int(usage.WebSearchCalls),
			WebFetchRequests:  int(usage.WebFetchCalls),
		}
	}
	if usage.ReasoningTokens > 0 {
		out.OutputTokensDetails = &anthropicOutputTokensDetails{ThinkingTokens: int(usage.ReasoningTokens)}
	}
	return out
}

func anthropicUsageMap(usage canonical.Usage) map[string]any {
	wire := anthropicUsageOf(usage)
	out := map[string]any{
		"input_tokens":                wire.InputTokens,
		"output_tokens":               wire.OutputTokens,
		"cache_creation_input_tokens": wire.CacheCreationInputTokens,
		"cache_read_input_tokens":     wire.CacheReadInputTokens,
	}
	if wire.CacheCreation != nil {
		out["cache_creation"] = wire.CacheCreation
	}
	if wire.ServerToolUse != nil {
		out["server_tool_use"] = wire.ServerToolUse
	}
	if wire.OutputTokensDetails != nil {
		out["output_tokens_details"] = wire.OutputTokensDetails
	}
	return out
}

// --- DecodeRequest ---

func (a *Adapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	var raw anthropicRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("anthropic decode: %w", err)
	}
	var probe map[string]json.RawMessage
	_ = sonic.Unmarshal(body, &probe)

	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          "conversation.anthropic_messages.create",
		InboundSDKType:       "anthropic",
		InboundRequestFormat: "Anthropic Messages",
		InboundEndpointType:  "conversation",
		InboundOperation:     "conversation.anthropic_messages.create",
		Transport:            "http",
		ClientFormat:         canonical.FormatAnthropic,
		Model:                raw.Model,
		Stream:               raw.Stream,
		MaxTokens:            raw.MaxTokens,
		Temperature:          raw.Temperature,
		TopP:                 raw.TopP,
		Stop:                 raw.StopSequences,
		Metadata:             raw.Metadata,
		ServiceTier:          raw.ServiceTier,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, body)
	if raw.Thinking != nil {
		req.Reasoning = &canonical.ReasoningConfig{
			Mode:    strings.TrimSpace(raw.Thinking.Type),
			Display: strings.TrimSpace(raw.Thinking.Display),
		}
		switch req.Reasoning.Mode {
		case "enabled":
			enabled := true
			req.Reasoning.Enabled = &enabled
		case "disabled":
			enabled := false
			req.Reasoning.Enabled = &enabled
		case "adaptive":

		}
		if raw.Thinking.BudgetTokens > 0 || rawThinkingHasKey(probe, "budget_tokens") {
			req.Reasoning.BudgetTokens = &raw.Thinking.BudgetTokens
		}
	}
	if raw.OutputConfig != nil {
		if len(raw.OutputConfig.Format) > 0 {
			req.ResponseFormat = parseAnthropicResponseFormat(raw.OutputConfig.Format)
		}
		if normalized := canonical.NormalizeEffort(raw.OutputConfig.Effort); normalized != "" {
			if req.Reasoning == nil {
				req.Reasoning = &canonical.ReasoningConfig{}
			}
			req.Reasoning.Effort = normalized
		}
	}

	if rawUserID := strings.TrimSpace(raw.Metadata["user_id"]); rawUserID != "" {
		var userIDProbe map[string]any
		if sonic.Unmarshal([]byte(rawUserID), &userIDProbe) == nil {
			if sid, _ := userIDProbe["session_id"].(string); strings.TrimSpace(sid) != "" {
				req.Session.ID = strings.TrimSpace(sid)
			}
		}
	}
	if raw.CacheControl != nil {
		req.Cache.PromptCacheRetention = raw.CacheControl.TTL
	}

	if len(raw.System) > 0 {
		var systemStr string
		if sonic.Unmarshal(raw.System, &systemStr) == nil {
			req.SystemPrompt = systemStr
			req.SystemInstruction = canonical.SystemInstruction{
				Blocks:         []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: systemStr}},
				NativeCarrier:  "system",
				SourceLocation: "$.system",
			}
		} else {
			var blocks []anthropicContentBlock
			if err := sonic.Unmarshal(raw.System, &blocks); err == nil {
				for _, b := range blocks {
					if b.Type == "text" {
						block := withBlockCacheControl(canonical.ContentBlock{
							Type: canonical.ContentTypeText,
							Text: b.Text,
						}, b.CacheControl)
						req.SystemBlocks = append(req.SystemBlocks, block)
						req.SystemInstruction.Blocks = append(req.SystemInstruction.Blocks, block)
						req.SystemInstruction.NativeCarrier = "system"
						req.SystemInstruction.SourceLocation = "$.system"
					}
				}
			}
		}
	}

	for _, msg := range raw.Messages {
		cm := canonical.Message{Role: canonical.Role(msg.Role)}

		var contentStr string
		if sonic.Unmarshal(msg.Content, &contentStr) == nil {
			cm.Content = []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: contentStr}}
		} else {
			var blocks []anthropicContentBlock
			if err := sonic.Unmarshal(msg.Content, &blocks); err != nil {
				return nil, fmt.Errorf("anthropic decode message content: %w", err)
			}
			for _, b := range blocks {
				cb := a.decodeContentBlock(b)
				cm.Content = append(cm.Content, cb)
			}
		}
		if msg.Role == "system" {
			clearAt := strings.TrimSpace(msg.ClearAt)
			effort := ""
			if msg.OutputConfig != nil {
				effort = strings.TrimSpace(msg.OutputConfig.Effort)
			}
			if (clearAt != "" || effort != "") && len(cm.Content) == 0 {
				cm.Content = []canonical.ContentBlock{{Type: ContentTypeSystemOptions}}
			}
			if clearAt != "" {
				for i := range cm.Content {
					cm.Content[i] = withBlockScopedField(cm.Content[i], MessageClearAtField, clearAt)
				}
			}
			if effort != "" {
				last := len(cm.Content) - 1
				cm.Content[last] = withBlockScopedField(cm.Content[last], MessageOutputEffortField, effort)
			}
		}

		req.Messages = append(req.Messages, cm)
	}

	for _, t := range raw.Tools {
		toolType := strings.TrimSpace(t.Type)
		if toolType == "" && t.InputSchema != nil {
			toolType = "function"
		}
		config := map[string]any{}
		if t.MaxUses != nil {
			config["max_uses"] = *t.MaxUses
		}
		if len(t.AllowedDomains) > 0 {
			config["allowed_domains"] = append([]string(nil), t.AllowedDomains...)
		}
		if len(t.BlockedDomains) > 0 {
			config["blocked_domains"] = append([]string(nil), t.BlockedDomains...)
		}
		if len(t.AllowedCallers) > 0 {
			config["allowed_callers"] = append([]string(nil), t.AllowedCallers...)
		}
		if len(t.UserLocation) > 0 {
			config["user_location"] = cloneToolConfigMap(t.UserLocation)
		}
		if t.DeferLoading != nil {
			config["defer_loading"] = *t.DeferLoading
		}
		if t.Strict != nil {
			config["strict"] = *t.Strict
		}
		tool := canonical.Tool{
			Type:        toolType,
			Name:        t.Name,
			Description: t.Description,
			Parameters:  schemautil.LowercaseTypes(t.InputSchema),
			Config:      emptyMapAsNil(config),
		}
		if len(t.CacheControl) > 0 {
			tool.ProviderScopedFields = map[string]any{BlockCacheControlField: string(t.CacheControl)}
		}
		req.Tools = append(req.Tools, tool)
	}

	if len(raw.ToolChoice) > 0 {
		req.ToolChoice = decodeToolChoice(raw.ToolChoice)
	}

	req.HeaderHints.AnthropicVersion = headers.Get("anthropic-version")
	req.HeaderHints.AnthropicBeta = append(req.HeaderHints.AnthropicBeta, anthropicBetaValues(headers)...)
	jsonfacts.MarkRequestMappings(req, probe, "$", []jsonfacts.RequestMapping{
		{Key: "model", Mapping: "request.model.name"},
		{Key: "messages", Mapping: "conversation.messages"},
		{Key: "system", Mapping: "conversation.system_instruction"},
		{Key: "stream", Mapping: "stream.enabled"},
		{Key: "max_tokens", Mapping: "generation.max_output_tokens"},
		{Key: "temperature", Mapping: "generation.temperature"},
		{Key: "top_p", Mapping: "generation.top_p"},
		{Key: "stop_sequences", Mapping: "generation.stop_sequences"},
		{Key: "tools", Mapping: "tool.definitions"},
		{Key: "tool_choice", Mapping: "tool.choice"},
		{Key: "metadata", Mapping: "request.metadata"},
		{Key: "cache_control", Mapping: "cache.prompt_cache_retention"},
		{Key: "service_tier", Mapping: "request.service_tier"},
	})
	if rawThinking, ok := probe["thinking"]; ok {
		var thinking map[string]json.RawMessage
		if sonic.Unmarshal(rawThinking, &thinking) == nil {
			jsonfacts.MarkRequestMappings(req, thinking, "$.thinking", []jsonfacts.RequestMapping{
				{Key: "type", Mapping: "reasoning.mode"},
				{Key: "display", Mapping: "reasoning.display"},
				{Key: "budget_tokens", Mapping: "reasoning.budget_tokens"},
			})
			if rawType, ok := thinking["type"]; ok {
				req.MarkPresentRaw("reasoning.enabled", "$.thinking.type", rawType)
			}
		}
	}
	if headers.Get("anthropic-version") != "" || headers.Get("anthropic-beta") != "" {
		req.MarkExtracted("header.provider_protocol", "$.headers.anthropic")
	}
	if rawCacheControl, ok := probe["cache_control"]; ok {
		var cacheControl map[string]json.RawMessage
		if sonic.Unmarshal(rawCacheControl, &cacheControl) == nil {
			jsonfacts.MarkRequestMappings(req, cacheControl, "$.cache_control", []jsonfacts.RequestMapping{
				{Key: "ttl", Mapping: "cache.prompt_cache_retention"},
			})
		}
	}
	if rawOutputConfig, ok := probe["output_config"]; ok {
		var outputConfig map[string]json.RawMessage
		if sonic.Unmarshal(rawOutputConfig, &outputConfig) == nil {
			jsonfacts.MarkRequestMappings(req, outputConfig, "$.output_config", []jsonfacts.RequestMapping{
				{Key: "format", Mapping: "response.format"},
				{Key: "effort", Mapping: "reasoning.effort"},
			})
		}
	}
	jsonfacts.AddProviderScopedFields(req, jsonfacts.ProviderScopedSpecsFromProbe(probe, anthropicProviderScopedMappings()))
	jsonfacts.AddUnknownFields(req, jsonfacts.UnknownSpecsFromProbe(probe, knownAnthropicMessagesRequestKey))
	req.ProjectSystemInstruction()

	return req, nil
}

const anthropicDefaultMaxTokens = 4096

// --- EncodeRequest ---

func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {

	if req.TokenCount != nil || req.Operation == canonical.OperationCountTokens {
		return encodeAnthropicCountTokensRequest(req, a.isVertexCountTokens())
	}
	maxTokens := req.MaxTokens

	if maxTokens <= 0 && !req.Presence.ContainsKind("generation.max_output_tokens", canonical.PresenceKindZero) {
		maxTokens = anthropicDefaultMaxTokens
	}
	ar := anthropicRequest{
		Model:       req.Model,
		Stream:      req.Stream,
		MaxTokens:   maxTokens,
		Metadata:    req.Metadata,
		ServiceTier: strings.TrimSpace(req.ServiceTier),
	}
	if a.isVertexMessages() {
		ar.Model = ""
		ar.AnthropicVersion = anthropicmessages.DefaultVertexAnthropicVersion
	}
	if req.Temperature != nil {
		ar.Temperature = req.Temperature
	}
	if req.TopP != nil {
		ar.TopP = req.TopP
	}
	if len(req.Stop) > 0 {
		ar.StopSequences = req.Stop
	}
	var outputConfigEffort string
	if req.Reasoning != nil {
		ar.Thinking, outputConfigEffort = encodeAnthropicThinking(req.Reasoning, req.Model, req.ModelReasoningEfforts)
		req.AuditReasoningEffortResolved("output_config.effort", canonical.NormalizeEffort(req.Reasoning.Effort), outputConfigEffort)
	}
	if req.ResponseFormat != nil {
		ar.OutputConfig = &anthropicOutputConfig{Format: encodeAnthropicResponseFormat(req.ResponseFormat)}
	}
	if outputConfigEffort != "" {
		if ar.OutputConfig == nil {
			ar.OutputConfig = &anthropicOutputConfig{}
		}
		ar.OutputConfig.Effort = outputConfigEffort
	}
	if strings.TrimSpace(req.Cache.PromptCacheRetention) != "" {
		ar.CacheControl = &anthropicCacheControl{
			Type: "ephemeral",
			TTL:  strings.TrimSpace(req.Cache.PromptCacheRetention),
		}
	}

	system, messages, err := buildAnthropicSystemAndMessages(req)
	if err != nil {
		return nil, err
	}
	ar.System, ar.Messages = system, messages

	// tools
	ar.Tools = encodeAnthropicTools(req)

	// tool_choice
	if req.ToolChoice != nil {
		ar.ToolChoice = encodeToolChoice(req.ToolChoice)
	}

	data, err := jsonfacts.Encode.Marshal(ar)
	if err != nil {
		return nil, err
	}
	if data, err = applyAnthropicPresence(req, data); err != nil {
		return nil, err
	}
	return writeRequestDiagnostics(req, data)
}

func writeRequestDiagnostics(req *canonical.Request, body []byte) ([]byte, error) {
	diagnostics, ok := req.ProviderScopedFields[DiagnosticsField]
	if !ok {
		return body, nil
	}
	raw, err := jsonfacts.Encode.Marshal(diagnostics)
	if err != nil {
		return nil, fmt.Errorf("anthropic: encode diagnostics: %w", err)
	}
	return sjson.SetRawBytes(body, "diagnostics", raw)
}

func buildAnthropicSystemAndMessages(req *canonical.Request) (json.RawMessage, []anthropicMessage, error) {
	var systemTextParts []string
	if strings.TrimSpace(req.SystemPrompt) != "" {
		systemTextParts = append(systemTextParts, strings.TrimSpace(req.SystemPrompt))
	}
	var systemBlocks []anthropicContentBlock
	for _, b := range req.SystemBlocks {
		if strings.TrimSpace(b.Text) == "" {
			continue
		}
		systemBlocks = append(systemBlocks, anthropicContentBlock{Type: "text", Text: b.Text, CacheControl: blockCacheControl(b)})
	}

	var messages []anthropicMessage
	sawTurn := false
	for _, msg := range req.Messages {
		if msg.Role == canonical.RoleSystemInstruction && msg.Synthetic {
			continue
		}
		if isAnthropicInstructionRole(msg.Role) {
			effortOnly := isAnthropicEffortOnlySystem(msg)
			if msg.Role == canonical.RoleSystem && (sawTurn || effortOnly) {
				am, err := encodeAnthropicSystemMessage(msg)
				if err != nil {
					return nil, nil, err
				}
				messages = append(messages, am)
				continue
			}
			if text := strings.TrimSpace(collectContentText(msg.Content)); text != "" {
				systemTextParts = append(systemTextParts, text)
			}
			continue
		}
		sawTurn = true
		am := anthropicMessage{Role: anthropicWireMessageRole(msg.Role)}
		var blocks []anthropicContentBlock
		for _, cb := range msg.Content {
			if cb.Type == canonical.ContentTypeImage && anthropicModelDisallowsImageInput(req.Model) {
				blocks = append(blocks, anthropicContentBlock{Type: "text", Text: "[image input omitted: target model does not support image input]"})
				continue
			}
			if isServerToolBlock(cb) {

				if native, ok := nativeServerToolBlock(cb); ok {
					blocks = append(blocks, native)
				}
				continue
			}
			encoded, err := encodeContentBlock(cb)
			if err != nil {
				return nil, nil, err
			}
			blocks = append(blocks, encoded)
		}
		if len(blocks) == 0 {
			blocks = []anthropicContentBlock{{Type: "text", Text: ""}}
		}
		content, err := jsonfacts.Encode.Marshal(blocks)
		if err != nil {
			return nil, nil, fmt.Errorf("encode anthropic message content: %w", err)
		}
		am.Content = content
		messages = append(messages, am)
	}

	system, err := encodeAnthropicSystem(systemBlocks, systemTextParts)
	if err != nil {
		return nil, nil, err
	}
	return system, messages, nil
}

func encodeAnthropicSystem(blocks []anthropicContentBlock, textParts []string) (json.RawMessage, error) {
	if len(blocks) == 0 && len(textParts) == 0 {
		return nil, nil
	}
	var value any
	if len(blocks) > 0 {
		seen := make(map[string]struct{}, len(blocks))
		for _, block := range blocks {
			seen[strings.TrimSpace(block.Text)] = struct{}{}
		}
		for _, text := range dedupeOrderedStrings(textParts) {
			if _, dup := seen[text]; dup {
				continue
			}
			blocks = append(blocks, anthropicContentBlock{Type: "text", Text: text})
		}
		value = blocks
	} else {
		value = strings.Join(dedupeOrderedStrings(textParts), "\n\n")
	}
	system, err := jsonfacts.Encode.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encode anthropic system: %w", err)
	}
	return system, nil
}

func encodeAnthropicTools(req *canonical.Request) []anthropicTool {
	var tools []anthropicTool
	for _, t := range req.Tools {
		at := anthropicTool{
			Type:        anthropicToolType(t.Type),
			Name:        t.Name,
			Description: t.Description,
			InputSchema: schemautil.LowercaseTypes(t.Parameters),
		}
		if at.Type == "function" {
			at.Type = ""
		}
		if at.Type != "" {
			at.InputSchema = nil
			at.MaxUses = intFromToolConfig(t.Config, "max_uses")
			at.AllowedDomains = stringSliceFromToolConfig(t.Config, "allowed_domains")
			at.BlockedDomains = stringSliceFromToolConfig(t.Config, "blocked_domains")
			at.AllowedCallers = stringSliceFromToolConfig(t.Config, "allowed_callers")
			at.UserLocation = mapFromToolConfig(t.Config, "user_location")
			at.DeferLoading = boolFromToolConfig(t.Config, "defer_loading")
			at.Strict = boolFromToolConfig(t.Config, "strict")
		} else if req.ClientFormat == canonical.FormatAnthropic {

			at.AllowedCallers = stringSliceFromToolConfig(t.Config, "allowed_callers")
			at.DeferLoading = boolFromToolConfig(t.Config, "defer_loading")
			at.Strict = boolFromToolConfig(t.Config, "strict")
		}
		if raw, _ := t.ProviderScopedFields[BlockCacheControlField].(string); raw != "" {
			at.CacheControl = compactJSON(raw)
		}
		tools = append(tools, at)
	}
	return tools
}

// DecodeOperationResponse decodes operation response from wire format.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	resp, err := a.DecodeResponse(body, headers)
	if err != nil {
		return nil, err
	}
	if operationID == operationTokenCountCreate {
		resp.Resource.OperationID = operationTokenCountCreate
		if resp.ProviderScopedFields == nil {
			resp.ProviderScopedFields = map[string]any{}
		}
		resp.ProviderScopedFields[tokenCountTotalField] = resp.Usage.InputTokens
	}
	return resp, nil
}

// --- DecodeResponse ---

func (a *Adapter) DecodeResponse(body []byte, _ http.Header) (*canonical.Response, error) {
	var raw anthropicResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("anthropic decode response: %w", err)
	}

	var errCheck struct {
		Type  string `json:"type"`
		Error *struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if sonic.Unmarshal(body, &errCheck) == nil && errCheck.Type == "error" && errCheck.Error != nil {
		return nil, fmt.Errorf("anthropic error: %s: %s", errCheck.Error.Type, errCheck.Error.Message)
	}

	if raw.ID == "" && len(raw.Content) == 0 {
		var countRaw struct {
			InputTokens *int64 `json:"input_tokens"`
		}
		if sonic.Unmarshal(body, &countRaw) == nil && countRaw.InputTokens != nil {
			resp := &canonical.Response{
				Usage: canonical.Usage{
					InputTokens: *countRaw.InputTokens,
					TotalTokens: *countRaw.InputTokens,
				},
			}
			resp.MarkExtracted("usage.input_tokens", "$.input_tokens")
			return resp, nil
		}
	}

	resp := &canonical.Response{
		ID:                 raw.ID,
		Model:              raw.Model,
		FinalModel:         raw.Model,
		ProviderResponseID: raw.ID,
		StopReason:         mapStopReason(raw.StopReason),
		Usage:              canonicalUsageOf(raw.Usage),
	}
	resp.MarkExtracted("provider.response.id", "$.id")
	resp.MarkExtracted("response.model.name", "$.model")
	resp.MarkExtracted("usage.input_tokens", "$.usage.input_tokens")
	resp.MarkExtracted("usage.output_tokens", "$.usage.output_tokens")
	resp.MarkExtracted("usage.cache_tokens", "$.usage.cache_creation_input_tokens")

	msg := canonical.Message{Role: canonical.RoleAssistant}
	for _, block := range raw.Content {
		decoded := a.decodeContentBlock(block)
		if block.Type == "text" {
			citations, err := decodeAnthropicCitations(block.Citations)
			if err != nil {
				return nil, err
			}
			decoded.Citations = citations
		}
		msg.Content = append(msg.Content, decoded)
	}
	resp.Choices = []canonical.Choice{{Index: 0, Message: msg}}
	if diagnostics := bytes.TrimSpace(raw.Diagnostics); len(diagnostics) > 0 && !bytes.Equal(diagnostics, []byte("null")) {
		resp.ProviderScopedFields = map[string]any{DiagnosticsField: string(raw.Diagnostics)}
	}

	return resp, nil
}

type anthropicCitationFields struct {
	Type          string `json:"type"`
	URL           string `json:"url"`
	Title         string `json:"title"`
	DocumentTitle string `json:"document_title"`
	CitedText     string `json:"cited_text"`
}

func decodeAnthropicCitation(raw json.RawMessage) (canonical.Citation, error) {
	var fields anthropicCitationFields
	if err := sonic.Unmarshal(raw, &fields); err != nil {
		return canonical.Citation{}, fmt.Errorf("anthropic decode citation: %w", err)
	}
	return canonical.Citation{
		Type:           fields.Type,
		URL:            fields.URL,
		Title:          firstNonEmpty(fields.Title, fields.DocumentTitle),
		CitedText:      fields.CitedText,
		SourceProtocol: "anthropic",
		Raw:            append(json.RawMessage(nil), raw...),
	}, nil
}

func decodeAnthropicCitations(raw json.RawMessage) ([]canonical.Citation, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var items []json.RawMessage
	if err := sonic.Unmarshal(trimmed, &items); err != nil {
		return nil, fmt.Errorf("anthropic decode citations: %w", err)
	}
	out := make([]canonical.Citation, 0, len(items))
	for _, item := range items {
		citation, err := decodeAnthropicCitation(item)
		if err != nil {
			return nil, err
		}
		out = append(out, citation)
	}
	return out, nil
}

func encodeAnthropicCitations(citations []canonical.Citation) (json.RawMessage, error) {
	var items []json.RawMessage
	for _, citation := range citations {
		if raw, ok := citationRaw(citation); ok {
			items = append(items, raw)
		}
	}
	if len(items) == 0 {
		return nil, nil
	}
	encoded, err := sonic.Marshal(items)
	if err != nil {
		return nil, fmt.Errorf("anthropic encode citations: %w", err)
	}
	return encoded, nil
}

// --- EncodeResponse ---

func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if resp != nil && resp.Resource.OperationID == operationTokenCountCreate {
		return encodeAnthropicCountTokensResponse(resp)
	}

	msgID := strings.TrimSpace(resp.ID)

	if msgID == "" {
		msgID = generateMsgID()
	} else if !strings.HasPrefix(msgID, "msg_") {
		msgID = "msg_" + msgID
	}

	stopReason := reverseMapStopReason(resp.StopReason)

	if stopReason == "" {
		stopReason = "end_turn"
	}

	ar := anthropicResponse{
		ID:         msgID,
		Type:       "message",
		Role:       "assistant",
		Model:      resp.Model,
		StopReason: stopReason,
		Usage:      anthropicUsageOf(resp.Usage),

		Content: []anthropicContentBlock{},
	}
	if raw, _ := resp.ProviderScopedFields[DiagnosticsField].(string); raw != "" {
		ar.Diagnostics = json.RawMessage(raw)
	}

	if len(resp.Choices) > 0 {
		for _, cb := range resp.Choices[0].Message.Content {
			switch {
			case cb.Type == canonical.ContentTypeImage && cb.Image != nil:

				ar.Content = append(ar.Content, anthropicContentBlock{Type: "text", Text: generatedImageMarkdown(*cb.Image)})
			case isServerToolBlock(cb):
				block, err := encodeServerToolBlock(cb)
				if err != nil {
					return nil, err
				}
				ar.Content = append(ar.Content, block)
			case cb.Type == canonical.ContentTypeText:
				blocks, err := encodeTextWithCitations(cb)
				if err != nil {
					return nil, err
				}
				ar.Content = append(ar.Content, blocks...)
			default:
				block, err := encodeContentBlock(cb)
				if err != nil {
					return nil, err
				}
				ar.Content = append(ar.Content, block)
			}
		}
	}

	return sonic.Marshal(ar)
}

// --- Stream ---

func (a *Adapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	evt := &canonical.StreamEvent{RawEventType: eventType, RawData: data}

	switch eventType {
	case "message_start":
		evt.Type = canonical.StreamEventStart
		var wrapper struct {
			Message struct {
				ID    string         `json:"id"`
				Model string         `json:"model"`
				Usage anthropicUsage `json:"usage"`
			} `json:"message"`
		}
		if err := sonic.Unmarshal(data, &wrapper); err != nil {
			return nil, fmt.Errorf("anthropic decode message_start stream event: %w", err)
		}
		evt.ResponseID = wrapper.Message.ID
		evt.ProviderResponseID = wrapper.Message.ID
		evt.Model = wrapper.Message.Model
		evt.Usage = canonicalUsageFromAnthropicUsage(wrapper.Message.Usage)
		markAnthropicStreamUsage(evt, "$.message.usage", wrapper.Message.Usage)

	case "content_block_start":
		evt.Type = canonical.StreamEventStart
		var wrapper struct {
			Index        int                   `json:"index"`
			ContentBlock anthropicContentBlock `json:"content_block"`
		}
		if err := sonic.Unmarshal(data, &wrapper); err != nil {
			return nil, fmt.Errorf("anthropic decode content_block_start stream event: %w", err)
		}
		evt.Index = wrapper.Index
		if wrapper.ContentBlock.Type == "tool_use" {
			td := canonical.ToolCallDelta{
				ID:   wrapper.ContentBlock.ID,
				Name: wrapper.ContentBlock.Name,
			}
			evt.Delta = &canonical.StreamDelta{ToolCall: &td}

			evt.ToolCallDelta = []canonical.ToolCallDelta{td}
		}

		content, err := a.blockStartContent(evt, wrapper.ContentBlock)
		if err != nil {
			return nil, err
		}
		if content != nil {
			events := []*canonical.StreamEvent{evt, content}
			canonical.MarkRawFrameSiblings(events)
			return events, nil
		}

	case "content_block_delta":
		evt.Type = canonical.StreamEventDelta
		var wrapper struct {
			Index int `json:"index"`
			Delta struct {
				Type        string          `json:"type"`
				Text        string          `json:"text,omitempty"`
				Thinking    string          `json:"thinking,omitempty"`
				Signature   string          `json:"signature,omitempty"`
				PartialJSON string          `json:"partial_json,omitempty"`
				Citation    json.RawMessage `json:"citation,omitempty"`
			} `json:"delta"`
			Usage anthropicUsage `json:"usage,omitempty"`
		}
		if err := sonic.Unmarshal(data, &wrapper); err != nil {
			return nil, fmt.Errorf("anthropic decode content_block_delta stream event: %w", err)
		}
		evt.Index = wrapper.Index
		switch wrapper.Delta.Type {
		case "text_delta":
			evt.Delta = &canonical.StreamDelta{Text: wrapper.Delta.Text}
			evt.ContentDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: wrapper.Delta.Text}}
			evt.MarkExtracted("content.text", "$.delta.text")
		case "input_json_delta":
			evt.Delta = &canonical.StreamDelta{
				ToolCall: &canonical.ToolCallDelta{Arguments: wrapper.Delta.PartialJSON},
			}
			evt.ToolCallDelta = []canonical.ToolCallDelta{*evt.Delta.ToolCall}
			evt.MarkExtracted("tool.call.delta", "$.delta.partial_json")
		case "thinking_delta", "signature_delta":
			text := firstNonEmpty(wrapper.Delta.Thinking, wrapper.Delta.Text, wrapper.Delta.PartialJSON)
			evt.ReasoningDelta = []canonical.ContentBlock{{
				Type:      canonical.ContentTypeReasoning,
				Text:      text,
				Reasoning: a.reasoningContent(text, wrapper.Delta.Signature, ""),
			}}
			evt.SubEvents = append(evt.SubEvents, canonical.StreamSubEvent{Type: "reasoning_delta", Index: evt.Index})
			evt.MarkExtracted("reasoning.delta", "$.delta.thinking")
		case "citations_delta":
			if len(wrapper.Delta.Citation) > 0 {
				citation, err := decodeAnthropicCitation(wrapper.Delta.Citation)
				if err != nil {
					return nil, err
				}
				evt.Citations = []canonical.Citation{citation}
			}
		}
		if usage := canonicalUsageFromAnthropicUsage(wrapper.Usage); usage != nil {
			evt.Usage = usage
			markAnthropicStreamUsage(evt, "$.usage", wrapper.Usage)
		}
		evt.MarkExtracted("stream.event", "$.type")

	case "content_block_stop":
		if err := validateAnthropicStreamPayload(eventType, data); err != nil {
			return nil, err
		}

		evt.Type = canonical.StreamEventDelta

	case "message_delta":
		evt.Type = canonical.StreamEventDelta
		var wrapper struct {
			Delta struct {
				StopReason string `json:"stop_reason"`
			} `json:"delta"`
			Usage anthropicUsage `json:"usage"`
		}
		if err := sonic.Unmarshal(data, &wrapper); err != nil {
			return nil, fmt.Errorf("anthropic decode message_delta stream event: %w", err)
		}
		evt.Delta = &canonical.StreamDelta{
			StopReason: mapStopReason(wrapper.Delta.StopReason),
		}
		evt.Usage = canonicalUsageFromAnthropicUsage(wrapper.Usage)
		markAnthropicStreamUsage(evt, "$.usage", wrapper.Usage)

	case "message_stop":
		if err := validateAnthropicStreamPayload(eventType, data); err != nil {
			return nil, err
		}
		evt.Type = canonical.StreamEventDone

	case "ping":
		if err := validateAnthropicStreamPayload(eventType, data); err != nil {
			return nil, err
		}
		evt.Type = canonical.StreamEventPing

	case "error":
		evt.Type = canonical.StreamEventError
		var errData struct {
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := sonic.Unmarshal(data, &errData); err != nil {
			return nil, fmt.Errorf("anthropic decode error stream event: %w", err)
		}
		evt.Error = &canonical.StreamError{
			Type:    errData.Error.Type,
			Message: errData.Error.Message,
		}

	default:
		if err := validateAnthropicStreamPayload(eventType, data); err != nil {
			return nil, err
		}
		evt.Type = canonical.StreamEventDelta
	}

	return []*canonical.StreamEvent{evt}, nil
}

func (a *Adapter) blockStartContent(start *canonical.StreamEvent, block anthropicContentBlock) (*canonical.StreamEvent, error) {
	evt := &canonical.StreamEvent{
		Type:         canonical.StreamEventDelta,
		RawEventType: start.RawEventType,
		RawData:      start.RawData,
		Index:        start.Index,
	}
	switch block.Type {
	case "text":
		citations, err := decodeAnthropicCitations(block.Citations)
		if err != nil {
			return nil, err
		}
		if block.Text == "" && len(citations) == 0 {
			return nil, nil
		}
		if block.Text != "" {
			evt.Delta = &canonical.StreamDelta{Text: block.Text}
			evt.ContentDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: block.Text}}
			evt.MarkExtracted("content.text", "$.content_block.text")
		} else {

			evt.Type = canonical.StreamEventPing
		}
		evt.Citations = citations
	case "redacted_thinking":
		if block.Data == "" {
			return nil, nil
		}

		evt.Type = canonical.StreamEventPing
		evt.ReasoningDelta = []canonical.ContentBlock{{
			Type:      canonical.ContentTypeReasoning,
			Reasoning: a.reasoningContent("", "", block.Data),
		}}
		evt.SubEvents = append(evt.SubEvents, canonical.StreamSubEvent{Type: "reasoning_delta", Index: evt.Index})
	case "thinking":
		thinking := blockThinking(block)
		if thinking == "" && block.Signature == "" {
			return nil, nil
		}
		evt.ReasoningDelta = []canonical.ContentBlock{{
			Type:      canonical.ContentTypeReasoning,
			Text:      thinking,
			Reasoning: a.reasoningContent(thinking, block.Signature, ""),
		}}
		evt.SubEvents = append(evt.SubEvents, canonical.StreamSubEvent{Type: "reasoning_delta", Index: evt.Index})
		evt.MarkExtracted("reasoning.delta", "$.content_block.thinking")
	case "tool_use":
		input := bytes.TrimSpace(block.Input)
		if len(input) == 0 || bytes.Equal(input, []byte("{}")) || bytes.Equal(input, []byte("null")) {
			return nil, nil
		}
		td := canonical.ToolCallDelta{ID: block.ID, Name: block.Name, Arguments: string(input), Complete: true}
		evt.Delta = &canonical.StreamDelta{ToolCall: &td}
		evt.ToolCallDelta = []canonical.ToolCallDelta{td}
		evt.MarkExtracted("tool.call.delta", "$.content_block.input")
	default:
		return nil, nil
	}
	return evt, nil
}

func validateAnthropicStreamPayload(eventType string, data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' || !sonic.Valid(trimmed) {
		return fmt.Errorf("anthropic decode %s stream event: malformed JSON object", eventType)
	}
	return nil
}

func canonicalUsageFromAnthropicUsage(usage anthropicUsage) *canonical.Usage {
	out := canonicalUsageOf(usage)
	if out.IsZero() && usage.TotalTokens == nil {
		return nil
	}
	return &out
}

func markAnthropicStreamUsage(evt *canonical.StreamEvent, basePath string, usage anthropicUsage) {
	if evt == nil || evt.Usage == nil {
		return
	}

	evt.UsageSemantics = canonical.StreamUsageCumulativeSnapshot
	evt.MarkExtracted("usage.input_tokens", basePath+".input_tokens")
	evt.MarkExtracted("usage.output_tokens", basePath+".output_tokens")
	if usage.TotalTokens != nil {
		evt.MarkExtracted("usage.total_tokens", basePath+".total_tokens")
	}
	evt.MarkExtracted("usage.cache_tokens", basePath+".cache_creation_input_tokens")
	evt.MarkExtracted("usage.cache_tokens", basePath+".cache_read_input_tokens")
}

func (a *Adapter) EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error) {

	if evt.RawDataPassthroughAllowed(a.Name()) && evt.RawEventType != "" {
		return evt.RawEventType, evt.RawData, nil
	}

	switch evt.Type {
	case canonical.StreamEventStart:
		if evt.Delta != nil && evt.Delta.ToolCall != nil {
			data, _ := sonic.Marshal(map[string]any{
				"type":  "content_block_start",
				"index": evt.Index,
				"content_block": map[string]any{
					"type": "tool_use",
					"id":   evt.Delta.ToolCall.ID,
					"name": evt.Delta.ToolCall.Name,
				},
			})
			return "content_block_start", data, nil
		}
		data, _ := sonic.Marshal(map[string]any{
			"type":  "content_block_start",
			"index": evt.Index,
			"content_block": map[string]any{
				"type": "text",
				"text": "",
			},
		})
		return "content_block_start", data, nil

	case canonical.StreamEventDelta:
		if len(evt.ReasoningDelta) > 0 {
			if signature := collectReasoningSignatures(evt.ReasoningDelta); signature != "" {
				data, _ := sonic.Marshal(map[string]any{
					"type":  "content_block_delta",
					"index": evt.Index,
					"delta": map[string]any{
						"type":      "signature_delta",
						"signature": signature,
					},
				})
				return "content_block_delta", data, nil
			}
			data, _ := sonic.Marshal(map[string]any{
				"type":  "content_block_delta",
				"index": evt.Index,
				"delta": map[string]any{
					"type":     "thinking_delta",
					"thinking": collectText(evt.ReasoningDelta),
				},
			})
			return "content_block_delta", data, nil
		}
		if evt.Delta == nil {
			return "content_block_stop", []byte(`{"type":"content_block_stop"}`), nil
		}
		if evt.Delta.ToolCall != nil {
			data, _ := sonic.Marshal(map[string]any{
				"type":  "content_block_delta",
				"index": evt.Index,
				"delta": map[string]any{
					"type":         "input_json_delta",
					"partial_json": evt.Delta.ToolCall.Arguments,
				},
			})
			return "content_block_delta", data, nil
		}
		if evt.Delta.StopReason != "" {
			usage := canonical.Usage{}
			if evt.Usage != nil {
				usage = *evt.Usage
			}
			data, _ := sonic.Marshal(map[string]any{
				"type": "message_delta",
				"delta": map[string]any{
					"stop_reason": reverseMapStopReason(evt.Delta.StopReason),
				},
				"usage": anthropicUsageMap(usage),
			})
			return "message_delta", data, nil
		}
		data, _ := sonic.Marshal(map[string]any{
			"type":  "content_block_delta",
			"index": evt.Index,
			"delta": map[string]any{
				"type": "text_delta",
				"text": evt.Delta.Text,
			},
		})
		return "content_block_delta", data, nil

	case canonical.StreamEventDone:
		return "message_stop", []byte(`{"type":"message_stop"}`), nil

	case canonical.StreamEventPing:
		return "ping", []byte(`{"type":"ping"}`), nil

	case canonical.StreamEventError:
		msg := "unknown error"
		errType := "api_error"
		if evt.Error != nil {
			msg = evt.Error.Message
			errType = evt.Error.Type
		}
		data, _ := sonic.Marshal(map[string]any{
			"type":  "error",
			"error": map[string]string{"type": errType, "message": msg},
		})
		return "error", data, nil

	default:
		return "", nil, fmt.Errorf("unsupported stream event type: %s", evt.Type)
	}
}

func (a *Adapter) EncodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	if evt != nil && evt.Type == canonical.StreamEventDone {
		encoded := make([]protocol.EncodedStreamEvent, 0, 2)
		if evt.Usage != nil || (evt.Delta != nil && evt.Delta.StopReason != "") || evt.FinishReason != "" {
			delta := *evt
			delta.Type = canonical.StreamEventDelta
			if delta.Delta == nil || delta.Delta.StopReason == "" {
				delta.Delta = &canonical.StreamDelta{StopReason: canonical.StopReason(delta.FinishReason)}
			}
			if delta.Delta != nil && delta.Delta.StopReason != "" {
				eventName, data, err := a.EncodeStreamEvent(&delta)
				if err != nil {
					return nil, err
				}
				if data != nil {
					encoded = append(encoded, protocol.EncodedStreamEvent{EventName: eventName, Data: data})
				}
			}
		}
		eventName, data, err := a.EncodeStreamEvent(evt)
		if err != nil {
			return nil, err
		}
		if data != nil {
			encoded = append(encoded, protocol.EncodedStreamEvent{EventName: eventName, Data: data})
		}
		return encoded, nil
	}
	eventName, data, err := a.EncodeStreamEvent(evt)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}
	return []protocol.EncodedStreamEvent{{EventName: eventName, Data: data}}, nil
}

func rawThinkingHasKey(probe map[string]json.RawMessage, key string) bool {
	rawThinking, ok := probe["thinking"]
	if !ok {
		return false
	}
	var thinking map[string]json.RawMessage
	if sonic.Unmarshal(rawThinking, &thinking) != nil {
		return false
	}
	_, ok = thinking[key]
	return ok
}

var anthropicPresenceEdits = []jsonfacts.PresenceEdit{
	{Presence: "conversation.messages", Kind: canonical.PresenceKindEmptyArray, Path: "messages"},
	{Presence: "conversation.system_instruction", Kind: canonical.PresenceKindEmptyString, Path: "system"},
	{Presence: "stream.enabled", Kind: canonical.PresenceKindFalse, Path: "stream"},
	{Presence: "generation.max_output_tokens", Kind: canonical.PresenceKindZero, Path: "max_tokens"},
	{Presence: "generation.stop_sequences", Kind: canonical.PresenceKindEmptyArray, Path: "stop_sequences"},
	{Presence: "tool.definitions", Kind: canonical.PresenceKindEmptyArray, Path: "tools"},
	{Presence: "request.metadata", Kind: canonical.PresenceKindEmptyObject, Path: "metadata"},
	{Presence: "cache.prompt_cache_retention", Kind: canonical.PresenceKindEmptyString, Path: "cache_control", Raw: `{"type":"ephemeral","ttl":""}`},
	{Presence: "response.format", Kind: canonical.PresenceKindEmptyObject, Path: "output_config.format"},
	{Presence: "request.service_tier", Kind: canonical.PresenceKindEmptyString, Path: "service_tier"},
	{Presence: "reasoning.budget_tokens", Kind: canonical.PresenceKindZero, Path: "thinking.budget_tokens"},
}

func applyAnthropicPresence(req *canonical.Request, body []byte) ([]byte, error) {
	return jsonfacts.ApplyPresence(req, body, anthropicPresenceEdits)
}

var _ protocol.OnDemandRequestReader = (*Adapter)(nil)

// UnknownRequestMembers handles unknown request members.
func (a *Adapter) UnknownRequestMembers(body []byte) []string {
	return a.UnknownRequestDocMembers(protocol.DocRoot(body))
}

func (a *Adapter) ReadsDocOnDemand(jsondoc.Value) bool { return true }

func knownAnthropicMessagesRequestKey(key string) bool {
	switch key {
	case "model", "messages", "system", "stream", "max_tokens", "temperature", "top_p", "stop_sequences", "thinking", "tools", "tool_choice", "metadata", "output_config",
		"cache_control", "container", "inference_geo", "service_tier", "top_k", "context_management", "diagnostics":
		return true
	default:
		return false
	}
}

// ProviderScopedMappingNames handles provider scoped mapping names.
func (a *Adapter) ProviderScopedMappingNames() []string {
	return jsonfacts.MappingNames(anthropicProviderScopedMappings())
}

func anthropicProviderScopedMappings() map[string]string {
	return map[string]string{

		"context_management": "provider.anthropic.context_management",
		"inference_geo":      "provider.anthropic.inference_geo",
		"top_k":              "provider.anthropic.top_k",

		"diagnostics": DiagnosticsField,
	}
}

// CarriedProviderScopedMappingNames handles carried provider scoped mapping names.
func (a *Adapter) CarriedProviderScopedMappingNames() []string {
	return []string{DiagnosticsField}
}

// WriteCarriedProviderScopedFields handles write carried provider scoped fields.
func (a *Adapter) WriteCarriedProviderScopedFields(req *canonical.Request, body []byte) ([]byte, error) {
	return writeRequestDiagnostics(req, body)
}

// ReadResponseProviderScopedFields handles read response provider scoped fields.
func (a *Adapter) ReadResponseProviderScopedFields(body []byte) map[string]any {
	return responseProviderScopedFields(gjson.GetBytes(body, "diagnostics"))
}

// WriteResponseProviderScopedFields handles write response provider scoped fields.
func (a *Adapter) WriteResponseProviderScopedFields(resp *canonical.Response, body []byte) ([]byte, error) {
	raw, _ := resp.ProviderScopedFields[DiagnosticsField].(string)
	if raw == "" {
		return body, nil
	}
	return sjson.SetRawBytes(body, "diagnostics", []byte(raw))
}

func responseProviderScopedFields(diagnostics gjson.Result) map[string]any {
	if jsonfacts.IsNullOrMissing(diagnostics) {
		return nil
	}
	return map[string]any{DiagnosticsField: strings.Clone(diagnostics.Raw)}
}

func parseAnthropicResponseFormat(raw json.RawMessage) *canonical.ResponseFormat {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var format struct {
		Type   string         `json:"type"`
		Schema map[string]any `json:"schema"`
	}
	if sonic.Unmarshal(raw, &format) != nil {
		return nil
	}
	format.Type = strings.TrimSpace(format.Type)
	if format.Type == "" {
		if len(format.Schema) == 0 {
			return nil
		}
		format.Type = "json_schema"
	}
	return &canonical.ResponseFormat{
		Type:   format.Type,
		Schema: format.Schema,
	}
}

func encodeAnthropicResponseFormat(rf *canonical.ResponseFormat) json.RawMessage {
	if rf == nil || strings.TrimSpace(rf.Type) == "" {
		return nil
	}
	typ := strings.TrimSpace(rf.Type)
	if typ == "json_object" {
		typ = "json_schema"
	}
	data, _ := jsonfacts.Encode.Marshal(struct {
		Type   string         `json:"type"`
		Schema map[string]any `json:"schema,omitempty"`
	}{typ, rf.Schema})
	return data
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func collectText(blocks []canonical.ContentBlock) string {
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Text != "" {
			parts = append(parts, block.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func collectReasoningSignatures(blocks []canonical.ContentBlock) string {
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Reasoning != nil && strings.TrimSpace(block.Reasoning.Signature) != "" {
			parts = append(parts, block.Reasoning.Signature)
		}
	}
	return strings.Join(parts, "")
}

func anthropicModelDisallowsImageInput(model string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(model)), "deepseek-v4")
}

func (a *Adapter) OutboundPath(op canonical.Operation) string {
	switch op {
	case canonical.OperationCountTokens:
		return "/v1/messages/count_tokens"
	default:
		return "/v1/messages"
	}
}

func (a *Adapter) OutboundHeaders(req *canonical.Request) http.Header {
	h := http.Header{}
	version := req.HeaderHints.AnthropicVersion
	if version == "" {
		version = "2023-06-01"
	}
	h.Set("anthropic-version", version)
	for _, beta := range req.HeaderHints.AnthropicBeta {
		h.Add("anthropic-beta", beta)
	}
	return h
}

func (a *Adapter) reasoningContent(text, signature, redacted string) *canonical.ReasoningContent {
	reasoning := &canonical.ReasoningContent{Text: text, Signature: signature, RedactedData: redacted}
	if (signature != "" || redacted != "") && structure.AnthropicClaudeEndpoint(a.endpoint) {
		reasoning.SignatureNamespace = "anthropic"
	}
	return reasoning
}

func (a *Adapter) decodeContentBlock(b anthropicContentBlock) canonical.ContentBlock {
	return withBlockCacheControl(a.decodeContentBlockBody(b), b.CacheControl)
}

func (a *Adapter) decodeContentBlockBody(b anthropicContentBlock) canonical.ContentBlock {
	if decoded, ok := decodeServerToolBlock(b); ok {
		return decoded
	}
	switch b.Type {
	case "text":
		return canonical.ContentBlock{Type: canonical.ContentTypeText, Text: b.Text}
	case "thinking":
		text := firstNonEmpty(blockThinking(b), b.Text)
		return canonical.ContentBlock{
			Type:      canonical.ContentTypeReasoning,
			Text:      text,
			Reasoning: a.reasoningContent(text, b.Signature, ""),
		}
	case "redacted_thinking":
		return canonical.ContentBlock{
			Type:      canonical.ContentTypeReasoning,
			Reasoning: a.reasoningContent("", "", b.Data),
		}
	case "image":
		return canonical.ContentBlock{
			Type: canonical.ContentTypeImage,
			Image: &canonical.ImageContent{
				URL:       sourceURL(b.Source),
				Data:      sourceData(b.Source),
				MediaType: sourceMediaType(b.Source),
			},
		}
	case "document":
		return canonical.ContentBlock{
			Type: canonical.ContentTypeDocument,
			Document: &canonical.DocumentContent{
				URL:       sourceURL(b.Source),
				Data:      sourceData(b.Source),
				MediaType: sourceMediaType(b.Source),
				FileID:    sourceFileID(b.Source),
			},
		}
	case "tool_use":
		args := string(b.Input)
		return canonical.ContentBlock{
			Type: canonical.ContentTypeToolCall,
			ToolCall: &canonical.ToolCall{
				ID:        b.ID,
				Name:      b.Name,
				Arguments: args,
			},
		}
	case "tool_result":

		var parts []canonical.ContentBlock
		if len(b.Content) > 0 {
			var s string
			if sonic.Unmarshal(b.Content, &s) == nil {
				parts = []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: s}}
			} else {
				var blocks []anthropicContentBlock
				if sonic.Unmarshal(b.Content, &blocks) == nil {
					for _, inner := range blocks {
						switch inner.Type {
						case "text", "image", "document":
							parts = append(parts, a.decodeContentBlock(inner))
						}
					}
				}
			}
		}
		return canonical.ContentBlock{
			Type:       canonical.ContentTypeToolResult,
			ToolResult: canonical.NewToolResult(b.ToolUseID, parts, "\n", b.IsError),
		}
	case "tool_addition", "tool_removal":
		cb := canonical.ContentBlock{Type: canonical.ContentType(b.Type)}
		if len(b.Tool) > 0 {
			var compact bytes.Buffer
			if json.Compact(&compact, b.Tool) == nil {
				cb = withBlockScopedField(cb, BlockToolChangeField, compact.String())
			} else {
				cb = withBlockScopedField(cb, BlockToolChangeField, string(b.Tool))
			}
		}
		return cb
	default:
		return canonical.ContentBlock{Type: canonical.ContentType(b.Type), Text: b.Text}
	}
}

func withBlockScopedField(cb canonical.ContentBlock, key string, value any) canonical.ContentBlock {
	fields := make(map[string]any, len(cb.ProviderScopedFields)+1)
	maps.Copy(fields, cb.ProviderScopedFields)
	fields[key] = value
	cb.ProviderScopedFields = fields
	return cb
}

func isAnthropicEffortOnlySystem(msg canonical.Message) bool {
	if msg.Role != canonical.RoleSystem {
		return false
	}
	hasEffort := false
	for _, cb := range msg.Content {
		switch cb.Type {
		case canonical.ContentTypeText, canonical.ContentTypeToolAddition, canonical.ContentTypeToolRemoval:
			return false
		case ContentTypeSystemOptions:
			if clearAt, _ := cb.ProviderScopedFields[MessageClearAtField].(string); clearAt != "" {
				return false
			}
			if effort, _ := cb.ProviderScopedFields[MessageOutputEffortField].(string); effort != "" {
				hasEffort = true
			}
		default:
			return false
		}
	}
	return hasEffort
}

func encodeAnthropicSystemMessage(msg canonical.Message) (anthropicMessage, error) {
	am := anthropicMessage{Role: "system"}
	blocks := make([]anthropicContentBlock, 0, len(msg.Content))
	for _, cb := range msg.Content {
		if clearAt, _ := cb.ProviderScopedFields[MessageClearAtField].(string); clearAt != "" && am.ClearAt == "" {
			am.ClearAt = clearAt
		}
		if effort, _ := cb.ProviderScopedFields[MessageOutputEffortField].(string); effort != "" {
			am.OutputConfig = &anthropicOutputConfig{Effort: effort}
		}
		if cb.Type == ContentTypeSystemOptions {
			continue
		}
		encoded, err := encodeContentBlock(cb)
		if err != nil {
			return anthropicMessage{}, err
		}
		blocks = append(blocks, encoded)
	}
	content, err := jsonfacts.Encode.Marshal(blocks)
	if err != nil {
		return anthropicMessage{}, fmt.Errorf("encode anthropic system message content: %w", err)
	}
	am.Content = content
	return am, nil
}

func blockThinking(b anthropicContentBlock) string {
	if b.Thinking == nil {
		return ""
	}
	return *b.Thinking
}

func generatedImageMarkdown(image canonical.ImageContent) string {
	url := image.URL
	if image.Data != "" {
		url = image.Data
		if !strings.HasPrefix(url, "data:") {
			payload := canonical.StripDataURL(image.Data)
			mt := image.MediaType
			if mt == "" {
				mt = canonical.ImageMediaType(image.OutputFormat, payload)
			}
			url = "data:" + mt + ";base64," + payload
		}
	}
	return "![generated image](" + url + ")"
}

func encodeContentBlock(cb canonical.ContentBlock) (anthropicContentBlock, error) {
	encoded, err := encodeContentBlockBody(cb)
	if err != nil {
		return anthropicContentBlock{}, err
	}
	if cacheControl := blockCacheControl(cb); cacheControl != nil {
		encoded.CacheControl = cacheControl
	}
	return encoded, nil
}

func encodeContentBlockBody(cb canonical.ContentBlock) (anthropicContentBlock, error) {
	switch cb.Type {
	case canonical.ContentTypeText:
		return anthropicContentBlock{Type: "text", Text: cb.Text}, nil
	case canonical.ContentTypeReasoning:
		text := cb.Text
		signature := ""
		redactedData := ""
		if cb.Reasoning != nil {
			text = firstNonEmpty(cb.Reasoning.Text, text)
			signature = cb.Reasoning.Signature
			redactedData = cb.Reasoning.RedactedData
		}
		if strings.TrimSpace(redactedData) != "" {
			return anthropicContentBlock{Type: "redacted_thinking", Data: redactedData}, nil
		}

		return anthropicContentBlock{Type: "thinking", Thinking: &text, Signature: signature}, nil
	case canonical.ContentTypeImage:
		if cb.Image == nil {
			return anthropicContentBlock{Type: "text"}, nil
		}
		return anthropicContentBlock{Type: "image", Source: anthropicSourceFromMedia(cb.Image.URL, cb.Image.Data, cb.Image.MediaType, "")}, nil
	case canonical.ContentTypeDocument:
		if cb.Document == nil {
			return anthropicContentBlock{Type: "text"}, nil
		}
		return anthropicContentBlock{Type: "document", Source: anthropicSourceFromMedia(cb.Document.URL, cb.Document.Data, defaultString(cb.Document.MediaType, "application/pdf"), cb.Document.FileID)}, nil
	case canonical.ContentTypeToolAddition, canonical.ContentTypeToolRemoval:
		ab := anthropicContentBlock{Type: string(cb.Type)}
		if raw, _ := cb.ProviderScopedFields[BlockToolChangeField].(string); raw != "" {
			ab.Tool = json.RawMessage(raw)
		}
		return ab, nil
	case canonical.ContentTypeToolCall:
		if cb.ToolCall == nil {
			return anthropicContentBlock{Type: "text"}, nil
		}
		return anthropicContentBlock{
			Type:  "tool_use",
			ID:    cb.ToolCall.ID,
			Name:  cb.ToolCall.Name,
			Input: json.RawMessage(cb.ToolCall.Arguments),
		}, nil
	case canonical.ContentTypeToolResult:
		if cb.ToolResult == nil {
			return anthropicContentBlock{Type: "text"}, nil
		}
		var contentJSON json.RawMessage
		var err error
		if len(cb.ToolResult.Parts) > 0 {

			blocks := make([]anthropicContentBlock, 0, len(cb.ToolResult.Parts))
			for _, part := range cb.ToolResult.Parts {
				encoded, err := encodeContentBlock(part)
				if err != nil {
					return anthropicContentBlock{}, err
				}
				blocks = append(blocks, encoded)
			}
			contentJSON, err = jsonfacts.Encode.Marshal(blocks)
		} else {
			contentJSON, err = jsonfacts.Encode.Marshal(cb.ToolResult.Content)
		}
		if err != nil {
			return anthropicContentBlock{}, fmt.Errorf("encode tool_result %q content: %w", cb.ToolResult.ToolCallID, err)
		}
		return anthropicContentBlock{
			Type:      "tool_result",
			ToolUseID: cb.ToolResult.ToolCallID,
			Content:   contentJSON,
			IsError:   cb.ToolResult.IsError,
		}, nil
	default:
		return anthropicContentBlock{Type: string(cb.Type), Text: cb.Text}, nil
	}
}

func anthropicSourceFromMedia(url string, data string, mediaType string, fileID string) *anthropicSource {
	url = strings.TrimSpace(url)
	data = strings.TrimSpace(data)
	mediaType = strings.TrimSpace(mediaType)
	fileID = strings.TrimSpace(fileID)
	if parsedMediaType, parsedData, ok := splitDataURL(firstNonEmpty(data, url)); ok {
		return &anthropicSource{Type: "base64", MediaType: defaultString(mediaType, parsedMediaType), Data: parsedData}
	}
	if data != "" {
		return &anthropicSource{Type: "base64", MediaType: mediaType, Data: data}
	}
	if fileID != "" {
		return &anthropicSource{Type: "file", FileID: fileID}
	}
	if url != "" {
		return &anthropicSource{Type: "url", URL: url}
	}
	return nil
}

func splitDataURL(value string) (string, string, bool) {
	value = strings.TrimSpace(value)
	if !strings.HasPrefix(value, "data:") {
		return "", "", false
	}
	head, data, ok := strings.Cut(strings.TrimPrefix(value, "data:"), ",")
	if !ok {
		return "", "", false
	}
	mediaType, _, _ := strings.Cut(head, ";")
	return mediaType, data, true
}

func sourceURL(source *anthropicSource) string {
	if source == nil || source.Type != "url" {
		return ""
	}
	return source.URL
}

func sourceData(source *anthropicSource) string {
	if source == nil || source.Type != "base64" {
		return ""
	}
	return source.Data
}

func sourceMediaType(source *anthropicSource) string {
	if source == nil {
		return ""
	}
	return source.MediaType
}

func sourceFileID(source *anthropicSource) string {
	if source == nil || source.Type != "file" {
		return ""
	}
	return source.FileID
}

func anthropicToolType(toolType string) string {
	switch strings.TrimSpace(toolType) {
	case "", "function", "custom":
		return "function"
	default:
		return strings.TrimSpace(toolType)
	}
}

func isAnthropicInstructionRole(role canonical.Role) bool {
	switch role {
	case canonical.RoleSystem, canonical.RoleSystemInstruction, canonical.RoleDeveloper:
		return true
	default:
		return false
	}
}

func anthropicWireMessageRole(role canonical.Role) string {
	switch role {
	case canonical.RoleAssistant, canonical.RoleModel:
		return "assistant"
	case canonical.RoleUser:
		return "user"
	case canonical.RoleTool, canonical.RoleToolResult, canonical.RoleFunction:

		return "user"
	default:

		return "user"
	}
}

func collectContentText(blocks []canonical.ContentBlock) string {
	parts := make([]string, 0, len(blocks))
	for _, block := range blocks {
		if block.Type != canonical.ContentTypeText {
			continue
		}
		if t := strings.TrimSpace(block.Text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n")
}

func dedupeOrderedStrings(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func intFromToolConfig(config map[string]any, key string) *int {
	if config == nil {
		return nil
	}
	switch v := config[key].(type) {
	case int:
		return &v
	case int64:
		i := int(v)
		return &i
	case float64:
		i := int(v)
		return &i
	default:
		return nil
	}
}

func boolFromToolConfig(config map[string]any, key string) *bool {
	if config == nil {
		return nil
	}
	switch v := config[key].(type) {
	case bool:
		return &v
	default:
		return nil
	}
}

func stringSliceFromToolConfig(config map[string]any, key string) []string {
	if config == nil {
		return nil
	}
	switch v := config[key].(type) {
	case []string:
		return append([]string(nil), v...)
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				out = append(out, s)
			}
		}
		return out
	default:
		return nil
	}
}

func mapFromToolConfig(config map[string]any, key string) map[string]any {
	if config == nil {
		return nil
	}
	if value, ok := config[key].(map[string]any); ok {
		return cloneToolConfigMap(value)
	}
	return nil
}

func cloneToolConfigMap(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

func emptyMapAsNil(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	return in
}

func defaultString(value string, fallback string) string {
	if strings.TrimSpace(value) != "" {
		return value
	}
	return fallback
}

func decodeToolChoice(raw json.RawMessage) *canonical.ToolChoice {
	var tc canonical.ToolChoice

	var tcObj struct {
		Type string `json:"type"`
		Name string `json:"name,omitempty"`
	}
	if sonic.Unmarshal(raw, &tcObj) == nil {
		tc.Type = tcObj.Type
		tc.Name = tcObj.Name
		return &tc
	}

	var tcStr string
	if sonic.Unmarshal(raw, &tcStr) == nil {
		tc.Type = tcStr
		return &tc
	}

	return nil
}

func encodeToolChoice(tc *canonical.ToolChoice) json.RawMessage {
	data, _ := jsonfacts.Encode.Marshal(struct {
		Type string `json:"type"`
		Name string `json:"name,omitempty"`
	}{tc.Type, tc.Name})
	return data
}

func isAnthropicAdaptiveModel(model string) bool {
	normalized := strings.ToLower(strings.TrimSpace(model))
	if normalized == "" {
		return false
	}

	if idx := strings.LastIndex(normalized, "anthropic."); idx >= 0 {
		normalized = normalized[idx+len("anthropic."):]
	}
	if idx := strings.LastIndexByte(normalized, '/'); idx >= 0 {
		normalized = normalized[idx+1:]
	}
	if !strings.HasPrefix(normalized, "claude-") {
		return false
	}

	if strings.HasPrefix(normalized, "claude-fable-") || strings.HasPrefix(normalized, "claude-mythos-") {
		return true
	}
	if strings.HasPrefix(normalized, "claude-instant") {
		return false
	}
	const adaptiveMinorFloor = 6
	rest := normalized[len("claude-"):]
	// Support both standard claude-<family>-<major>[-.<minor>] (including future family names)
	// and legacy claude-<major>[-.<minor>]-<family>.
	if major, minor, ok := parseClaudeMajorMinor(rest); ok {
		return major >= 5 || (major == 4 && minor >= adaptiveMinorFloor)
	}
	if dash := strings.IndexByte(rest, '-'); dash >= 0 && dash+1 < len(rest) {
		if major, minor, ok := parseClaudeMajorMinor(rest[dash+1:]); ok {
			return major >= 5 || (major == 4 && minor >= adaptiveMinorFloor)
		}
	}
	return false
}

func parseClaudeMajorMinor(rest string) (int, int, bool) {
	if rest == "" {
		return 0, 0, false
	}
	majorEnd := 0
	for majorEnd < len(rest) && rest[majorEnd] >= '0' && rest[majorEnd] <= '9' {
		majorEnd++
	}
	if majorEnd == 0 {
		return 0, 0, false
	}
	major := atoi(rest[:majorEnd])

	if majorEnd >= len(rest) || rest[majorEnd] != '-' {
		return major, 0, true
	}
	minorStart := majorEnd + 1
	minorEnd := minorStart
	for minorEnd < len(rest) && rest[minorEnd] >= '0' && rest[minorEnd] <= '9' {
		minorEnd++
	}
	if minorEnd == minorStart {
		return 0, 0, false
	}
	minorDigits := minorEnd - minorStart

	if minorDigits == 8 {
		return major, 0, true
	}
	minor := atoi(rest[minorStart:minorEnd])
	return major, minor, true
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

func anthropicAdaptiveOutputEffort(effort string, modelEfforts []string) string {
	resolved, ok := effortlevel.Resolve(effort, effortlevel.Available(anthropicOutputEfforts, modelEfforts))
	if !ok {
		return ""
	}
	return resolved
}

func encodeAnthropicThinking(reasoning *canonical.ReasoningConfig, model string, modelEfforts []string) (thinking *anthropicThinking, outputConfigEffort string) {
	if reasoning == nil {
		return nil, ""
	}
	mode := strings.TrimSpace(reasoning.Mode)
	display := strings.TrimSpace(reasoning.Display)
	effort := canonical.NormalizeEffort(reasoning.Effort)

	if (reasoning.Enabled != nil && !*reasoning.Enabled) || effort == canonical.EffortNone || mode == "disabled" {
		out := &anthropicThinking{Type: "disabled"}
		if display != "" {
			out.Display = display
		}
		return out, ""
	}

	if mode == "" && display == "" && reasoning.BudgetTokens == nil && reasoning.Enabled == nil && effort == "" {
		return nil, ""
	}

	if mode == "between_tools" {
		return &anthropicThinking{Type: "between_tools"}, anthropicAdaptiveOutputEffort(effort, modelEfforts)
	}

	wantAdaptive := false
	switch mode {
	case "adaptive":
		wantAdaptive = true
	case "enabled":
		wantAdaptive = false
	default:

		wantAdaptive = isAnthropicAdaptiveModel(model)
	}

	if wantAdaptive {
		out := &anthropicThinking{Type: "adaptive"}
		if display != "" {
			out.Display = display
		}

		return out, anthropicAdaptiveOutputEffort(effort, modelEfforts)
	}

	out := &anthropicThinking{Type: "enabled"}
	if display != "" {
		out.Display = display
	}
	switch {
	case reasoning.BudgetTokens != nil:
		budget := *reasoning.BudgetTokens
		if budget < anthropicLegacyMinBudgetTokens && budget > 0 {
			budget = anthropicLegacyMinBudgetTokens
		}
		if budget < 0 {
			budget = 0
		}
		out.BudgetTokens = budget
	case effort != "":
		if budget, ok := anthropicLegacyEffortBudgetTable[effort]; ok {
			if budget < anthropicLegacyMinBudgetTokens && budget > 0 {
				budget = anthropicLegacyMinBudgetTokens
			}
			out.BudgetTokens = budget
		}
	}
	return out, ""
}

func mapStopReason(reason string) canonical.StopReason {
	switch reason {
	case "end_turn":
		return canonical.StopReasonEnd
	case "max_tokens":
		return canonical.StopReasonMaxTokens
	case "tool_use":
		return canonical.StopReasonToolUse
	case "stop_sequence":
		return canonical.StopReasonStop
	default:
		if reason == "" {
			return ""
		}
		return canonical.StopReason(reason)
	}
}

func reverseMapStopReason(reason canonical.StopReason) string {
	switch reason {
	case canonical.StopReasonEnd:
		return "end_turn"
	case canonical.StopReasonMaxTokens:
		return "max_tokens"
	case canonical.StopReasonToolUse:
		return "tool_use"
	case canonical.StopReasonStop:

		return "end_turn"
	case "":

		return ""
	default:
		return string(reason)
	}
}

func anthropicBetaValues(headers http.Header) []string {
	var out []string
	for _, line := range headers.Values("anthropic-beta") {
		for part := range strings.SplitSeq(line, ",") {
			if value := strings.TrimSpace(part); value != "" {
				out = append(out, value)
			}
		}
	}
	return out
}

var msgIDCounter uint64

func generateMsgID() string {
	n := atomic.AddUint64(&msgIDCounter, 1)
	return fmt.Sprintf("msg_%016x", n)
}

// --- per-stream stateful encoder (StreamEncoderFactory) ---

// NewStreamEncoder constructs and initializes a stream encoder.
func (a *Adapter) NewStreamEncoder() protocol.StreamEncoder {
	return &anthropicStreamEncoder{adapter: a}
}

var _ protocol.StreamEncoderFactory = (*Adapter)(nil)

type anthropicStreamEncoder struct {
	adapter *Adapter

	sentMessageStart bool

	nextBlockIndex int

	blockOpen bool

	blockIndex int

	blockKind string

	toolID string

	toolArgsSent bool

	serverToolID string

	responseID string

	model string
}

const (
	anthropicBlockThinking = "thinking"
	anthropicBlockText     = "text"
	anthropicBlockToolUse  = "tool_use"
)

// PrepareStreamEvents handles prepare stream events.
func (e *anthropicStreamEncoder) PrepareStreamEvents(evt *canonical.StreamEvent) (*protocol.PreparedStreamEvents, error) {
	working := *e
	events, err := working.encodeStreamEvents(evt)
	if err != nil {
		return nil, err
	}
	return protocol.NewPreparedStreamEvents(events, func() { *e = working }), nil
}

func (e *anthropicStreamEncoder) encodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	if evt == nil {
		return nil, nil
	}

	if evt.RawDataPassthroughAllowed(e.adapter.Name()) && evt.RawEventType != "" {
		return []protocol.EncodedStreamEvent{{EventName: evt.RawEventType, Data: evt.RawData}}, nil
	}

	var out []protocol.EncodedStreamEvent

	switch evt.Type {
	case canonical.StreamEventStart:

		if evt.ResponseID != "" {
			e.responseID = evt.ResponseID
		}
		if evt.Model != "" {
			e.model = evt.Model
		}

		if evt.Delta != nil && evt.Delta.ToolCall != nil {
			out = append(out, e.ensureMessageStart(evt)...)
			tc := evt.Delta.ToolCall
			if e.blockOpen && e.blockKind == anthropicBlockToolUse && tc.ID != "" && tc.ID == e.toolID {
				return out, nil
			}
			out = append(out, e.openToolUseBlock(tc)...)
			return out, nil
		}

		out = append(out, e.ensureMessageStart(evt)...)

	case canonical.StreamEventDelta:
		out = append(out, e.ensureMessageStart(evt)...)
		if hasServerToolContent(evt) {
			tools, err := e.encodeServerToolEvent(evt)
			if err != nil {
				return nil, err
			}
			return append(out, tools...), nil
		}
		out = append(out, e.encodeContent(evt)...)
		out = append(out, e.encodeCitations(evt)...)

	case canonical.StreamEventDone:

		out = append(out, e.ensureMessageStart(evt)...)

		out = append(out, e.encodeContent(evt)...)
		out = append(out, e.closeOpenBlock()...)

		stopReason := ""
		if evt.Delta != nil && evt.Delta.StopReason != "" {
			stopReason = reverseMapStopReason(evt.Delta.StopReason)
		}
		if stopReason == "" && evt.FinishReason != "" {
			stopReason = reverseMapStopReason(canonical.StopReason(evt.FinishReason))
		}
		if stopReason == "" {
			stopReason = "end_turn"
		}
		usage := canonical.Usage{}
		if evt.Usage != nil {
			usage = *evt.Usage
		}
		msgDeltaData, _ := sonic.Marshal(map[string]any{
			"type": "message_delta",
			"delta": map[string]any{
				"stop_reason":   stopReason,
				"stop_sequence": nil,
			},
			"usage": anthropicUsageMap(usage),
		})
		out = append(out, protocol.EncodedStreamEvent{EventName: "message_delta", Data: msgDeltaData})

		out = append(out, protocol.EncodedStreamEvent{
			EventName: "message_stop",
			Data:      []byte(`{"type":"message_stop"}`),
		})

	case canonical.StreamEventPing:
		return []protocol.EncodedStreamEvent{{EventName: "ping", Data: []byte(`{"type":"ping"}`)}}, nil

	case canonical.StreamEventError:

		eventName, data, err := e.adapter.EncodeStreamEvent(evt)
		if err != nil {
			return nil, err
		}
		return []protocol.EncodedStreamEvent{{EventName: eventName, Data: data}}, nil
	}

	return out, nil
}

func (e *anthropicStreamEncoder) ensureMessageStart(evt *canonical.StreamEvent) []protocol.EncodedStreamEvent {
	if e.sentMessageStart {
		return nil
	}
	e.sentMessageStart = true

	if evt != nil {
		if evt.ResponseID != "" {
			e.responseID = evt.ResponseID
		}
		if evt.Model != "" {
			e.model = evt.Model
		}
	}

	msgID := strings.TrimSpace(e.responseID)
	if msgID == "" {
		msgID = generateMsgID()
	} else if !strings.HasPrefix(msgID, "msg_") {
		msgID = "msg_" + msgID
	}

	usage := map[string]any{"input_tokens": 0, "output_tokens": 0}
	if evt != nil && evt.Usage != nil {
		wire := anthropicUsageOf(*evt.Usage)
		usage["input_tokens"] = wire.InputTokens
		usage["output_tokens"] = wire.OutputTokens
	}

	data, _ := sonic.Marshal(map[string]any{
		"type": "message_start",
		"message": map[string]any{
			"id":            msgID,
			"type":          "message",
			"role":          "assistant",
			"content":       []any{},
			"model":         e.model,
			"stop_reason":   nil,
			"stop_sequence": nil,
			"usage":         usage,
		},
	})
	return []protocol.EncodedStreamEvent{{EventName: "message_start", Data: data}}
}

func (e *anthropicStreamEncoder) closeOpenBlock() []protocol.EncodedStreamEvent {
	if !e.blockOpen {
		return nil
	}
	e.blockOpen = false
	e.blockKind = ""
	e.toolID = ""
	e.toolArgsSent = false
	data, _ := sonic.Marshal(map[string]any{
		"type":  "content_block_stop",
		"index": e.blockIndex,
	})
	return []protocol.EncodedStreamEvent{{EventName: "content_block_stop", Data: data}}
}

func (e *anthropicStreamEncoder) openBlock(kind string, contentBlock map[string]any) []protocol.EncodedStreamEvent {
	out := e.closeOpenBlock()
	data, _ := sonic.Marshal(map[string]any{
		"type":          "content_block_start",
		"index":         e.nextBlockIndex,
		"content_block": contentBlock,
	})
	out = append(out, protocol.EncodedStreamEvent{EventName: "content_block_start", Data: data})
	e.blockOpen = true
	e.blockIndex = e.nextBlockIndex
	e.blockKind = kind
	e.nextBlockIndex++
	return out
}

func (e *anthropicStreamEncoder) ensureBlock(kind string) []protocol.EncodedStreamEvent {
	if e.blockOpen && e.blockKind == kind {
		return nil
	}
	switch kind {
	case anthropicBlockThinking:
		return e.openBlock(kind, map[string]any{"type": "thinking", "thinking": "", "signature": ""})
	default:
		return e.openBlock(kind, map[string]any{"type": "text", "text": ""})
	}
}

func (e *anthropicStreamEncoder) openToolUseBlock(tc *canonical.ToolCallDelta) []protocol.EncodedStreamEvent {
	out := e.openBlock(anthropicBlockToolUse, map[string]any{
		"type":  "tool_use",
		"id":    tc.ID,
		"name":  tc.Name,
		"input": map[string]any{},
	})
	e.toolID = tc.ID
	return out
}

func (e *anthropicStreamEncoder) blockDelta(delta map[string]any) protocol.EncodedStreamEvent {
	data, _ := sonic.Marshal(map[string]any{
		"type":  "content_block_delta",
		"index": e.blockIndex,
		"delta": delta,
	})
	return protocol.EncodedStreamEvent{EventName: "content_block_delta", Data: data}
}

func (e *anthropicStreamEncoder) encodeContent(evt *canonical.StreamEvent) []protocol.EncodedStreamEvent {
	var out []protocol.EncodedStreamEvent

	if thinking := streamReasoningText(evt.ReasoningDelta); thinking != "" {
		out = append(out, e.ensureBlock(anthropicBlockThinking)...)
		out = append(out, e.blockDelta(map[string]any{"type": "thinking_delta", "thinking": thinking}))
	}
	if signature := collectReasoningSignatures(evt.ReasoningDelta); signature != "" {
		out = append(out, e.ensureBlock(anthropicBlockThinking)...)
		out = append(out, e.blockDelta(map[string]any{"type": "signature_delta", "signature": signature}))
	}

	if text := streamDeltaText(evt); text != "" {
		out = append(out, e.ensureBlock(anthropicBlockText)...)
		out = append(out, e.blockDelta(map[string]any{"type": "text_delta", "text": text}))
	}

	if evt.Delta != nil && evt.Delta.ToolCall != nil {
		tc := evt.Delta.ToolCall
		sameTool := e.blockOpen && e.blockKind == anthropicBlockToolUse && (tc.ID == "" || tc.ID == e.toolID)
		if !sameTool {
			out = append(out, e.openToolUseBlock(tc)...)
		}

		if tc.Arguments != "" && (!tc.Complete || !e.toolArgsSent) {
			out = append(out, e.blockDelta(map[string]any{"type": "input_json_delta", "partial_json": tc.Arguments}))
			e.toolArgsSent = true
		}
	}
	return out
}

func streamReasoningText(blocks []canonical.ContentBlock) string {
	var b strings.Builder
	for _, block := range blocks {
		text := block.Text
		if text == "" && block.Reasoning != nil {
			text = block.Reasoning.VisibleText()
		}
		b.WriteString(text)
	}
	return b.String()
}

func streamDeltaText(evt *canonical.StreamEvent) string {
	if evt.Delta != nil && evt.Delta.Text != "" {
		return evt.Delta.Text
	}
	var b strings.Builder
	for _, cb := range evt.ContentDelta {
		if cb.Type == canonical.ContentTypeText {
			b.WriteString(cb.Text)
		}
	}
	return b.String()
}
