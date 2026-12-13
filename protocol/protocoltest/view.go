// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/jsondoc"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/rawview"
)

type ViewCompareOptions struct {
	SemanticToolJSON bool
}

// CompareRequestView handles compare request view.
func CompareRequestView(adapter protocol.Adapter, body []byte, headers http.Header, opts ViewCompareOptions) string {
	reader, ok := adapter.(protocol.RequestViewReader)
	if !ok {
		return fmt.Sprintf("adapter %s does not implement protocol.RequestViewReader", adapter.Name())
	}
	if headers == nil {
		headers = http.Header{}
	}
	decoded, err := adapter.DecodeRequest(body, headers.Clone())
	if err != nil {
		return ""
	}
	got := reader.ReadRequestView(body, headers.Clone())
	want := rawview.FromCanonical(decoded)
	DecodeViewTexts(got)
	DecodeViewTexts(want)
	if opts.SemanticToolJSON {
		normalizeToolJSON(got)
		normalizeToolJSON(want)
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		return fmt.Sprintf("request view mismatch\n got: %s\nwant: %s\nbody=%s", gotJSON, wantJSON, body)
	}
	return ""
}

// DecodeViewTexts decodes view texts from wire format.
func DecodeViewTexts(view *rawview.Request) {
	view.SystemPrompt = plainText(view.SystemPrompt)
	decodeBlockTexts(view.SystemInstruction.Blocks)
	decodeBlockTexts(view.SystemBlocks)
	for i := range view.Messages {
		decodeBlockTexts(view.Messages[i].Blocks)
	}
}

func decodeBlockTexts(blocks []rawview.Block) {
	for i := range blocks {
		block := &blocks[i]
		block.Text = plainText(block.Text)
		if block.Reasoning != nil {
			block.Reasoning.Text = plainText(block.Reasoning.Text)
		}
		if block.ToolCall != nil {
			block.ToolCall.Arguments = plainText(block.ToolCall.JSONArguments())
			block.ToolCall.Input = plainText(block.ToolCall.Input)
		}
		if block.ToolResult != nil {
			block.ToolResult.Content = plainText(block.ToolResult.Content)
			decodeBlockTexts(block.ToolResult.Parts)
		}
		if block.Compaction != nil {
			block.Compaction.EncryptedContent = plainText(block.Compaction.EncryptedContent)
		}
		if block.AgentMessage != nil {
			for j := range block.AgentMessage.Parts {
				part := &block.AgentMessage.Parts[j]
				part.Text = plainText(part.Text)
				part.EncryptedContent = plainText(part.EncryptedContent)
			}
		}
	}
}

func plainText(text jsondoc.Text) jsondoc.Text {
	return jsondoc.Plain(strings.Clone(text.String()))
}

func normalizeToolJSON(view *rawview.Request) {
	for i := range view.Messages {
		for j := range view.Messages[i].Blocks {
			block := &view.Messages[i].Blocks[j]
			if block.ToolCall != nil {
				block.ToolCall.Arguments = semanticJSON(block.ToolCall.Arguments)
			}
			if block.ToolResult != nil {
				block.ToolResult.Content = semanticJSON(block.ToolResult.Content)

				for k := range block.ToolResult.Parts {
					if part := &block.ToolResult.Parts[k]; part.Type == canonical.ContentTypeText {
						part.Text = semanticJSON(part.Text)
					}
				}
			}
		}
	}
}

func semanticJSON(text jsondoc.Text) jsondoc.Text {
	raw := text.String()
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return text
	}
	out, err := json.Marshal(normalizeNegativeZero(v))
	if err != nil {
		return text
	}
	return jsondoc.Plain(string(out))
}

func normalizeNegativeZero(v any) any {
	switch typed := v.(type) {
	case float64:
		if typed == 0 {
			return float64(0)
		}
		return typed
	case []any:
		for i := range typed {
			typed[i] = normalizeNegativeZero(typed[i])
		}
		return typed
	case map[string]any:
		for key, value := range typed {
			typed[key] = normalizeNegativeZero(value)
		}
		return typed
	default:
		return v
	}
}
