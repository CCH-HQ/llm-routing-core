// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package gemini

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

const (
	operationTokenCountCreate         = "token_count.create"
	tokenCountTotalField              = "token_count.total_tokens"
	tokenCountCachedField             = "token_count.cached_tokens"
	tokenCountBillableCharactersField = "token_count.billable_characters"

	tokenCountPromptDetailsField = "token_count.prompt_tokens_details"
	tokenCountCacheDetailsField  = "token_count.cache_tokens_details"

	fieldAuditReasonDropped = "dropped"
)

var _ protocol.OperationRequestContent = (*Adapter)(nil)

type geminiCountTokensBody struct {
	Contents               []geminiContent                    `json:"contents,omitempty"`
	SystemInstruction      *geminiInstruction                 `json:"systemInstruction,omitempty"`
	Tools                  []geminiTool                       `json:"tools,omitempty"`
	GenerationConfig       *geminiGenerationConfig            `json:"generationConfig,omitempty"`
	GenerateContentRequest *geminiCountGenerateContentRequest `json:"generateContentRequest,omitempty"`
}

type geminiCountGenerateContentRequest struct {
	Model             string                  `json:"model"`
	Contents          []geminiContent         `json:"contents"`
	SystemInstruction *geminiInstruction      `json:"systemInstruction,omitempty"`
	Tools             []geminiTool            `json:"tools,omitempty"`
	ToolConfig        *geminiToolConfig       `json:"toolConfig,omitempty"`
	GenerationConfig  *geminiGenerationConfig `json:"generationConfig,omitempty"`
}

// DecodeOperationRequestContent decodes operation request content from wire format.
func (a *Adapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if operationID != operationTokenCountCreate {
		return false, nil
	}
	body = googlegeneratecontent.CamelCountTokensRequestKeys(body)
	unwrapped := body
	var embeddedModel string
	wrapped := gjson.GetBytes(body, "generateContentRequest")
	if wrapped.IsObject() {
		if body != nil && wrapped.Index > 0 {
			unwrapped = body[wrapped.Index : wrapped.Index+len(wrapped.Raw)]
		} else {
			unwrapped = []byte(wrapped.Raw)
		}
		embeddedModel = strings.TrimPrefix(strings.TrimSpace(wrapped.Get("model").String()), "models/")
		if gjson.GetBytes(body, "contents").Exists() {
			req.AddFieldAudit(canonical.FieldAuditEntry{
				Direction:  "request",
				Kind:       canonical.FieldAuditKindDecodeTolerated,
				WirePath:   "$.contents",
				Reason:     fieldAuditReasonDropped,
				FieldClass: canonical.FieldClassObserved,
			})
		}
	}
	decoded, err := a.DecodeRequest(unwrapped, http.Header{})
	if err != nil {
		return true, err
	}
	if req.Model == "" {
		req.Model = firstNonEmpty(decoded.Model, embeddedModel)
	}
	req.Operation = canonical.OperationCountTokens
	if req.OperationID == "" {
		req.OperationID = operationID
	}
	req.SystemPrompt = decoded.SystemPrompt
	req.SystemBlocks = decoded.SystemBlocks
	req.SystemInstruction = decoded.SystemInstruction
	req.Messages = decoded.Messages
	req.Tools = decoded.Tools
	req.ToolChoice = decoded.ToolChoice
	req.Reasoning = decoded.Reasoning
	req.FieldAudit = append(req.FieldAudit, decoded.FieldAudit...)
	req.UnsafeReplayReasons = append(req.UnsafeReplayReasons, decoded.UnsafeReplayReasons...)

	wire := gjson.Parse(jsonview.Of(unwrapped))
	decodeGeminiCountToolChoice(wire, req.ToolChoice)
	decodeGeminiCountJSONSchemaParameters(wire, req.Tools)
	auditGeminiCountUnreadTools(wire, req)
	for i := range req.Messages {
		for j := range req.Messages[i].Content {
			block := &req.Messages[i].Content[j]

			if call := block.ToolCall; call != nil && (call.Arguments == "" || call.Arguments == "null") {
				call.Arguments = "{}"
			}
			if block.ToolResult != nil {
				unwrapGeminiCountFunctionResponse(block.ToolResult)
			}
		}
	}
	return true, nil
}

var geminiCountReadTools = map[string]bool{
	"functionDeclarations": true, "googleSearch": true, "googleSearchRetrieval": true, "urlContext": true,
}

func auditGeminiCountUnreadTools(wire gjson.Result, req *canonical.Request) {
	for i, tool := range wire.Get("tools").Array() {
		tool.ForEach(func(kind, _ gjson.Result) bool {
			if geminiCountReadTools[kind.String()] {
				return true
			}
			req.AddFieldAudit(canonical.FieldAuditEntry{
				Direction:  "request",
				Kind:       canonical.FieldAuditKindLossy,
				WirePath:   fmt.Sprintf("$.tools[%d].%s", i, kind.String()),
				WireName:   kind.String(),
				Reason:     "the " + kind.String() + " tool has no counterpart in a count request of another format and is not counted",
				FieldClass: canonical.FieldClassObserved,
			})
			return true
		})
	}
}

func decodeGeminiCountToolChoice(wire gjson.Result, choice *canonical.ToolChoice) {
	if choice == nil || choice.Type != "any" {
		return
	}
	names := wire.Get("toolConfig.functionCallingConfig.allowedFunctionNames").Array()
	if len(names) == 1 && names[0].String() != "" {
		choice.Type = "tool"
		choice.Name = names[0].String()
	}
}

func decodeGeminiCountJSONSchemaParameters(wire gjson.Result, tools []canonical.Tool) {
	for _, tool := range wire.Get("tools").Array() {
		for _, declaration := range tool.Get("functionDeclarations").Array() {
			schema := declaration.Get("parametersJsonSchema")
			if !schema.IsObject() || declaration.Get("parameters").Exists() {
				continue
			}
			name := declaration.Get("name").String()
			for i := range tools {
				if tools[i].Name == name && tools[i].Type == "" && tools[i].Parameters == nil {
					tools[i].Parameters, _ = schema.Value().(map[string]any)
					break
				}
			}
		}
	}
}

func unwrapGeminiCountFunctionResponse(result *canonical.ToolResult) {
	text := &result.Content
	if len(result.Parts) > 0 {
		if result.Parts[0].Type != canonical.ContentTypeText {
			return
		}
		text = &result.Parts[0].Text
	}
	response := gjson.Parse(*text)
	if !response.IsObject() {
		return
	}
	var value gjson.Result
	key, members := "", 0
	response.ForEach(func(k, v gjson.Result) bool {
		members++
		switch k.String() {
		case "name":
		case "content", "error":
			if key != "" || v.Type != gjson.String {
				key = ""
				return false
			}
			key, value = k.String(), v
		default:
			key = ""
			return false
		}
		return true
	})
	if key == "" || members > 2 {
		return
	}
	*text = value.String()
	if key == "error" {
		result.IsError = true
	}
	result.SyncContentFromParts()
}

func encodeGeminiCountTokensRequest(req *canonical.Request, vertex bool) ([]byte, error) {
	if req.TokenCount != nil {
		var parts []geminiPart
		for _, b := range req.TokenCount.Texts {
			if b.Type == canonical.ContentTypeText && b.Text != "" {
				parts = append(parts, geminiPart{Text: b.Text})
			}
		}
		if len(parts) == 0 {
			return nil, fmt.Errorf("gemini countTokens encode: no text content to count")
		}
		return jsonfacts.Encode.Marshal(geminiCountTokensBody{
			Contents: []geminiContent{{Role: "user", Parts: parts}},
		})
	}

	var system *geminiInstruction
	systemText := strings.TrimSpace(req.SystemPrompt)
	if systemText == "" && len(req.SystemBlocks) > 0 {
		systemText = collectTextBlocks(req.SystemBlocks)
	}
	if systemText != "" {
		system = &geminiInstruction{
			Role:  "user",
			Parts: []geminiPart{{Text: systemText}},
		}
	}
	contents := encodeGeminiCountContents(req)
	tools := encodeGeminiCountTools(req)
	toolConfig := encodeGeminiCountToolConfig(req.ToolChoice)
	var generation *geminiGenerationConfig
	if thinking := encodeGeminiThinkingConfig(req); thinking != nil {
		generation = &geminiGenerationConfig{ThinkingConfig: thinking}
	}
	if len(contents) == 0 {
		if system == nil && len(tools) == 0 {
			return nil, fmt.Errorf("gemini countTokens encode: no text content to count")
		}
		return nil, fmt.Errorf("gemini countTokens encode: generateContentRequest.contents is required")
	}
	if vertex {
		if toolConfig != nil {
			auditGeminiCountLossy(req, "$.toolConfig", "Vertex AI CountTokensRequest has no toolConfig field; omitted")
		}
		return jsonfacts.Encode.Marshal(geminiCountTokensBody{
			Contents:          contents,
			SystemInstruction: system,
			Tools:             tools,
			GenerationConfig:  generation,
		})
	}
	if system == nil && len(tools) == 0 && toolConfig == nil && generation == nil {
		return jsonfacts.Encode.Marshal(geminiCountTokensBody{Contents: contents})
	}
	model := strings.TrimPrefix(strings.TrimSpace(req.Model), "models/")
	if model == "" {
		return nil, fmt.Errorf("gemini countTokens encode: generateContentRequest.model is required")
	}
	return jsonfacts.Encode.Marshal(geminiCountTokensBody{
		GenerateContentRequest: &geminiCountGenerateContentRequest{
			Model:             "models/" + model,
			Contents:          contents,
			SystemInstruction: system,
			Tools:             tools,
			ToolConfig:        toolConfig,
			GenerationConfig:  generation,
		},
	})
}

func encodeGeminiCountContents(req *canonical.Request) []geminiContent {
	var contents []geminiContent
	var names map[string]string
	for _, msg := range req.Messages {
		if msg.Role == canonical.RoleSystem || (msg.Role == canonical.RoleSystemInstruction && msg.Synthetic) {
			continue
		}
		content := geminiContent{Role: encodeGeminiRole(msg.Role)}
		for _, block := range msg.Content {
			switch block.Type {
			case canonical.ContentTypeToolCall:
				call := block.ToolCall
				if call == nil {
					continue
				}
				if call.ID != "" {
					if names == nil {
						names = map[string]string{}
					}
					names[call.ID] = call.Name
				}
				content.Parts = append(content.Parts, geminiPart{FunctionCall: &geminiFunctionCall{
					ID:   call.ID,
					Name: call.Name,
					Args: decodeJSONMap(call.Arguments),
				}})
			case canonical.ContentTypeToolResult:
				if block.ToolResult != nil {
					content.Parts = appendGeminiCountToolResult(content.Parts, block.ToolResult, names)
				}
			default:
				content.Parts = appendGeminiContentPart(content.Parts, block)
			}
		}
		if len(content.Parts) > 0 {
			contents = append(contents, content)
		}
	}
	return contents
}

func appendGeminiCountToolResult(parts []geminiPart, result *canonical.ToolResult, names map[string]string) []geminiPart {
	name := names[result.ToolCallID]
	if name == "" {
		name = result.ToolCallID
	}
	key := "content"
	if result.IsError {
		key = "error"
	}
	response := &geminiFunctionResponse{
		ID:       result.ToolCallID,
		Name:     name,
		Response: map[string]any{"name": name, key: result.Content},
	}
	parts = append(parts, geminiPart{FunctionResponse: response})
	for _, part := range result.Parts {
		var media geminiPart
		switch {
		case part.Type == canonical.ContentTypeImage && part.Image != nil:
			media = geminiPartFromMedia(part.Image.MediaType, part.Image.Data, part.Image.URL, "image/png")
		case part.Type == canonical.ContentTypeDocument && part.Document != nil:
			media = geminiPartFromMedia(part.Document.MediaType, part.Document.Data, firstNonEmpty(part.Document.URL, part.Document.FileID), "application/pdf")
		default:
			continue
		}
		if media.InlineData != nil {
			response.Parts = append(response.Parts, media)
		} else {
			parts = append(parts, media)
		}
	}
	return parts
}

func encodeGeminiCountTools(req *canonical.Request) []geminiTool {
	var out []geminiTool
	var declarations []geminiFunctionDeclaration
	for i, tool := range req.Tools {
		switch canonical.HostedToolKind(tool) {
		case canonical.ServerToolWebSearch:
			search := encodeGeminiGoogleSearchTool(tool)
			if len(search.ExcludeDomains) > 0 || search.BlockingConfidence != "" {
				search.ExcludeDomains, search.BlockingConfidence = nil, ""
				auditGeminiCountLossy(req, fmt.Sprintf("$.tools[%d]", i), "countTokens googleSearch carries only searchTypes and timeRangeFilter")
			}
			out = append(out, geminiTool{GoogleSearch: search})
		case canonical.ServerToolWebFetch:
			out = append(out, geminiTool{URLContext: &geminiURLContext{}})
		default:
			if strings.TrimSpace(tool.Name) == "" {
				auditGeminiCountLossy(req, fmt.Sprintf("$.tools[%d]", i), "tool without a name cannot be written as a function declaration")
				continue
			}
			declarations = append(declarations, geminiFunctionDeclaration{
				Name:                 tool.Name,
				Description:          tool.Description,
				ParametersJSONSchema: tool.Parameters,
			})
		}
	}
	if len(declarations) > 0 {
		out = append(out, geminiTool{FunctionDeclarations: declarations})
	}
	return out
}

func auditGeminiCountLossy(req *canonical.Request, wirePath, reason string) {
	req.AddFieldAudit(canonical.FieldAuditEntry{
		Direction:  "request",
		Kind:       canonical.FieldAuditKindLossy,
		WirePath:   wirePath,
		Reason:     reason,
		FieldClass: canonical.FieldClassObserved,
	})
}

func encodeGeminiCountToolConfig(choice *canonical.ToolChoice) *geminiToolConfig {
	if choice == nil {
		return nil
	}
	config := &geminiFunctionCallingConfig{}
	switch strings.ToLower(strings.TrimSpace(choice.Type)) {
	case "auto":
		config.Mode = "AUTO"
	case "any", "required":
		config.Mode = "ANY"
	case "tool", "function":
		config.Mode = "ANY"
		if name := strings.TrimSpace(choice.Name); name != "" {
			config.AllowedFunctionNames = []string{name}
		}
	case "none":
		config.Mode = "NONE"
	case "validated":
		config.Mode = "VALIDATED"
	default:
		return nil
	}
	return &geminiToolConfig{FunctionCallingConfig: config}
}

type geminiCountTokensResponse struct {
	TotalTokens             *int64          `json:"totalTokens"`
	TotalBillableCharacters int64           `json:"totalBillableCharacters,omitempty"`
	CachedContentTokenCount int64           `json:"cachedContentTokenCount,omitempty"`
	PromptTokensDetails     json.RawMessage `json:"promptTokensDetails,omitempty"`
	CacheTokensDetails      json.RawMessage `json:"cacheTokensDetails,omitempty"`
}

func decodeGeminiCountTokensResponse(body []byte) (*canonical.Response, bool) {
	var raw geminiCountTokensResponse
	if sonic.Unmarshal(body, &raw) != nil || raw.TotalTokens == nil {
		return nil, false
	}
	resp := &canonical.Response{
		Resource: canonical.CanonicalResource{OperationID: operationTokenCountCreate},
		Usage: canonical.Usage{
			InputTokens:       *raw.TotalTokens,
			TotalTokens:       *raw.TotalTokens,
			CachedInputTokens: raw.CachedContentTokenCount,
			CacheReadTokens:   raw.CachedContentTokenCount,
		},
		ProviderScopedFields: map[string]any{
			tokenCountTotalField:  *raw.TotalTokens,
			tokenCountCachedField: raw.CachedContentTokenCount,
		},
	}
	if raw.TotalBillableCharacters > 0 {
		resp.ProviderScopedFields[tokenCountBillableCharactersField] = raw.TotalBillableCharacters
	}
	if details := modalityDetailsJSON(raw.PromptTokensDetails); details != "" {
		resp.ProviderScopedFields[tokenCountPromptDetailsField] = details
	}
	if details := modalityDetailsJSON(raw.CacheTokensDetails); details != "" {
		resp.ProviderScopedFields[tokenCountCacheDetailsField] = details
	}
	resp.ID = syntheticResponseID(body)
	resp.MarkExtracted("usage.input_tokens", "$.totalTokens")
	resp.MarkExtracted("usage.total_tokens", "$.totalTokens")
	resp.MarkExtracted("provider.response.id", "$.provider.synthetic_response_id")
	return resp, true
}

func modalityDetailsJSON(raw json.RawMessage) string {
	if details := gjson.ParseBytes(raw); details.IsArray() && len(details.Array()) > 0 {
		return details.Raw
	}
	return ""
}

func encodeGeminiCountTokensResponse(resp *canonical.Response, vertex bool) ([]byte, error) {
	totalTokens := resp.Usage.InputTokens
	if totalTokens == 0 {
		if v, ok := resp.ProviderScopedFields[tokenCountTotalField].(int64); ok {
			totalTokens = v
		}
	}
	out := geminiCountTokensResponse{TotalTokens: &totalTokens}
	if details, _ := resp.ProviderScopedFields[tokenCountPromptDetailsField].(string); details != "" {
		out.PromptTokensDetails = json.RawMessage(details)
	}
	if vertex {
		if chars, ok := resp.ProviderScopedFields[tokenCountBillableCharactersField].(int64); ok && chars > 0 {
			out.TotalBillableCharacters = chars
		}
		return sonic.Marshal(out)
	}
	cachedTokens := resp.Usage.CachedInputTokens
	if cachedTokens == 0 {
		if v, ok := resp.ProviderScopedFields[tokenCountCachedField].(int64); ok {
			cachedTokens = v
		}
	}
	if cachedTokens > 0 {
		out.CachedContentTokenCount = cachedTokens
	}
	if details, _ := resp.ProviderScopedFields[tokenCountCacheDetailsField].(string); details != "" {
		out.CacheTokensDetails = json.RawMessage(details)
	}
	return sonic.Marshal(out)
}
