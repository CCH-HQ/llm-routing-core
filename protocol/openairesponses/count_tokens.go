// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

const (
	operationTokenCountCreate = "token_count.create"
	tokenCountTotalField      = "token_count.total_tokens"
)

var (
	_ protocol.OperationRequestContent  = (*Adapter)(nil)
	_ protocol.OperationResponseDecoder = (*Adapter)(nil)
)

// DecodeOperationRequestContent decodes OpenAI/Azure Responses POST /v1/responses/input_tokens
// requests into canonical.Request for token_count.create.
func (a *Adapter) DecodeOperationRequestContent(operationID string, body []byte, req *canonical.Request) (bool, error) {
	if operationID != operationTokenCountCreate {
		return false, nil
	}
	decoded, err := a.DecodeRequest(body, http.Header{})
	if err != nil {
		return true, err
	}
	if req.Model == "" && decoded.Model != "" {
		req.Model = decoded.Model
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
	req.Session.PreviousResponseID = decoded.Session.PreviousResponseID
	req.Session.ConversationID = decoded.Session.ConversationID
	req.FieldAudit = append(req.FieldAudit, decoded.FieldAudit...)
	req.UnsafeReplayReasons = append(req.UnsafeReplayReasons, decoded.UnsafeReplayReasons...)
	return true, nil
}

// DecodeOperationResponse decodes OpenAI/Azure Responses input_tokens responses:
// {"object":"response.input_tokens","input_tokens":N}.
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	if operationID != operationTokenCountCreate {
		return a.DecodeResponse(body, headers)
	}
	if !jsonfacts.Readable(body) {
		return nil, fmt.Errorf("openairesponses %s decode response: body is not a JSON object", operationID)
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, fmt.Errorf("openairesponses %s decode response: body is not a JSON object", operationID)
	}
	tok := doc.Get("input_tokens")
	if !tok.Exists() || tok.Type != gjson.Number || tok.Int() < 0 {
		return nil, fmt.Errorf("openairesponses %s decode response: missing valid input_tokens", operationID)
	}
	n := tok.Int()
	resp := &canonical.Response{
		Resource: canonical.CanonicalResource{OperationID: operationTokenCountCreate},
		Usage: canonical.Usage{
			InputTokens: n,
			TotalTokens: n,
		},
		ProviderScopedFields: map[string]any{
			tokenCountTotalField: n,
		},
		RawHeaders: headers.Clone(),
	}
	resp.MarkExtracted("usage.input_tokens", "$.input_tokens")
	return resp, nil
}

func (a *Adapter) encodeCountTokensRequest(req *canonical.Request) ([]byte, error) {
	if req == nil {
		return nil, fmt.Errorf("openairesponses count_tokens encode: nil request")
	}
	scrubbed := *req
	scrubbed.Operation = canonical.OperationGenerate
	scrubbed.TokenCount = nil
	scrubbed.Stream = false
	scrubbed.MaxTokens = 0
	scrubbed.Temperature = nil
	scrubbed.TopP = nil
	scrubbed.Metadata = nil
	scrubbed.ServiceTier = ""
	scrubbed.Session.Store = nil
	scrubbed.Cache.PromptCacheKey = ""
	scrubbed.Cache.PromptCacheRetention = ""
	if req.TokenCount != nil {
		if strings.TrimSpace(req.TokenCount.Model) != "" {
			scrubbed.Model = req.TokenCount.Model
		}
		var parts []string
		for _, b := range req.TokenCount.Texts {
			if b.Type == canonical.ContentTypeText && b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		if len(parts) == 0 {
			return nil, fmt.Errorf("openairesponses count_tokens encode: no text content to count")
		}
		scrubbed.Messages = []canonical.Message{{
			Role:    canonical.RoleUser,
			Content: []canonical.ContentBlock{{Type: canonical.ContentTypeText, Text: strings.Join(parts, "\n\n")}},
		}}
	}
	return a.EncodeRequest(&scrubbed)
}

func encodeOpenAIResponsesCountTokensResponse(resp *canonical.Response) ([]byte, error) {
	inputTokens := resp.Usage.InputTokens
	if inputTokens == 0 {
		if v, ok := resp.ProviderScopedFields[tokenCountTotalField].(int64); ok {
			inputTokens = v
		}
	}
	return sonic.Marshal(struct {
		Object      string `json:"object"`
		InputTokens int64  `json:"input_tokens"`
	}{
		Object:      "response.input_tokens",
		InputTokens: inputTokens,
	})
}
