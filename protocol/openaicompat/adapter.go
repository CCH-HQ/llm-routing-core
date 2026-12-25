// Package openaicompat provides openaicompat primitives.
package openaicompat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/bytedance/sonic"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert/effortlevel"
	openaichat "github.com/CCH-HQ/llm-routing-core/convert/openai_chat"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

type Adapter struct {
	endpoint string
}

func NewAdapter() *Adapter { return &Adapter{} }

func (a *Adapter) Name() string { return "openaicompat" }
func (a *Adapter) Capabilities() protocol.Capabilities {
	return protocol.Capabilities{Buffered: true, Streaming: true}
}

type oaiRequest struct {
	Model                string            `json:"model"`
	Messages             []oaiMessage      `json:"messages"`
	Stream               bool              `json:"stream,omitempty"`
	MaxTokens            *int              `json:"max_tokens,omitempty"`
	MaxCompletionTokens  *int              `json:"max_completion_tokens,omitempty"`
	Temperature          *float64          `json:"temperature,omitempty"`
	TopP                 *float64          `json:"top_p,omitempty"`
	Stop                 json.RawMessage   `json:"stop,omitempty"`
	ReasoningEffort      *string           `json:"reasoning_effort,omitempty"`
	Tools                []oaiTool         `json:"tools,omitempty"`
	ToolChoice           json.RawMessage   `json:"tool_choice,omitempty"`
	WebSearchOptions     json.RawMessage   `json:"web_search_options,omitempty"`
	ResponseFormat       json.RawMessage   `json:"response_format,omitempty"`
	Metadata             map[string]string `json:"metadata,omitempty"`
	PromptCacheKey       string            `json:"prompt_cache_key,omitempty"`
	PromptCacheRetention string            `json:"prompt_cache_retention,omitempty"`
	ServiceTier          string            `json:"service_tier,omitempty"`
}

type openAIAudioMultipartPart struct {
	Name        string
	FileName    string
	ContentType string
	Data        []byte
}

type openAIAudioMultipartParts []openAIAudioMultipartPart

var _ canonical.DynamicValueCloner = openAIAudioMultipartParts(nil)

func (parts openAIAudioMultipartParts) CloneCanonicalValue() any {
	if parts == nil {
		return openAIAudioMultipartParts(nil)
	}
	out := make(openAIAudioMultipartParts, len(parts))
	for i := range parts {
		out[i] = parts[i]
		if parts[i].Data != nil {
			out[i].Data = make([]byte, len(parts[i].Data))
			copy(out[i].Data, parts[i].Data)
		}
	}
	return out
}

const (
	openAIAudioJSONBodyField       = "provider.openai.audio.json_body"
	openAIAudioMultipartPartsField = "provider.openai.audio.multipart_parts"
)

type oaiMessage struct {
	Role             string          `json:"role"`
	Content          json.RawMessage `json:"content"`
	ReasoningContent string          `json:"reasoning_content,omitempty"`
	ToolCalls        []oaiToolCall   `json:"tool_calls,omitempty"`
	ToolCallID       string          `json:"tool_call_id,omitempty"`
	Name             string          `json:"name,omitempty"`
	Annotations      []oaiAnnotation `json:"annotations,omitempty"`

	Images []oaiMessageImage `json:"images,omitempty"`
}

type oaiMessageImage struct {
	Type     string `json:"type"`
	ImageURL struct {
		URL string `json:"url"`
	} `json:"image_url"`
}

type oaiContentPart struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	ImageURL *struct {
		URL string `json:"url"`
	} `json:"image_url,omitempty"`
	File *struct {
		FileData string `json:"file_data,omitempty"`
		FileID   string `json:"file_id,omitempty"`
		Filename string `json:"filename,omitempty"`
	} `json:"file,omitempty"`
	InputAudio *oaiInputAudio `json:"input_audio,omitempty"`
}

type oaiInputAudio struct {
	Data   string `json:"data"`
	Format string `json:"format"`
}

type oaiToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaiTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description,omitempty"`
		Parameters  map[string]any `json:"parameters,omitempty"`
	} `json:"function"`
}

type oaiResponse struct {
	ID      string      `json:"id"`
	Object  string      `json:"object"`
	Created int64       `json:"created"`
	Model   string      `json:"model"`
	Choices []oaiChoice `json:"choices"`
	Usage   *oaiUsage   `json:"usage,omitempty"`
}

type oaiChoice struct {
	Index        int        `json:"index"`
	Message      oaiMessage `json:"message"`
	FinishReason string     `json:"finish_reason"`
}

type oaiUsage struct {
	PromptTokens            int                         `json:"prompt_tokens"`
	CompletionTokens        int                         `json:"completion_tokens"`
	TotalTokens             int                         `json:"total_tokens"`
	PromptTokensDetails     *oaiPromptTokensDetails     `json:"prompt_tokens_details,omitempty"`
	CompletionTokensDetails *oaiCompletionTokensDetails `json:"completion_tokens_details,omitempty"`
}

type oaiPromptTokensDetails struct {
	CachedTokens int `json:"cached_tokens"`
	AudioTokens  int `json:"audio_tokens"`
	ImageTokens  int `json:"image_tokens,omitempty"`
}

type oaiCompletionTokensDetails struct {
	ReasoningTokens int `json:"reasoning_tokens"`
	AudioTokens     int `json:"audio_tokens"`

	ImageTokens int `json:"image_tokens,omitempty"`
}

type oaiStreamChunk struct {
	ID      string            `json:"id"`
	Object  string            `json:"object"`
	Created int64             `json:"created"`
	Model   string            `json:"model"`
	Choices []oaiStreamChoice `json:"choices"`
	Usage   *oaiUsage         `json:"usage,omitempty"`
}

type oaiStreamChoice struct {
	Index        int      `json:"index"`
	Delta        oaiDelta `json:"delta"`
	FinishReason *string  `json:"finish_reason"`

	Usage *oaiUsage `json:"usage,omitempty"`
}

type oaiDelta struct {
	Role    string  `json:"role,omitempty"`
	Content *string `json:"content,omitempty"`

	ReasoningContent string          `json:"reasoning_content,omitempty"`
	ToolCalls        []oaiToolCall   `json:"tool_calls,omitempty"`
	Annotations      []oaiAnnotation `json:"annotations,omitempty"`
}

type oaiDeltaWire oaiDelta

// UnmarshalJSON handles unmarshal JSON.
func (d *oaiDelta) UnmarshalJSON(b []byte) error {
	content := gjson.GetBytes(b, "content")
	if !content.IsArray() {
		return sonic.Unmarshal(b, (*oaiDeltaWire)(d))
	}

	end := content.Index + len(content.Raw)
	if content.Index <= 0 || end > len(b) {
		return fmt.Errorf("openai decode stream: delta.content array is not locatable")
	}
	rest := make([]byte, 0, len(b)-len(content.Raw)+len("null"))
	rest = append(rest, b[:content.Index]...)
	rest = append(rest, "null"...)
	rest = append(rest, b[end:]...)
	if err := sonic.Unmarshal(rest, (*oaiDeltaWire)(d)); err != nil {
		return err
	}
	var text, reasoning strings.Builder
	openaichat.TypedContent(content, func(s string, thinking bool) {
		if thinking {
			reasoning.WriteString(s)
		} else {
			text.WriteString(s)
		}
	})
	if text.Len() > 0 {
		s := text.String()
		d.Content = &s
	}
	d.ReasoningContent += reasoning.String()
	return nil
}

// --- DecodeRequest ---

func (a *Adapter) DecodeRequest(body []byte, headers http.Header) (*canonical.Request, error) {
	path := headers.Get("X-Gateway-Request-Path")
	if isOpenAIAudioPath(path) {
		return a.decodeAudioRequest(body, headers, path)
	}
	if isOpenAIImagePath(path) {
		return a.decodeImageRequest(body, headers, path)
	}
	if isOpenAIEmbeddingPath(path) {
		return a.decodeEmbeddingRequest(body)
	}
	if isOpenAIEmbeddingBody(body) {
		return a.decodeEmbeddingRequest(body)
	}
	if isOpenAIVideoPath(path) || isOpenAIVideoBody(body) {
		return a.decodeVideoRequest(body)
	}

	var raw oaiRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai decode: %w", err)
	}
	var probe map[string]json.RawMessage
	_ = sonic.Unmarshal(body, &probe)
	messageProbes := decodeMessageProbes(probe["messages"])

	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          "conversation.chat_completions.create",
		InboundSDKType:       "openai",
		InboundRequestFormat: "OpenAI Compatible",
		InboundEndpointType:  "conversation",
		InboundOperation:     "conversation.chat_completions.create",
		Transport:            "http",
		ClientFormat:         canonical.FormatOpenAI,
		Model:                raw.Model,
		Stream:               raw.Stream,
		Temperature:          raw.Temperature,
		TopP:                 raw.TopP,
		Metadata:             raw.Metadata,
		ServiceTier:          raw.ServiceTier,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	jsonfacts.ApplyDuplicateKeyFacts(req, body)

	// max_tokens / max_completion_tokens
	if raw.MaxCompletionTokens != nil {
		req.MaxTokens = *raw.MaxCompletionTokens
	} else if raw.MaxTokens != nil {
		req.MaxTokens = *raw.MaxTokens
	}

	// stop sequences
	if len(raw.Stop) > 0 {
		var stopStr string
		if sonic.Unmarshal(raw.Stop, &stopStr) == nil {
			req.Stop = []string{stopStr}
		} else {
			var stops []string
			if sonic.Unmarshal(raw.Stop, &stops) == nil {
				req.Stop = stops
			}
		}
	}
	if raw.ReasoningEffort != nil && strings.TrimSpace(*raw.ReasoningEffort) != "" {
		req.Reasoning = &canonical.ReasoningConfig{Effort: canonical.NormalizeEffort(*raw.ReasoningEffort)}
	}
	if strings.TrimSpace(raw.PromptCacheKey) != "" || hasKey(probe, "prompt_cache_key") {
		req.Cache.PromptCacheKey = raw.PromptCacheKey
	}
	if strings.TrimSpace(raw.PromptCacheRetention) != "" || hasKey(probe, "prompt_cache_retention") {
		req.Cache.PromptCacheRetention = raw.PromptCacheRetention
	}

	// messages
	for i, msg := range raw.Messages {
		cm := canonical.Message{Role: mapRole(msg.Role)}
		messageHasExplicitPresence := false
		messagePath := fmt.Sprintf("$.messages[%d]", i)
		if msg.Role != "" {
			if len(messageProbes) > i {
				req.MarkPresentRaw("message.role", messagePath+".role", messageProbes[i]["role"])
			} else {
				req.MarkPresentValue("message.role", messagePath+".role", msg.Role)
			}
			messageHasExplicitPresence = true
		}

		if msg.Role == "system" {
			var text string
			if sonic.Unmarshal(msg.Content, &text) == nil {
				req.SystemPrompt += text
				req.SystemInstruction = canonical.SystemInstruction{
					Blocks:         []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: text}},
					NativeCarrier:  "messages[].role=system",
					SourceLocation: "$.messages[]",
				}
			}
			req.ProjectSystemInstruction()
			continue
		}

		if msg.Role == "tool" {
			parts, err := decodeToolMessageContent(msg.Content)
			if err != nil {
				return nil, fmt.Errorf("openai decode tool message content: %w", err)
			}
			cm.Content = []canonical.ContentBlock{{
				Type:       canonical.ContentTypeToolResult,
				ToolResult: canonical.NewToolResult(msg.ToolCallID, parts, "", false),
			}}
			req.Messages = append(req.Messages, cm)
			continue
		}

		if len(msg.Content) > 0 {
			req.MarkPresentRaw("message.content", messagePath+".content", msg.Content)
			messageHasExplicitPresence = true
			if parts, ok := decodeOAIContentParts(msg.Content); ok {
				cm.Content = append(cm.Content, parts...)
			} else {
				var text string
				if sonic.Unmarshal(msg.Content, &text) == nil && text != "" {
					cm.Content = append(cm.Content, canonical.ContentBlock{
						Type: canonical.ContentTypeText,
						Text: text,
					})
				}
			}
		}
		if messageProbeHasKey(messageProbes, i, "reasoning_content") {
			req.MarkPresentRaw("reasoning.delta", messagePath+".reasoning_content", messageProbes[i]["reasoning_content"])
			messageHasExplicitPresence = true
			cm.Content = append(cm.Content, canonical.ContentBlock{
				Type: canonical.ContentTypeReasoning,
				Text: msg.ReasoningContent,
				Reasoning: &canonical.ReasoningContent{
					Text: msg.ReasoningContent,
				},
			})
		}

		// tool_calls
		if messageProbeHasKey(messageProbes, i, "tool_calls") {
			req.MarkPresentRaw("tool.call", messagePath+".tool_calls", messageProbes[i]["tool_calls"])
			messageHasExplicitPresence = true
		}
		for _, tc := range msg.ToolCalls {
			cm.Content = append(cm.Content, canonical.ContentBlock{
				Type: canonical.ContentTypeToolCall,
				ToolCall: &canonical.ToolCall{
					ID:        tc.ID,
					Name:      tc.Function.Name,
					Arguments: tc.Function.Arguments,
				},
			})
		}

		if len(cm.Content) > 0 || messageHasExplicitPresence {
			req.Messages = append(req.Messages, cm)
		}
	}

	// tools
	for _, t := range raw.Tools {
		req.Tools = append(req.Tools, canonical.Tool{
			Type:        t.Type,
			Name:        t.Function.Name,
			Description: t.Function.Description,
			Parameters:  t.Function.Parameters,
		})
	}
	if len(raw.WebSearchOptions) > 0 {
		req.Tools = append(req.Tools, canonical.Tool{
			Type:   "web_search_20250305",
			Name:   "web_search",
			Config: emptyMapAsNil(decodeOpenAIChatWebSearchOptions(raw.WebSearchOptions)),
		})
	}

	// tool_choice
	if len(raw.ToolChoice) > 0 {
		var tcStr string
		if sonic.Unmarshal(raw.ToolChoice, &tcStr) == nil {
			req.ToolChoice = &canonical.ToolChoice{Type: tcStr}
		} else {
			var tcObj struct {
				Type     string `json:"type"`
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			}
			if sonic.Unmarshal(raw.ToolChoice, &tcObj) == nil {
				req.ToolChoice = &canonical.ToolChoice{
					Type: tcObj.Type,
					Name: tcObj.Function.Name,
				}
			}
		}
	}

	// response_format
	if len(raw.ResponseFormat) > 0 {
		req.ResponseFormat = protocol.ParseOpenAIResponseFormat(raw.ResponseFormat)
	}

	jsonfacts.MarkRequestMappings(req, probe, "$", []jsonfacts.RequestMapping{
		{Key: "model", Mapping: "request.model.name"},
		{Key: "messages", Mapping: "conversation.messages"},
		{Key: "stream", Mapping: "stream.enabled"},
		{Key: "temperature", Mapping: "generation.temperature"},
		{Key: "top_p", Mapping: "generation.top_p"},
		{Key: "max_completion_tokens", Mapping: "generation.max_output_tokens"},
		{Key: "max_tokens", Mapping: "generation.max_output_tokens"},
		{Key: "reasoning_effort", Mapping: "reasoning.effort"},
		{Key: "stop", Mapping: "generation.stop_sequences"},
		{Key: "tools", Mapping: "tool.definitions"},
		{Key: "tool_choice", Mapping: "tool.choice"},
		{Key: "web_search_options", Mapping: "tool.web_search"},
		{Key: "response_format", Mapping: "response.format"},
		{Key: "metadata", Mapping: "request.metadata"},
		{Key: "prompt_cache_key", Mapping: "cache.prompt_cache_key"},
		{Key: "prompt_cache_retention", Mapping: "cache.prompt_cache_retention"},
		{Key: "service_tier", Mapping: "request.service_tier"},
	})
	jsonfacts.AddProviderScopedFields(req, jsonfacts.ProviderScopedSpecsFromProbe(probe, openAIChatProviderScopedMappings()))
	jsonfacts.AddUnknownFields(req, jsonfacts.UnknownSpecsFromProbe(probe, knownOpenAIChatRequestKey))
	req.ProjectSystemInstruction()
	if err := applyChatImageOutputIntent(req, probe); err != nil {
		return nil, err
	}
	if err := applyChatAudioOutputIntent(req, probe); err != nil {
		return nil, err
	}

	return req, nil
}

func applyChatImageOutputIntent(req *canonical.Request, probe map[string]json.RawMessage) error {
	var modalities []string
	if raw, ok := probe["modalities"]; ok {
		if err := sonic.Unmarshal(raw, &modalities); err != nil {
			return fmt.Errorf("openai decode modalities: %w", err)
		}
	}
	if !slices.Contains(modalities, "image") {
		return nil
	}
	image := &canonical.ImageRequest{Verb: canonical.ImageVerbGenerate}
	for _, msg := range req.Messages {
		for _, block := range msg.Content {
			if msg.Role != canonical.RoleUser {
				continue
			}
			switch {
			case block.Type == canonical.ContentTypeText && strings.TrimSpace(block.Text) != "":
				image.Prompt = strings.TrimSpace(block.Text)
			case block.Type == canonical.ContentTypeImage && block.Image != nil:
				ref, err := canonical.MediaRefFromImage(*block.Image)
				if err != nil {
					return fmt.Errorf("openai decode image reference: %w", err)
				}
				image.SourceImages = append(image.SourceImages, ref)
			}
		}
	}
	if len(image.SourceImages) > 0 {
		image.Verb = canonical.ImageVerbEdit
	}
	if raw, ok := probe["image_config"]; ok {
		var cfg struct {
			AspectRatio string `json:"aspect_ratio"`
			ImageSize   string `json:"image_size"`
		}
		if err := sonic.Unmarshal(raw, &cfg); err != nil {
			return fmt.Errorf("openai decode image_config: %w", err)
		}
		image.AspectRatio = cfg.AspectRatio
		image.Resolution = cfg.ImageSize
		if image.Resolution == "512" {
			image.Resolution = canonical.ImageResolution05K
		}
	}
	req.Image = image
	return nil
}

func chatImageOutputFields(req *canonical.Request) map[string]any {
	if req.Image == nil {
		return nil
	}
	out := map[string]any{"modalities": []string{"image", "text"}}
	cfg := map[string]any{}
	aspect := req.Image.AspectRatio
	w, h, sized := canonical.ParseImageSize(req.Image.Size)
	if aspect == "" && sized {
		aspect = canonical.NearestAspectRatio(w, h, canonical.GeminiImageAspectRatios)
	}
	if aspect != "" {
		cfg["aspect_ratio"] = aspect
	}
	resolution := req.Image.Resolution
	if resolution == "" && sized {
		resolution = canonical.ImageResolutionFor(max(w, h))
	}
	if resolution == canonical.ImageResolution05K {
		resolution = "512"
	}
	if resolution != "" {
		cfg["image_size"] = resolution
	}
	if len(cfg) > 0 {
		out["image_config"] = cfg
	}
	return out
}

// --- EncodeRequest ---

func (a *Adapter) EncodeRequest(req *canonical.Request) ([]byte, error) {
	if body, handled, err := encodeNonConversationRequest(req); handled {
		return body, err
	}
	if shouldEncodeOpenAIAudioRequest(req) {
		return encodeOpenAIAudioRequest(req)
	}
	if shouldEncodeOpenAIImageRequest(req) {
		return encodeOpenAIImageRequest(a.endpoint, req)
	}
	if shouldEncodeOpenAIEmbeddingRequest(req) {
		return encodeOpenAIEmbeddingRequest(req)
	}
	if shouldEncodeOpenAIVideoRequest(req) {
		return encodeOpenAIVideoRequest(req)
	}

	or := oaiRequest{
		Model:       req.Model,
		Stream:      req.Stream,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		Metadata:    req.Metadata,
		ServiceTier: req.ServiceTier,
	}

	if req.MaxTokens > 0 {
		or.MaxTokens = &req.MaxTokens
	}

	if len(req.Stop) > 0 {
		s, _ := sonic.Marshal(req.Stop)
		or.Stop = s
	}
	if req.Reasoning != nil && strings.TrimSpace(req.Reasoning.Effort) != "" {
		if effort := encodeOpenAIChatEffort(req.Reasoning.Effort, req.ModelReasoningEfforts); effort != "" {
			req.AuditReasoningEffortResolved("reasoning_effort", canonical.NormalizeEffort(req.Reasoning.Effort), effort)
			or.ReasoningEffort = &effort
		}
	}
	if strings.TrimSpace(req.Cache.PromptCacheKey) != "" {
		or.PromptCacheKey = strings.TrimSpace(req.Cache.PromptCacheKey)
	}
	if strings.TrimSpace(req.Cache.PromptCacheRetention) != "" {
		or.PromptCacheRetention = strings.TrimSpace(req.Cache.PromptCacheRetention)
	}

	// system prompt -> system message
	if req.SystemPrompt != "" {
		s, _ := sonic.Marshal(req.SystemPrompt)
		or.Messages = append(or.Messages, oaiMessage{
			Role:    "system",
			Content: s,
		})
	}

	// messages
	reasoner := isDeepSeekReasonerModel(req.Model)
	lastUserIdx := -1
	if reasoner {
		for i := range req.Messages {
			if req.Messages[i].Role == canonical.RoleUser && !openAICompatToolResultOnly(req.Messages[i].Content) {
				lastUserIdx = i
			}
		}
	}
	for i, msg := range req.Messages {
		if msg.Role == canonical.RoleSystemInstruction && msg.Synthetic {
			continue
		}
		om := oaiMessage{Role: reverseMapRole(msg.Role)}

		var (
			textParts        []string
			multipartContent []oaiContentPart
		)
		for _, cb := range msg.Content {
			switch cb.Type {
			case canonical.ContentTypeText:
				textParts = append(textParts, cb.Text)
				multipartContent = append(multipartContent, oaiContentPart{
					Type: "text",
					Text: cb.Text,
				})
			case canonical.ContentTypeImage:
				if cb.Image != nil {
					if !openAICompatibleModelSupportsImageInput(req.Model) {
						textParts = append(textParts, "[image input omitted: target model does not support image input]")
						continue
					}
					part := oaiContentPart{Type: "image_url", ImageURL: &struct {
						URL string `json:"url"`
					}{URL: openAIChatImageURL(*cb.Image)}}
					multipartContent = append(multipartContent, part)
				}
			case canonical.ContentTypeDocument:
				if cb.Document != nil && canonical.IsAudioMediaType(cb.Document.MediaType) {
					format, err := inputAudioFormat(cb.Document.MediaType)
					if err != nil {
						return nil, err
					}
					_, data := splitDataURL(cb.Document.Data)
					multipartContent = append(multipartContent, oaiContentPart{Type: "input_audio", InputAudio: &oaiInputAudio{Data: data, Format: format}})
					continue
				}
				if cb.Document != nil {
					multipartContent = append(multipartContent, oaiContentPart{Type: "file", File: &struct {
						FileData string `json:"file_data,omitempty"`
						FileID   string `json:"file_id,omitempty"`
						Filename string `json:"filename,omitempty"`
					}{
						FileData: documentDataURL(cb.Document),
						FileID:   cb.Document.FileID,
						Filename: cb.Document.Name,
					}})
				}
			case canonical.ContentTypeReasoning:
				if !reasoner || i >= lastUserIdx {
					om.ReasoningContent = appendOpenAIReasoningContent(om.ReasoningContent, reasoningBlockText(cb))
				}
			case canonical.ContentTypeToolCall:
				if cb.ToolCall != nil {
					om.ToolCalls = append(om.ToolCalls, oaiToolCall{
						ID:   cb.ToolCall.ID,
						Type: "function",
						Function: struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						}{
							Name:      cb.ToolCall.Name,
							Arguments: cb.ToolCall.Arguments,
						},
					})
				}
			case canonical.ContentTypeToolResult:
				if cb.ToolResult != nil {
					om.ToolCallID = cb.ToolResult.ToolCallID
					om.Role = "tool"
					textParts = append(textParts, chatToolResultText(cb.ToolResult))
				}
			}
		}

		if len(multipartContent) > 1 || (len(multipartContent) == 1 && multipartContent[0].Type != "text") {
			c, _ := jsonfacts.Encode.Marshal(multipartContent)
			om.Content = c
		} else if len(textParts) > 0 {
			text := ""
			for i, p := range textParts {
				if i > 0 {
					text += "\n"
				}
				text += p
			}
			c, _ := sonic.Marshal(text)
			om.Content = c
		} else if om.Content == nil {
			om.Content = json.RawMessage(`null`)
		}
		if om.Role == "assistant" && om.ReasoningContent == "" &&
			(openAICompatibleRequiresAssistantReasoningContent(req) || (reasoner && i > lastUserIdx)) {
			om.ReasoningContent = " "
		}

		or.Messages = append(or.Messages, om)
	}

	// tools
	for _, t := range req.Tools {
		switch canonical.HostedToolKind(t) {
		case canonical.ServerToolWebSearch:
			or.WebSearchOptions = encodeOpenAIChatWebSearchOptions(t.Config)
			continue
		case canonical.ServerToolWebFetch:

			continue
		}
		or.Tools = append(or.Tools, oaiTool{
			Type: coalesceToolType(t.Type),
			Function: struct {
				Name        string         `json:"name"`
				Description string         `json:"description,omitempty"`
				Parameters  map[string]any `json:"parameters,omitempty"`
			}{
				Name:        t.Name,
				Description: t.Description,
				Parameters:  t.Parameters,
			},
		})
	}

	if encoded := protocol.EncodeOpenAIChatResponseFormat(req.ResponseFormat); encoded != nil {
		data, _ := jsonfacts.Encode.Marshal(encoded)
		or.ResponseFormat = data
	}

	data, err := jsonfacts.Encode.Marshal(or)
	if err != nil {
		return nil, err
	}
	if data, err = applyOpenAICompatiblePresence(req, data); err != nil {
		return nil, err
	}
	fields := chatImageOutputFields(req)
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		raw, err := jsonfacts.Encode.Marshal(fields[key])
		if err != nil {
			return nil, err
		}
		if data, err = sjson.SetRawBytes(data, key, raw); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// --- DecodeResponse ---

// DecodeResponse decodes response from wire format.
func (a *Adapter) DecodeResponse(body []byte, _ http.Header) (*canonical.Response, error) {
	if looksLikeOpenAIEmbeddingResponse(body) {
		return decodeOpenAIEmbeddingResponse(body)
	}

	var raw oaiResponse
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai decode response: %w", err)
	}

	var errCheck struct {
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
	}
	if sonic.Unmarshal(body, &errCheck) == nil && errCheck.Error != nil {
		return nil, fmt.Errorf("openai error: %s: %s", errCheck.Error.Type, errCheck.Error.Message)
	}

	resp := &canonical.Response{
		ID:                 raw.ID,
		Model:              raw.Model,
		FinalModel:         raw.Model,
		ProviderResponseID: raw.ID,
	}

	resp.Usage = canonicalUsageFromOAI(raw.Usage)
	for _, choice := range raw.Choices {
		resp.Usage.WebSearchCalls += webSearchCallsFromAnnotations(choice.Message.Annotations)
	}
	resp.MarkExtracted("provider.response.id", "$.id")
	resp.MarkExtracted("response.model.name", "$.model")
	resp.MarkExtracted("usage.input_tokens", "$.usage.prompt_tokens")
	resp.MarkExtracted("usage.output_tokens", "$.usage.completion_tokens")
	resp.MarkExtracted("usage.total_tokens", "$.usage.total_tokens")
	resp.MarkExtracted("usage.cache_tokens", "$.usage.prompt_tokens_details.cached_tokens")
	resp.MarkExtracted("usage.reasoning_tokens", "$.usage.completion_tokens_details.reasoning_tokens")

	for _, choice := range raw.Choices {
		cm := canonical.Message{Role: canonical.RoleAssistant}

		if choice.Message.ReasoningContent != "" {
			cm.Content = append(cm.Content, canonical.ContentBlock{
				Type: canonical.ContentTypeReasoning,
				Text: choice.Message.ReasoningContent,
				Reasoning: &canonical.ReasoningContent{
					Text: choice.Message.ReasoningContent,
				},
			})
		}
		var text string
		if sonic.Unmarshal(choice.Message.Content, &text) == nil && text != "" {
			cm.Content = append(cm.Content, canonical.ContentBlock{
				Type:      canonical.ContentTypeText,
				Text:      text,
				Citations: canonicalCitationsFromOAI(choice.Message.Annotations),
			})
		}
		cm.Content = append(cm.Content, chatMessageImageBlocks(choice.Message.Images)...)

		for _, tc := range choice.Message.ToolCalls {
			cm.Content = append(cm.Content, canonical.ContentBlock{
				Type: canonical.ContentTypeToolCall,
				ToolCall: &canonical.ToolCall{
					ID:        tc.ID,
					Name:      tc.Function.Name,
					Arguments: tc.Function.Arguments,
				},
			})
		}

		resp.Choices = append(resp.Choices, canonical.Choice{
			Index:   choice.Index,
			Message: cm,
		})

		resp.StopReason = mapFinishReason(choice.FinishReason)
	}

	return resp, nil
}

// --- EncodeResponse ---

func (a *Adapter) EncodeResponse(resp *canonical.Response) ([]byte, error) {
	if isImageOperationID(resp.Resource.OperationID) {
		if _, ok := isXAIImageEndpoint(a.endpoint); ok {
			return encodeXAIImagesResponse(resp)
		}
		return encodeOpenAIImagesResponse(resp)
	}
	if body, handled, err := encodeNonConversationResponse(resp); handled {
		return body, err
	}

	if len(resp.Choices) == 0 {
		return nil, fmt.Errorf("openai encode response: operation %q has no choices to encode as a chat completion", resp.Resource.OperationID)
	}

	or := oaiResponse{
		ID:      resp.ID,
		Object:  "chat.completion",
		Created: time.Now().Unix(),
		Model:   resp.Model,
		Usage: &oaiUsage{
			PromptTokens:     int(resp.Usage.InputTokens),
			CompletionTokens: int(resp.Usage.OutputTokens),
			TotalTokens:      totalUsageTokens(resp.Usage),
			PromptTokensDetails: &oaiPromptTokensDetails{
				CachedTokens: int(resp.Usage.CacheReadTokens),
				AudioTokens:  int(resp.Usage.InputAudioTokens),
			},
			CompletionTokensDetails: &oaiCompletionTokensDetails{
				ReasoningTokens: int(resp.Usage.ReasoningTokens),
				AudioTokens:     int(resp.Usage.OutputAudioTokens),
			},
		},
	}

	for _, choice := range resp.Choices {
		om := oaiMessage{Role: "assistant"}
		var text string
		for _, cb := range choice.Message.Content {
			switch cb.Type {
			case canonical.ContentTypeText:
				om.Annotations = append(om.Annotations, oaiAnnotationsForBlock(cb, runeLen(text))...)
				text += cb.Text
			case canonical.ContentTypeReasoning:
				om.ReasoningContent = appendOpenAIReasoningContent(om.ReasoningContent, reasoningBlockText(cb))
			case canonical.ContentTypeImage:
				if cb.Image != nil {
					text = appendChatImageText(text, *cb.Image)
					om.Images = append(om.Images, chatMessageImage(*cb.Image))
				}
			case canonical.ContentTypeToolCall:
				if cb.ToolCall != nil {
					om.ToolCalls = append(om.ToolCalls, oaiToolCall{
						ID:   cb.ToolCall.ID,
						Type: "function",
						Function: struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						}{
							Name:      cb.ToolCall.Name,
							Arguments: cb.ToolCall.Arguments,
						},
					})
				}
			}
		}
		if text != "" {
			c, _ := sonic.Marshal(text)
			om.Content = c
		} else if om.Content == nil {
			om.Content = json.RawMessage(`null`)
		}

		or.Choices = append(or.Choices, oaiChoice{
			Index:        choice.Index,
			Message:      om,
			FinishReason: reverseMapFinishReason(resp.StopReason),
		})
	}

	return sonic.Marshal(or)
}

// --- Stream ---

func (a *Adapter) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {

	if string(data) == "[DONE]" {
		return []*canonical.StreamEvent{{Type: canonical.StreamEventDone}}, nil
	}
	if image, ok, err := decodeOpenAIImageStreamFrame(eventType, data); err != nil || ok {
		return image, err
	}

	if evt, ok, err := decodeAudioDoneStreamEvent(eventType, data); ok {
		if err != nil {
			return nil, err
		}
		return []*canonical.StreamEvent{evt}, nil
	}

	var chunk oaiStreamChunk
	if err := sonic.Unmarshal(data, &chunk); err != nil {
		return nil, fmt.Errorf("openai decode stream: %w", err)
	}

	evt := &canonical.StreamEvent{
		RawEventType: eventType,
		RawData:      data,
	}
	evt.ResponseID = chunk.ID
	evt.ProviderResponseID = chunk.ID
	evt.Model = chunk.Model

	if len(chunk.Choices) == 0 {

		if chunk.Usage != nil {
			evt.Type = canonical.StreamEventDelta
			setChatChunkUsage(evt, chunk.Usage, nil, 0)
		} else {
			evt.Type = canonical.StreamEventPing
		}
		return []*canonical.StreamEvent{evt}, nil
	}

	choice := chunk.Choices[0]
	finished := choice.FinishReason != nil && *choice.FinishReason != ""

	newEvent := func() *canonical.StreamEvent {
		e := &canonical.StreamEvent{
			RawEventType:       eventType,
			RawData:            data,
			Type:               canonical.StreamEventDelta,
			ResponseID:         chunk.ID,
			ProviderResponseID: chunk.ID,
			Model:              chunk.Model,
			Index:              choice.Index,
			ContentIndex:       choice.Index,
			OutputIndex:        choice.Index,
		}
		e.MarkExtracted("stream.event", "$")
		return e
	}

	var events []*canonical.StreamEvent

	var contentEvent *canonical.StreamEvent
	if choice.Delta.ReasoningContent != "" {
		e := newEvent()
		e.ReasoningDelta = []canonical.ContentBlock{{
			Type:      canonical.ContentTypeReasoning,
			Text:      choice.Delta.ReasoningContent,
			Reasoning: &canonical.ReasoningContent{Text: choice.Delta.ReasoningContent},
		}}
		e.SubEvents = append(e.SubEvents, canonical.StreamSubEvent{Type: "reasoning_delta", Index: e.Index})
		e.MarkExtracted("reasoning.delta", "$.choices[].delta.reasoning_content")
		events = append(events, e)
	}
	if choice.Delta.Content != nil && (*choice.Delta.Content != "" || !finished) {
		e := newEvent()
		e.Delta = &canonical.StreamDelta{Text: *choice.Delta.Content}
		e.ContentDelta = []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: *choice.Delta.Content}}
		e.MarkExtracted("content.text", "$.choices[].delta.content")
		events = append(events, e)
		contentEvent = e
	}

	for _, tc := range choice.Delta.ToolCalls {
		e := newEvent()
		td := canonical.ToolCallDelta{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: tc.Function.Arguments,
		}
		e.Delta = &canonical.StreamDelta{ToolCall: &td}
		e.ToolCallDelta = []canonical.ToolCallDelta{td}
		e.MarkExtracted("tool.call.delta", "$.choices[].delta.tool_calls")
		events = append(events, e)
	}

	webSearchCalls := webSearchCallsFromAnnotations(choice.Delta.Annotations)
	if finished {
		finish := newEvent()
		finish.Delta = &canonical.StreamDelta{StopReason: mapFinishReason(*choice.FinishReason)}

		events = append(events, finish)
	} else {
		if len(events) == 0 {

			e := newEvent()
			e.Delta = &canonical.StreamDelta{}
			events = append(events, e)
		}
	}
	setChatChunkUsage(events[len(events)-1], chunk.Usage, choice.Usage, webSearchCalls)

	if citations := canonicalCitationsFromOAI(choice.Delta.Annotations); len(citations) > 0 {
		target := events[len(events)-1]
		if contentEvent != nil {
			target = contentEvent
		}
		target.Citations = citations
	}

	canonical.MarkRawFrameSiblings(events)
	return events, nil
}

func (a *Adapter) EncodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	encoded := make([]protocol.EncodedStreamEvent, 0, 2)
	if evt != nil && evt.Type == canonical.StreamEventDone {

		if (evt.Delta != nil && (evt.Delta.Text != "" || evt.Delta.ToolCall != nil)) || streamReasoningContent(evt.ReasoningDelta) != "" {
			deltaEvt := *evt
			deltaEvt.Type = canonical.StreamEventDelta
			deltaEvt.Usage = nil
			if evt.Delta != nil {
				deltaCopy := *evt.Delta
				deltaCopy.StopReason = ""
				deltaEvt.Delta = &deltaCopy
			}
			if _, data, err := a.EncodeStreamEvent(&deltaEvt); err != nil {
				return nil, err
			} else if data != nil {
				encoded = append(encoded, protocol.EncodedStreamEvent{Data: data})
			}
		}
		if terminal := chatTerminalChunk(evt); terminal != nil {
			data, err := sonic.Marshal(terminal)
			if err != nil {
				return nil, err
			}
			encoded = append(encoded, protocol.EncodedStreamEvent{Data: data})
		}
		encoded = append(encoded, protocol.EncodedStreamEvent{Data: []byte("[DONE]")})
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

func isOpenAIImagePath(path string) bool {
	return strings.Contains(path, "/images/generations") || strings.Contains(path, "/images/edits") || strings.Contains(path, "/images/variations")
}

func isOpenAIAudioPath(path string) bool {
	return strings.Contains(path, "/audio/speech") || strings.Contains(path, "/audio/transcriptions") || strings.Contains(path, "/audio/translations")
}

func isOpenAIEmbeddingPath(path string) bool {
	return strings.Contains(path, "/embeddings")
}

func isOpenAIEmbeddingBody(body []byte) bool {
	keys, ok := topLevelKeys(body)
	return ok && keys["input"] && (keys["dimensions"] || keys["encoding_format"])
}

func topLevelKeys(body []byte) (keys map[string]bool, ok bool) {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return nil, false
	}
	root := gjson.Parse(unsafe.String(unsafe.SliceData(body), len(body)))
	if !root.IsObject() {
		return nil, false
	}
	keys = map[string]bool{}
	root.ForEach(func(k, _ gjson.Result) bool {
		keys[strings.Clone(k.String())] = true
		return true
	})
	return keys, true
}

func (a *Adapter) ReadsDocOnDemand(root jsondoc.Value) bool {
	var seen [9]bool
	for name := range root.Members() {
		for i, probe := range openAIChatOperationNames {
			if name == probe {
				seen[i] = true
			}
		}
	}
	input, dimensions, encodingFormat, prompt := seen[0], seen[1], seen[2], seen[3]
	if input && (dimensions || encodingFormat) {
		return false
	}
	return !prompt || !slices.Contains(seen[4:], true)
}

var openAIChatOperationNames = [9]string{"input", "dimensions", "encoding_format", "prompt", "duration_seconds", "duration", "resolution", "fps", "aspect_ratio"}

func shouldEncodeOpenAIEmbeddingRequest(req *canonical.Request) bool {
	if req == nil {
		return false
	}
	if req.Embedding != nil {
		return true
	}
	return strings.TrimSpace(req.OperationID) == "embedding.create"
}

const openAIEmbeddingEndpoint = "openai.embedding.create"

func openAIEmbeddingCodec() *embedrerank.Endpoint {
	ep, err := embedrerank.ForEndpoint(openAIEmbeddingEndpoint)
	if err != nil {
		panic(err)
	}
	return ep
}

func (a *Adapter) decodeEmbeddingRequest(body []byte) (*canonical.Request, error) {
	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          operationEmbeddingCreate,
		InboundSDKType:       "openai",
		InboundRequestFormat: "OpenAI Embeddings",
		InboundEndpointType:  "embedding",
		InboundOperation:     operationEmbeddingCreate,
		Transport:            "http",
		ClientFormat:         canonical.FormatOpenAI,
		Model:                gjson.GetBytes(body, "model").Str,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	if model := gjson.GetBytes(body, "model"); model.Exists() {
		req.MarkPresentRaw("request.model.name", "$.model", json.RawMessage(model.Raw))
	}
	if err := openAIEmbeddingCodec().DecodeRequest(body, req); err != nil {
		return nil, fmt.Errorf("openai embedding decode: %w", err)
	}
	return req, nil
}

func encodeOpenAIEmbeddingRequest(req *canonical.Request) ([]byte, error) {
	if req == nil || req.Embedding == nil {
		return nil, fmt.Errorf("openai embedding encode: missing Embedding subrequest")
	}
	return openAIEmbeddingCodec().EncodeRequest(req)
}

// ForEndpoint handles for endpoint.
func (a *Adapter) ForEndpoint(key string) (protocol.Adapter, error) {
	bound := *a
	bound.endpoint = key
	return embedrerank.Bind(&bound, key)
}

func (a *Adapter) decodeAudioRequest(body []byte, headers http.Header, path string) (*canonical.Request, error) {
	switch {
	case strings.Contains(path, "/audio/transcriptions"):
		return decodeOpenAIAudioTranscriptionRequest(operationAudioTranscribe, body, headers)
	case strings.Contains(path, "/audio/translations"):
		return decodeOpenAIAudioTranscriptionRequest(operationAudioTranslate, body, headers)
	default:
		return decodeOpenAIAudioSpeechRequest(body)
	}
}

func decodeOpenAIAudioSpeechRequest(body []byte) (*canonical.Request, error) {
	var probe map[string]json.RawMessage
	if err := sonic.Unmarshal(body, &probe); err != nil {
		return nil, fmt.Errorf("openai audio speech decode: %w", err)
	}
	model, err := rawJSONString(probe["model"])
	if err != nil {
		return nil, fmt.Errorf("openai audio speech model: %w", err)
	}
	streamFormat, err := rawJSONString(probe["stream_format"])
	if err != nil {
		return nil, fmt.Errorf("openai audio speech stream_format: %w", err)
	}
	req := newOpenAIAudioCanonicalRequest("audio.speech", model)
	req.Stream = strings.EqualFold(strings.TrimSpace(streamFormat), "sse")
	req.ProviderScopedFields[openAIAudioJSONBodyField] = cloneRawJSONMap(probe)
	if req.Speech, err = decodeOpenAISpeechSemantics(body); err != nil {
		return nil, err
	}
	if raw, ok := probe["model"]; ok {
		req.MarkPresentRaw("request.model.name", "$.model", raw)
	}
	if raw, ok := probe["stream_format"]; ok {
		req.MarkPresentRaw("stream.enabled", "$.stream_format", raw)
	}
	return req, nil
}

func decodeOpenAIAudioTranscriptionRequest(operationID string, body []byte, headers http.Header) (*canonical.Request, error) {
	_, params, err := mime.ParseMediaType(headers.Get("Content-Type"))
	if err != nil {
		return nil, fmt.Errorf("openai audio transcription content type: %w", err)
	}
	boundary := params["boundary"]
	if boundary == "" {
		return nil, fmt.Errorf("openai audio transcription missing boundary")
	}
	reader := multipart.NewReader(bytes.NewReader(body), boundary)
	parts := make(openAIAudioMultipartParts, 0, 8)
	model := ""
	streaming := false
	files := make([]canonical.FileRef, 0, 1)
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("openai audio transcription part: %w", err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, fmt.Errorf("openai audio transcription read %s: %w", part.FormName(), err)
		}
		item := openAIAudioMultipartPart{
			Name:        part.FormName(),
			FileName:    part.FileName(),
			ContentType: strings.TrimSpace(part.Header.Get("Content-Type")),
			Data:        append([]byte(nil), data...),
		}
		parts = append(parts, item)
		if item.FileName != "" {
			files = append(files, canonical.FileRef{Name: item.FileName, MIMEType: item.ContentType, Bytes: int64(len(item.Data))})
			continue
		}
		value := strings.TrimSpace(string(item.Data))
		switch item.Name {
		case "model":
			model = value
		case "stream":
			parsed, err := strconv.ParseBool(value)
			if err != nil {
				return nil, fmt.Errorf("openai audio multipart field stream: %w", err)
			}
			streaming = parsed
		}
	}
	req := newOpenAIAudioCanonicalRequest(operationID, model)
	req.Stream = streaming
	req.Files = files
	req.ProviderScopedFields[openAIAudioMultipartPartsField] = parts
	req.Transcription = transcriptionSemantics(operationID, parts)
	if model != "" {
		req.MarkPresentValue("request.model.name", "$multipart.model", model)
	}
	if hasOpenAIAudioMultipartField(parts, "stream") {
		req.MarkPresentValue("stream.enabled", "$multipart.stream", streaming)
	}
	return req, nil
}

func newOpenAIAudioCanonicalRequest(operationID, model string) *canonical.Request {
	req := &canonical.Request{
		Operation:            canonical.OperationResource,
		OperationID:          operationID,
		InboundSDKType:       "openai",
		InboundRequestFormat: "OpenAI Compatible",
		InboundEndpointType:  "audio",
		InboundOperation:     operationID,
		Transport:            "http",
		ClientFormat:         canonical.FormatOpenAI,
		Model:                model,
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}
	req.Resource.OperationID = operationID
	req.MarkExtracted("endpoint.operation", "catalog."+operationID)
	req.MarkExtracted("resource.operation_id", "catalog."+operationID)
	return req
}

func rawJSONString(raw json.RawMessage) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	var value string
	if err := sonic.Unmarshal(raw, &value); err != nil {
		return "", err
	}
	return value, nil
}

func cloneRawJSONMap(source map[string]json.RawMessage) map[string]json.RawMessage {
	clone := make(map[string]json.RawMessage, len(source))
	for key, value := range source {
		clone[key] = append(json.RawMessage(nil), value...)
	}
	return clone
}

func hasOpenAIAudioMultipartField(parts openAIAudioMultipartParts, name string) bool {
	for _, part := range parts {
		if part.FileName == "" && part.Name == name {
			return true
		}
	}
	return false
}

func shouldEncodeOpenAIAudioRequest(req *canonical.Request) bool {
	if req == nil {
		return false
	}
	switch strings.TrimSpace(req.OperationID) {
	case operationAudioSpeech, operationAudioTranscribe, operationAudioTranslate:
		return true
	default:
		return false
	}
}

func encodeOpenAIAudioRequest(req *canonical.Request) ([]byte, error) {
	if isOpenAIAudioTranscriptionOperation(req.OperationID) {
		return encodeOpenAIAudioTranscriptionRequest(req)
	}
	body := map[string]json.RawMessage{}
	raw, sameFormat := req.ProviderScopedFields[openAIAudioJSONBodyField].(map[string]json.RawMessage)
	switch {
	case sameFormat:
		body = cloneRawJSONMap(raw)
	case req.Speech != nil:

		encoded, err := encodeOpenAISpeechSemantics(req.Speech)
		if err != nil {
			return nil, err
		}
		body = encoded
	}
	if strings.TrimSpace(req.Model) != "" {
		model, err := sonic.Marshal(strings.TrimSpace(req.Model))
		if err != nil {
			return nil, err
		}
		body["model"] = model
	}
	if req.Stream {
		body["stream_format"] = json.RawMessage(`"sse"`)
	} else if original, err := rawJSONString(body["stream_format"]); err == nil && strings.EqualFold(strings.TrimSpace(original), "sse") {
		delete(body, "stream_format")
	}

	return jsonfacts.Encode.Marshal(body)
}

func isOpenAIAudioTranscriptionOperation(operationID string) bool {
	switch strings.TrimSpace(operationID) {
	case operationAudioTranscribe, operationAudioTranslate:
		return true
	default:
		return false
	}
}

func encodeOpenAIAudioTranscriptionRequest(req *canonical.Request) ([]byte, error) {
	parts := openAIAudioMultipartParts{}
	raw, sameFormat := req.ProviderScopedFields[openAIAudioMultipartPartsField].(openAIAudioMultipartParts)
	switch {
	case sameFormat:
		parts = raw
	case req.Transcription != nil:

		parts = transcriptionParts(req.Transcription)
	}
	buf := bytes.NewBuffer(nil)
	writer := multipart.NewWriter(buf)
	wroteModel := false
	wroteStream := false
	for _, part := range parts {
		data := part.Data
		if part.FileName == "" {
			switch part.Name {
			case "model":
				wroteModel = true
				if strings.TrimSpace(req.Model) != "" {
					data = []byte(strings.TrimSpace(req.Model))
				}
			case "stream":
				wroteStream = true
				data = []byte(strconv.FormatBool(req.Stream))
			}
			if err := writer.WriteField(part.Name, string(data)); err != nil {
				return nil, err
			}
			continue
		}
		header := make(textproto.MIMEHeader)
		header.Set("Content-Disposition", multipart.FileContentDisposition(part.Name, part.FileName))
		if part.ContentType != "" {
			header.Set("Content-Type", part.ContentType)
		}
		dst, err := writer.CreatePart(header)
		if err != nil {
			return nil, err
		}
		if _, err := dst.Write(data); err != nil {
			return nil, err
		}
	}
	if !wroteModel && strings.TrimSpace(req.Model) != "" {
		if err := writer.WriteField("model", strings.TrimSpace(req.Model)); err != nil {
			return nil, err
		}
	}
	if !wroteStream && req.Stream {
		if err := writer.WriteField("stream", "true"); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	if req.ProviderScopedFields == nil {
		req.ProviderScopedFields = map[string]any{}
	}
	req.ProviderScopedFields["provider.openai.multipart_content_type"] = writer.FormDataContentType()
	return buf.Bytes(), nil
}

var openAICompatiblePresenceEdits = []jsonfacts.PresenceEdit{
	{Presence: "stream.enabled", Kind: canonical.PresenceKindFalse, Path: "stream"},
	{Presence: "generation.max_output_tokens", Kind: canonical.PresenceKindZero, Path: "max_tokens"},
	{Presence: "generation.stop_sequences", Kind: canonical.PresenceKindEmptyArray, Path: "stop"},
	{Presence: "tool.definitions", Kind: canonical.PresenceKindEmptyArray, Path: "tools"},
	{Presence: "response.format", Kind: canonical.PresenceKindEmptyObject, Path: "response_format"},
	{Presence: "request.metadata", Kind: canonical.PresenceKindEmptyObject, Path: "metadata"},
	{Presence: "cache.prompt_cache_key", Kind: canonical.PresenceKindEmptyString, Path: "prompt_cache_key"},
	{Presence: "cache.prompt_cache_retention", Kind: canonical.PresenceKindEmptyString, Path: "prompt_cache_retention"},
	{Presence: "request.service_tier", Kind: canonical.PresenceKindEmptyString, Path: "service_tier"},
	{Presence: "conversation.messages", Kind: canonical.PresenceKindEmptyArray, Path: "messages"},
}

func applyOpenAICompatiblePresence(req *canonical.Request, body []byte) ([]byte, error) {
	body, err := jsonfacts.ApplyPresence(req, body, openAICompatiblePresenceEdits)
	if err != nil || req == nil || req.Presence.ContainsKind("conversation.messages", canonical.PresenceKindEmptyArray) {
		return body, err
	}
	for _, entry := range req.Presence.Entries {
		var member, raw string
		switch {
		case entry.MappingName == "message.content" && entry.Kind == canonical.PresenceKindNull:
			member, raw = "content", "null"
		case entry.MappingName == "tool.call" && entry.Kind == canonical.PresenceKindEmptyArray:
			member, raw = "tool_calls", "[]"
		default:
			continue
		}
		var index int
		if _, scanErr := fmt.Sscanf(entry.WirePath, "$.messages[%d].", &index); scanErr != nil {
			continue
		}
		message := gjson.GetBytes(body, fmt.Sprintf("messages.%d", index))
		if !message.IsObject() || message.Get(member).Exists() {
			continue
		}
		if body, err = sjson.SetRawBytes(body, fmt.Sprintf("messages.%d.%s", index, member), []byte(raw)); err != nil {
			return nil, fmt.Errorf("openai compatible: write the explicit messages[%d].%s: %w", index, member, err)
		}
	}
	return body, nil
}

func hasKey(probe map[string]json.RawMessage, key string) bool {
	if probe == nil {
		return false
	}
	_, ok := probe[key]
	return ok
}

// ProviderScopedMappingNames handles provider scoped mapping names.
func (a *Adapter) ProviderScopedMappingNames() []string {
	return jsonfacts.MappingNames(openAIChatProviderScopedMappings())
}

func openAIChatProviderScopedMappings() map[string]string {
	return map[string]string{
		"audio":               "provider.openai.audio",
		"frequency_penalty":   "provider.openai.frequency_penalty",
		"function_call":       "provider.openai.function_call",
		"functions":           "provider.openai.functions",
		"logit_bias":          "provider.openai.logit_bias",
		"logprobs":            "provider.openai.logprobs",
		"modalities":          "provider.openai.modalities",
		"n":                   "provider.openai.n",
		"parallel_tool_calls": "provider.openai.parallel_tool_calls",
		"prediction":          "provider.openai.prediction",
		"presence_penalty":    "provider.openai.presence_penalty",
		"safety_identifier":   "provider.openai.safety_identifier",
		"seed":                "provider.openai.seed",
		"store":               "provider.openai.store",
		"stream_options":      "provider.openai.stream_options",
		"top_logprobs":        "provider.openai.top_logprobs",
		"user":                "provider.openai.user",
		"verbosity":           "provider.openai.verbosity",
	}
}

// UnknownRequestMembers handles unknown request members.
func (a *Adapter) UnknownRequestMembers(body []byte) []string {
	return a.UnknownRequestDocMembers(protocol.DocRoot(body))
}

func knownOpenAIChatRequestKey(key string) bool {
	switch key {
	case "model", "messages", "stream", "max_tokens", "max_completion_tokens", "reasoning_effort", "temperature", "top_p", "stop", "tools", "tool_choice", "web_search_options", "response_format", "metadata", "prompt_cache_key", "prompt_cache_retention",
		"audio", "frequency_penalty", "function_call", "functions", "logit_bias", "logprobs", "modalities", "n", "parallel_tool_calls", "prediction", "presence_penalty", "safety_identifier", "seed", "service_tier", "store", "stream_options", "top_logprobs", "user", "verbosity":
		return true
	default:
		return false
	}
}

const (
	chatToolResultImageOmitted    = "[image omitted: OpenAI Chat Completions tool messages carry text only]"
	chatToolResultDocumentOmitted = "[file omitted: OpenAI Chat Completions tool messages carry text only]"
)

func (a *Adapter) OmitsToolResultMedia() bool { return true }

func chatToolResultText(result *canonical.ToolResult) string {
	if len(result.Parts) == 0 {
		return result.Content
	}
	pieces := make([]string, 0, len(result.Parts))
	for _, part := range result.Parts {
		switch part.Type {
		case canonical.ContentTypeText:
			pieces = append(pieces, part.Text)
		case canonical.ContentTypeImage:
			pieces = append(pieces, chatToolResultImageOmitted)
		case canonical.ContentTypeDocument:
			pieces = append(pieces, chatToolResultDocumentOmitted)
		}
	}
	return strings.Join(pieces, "\n")
}

func decodeToolMessageContent(raw json.RawMessage) ([]canonical.ContentBlock, error) {
	if len(raw) == 0 {
		return nil, nil
	}

	var text string
	if sonic.Unmarshal(raw, &text) == nil {
		return []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: text}}, nil
	}

	var items []oaiContentPart
	if err := sonic.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("无法解析为字符串或内容块数组: %w", err)
	}
	return contentBlocksFromOAIParts(items), nil
}

func decodeMessageProbes(raw json.RawMessage) []map[string]json.RawMessage {

	if len(raw) == 0 {
		return []map[string]json.RawMessage{}
	}
	var probes []map[string]json.RawMessage
	if sonic.Unmarshal(raw, &probes) != nil || probes == nil {
		return []map[string]json.RawMessage{}
	}
	return probes
}

func messageProbeHasKey(probes []map[string]json.RawMessage, index int, key string) bool {
	if index < 0 || index >= len(probes) {
		return false
	}
	_, ok := probes[index][key]
	return ok
}

func (a *Adapter) EncodeStreamEvent(evt *canonical.StreamEvent) (string, []byte, error) {
	if evt.RawDataPassthroughAllowed(a.Name()) {
		return evt.RawEventType, evt.RawData, nil
	}

	switch evt.Type {
	case canonical.StreamEventDone:
		return "", []byte("[DONE]"), nil

	case canonical.StreamEventPing:
		return "", nil, nil

	case canonical.StreamEventStart:

		return "", nil, nil

	case canonical.StreamEventError:
		msg := "stream failed"
		errType := "api_error"
		var code string
		if evt.Error != nil {
			if evt.Error.Message != "" {
				msg = evt.Error.Message
			}
			if evt.Error.Type != "" {
				errType = evt.Error.Type
			}
			code = evt.Error.Code
		}
		data, err := EncodeErrorEnvelope(http.StatusInternalServerError, protocol.ClientError{Message: msg, Type: errType, Code: code})
		return "error", data, err

	case canonical.StreamEventDelta:

		chunk := oaiStreamChunk{
			ID:      "chatcmpl-" + uuid.New().String()[:8],
			Object:  "chat.completion.chunk",
			Created: time.Now().Unix(),
			Model:   evt.Model,
			Choices: []oaiStreamChoice{},
		}

		reasoning := streamReasoningContent(evt.ReasoningDelta)
		if evt.Delta != nil || reasoning != "" {
			choice := oaiStreamChoice{Index: evt.Index}
			hasContent := false
			if reasoning != "" {
				choice.Delta.ReasoningContent = reasoning
				hasContent = true
			}
			if evt.Delta != nil {

				if evt.Delta.StopReason != "" {
					fr := reverseMapFinishReason(evt.Delta.StopReason)
					choice.FinishReason = &fr
					hasContent = true
				}
				if evt.Delta.Text != "" {
					choice.Delta.Content = &evt.Delta.Text
					hasContent = true
				}

				if evt.Delta.ToolCall != nil {
					choice.Delta.ToolCalls = []oaiToolCall{{
						ID:   evt.Delta.ToolCall.ID,
						Type: "function",
						Function: struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						}{
							Name:      evt.Delta.ToolCall.Name,
							Arguments: evt.Delta.ToolCall.Arguments,
						},
					}}
					hasContent = true
				}
			}

			if hasContent {
				chunk.Choices = []oaiStreamChoice{choice}
			}
		}

		if len(chunk.Choices) == 0 && len(evt.ToolCallDelta) > 0 {
			choice := oaiStreamChoice{Index: evt.Index}
			tcd := evt.ToolCallDelta[0]
			choice.Delta.ToolCalls = []oaiToolCall{{
				ID:   tcd.ID,
				Type: "function",
				Function: struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				}{
					Name:      tcd.Name,
					Arguments: tcd.Arguments,
				},
			}}
			chunk.Choices = []oaiStreamChoice{choice}
		}

		if evt.Usage != nil {
			chunk.Usage = &oaiUsage{
				PromptTokens:     int(evt.Usage.InputTokens),
				CompletionTokens: int(evt.Usage.OutputTokens),
				TotalTokens:      totalUsageTokens(*evt.Usage),
				PromptTokensDetails: &oaiPromptTokensDetails{
					CachedTokens: int(evt.Usage.CacheReadTokens),
					AudioTokens:  int(evt.Usage.InputAudioTokens),
				},
				CompletionTokensDetails: &oaiCompletionTokensDetails{
					ReasoningTokens: int(evt.Usage.ReasoningTokens),
					AudioTokens:     int(evt.Usage.OutputAudioTokens),
				},
			}
		}

		data, err := sonic.Marshal(chunk)
		return "", data, err

	default:
		return "", nil, fmt.Errorf("unsupported event type: %s", evt.Type)
	}
}

func streamReasoningContent(blocks []canonical.ContentBlock) string {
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

func chatTerminalChunk(evt *canonical.StreamEvent) *oaiStreamChunk {
	if evt == nil {
		return nil
	}
	stopReason := terminalStopReason(evt)
	if stopReason == "" && evt.Usage == nil {
		return nil
	}
	chunk := &oaiStreamChunk{
		ID:      firstNonEmptyString(evt.ResponseID, evt.ProviderResponseID, "chatcmpl-"+uuid.New().String()[:8]),
		Object:  "chat.completion.chunk",
		Created: time.Now().Unix(),
		Model:   evt.Model,
	}
	choice := oaiStreamChoice{Index: evt.Index}
	if stopReason != "" {
		finish := reverseMapFinishReason(stopReason)
		choice.FinishReason = &finish
	}
	if stopReason != "" {
		chunk.Choices = []oaiStreamChoice{choice}
	}
	if evt.Usage != nil {
		chunk.Usage = encodeUsage(evt.Usage)
	}
	return chunk
}

func encodeUsage(usage *canonical.Usage) *oaiUsage {
	if usage == nil {
		return nil
	}
	out := &oaiUsage{
		PromptTokens:     int(usage.InputTokens),
		CompletionTokens: int(usage.OutputTokens),
		TotalTokens:      totalUsageTokens(*usage),
		PromptTokensDetails: &oaiPromptTokensDetails{
			CachedTokens: int(usage.CacheReadTokens),
			AudioTokens:  int(usage.InputAudioTokens),
		},
		CompletionTokensDetails: &oaiCompletionTokensDetails{
			ReasoningTokens: int(usage.ReasoningTokens),
			AudioTokens:     int(usage.OutputAudioTokens),
		},
	}
	return out
}

func terminalStopReason(evt *canonical.StreamEvent) canonical.StopReason {
	if evt == nil {
		return ""
	}
	if evt.Delta != nil && evt.Delta.StopReason != "" {
		return evt.Delta.StopReason
	}
	if strings.TrimSpace(evt.FinishReason) != "" {
		return canonical.StopReason(evt.FinishReason)
	}
	return ""
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func appendOpenAIReasoningContent(current string, next string) string {
	if next == "" {
		return current
	}
	if current == "" {
		return next
	}
	return current + "\n" + next
}

func reasoningBlockText(block canonical.ContentBlock) string {
	if block.Reasoning != nil && block.Reasoning.Text != "" {
		return block.Reasoning.Text
	}
	return block.Text
}

func isDeepSeekV4OrNewerModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	idx := strings.Index(m, "deepseek-v")
	if idx < 0 {
		return false
	}
	rest := m[idx+len("deepseek-v"):]
	if len(rest) == 0 || rest[0] < '0' || rest[0] > '9' {
		return false
	}
	n := 0
	for i := 0; i < len(rest) && rest[i] >= '0' && rest[i] <= '9'; i++ {
		n = n*10 + int(rest[i]-'0')
	}
	return n >= 4
}

func openAICompatibleRequiresAssistantReasoningContent(req *canonical.Request) bool {
	if req == nil || !openAICompatibleReasoningRequested(req.Reasoning) {
		return false
	}
	return isDeepSeekV4OrNewerModel(req.Model)
}

func isDeepSeekReasonerModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	if idx := strings.LastIndexByte(m, '/'); idx >= 0 {
		m = m[idx+1:]
	}
	return m == "deepseek-reasoner" || strings.HasPrefix(m, "deepseek-reasoner-") ||
		m == "deepseek-r1" || strings.HasPrefix(m, "deepseek-r1-") || strings.HasPrefix(m, "deepseek-r1:")
}

func openAICompatToolResultOnly(blocks []canonical.ContentBlock) bool {
	if len(blocks) == 0 {
		return false
	}
	for i := range blocks {
		if blocks[i].Type != canonical.ContentTypeToolResult {
			return false
		}
	}
	return true
}

func openAICompatibleModelSupportsImageInput(model string) bool {
	normalized := strings.ToLower(strings.TrimSpace(model))
	return !strings.Contains(normalized, "deepseek-v4")
}

func openAICompatibleReasoningRequested(reasoning *canonical.ReasoningConfig) bool {
	if reasoning == nil {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(reasoning.Mode))
	if mode == "disabled" {
		return false
	}
	if reasoning.Enabled != nil {
		return *reasoning.Enabled
	}
	return mode != "" ||
		strings.TrimSpace(reasoning.Display) != "" ||
		strings.TrimSpace(reasoning.Effort) != "" ||
		strings.TrimSpace(reasoning.ThinkingLevel) != "" ||
		strings.TrimSpace(reasoning.Summary) != "" ||
		reasoning.BudgetTokens != nil ||
		reasoning.IncludeThoughts != nil
}

func (a *Adapter) OutboundPath(_ canonical.Operation) string {
	return "/v1/chat/completions"
}

func (a *Adapter) OutboundHeaders(req *canonical.Request) http.Header {
	if req != nil && req.ProviderScopedFields != nil {
		if value, ok := req.ProviderScopedFields["provider.openai.multipart_content_type"].(string); ok && strings.TrimSpace(value) != "" {
			return http.Header{"Content-Type": []string{value}}
		}
	}
	return http.Header{}
}

func mapRole(role string) canonical.Role {
	switch role {
	case "system":
		return canonical.RoleSystem
	case "user":
		return canonical.RoleUser
	case "assistant":
		return canonical.RoleAssistant
	case "tool":
		return canonical.RoleTool
	default:
		return canonical.Role(role)
	}
}

func reverseMapRole(role canonical.Role) string {
	if role == canonical.RoleDeveloper {
		return "system"
	}
	return string(role)
}

func openAIChatImageURL(image canonical.ImageContent) string {
	url := strings.TrimSpace(image.URL)
	data := strings.TrimSpace(image.Data)
	if url != "" {
		if strings.HasPrefix(url, "data:") {
			return url
		}
		return url
	}
	if data == "" {
		return ""
	}
	if strings.HasPrefix(data, "data:") {
		return data
	}
	mediaType := firstNonEmptyString(image.MediaType, "image/png")
	return "data:" + mediaType + ";base64," + data
}

func decodeOAIContentParts(raw json.RawMessage) ([]canonical.ContentBlock, bool) {
	var parts []oaiContentPart
	if sonic.Unmarshal(raw, &parts) != nil {
		return nil, false
	}
	return contentBlocksFromOAIParts(parts), true
}

func contentBlocksFromOAIParts(parts []oaiContentPart) []canonical.ContentBlock {
	out := make([]canonical.ContentBlock, 0, len(parts))
	for _, part := range parts {
		switch part.Type {
		case "text", "input_text", "output_text":
			out = append(out, canonical.ContentBlock{
				Type: canonical.ContentTypeText,
				Text: part.Text,
			})
		case "image_url", "input_image":
			if part.ImageURL != nil {
				out = append(out, canonical.ContentBlock{
					Type:  canonical.ContentTypeImage,
					Image: &canonical.ImageContent{URL: part.ImageURL.URL},
				})
			}
		case "file", "input_file":
			if part.File != nil {
				out = append(out, canonical.ContentBlock{
					Type: canonical.ContentTypeDocument,
					Document: &canonical.DocumentContent{
						Data:      part.File.FileData,
						FileID:    part.File.FileID,
						Name:      part.File.Filename,
						MediaType: mediaTypeFromDataURL(part.File.FileData),
					},
				})
			}
		case "input_audio":
			if part.InputAudio != nil {
				out = append(out, canonical.ContentBlock{
					Type:     canonical.ContentTypeDocument,
					Document: &canonical.DocumentContent{Data: part.InputAudio.Data, MediaType: inputAudioMediaType(part.InputAudio.Format)},
				})
			}
		}
	}
	return out
}

func inputAudioMediaType(format string) string {
	if format == "mp3" {
		return "audio/mpeg"
	}
	return "audio/wav"
}

func inputAudioFormat(mediaType string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(mediaType)) {
	case "audio/wav", "audio/x-wav", "audio/wave":
		return "wav", nil
	case "audio/mpeg", "audio/mp3":
		return "mp3", nil
	}
	return "", fmt.Errorf("openai encode: chat completions input_audio accepts wav and mp3, not %s", mediaType)
}

func documentDataURL(doc *canonical.DocumentContent) string {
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

func mediaTypeFromDataURL(value string) string {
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

func splitDataURL(value string) (mediaType, data string) {
	trimmed := strings.TrimSpace(value)
	if !strings.HasPrefix(trimmed, "data:") {
		return "", value
	}
	head, payload, ok := strings.Cut(strings.TrimPrefix(trimmed, "data:"), ",")
	if !ok {
		return "", value
	}
	mediaType, _, _ = strings.Cut(head, ";")
	return mediaType, payload
}

func decodeOpenAIChatWebSearchOptions(raw json.RawMessage) map[string]any {
	var options map[string]any
	if len(raw) == 0 || sonic.Unmarshal(raw, &options) != nil {
		return nil
	}
	config := map[string]any{"source_type": "openai_chat_web_search_options"}
	if size, ok := options["search_context_size"].(string); ok && strings.TrimSpace(size) != "" {
		config["search_context_size"] = size
	}
	if userLocation, ok := options["user_location"].(map[string]any); ok {
		if approximate, ok := userLocation["approximate"].(map[string]any); ok {
			config["user_location"] = normalizeOpenAIChatUserLocation(approximate)
		} else {
			config["user_location"] = normalizeOpenAIChatUserLocation(userLocation)
		}
	}
	return config
}

func encodeOpenAIChatWebSearchOptions(config map[string]any) json.RawMessage {
	options := map[string]any{}
	if size, ok := config["search_context_size"].(string); ok && strings.TrimSpace(size) != "" {
		options["search_context_size"] = size
	}
	if location, ok := config["user_location"].(map[string]any); ok && len(location) > 0 {
		options["user_location"] = map[string]any{
			"type":        "approximate",
			"approximate": openAIChatApproximateLocation(location),
		}
	}
	data, _ := jsonfacts.Encode.Marshal(options)
	if len(data) == 0 {
		return json.RawMessage(`{}`)
	}
	return data
}

func normalizeOpenAIChatUserLocation(in map[string]any) map[string]any {
	out := map[string]any{"type": "approximate"}
	for _, key := range []string{"city", "country", "region", "timezone"} {
		if value, ok := in[key].(string); ok && strings.TrimSpace(value) != "" {
			out[key] = value
		}
	}
	return out
}

func openAIChatApproximateLocation(in map[string]any) map[string]any {
	out := map[string]any{}
	for _, key := range []string{"city", "country", "region", "timezone"} {
		if value, ok := in[key].(string); ok && strings.TrimSpace(value) != "" {
			out[key] = value
		}
	}
	return out
}

func emptyMapAsNil(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	return in
}

func coalesceToolType(toolType string) string {
	if toolType == "" {
		return "function"
	}
	return toolType
}

func totalUsageTokens(usage canonical.Usage) int {
	if usage.TotalTokens > 0 {
		return int(usage.TotalTokens)
	}
	return int(usage.InputTokens + usage.OutputTokens)
}

func usagePromptCachedTokens(usage *oaiUsage) int {
	if usage == nil || usage.PromptTokensDetails == nil {
		return 0
	}
	return usage.PromptTokensDetails.CachedTokens
}

func usagePromptAudioTokens(usage *oaiUsage) int {
	if usage == nil || usage.PromptTokensDetails == nil {
		return 0
	}
	return usage.PromptTokensDetails.AudioTokens
}

func usageCompletionReasoningTokens(usage *oaiUsage) int {
	if usage == nil || usage.CompletionTokensDetails == nil {
		return 0
	}
	return usage.CompletionTokensDetails.ReasoningTokens
}

func usageCompletionAudioTokens(usage *oaiUsage) int {
	if usage == nil || usage.CompletionTokensDetails == nil {
		return 0
	}
	return usage.CompletionTokensDetails.AudioTokens
}

func mapFinishReason(reason string) canonical.StopReason {
	switch reason {
	case "stop":
		return canonical.StopReasonEnd
	case "length":
		return canonical.StopReasonMaxTokens
	case "tool_calls":
		return canonical.StopReasonToolUse
	case "content_filter":
		return canonical.StopReasonStop
	default:
		if reason == "" {
			return ""
		}
		return canonical.StopReason(reason)
	}
}

func reverseMapFinishReason(reason canonical.StopReason) string {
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

func isOpenAIVideoPath(path string) bool {
	return strings.Contains(path, "/videos")
}

func isOpenAIVideoBody(body []byte) bool {
	keys, ok := topLevelKeys(body)
	if !ok || !keys["prompt"] {
		return false
	}
	for _, k := range []string{"duration_seconds", "duration", "resolution", "fps", "aspect_ratio"} {
		if keys[k] {
			return true
		}
	}
	return false
}

func shouldEncodeOpenAIVideoRequest(req *canonical.Request) bool {
	if req == nil {
		return false
	}
	if req.Video != nil {
		return true
	}
	return strings.TrimSpace(req.OperationID) == "video.generate"
}

type oaiVideoRequest struct {
	Model           string `json:"model,omitempty"`
	Prompt          string `json:"prompt,omitempty"`
	DurationSeconds *int   `json:"duration_seconds,omitempty"`
	Resolution      string `json:"resolution,omitempty"`
	FPS             *int   `json:"fps,omitempty"`
	AspectRatio     string `json:"aspect_ratio,omitempty"`
	Seed            *int64 `json:"seed,omitempty"`
	User            string `json:"user,omitempty"`
}

func (a *Adapter) decodeVideoRequest(body []byte) (*canonical.Request, error) {
	var raw oaiVideoRequest
	if err := sonic.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("openai video decode: %w", err)
	}
	var probe map[string]json.RawMessage
	_ = sonic.Unmarshal(body, &probe)
	var durationMillis *int64
	if raw.DurationSeconds != nil {
		millis := int64(*raw.DurationSeconds) * 1_000
		durationMillis = &millis
	}

	req := &canonical.Request{
		Operation:            canonical.OperationGenerate,
		OperationID:          "video.generate",
		InboundSDKType:       "openai",
		InboundRequestFormat: "OpenAI Video Generations",
		InboundEndpointType:  "video",
		InboundOperation:     "video.generate",
		Transport:            "http",
		ClientFormat:         canonical.FormatOpenAI,
		Model:                raw.Model,
		Video: &canonical.VideoRequest{
			Prompt:         raw.Prompt,
			DurationMillis: durationMillis,
			Resolution:     raw.Resolution,
			FPS:            raw.FPS,
			AspectRatio:    raw.AspectRatio,
			Seed:           raw.Seed,
			User:           raw.User,
		},
		ProviderScopedFields: map[string]any{},
		ConversionPolicy:     canonical.ConversionPolicy{DropUnknownWithWarn: true},
	}

	// presence facts
	for _, mapping := range []struct {
		key  string
		path string
		name string
	}{
		{"model", "$.model", "request.model.name"},
		{"prompt", "$.prompt", "video.prompt"},
		{"duration_seconds", "$.duration_seconds", "video.duration_sec"},
		{"resolution", "$.resolution", "video.resolution"},
		{"fps", "$.fps", "video.fps"},
		{"aspect_ratio", "$.aspect_ratio", "video.aspect_ratio"},
		{"seed", "$.seed", "video.seed"},
		{"user", "$.user", "user"},
	} {
		if r, ok := probe[mapping.key]; ok {
			req.MarkPresentRaw(mapping.name, mapping.path, r)
		}
	}

	knownKeys := map[string]struct{}{
		"model": {}, "prompt": {}, "duration_seconds": {}, "duration": {},
		"resolution": {}, "fps": {}, "aspect_ratio": {}, "seed": {}, "user": {},
	}
	for k, v := range probe {
		if _, ok := knownKeys[k]; ok {
			continue
		}
		req.UnknownFields = append(req.UnknownFields, canonical.UnknownField{
			SDKType:              "openai",
			InboundRequestFormat: "OpenAI Video Generations",
			EndpointType:         "video",
			Operation:            "video.generate",
			WireLocation:         "body",
			WirePath:             "$." + k,
			WireName:             k,
			Reason:               "sdk_unknown",
			Value:                json.RawMessage(append([]byte(nil), v...)),
		})
	}

	return req, nil
}

func encodeOpenAIVideoRequest(req *canonical.Request) ([]byte, error) {
	if req == nil || req.Video == nil {
		return nil, fmt.Errorf("openai video encode: missing Video subrequest")
	}
	v := req.Video
	var seconds *int
	if v.DurationMillis != nil {

		s := int((*v.DurationMillis + 999) / 1_000)
		seconds = &s
	}
	out := oaiVideoRequest{
		Model:           req.Model,
		Prompt:          v.Prompt,
		DurationSeconds: seconds,
		Resolution:      v.Resolution,
		FPS:             v.FPS,
		AspectRatio:     v.AspectRatio,
		Seed:            v.Seed,
		User:            v.User,
	}
	return sonic.Marshal(out)
}

func encodeOpenAIChatEffort(raw string, modelEfforts []string) string {
	effort, _ := effortlevel.Resolve(canonical.NormalizeEffort(raw), modelEfforts)
	return effort
}
