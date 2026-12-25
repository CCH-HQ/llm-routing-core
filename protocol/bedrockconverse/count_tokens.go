// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

const (
	operationTokenCountCreate = "token_count.create"
	tokenCountTotalField      = "token_count.total_tokens"
)

var _ protocol.OperationResponseDecoder = (*Adapter)(nil)

// DecodeOperationResponse decodes non-conversation operation responses for Bedrock Converse,
// including Amazon Bedrock Runtime POST /model/{model}/count-tokens ({"inputTokens": N}).
func (a *Adapter) DecodeOperationResponse(operationID string, body []byte, headers http.Header) (*canonical.Response, error) {
	if operationID != operationTokenCountCreate {
		return a.DecodeResponse(body, headers)
	}
	if !jsonfacts.Readable(body) {
		return nil, fmt.Errorf("bedrock_converse %s decode response: body is not a JSON object", operationID)
	}
	doc := gjson.Parse(jsonfacts.BodyView(body))
	if !doc.IsObject() {
		return nil, fmt.Errorf("bedrock_converse %s decode response: body is not a JSON object", operationID)
	}
	tok := doc.Get("inputTokens")
	if !tok.Exists() || tok.Type != gjson.Number || tok.Int() < 0 {
		return nil, fmt.Errorf("bedrock_converse %s decode response: missing valid inputTokens", operationID)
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
	resp.MarkExtracted("usage.input_tokens", "$.inputTokens")
	return resp, nil
}

type bedrockCountTokensEnvelope struct {
	Input bedrockCountTokensInput `json:"input"`
}

type bedrockCountTokensInput struct {
	Converse bedrockCountTokensConverse `json:"converse"`
}

type bedrockCountTokensConverse struct {
	Messages   []bedrockCountMessage   `json:"messages"`
	System     []bedrockCountSystem    `json:"system,omitempty"`
	ToolConfig *bedrockCountToolConfig `json:"toolConfig,omitempty"`
}

type bedrockCountMessage struct {
	Role    string           `json:"role"`
	Content []map[string]any `json:"content"`
}

type bedrockCountSystem struct {
	Text string `json:"text"`
}

type bedrockCountToolConfig struct {
	Tools      []bedrockCountTool `json:"tools,omitempty"`
	ToolChoice map[string]any     `json:"toolChoice,omitempty"`
}

type bedrockCountTool struct {
	ToolSpec bedrockCountToolSpec `json:"toolSpec"`
}

type bedrockCountToolSpec struct {
	Name        string                `json:"name"`
	Description string                `json:"description,omitempty"`
	InputSchema bedrockCountToolInput `json:"inputSchema"`
}

type bedrockCountToolInput struct {
	JSON map[string]any `json:"json"`
}

func encodeBedrockCountTokensRequest(req *canonical.Request) ([]byte, error) {
	if req == nil {
		return nil, fmt.Errorf("bedrock_converse count_tokens encode: nil request")
	}
	if req.TokenCount != nil {
		var parts []string
		for _, b := range req.TokenCount.Texts {
			if b.Type == canonical.ContentTypeText && b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		if len(parts) == 0 {
			return nil, fmt.Errorf("bedrock_converse count_tokens encode: no text content to count")
		}
		env := bedrockCountTokensEnvelope{
			Input: bedrockCountTokensInput{
				Converse: bedrockCountTokensConverse{
					Messages: []bedrockCountMessage{{
						Role:    "user",
						Content: []map[string]any{{"text": strings.Join(parts, "\n\n")}},
					}},
				},
			},
		}
		return jsonfacts.Encode.Marshal(env)
	}

	converse := bedrockCountTokensConverse{
		Messages: make([]bedrockCountMessage, 0, len(req.Messages)),
		System:   encodeBedrockCountSystem(req),
	}

	for _, msg := range req.Messages {
		if msg.Role == canonical.RoleSystem || msg.Role == canonical.RoleSystemInstruction || msg.Role == canonical.RoleDeveloper {
			if msg.Synthetic {
				continue
			}
			for _, b := range msg.Content {
				if b.Type == canonical.ContentTypeText && b.Text != "" {
					converse.System = append(converse.System, bedrockCountSystem{Text: b.Text})
				}
			}
			continue
		}
		role := "user"
		if msg.Role == canonical.RoleAssistant {
			role = "assistant"
		}
		blocks := encodeBedrockCountBlocks(msg.Content)
		if len(blocks) == 0 {
			continue
		}
		converse.Messages = append(converse.Messages, bedrockCountMessage{
			Role:    role,
			Content: blocks,
		})
	}

	if tc := encodeBedrockCountToolConfig(req); tc != nil {
		converse.ToolConfig = tc
	}
	if len(converse.Messages) == 0 && len(converse.System) == 0 && converse.ToolConfig == nil {
		return nil, fmt.Errorf("bedrock_converse count_tokens encode: no content to count")
	}

	return jsonfacts.Encode.Marshal(bedrockCountTokensEnvelope{
		Input: bedrockCountTokensInput{Converse: converse},
	})
}

func encodeBedrockCountSystem(req *canonical.Request) []bedrockCountSystem {
	var out []bedrockCountSystem
	switch {
	case len(req.SystemInstruction.Blocks) > 0:
		for _, b := range req.SystemInstruction.Blocks {
			if b.Type == canonical.ContentTypeText && b.Text != "" {
				out = append(out, bedrockCountSystem{Text: b.Text})
			}
		}
	case len(req.SystemBlocks) > 0:
		for _, b := range req.SystemBlocks {
			if b.Type == canonical.ContentTypeText && b.Text != "" {
				out = append(out, bedrockCountSystem{Text: b.Text})
			}
		}
	case strings.TrimSpace(req.SystemPrompt) != "":
		out = append(out, bedrockCountSystem{Text: req.SystemPrompt})
	}
	return out
}

func encodeBedrockCountBlocks(blocks []canonical.ContentBlock) []map[string]any {
	out := make([]map[string]any, 0, len(blocks))
	for _, b := range blocks {
		switch b.Type {
		case canonical.ContentTypeText:
			if b.Text != "" {
				out = append(out, map[string]any{"text": b.Text})
			}
		case canonical.ContentTypeToolCall:
			if b.ToolCall != nil {
				input := map[string]any{}
				if trimmed := strings.TrimSpace(b.ToolCall.Arguments); trimmed != "" {
					_ = json.Unmarshal([]byte(trimmed), &input)
				}
				out = append(out, map[string]any{
					"toolUse": map[string]any{
						"toolUseId": b.ToolCall.ID,
						"name":      b.ToolCall.Name,
						"input":     input,
					},
				})
			}
		case canonical.ContentTypeToolResult:
			if b.ToolResult != nil {
				content := []map[string]any{}
				if b.ToolResult.Content != "" {
					content = append(content, map[string]any{"text": b.ToolResult.Content})
				}
				for _, sub := range b.ToolResult.Parts {
					if sub.Type == canonical.ContentTypeText && sub.Text != "" {
						content = append(content, map[string]any{"text": sub.Text})
					}
				}
				if len(content) == 0 {
					content = append(content, map[string]any{"text": ""})
				}
				tr := map[string]any{
					"toolUseId": b.ToolResult.ToolCallID,
					"content":   content,
				}
				if b.ToolResult.IsError {
					tr["status"] = "error"
				}
				out = append(out, map[string]any{"toolResult": tr})
			}
		case canonical.ContentTypeImage:
			if b.Image != nil && b.Image.Data != "" {
				format := bedrockMediaFormat(b.Image.MediaType, "png")
				out = append(out, map[string]any{
					"image": map[string]any{
						"format": format,
						"source": map[string]any{"bytes": b.Image.Data},
					},
				})
			}
		case canonical.ContentTypeDocument:
			if b.Document != nil && b.Document.Data != "" {
				format := bedrockMediaFormat(b.Document.MediaType, "pdf")
				name := strings.TrimSpace(b.Document.Name)
				if name == "" {
					name = "document"
				}
				out = append(out, map[string]any{
					"document": map[string]any{
						"format": format,
						"name":   name,
						"source": map[string]any{"bytes": b.Document.Data},
					},
				})
			}
		}
	}
	return out
}

func bedrockMediaFormat(mimeType, fallback string) string {
	m := strings.ToLower(strings.TrimSpace(mimeType))
	if _, sub, ok := strings.Cut(m, "/"); ok && sub != "" {
		if sub == "jpg" {
			return "jpeg"
		}
		return sub
	}
	return fallback
}

func encodeBedrockCountToolConfig(req *canonical.Request) *bedrockCountToolConfig {
	var tools []bedrockCountTool
	for _, t := range req.Tools {
		if (t.Type != "" && t.Type != "function") || strings.TrimSpace(t.Name) == "" {
			continue
		}
		schema := t.Parameters
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		tools = append(tools, bedrockCountTool{
			ToolSpec: bedrockCountToolSpec{
				Name:        t.Name,
				Description: t.Description,
				InputSchema: bedrockCountToolInput{JSON: schema},
			},
		})
	}
	if len(tools) == 0 {
		return nil
	}
	tc := &bedrockCountToolConfig{Tools: tools}
	if req.ToolChoice != nil {
		switch strings.ToLower(strings.TrimSpace(req.ToolChoice.Type)) {
		case "auto":
			tc.ToolChoice = map[string]any{"auto": map[string]any{}}
		case "any", "required":
			tc.ToolChoice = map[string]any{"any": map[string]any{}}
		case "tool", "function":
			if name := strings.TrimSpace(req.ToolChoice.Name); name != "" {
				tc.ToolChoice = map[string]any{"tool": map[string]any{"name": name}}
			}
		}
	}
	return tc
}
