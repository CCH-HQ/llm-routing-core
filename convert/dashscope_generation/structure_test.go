// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package dashscopegeneration_test

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestDashScopeGenerationFinishReasonDecodeAndEncode(t *testing.T) {
	eng := convert.NewDefault()
	codec, err := eng.Codec("dashscope_generation")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{
		Model:       "qwen-plus",
		Endpoint:    "alibaba.conversation.dashscope_generation.create",
		ClientCodec: "dashscope_generation",
	}

	decodeCases := []struct {
		name        string
		body        string
		wantUnified v4.LanguageModelFinishReasonUnified
		wantRaw     string
	}{
		{
			name:        "empty output.text with stop",
			body:        `{"request_id":"req-1","output":{"text":"","finish_reason":"stop"},"usage":{"input_tokens":5,"output_tokens":0}}`,
			wantUnified: v4.LanguageModelFinishReasonUnifiedStop,
			wantRaw:     "stop",
		},
		{
			name:        "null output.text with content_filter",
			body:        `{"request_id":"req-2","output":{"text":null,"finish_reason":"content_filter"},"usage":{"input_tokens":5,"output_tokens":0}}`,
			wantUnified: v4.LanguageModelFinishReasonUnifiedContentFilter,
			wantRaw:     "content_filter",
		},
		{
			name:        "omitted output.text with length",
			body:        `{"request_id":"req-3","output":{"finish_reason":"length"},"usage":{"input_tokens":5,"output_tokens":10}}`,
			wantUnified: v4.LanguageModelFinishReasonUnifiedLength,
			wantRaw:     "length",
		},
	}

	for _, tc := range decodeCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, _, err := codec.DecodeResponse(call, &structure.Wire{Body: []byte(tc.body)})
			if err != nil {
				t.Fatalf("DecodeResponse: %v", err)
			}
			if got := resp.Language.FinishReason.Unified; got != tc.wantUnified {
				t.Fatalf("finishReason.unified = %q, want %q", got, tc.wantUnified)
			}
			if got := structure.Deref(resp.Language.FinishReason.Raw); got != tc.wantRaw {
				t.Fatalf("finishReason.raw = %q, want %q", got, tc.wantRaw)
			}

			encoded, _, err := codec.EncodeResponse(call, resp)
			if err != nil {
				t.Fatalf("EncodeResponse: %v", err)
			}
			if got := gjson.GetBytes(encoded.Body, "output.choices.0.finish_reason").String(); got != tc.wantRaw {
				t.Fatalf("encoded finish_reason = %q, want %q (body=%s)", got, tc.wantRaw, encoded.Body)
			}
		})
	}

	t.Run("stream encoder preserves content_filter", func(t *testing.T) {
		streamCall := call
		streamCall.Streaming = true
		enc, err := codec.NewStreamEncoder(streamCall)
		if err != nil {
			t.Fatal(err)
		}
		zero := int64(0)
		frames, err := enc.Encode(&composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:         v4.LanguageModelStreamPartTypeFinish,
				FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedContentFilter},
				Usage: &v4.LanguageModelUsage{
					InputTokens:  v4.LanguageModelUsageInputTokens{Total: &zero},
					OutputTokens: v4.LanguageModelUsageOutputTokens{Total: &zero},
				},
			},
		})
		if err != nil {
			t.Fatalf("Encode Finish: %v", err)
		}
		if len(frames) != 1 {
			t.Fatalf("expected 1 frame, got %d", len(frames))
		}
		if got := gjson.GetBytes(frames[0].Data, "output.choices.0.finish_reason").String(); got != "content_filter" {
			t.Fatalf("stream finish_reason = %q, want content_filter (frame=%s)", got, frames[0].Data)
		}
	})

	t.Run("stream encoder upgrades stop to tool_calls when tools were emitted", func(t *testing.T) {
		streamCall := call
		streamCall.Streaming = true
		enc, err := codec.NewStreamEncoder(streamCall)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := enc.Encode(&composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:       v4.LanguageModelStreamPartTypeToolCall,
				ToolCallID: structure.Ptr("call_1"),
				ToolName:   structure.Ptr("lookup"),
				Input:      structure.Ptr(`{"q":"tea"}`),
			},
		}); err != nil {
			t.Fatalf("Encode ToolCall: %v", err)
		}
		zero := int64(0)
		frames, err := enc.Encode(&composite.StreamEvent{
			LanguageModelStreamPart: v4.LanguageModelStreamPart{
				Type:         v4.LanguageModelStreamPartTypeFinish,
				FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop},
				Usage: &v4.LanguageModelUsage{
					InputTokens:  v4.LanguageModelUsageInputTokens{Total: &zero},
					OutputTokens: v4.LanguageModelUsageOutputTokens{Total: &zero},
				},
			},
		})
		if err != nil {
			t.Fatalf("Encode Finish: %v", err)
		}
		if len(frames) != 1 {
			t.Fatalf("expected 1 finish frame, got %d", len(frames))
		}
		if got := gjson.GetBytes(frames[0].Data, "output.choices.0.finish_reason").String(); got != "tool_calls" {
			t.Fatalf("stream finish_reason = %q, want tool_calls (frame=%s)", got, frames[0].Data)
		}
	})
}
