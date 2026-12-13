// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package hunyuanchat_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestHunyuanNonStreamErrorMsgStructuredToolOutputAndNullInput(t *testing.T) {
	eng := convert.NewDefault()
	codec, err := eng.Codec("hunyuan_chat")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{
		Model:       "hunyuan-turbos-latest",
		Endpoint:    "hunyuan.conversation.chat_completions.create~tc3",
		ClientCodec: "hunyuan_chat",
	}

	// 1. DecodeResponse surfaces ErrorMsg envelope just like stream DecodeFrame.
	_, _, err = codec.DecodeResponse(call, &structure.Wire{
		Body: []byte(`{"Response":{"ErrorMsg":{"Code":4001,"Msg":"invalid secret key"}}}`),
	})
	if err == nil || !strings.Contains(err.Error(), "invalid secret key") {
		t.Fatalf("DecodeResponse expected ErrorMsg error, got %v", err)
	}

	// 2. EncodeRequest serializes structured "content"-typed tool results cleanly to text instead of raw wrapper JSON.
	req := &composite.Request{
		Kind:  composite.KindLanguage,
		Model: "hunyuan-turbos-latest",
		Language: &composite.LanguageRequest{
			Prompt: []composite.Message{
				{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
						Type: v4.LanguageModelMessageUserContentTypeText,
						Text: structure.Ptr("run tool"),
					}}},
				},
				{
					Role: v4.LanguageModelMessageRoleAssistant,
					Assistant: []composite.AssistantPart{{LanguageModelMessageAssistantContent: v4.LanguageModelMessageAssistantContent{
						Type:       v4.LanguageModelMessageAssistantContentTypeToolCall,
						ToolCallID: structure.Ptr("call_1"),
						ToolName:   structure.Ptr("lookup"),
						Input:      json.RawMessage(`{"q":"abc"}`),
					}}},
				},
				{
					Role: v4.LanguageModelMessageRoleTool,
					Tool: []composite.ToolPart{{LanguageModelMessageToolContent: v4.LanguageModelMessageToolContent{
						Type:       v4.LanguageModelMessageToolContentTypeToolResult,
						ToolCallID: structure.Ptr("call_1"),
						ToolName:   structure.Ptr("lookup"),
						Output: &v4.LanguageModelToolResultOutput{
							Type:  v4.LanguageModelToolResultOutputTypeContent,
							Value: json.RawMessage(`[{"type":"text","text":"part one"},{"type":"text","text":"part two"}]`),
						},
					}}},
				},
			},
		},
	}
	wireReq, _, err := codec.EncodeRequest(call, req)
	if err != nil {
		t.Fatalf("EncodeRequest: %v", err)
	}
	if got := gjson.GetBytes(wireReq.Body, "Messages.2.Content").String(); got != "part one\npart two" {
		t.Fatalf("Messages.2.Content = %q, want %q", got, "part one\npart two")
	}

	// 3. EncodeResponse normalizes "null" tool input to "{}".
	resp := &composite.Response{
		Kind: composite.KindLanguage,
		Language: &composite.LanguageResponse{
			Content: []composite.Content{{LanguageModelContent: v4.LanguageModelContent{
				Type:       v4.LanguageModelContentTypeToolCall,
				ToolCallID: structure.Ptr("call_1"),
				ToolName:   structure.Ptr("lookup"),
				Input:      structure.Ptr("null"),
			}}},
			FinishReason: v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedToolCalls},
		},
	}
	wireResp, _, err := codec.EncodeResponse(call, resp)
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}
	if got := gjson.GetBytes(wireResp.Body, "Response.Choices.0.Message.ToolCalls.0.Function.Arguments").String(); got != "{}" {
		t.Fatalf("EncodeResponse ToolCalls.0.Function.Arguments = %q, want {}", got)
	}
}
