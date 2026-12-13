// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages_test

import (
	"errors"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	anthropicmessages "github.com/CCH-HQ/llm-routing-core/convert/anthropic_messages"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// TestImageInputLimitsFromCatalog 校验 anthropic_messages 转换器从端点目录读取
// x-cchp-imageInput 后，拒绝图片时的错误字段、报错文案与 FitsEndpoint 判定与原先完全一致。
func TestImageInputLimitsFromCatalog(t *testing.T) {
	t.Parallel()
	rt := convert.Default()
	codec, err := rt.Codec("anthropic_messages")
	if err != nil {
		t.Fatalf("Codec(anthropic_messages): %v", err)
	}

	makeImageReq := func(mediaType string, data *v4.SharedFileData) *composite.Request {
		return &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "claude-sonnet-4-6",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{
						Type:      v4.LanguageModelMessageUserContentTypeFile,
						MediaType: structure.Ptr(mediaType),
						Data:      data,
					}},
				}},
			},
		}
	}

	urlVal := "https://example.com/a.png"
	urlData := &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &urlVal}
	fileData := &v4.SharedFileData{Type: v4.SharedFileDataTypeReference, Reference: map[string]string{"anthropic": "file_123"}}
	b64Data := &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: "iVBORw0KGgo="}

	cases := []struct {
		name       string
		endpoint   string
		mediaType  string
		data       *v4.SharedFileData
		wantReason string // 空字符串表示允许通过
	}{
		{
			name:       "xai_rejects_file_source",
			endpoint:   "xai.conversation.anthropic_messages.create",
			mediaType:  "image/png",
			data:       fileData,
			wantReason: "an image with a file source cannot be sent to xai.conversation.anthropic_messages.create (https://api.x.ai/api-docs/openapi.json#/components/schemas/MessageRequest)",
		},
		{
			name:       "xai_rejects_gif",
			endpoint:   "xai.conversation.anthropic_messages.create",
			mediaType:  "image/gif",
			data:       b64Data,
			wantReason: "an image of media type image/gif cannot be sent to xai.conversation.anthropic_messages.create (https://api.x.ai/api-docs/openapi.json#/components/schemas/MessageRequest)",
		},
		{
			name:      "xai_accepts_url_and_webp",
			endpoint:  "xai.conversation.anthropic_messages.create",
			mediaType: "image/webp",
			data:      urlData,
		},
		{
			name:       "ollama_rejects_url",
			endpoint:   "ollama.conversation.anthropic_messages.create",
			mediaType:  "image/png",
			data:       urlData,
			wantReason: "an image with a url source cannot be sent to ollama.conversation.anthropic_messages.create (https://docs.ollama.com/api/anthropic-compatibility)",
		},
		{
			name:       "ollama_rejects_gif",
			endpoint:   "ollama.conversation.anthropic_messages.create",
			mediaType:  "image/gif",
			data:       b64Data,
			wantReason: "an image of media type image/gif cannot be sent to ollama.conversation.anthropic_messages.create (https://docs.ollama.com/api/anthropic-compatibility)",
		},
		{
			name:      "ollama_accepts_base64_png",
			endpoint:  "ollama.conversation.anthropic_messages.create",
			mediaType: "image/png",
			data:      b64Data,
		},
		{
			name:       "vertex_rejects_url",
			endpoint:   anthropicmessages.VertexAnthropicMessagesEndpoint,
			mediaType:  "image/png",
			data:       urlData,
			wantReason: "an image with a url source cannot be sent to google.conversation.anthropic_messages.create~vertex (https://platform.claude.com/docs/en/build-with-claude/claude-on-vertex-ai)",
		},
		{
			// Vertex 原来在转换期只检查图片来源；目录的 formats 只用于图片预处理，转换期不新增媒体类型报错(§2.2)。
			name:      "vertex_keeps_base64_bmp_at_conversion",
			endpoint:  anthropicmessages.VertexAnthropicMessagesEndpoint,
			mediaType: "image/bmp",
			data:      b64Data,
		},
		{
			name:      "vertex_accepts_base64_gif",
			endpoint:  anthropicmessages.VertexAnthropicMessagesEndpoint,
			mediaType: "image/gif",
			data:      b64Data,
		},
		{
			name:       "dashscope_rejects_file_source",
			endpoint:   "dashscope.conversation.anthropic_messages.create",
			mediaType:  "image/png",
			data:       fileData,
			wantReason: "an image with a file source cannot be sent to dashscope.conversation.anthropic_messages.create (https://help.aliyun.com/zh/model-studio/claude-code)",
		},
		{
			name:       "minimax_rejects_file_source",
			endpoint:   "minimax.conversation.anthropic_messages.create",
			mediaType:  "image/png",
			data:       fileData,
			wantReason: "an image with a file source cannot be sent to minimax.conversation.anthropic_messages.create (https://platform.minimaxi.com/docs/api-reference/text-chat-anthropic)",
		},
		{
			name:      "minimax_accepts_url",
			endpoint:  "minimax.conversation.anthropic_messages.create",
			mediaType: "image/png",
			data:      urlData,
		},
		{
			name:       "siliconflow_rejects_bmp",
			endpoint:   "siliconflow.conversation.anthropic_messages.create",
			mediaType:  "image/bmp",
			data:       b64Data,
			wantReason: "an image of media type image/bmp cannot be sent to siliconflow.conversation.anthropic_messages.create (https://docs.siliconflow.cn/docs/api/messages-post)",
		},
		{
			name:      "siliconflow_accepts_gif",
			endpoint:  "siliconflow.conversation.anthropic_messages.create",
			mediaType: "image/gif",
			data:      b64Data,
		},
		{
			// Bedrock 与 Anthropic 官方端点原来在转换期不检查图片；目录限制只用于图片预处理，
			// 预处理关闭或媒体处理不可用时图片原样发出，客户端收到上游的原始错误(§2.2、§5.5)。
			name:      "bedrock_keeps_url_at_conversion",
			endpoint:  "amazon_bedrock.conversation.anthropic_messages.create",
			mediaType: "image/png",
			data:      urlData,
		},
		{
			name:      "anthropic_keeps_heic_at_conversion",
			endpoint:  "anthropic.conversation.anthropic_messages.create",
			mediaType: "image/heic",
			data:      b64Data,
		},
		{
			name:      "anthropic_accepts_file_source",
			endpoint:  "anthropic.conversation.anthropic_messages.create",
			mediaType: "image/png",
			data:      fileData,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := codec.EncodeRequest(structure.Call{
				Endpoint: tc.endpoint,
				Model:    "claude-sonnet-4-6",
			}, makeImageReq(tc.mediaType, tc.data))
			if tc.wantReason == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			var unsup *structure.UnsupportedError
			if !errors.As(err, &unsup) {
				t.Fatalf("err = %v, want *structure.UnsupportedError", err)
			}
			if unsup.Field != "file" {
				t.Errorf("Field = %q, want %q", unsup.Field, "file")
			}
			if unsup.Reason != tc.wantReason {
				t.Errorf("Reason =\n  %q\nwant:\n  %q", unsup.Reason, tc.wantReason)
			}
		})
	}
}

// TestFitsEndpointImageInputFromCatalog 校验 FitsEndpoint 读取目录图片限制时的同格式判定。
func TestFitsEndpointImageInputFromCatalog(t *testing.T) {
	t.Parallel()
	gifBody := []byte(`{"model":"m","max_tokens":16,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/gif","data":"R0lGODlh"}}]}]}`)
	pngBody := []byte(`{"model":"m","max_tokens":16,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}]}]}`)
	urlBody := []byte(`{"model":"m","max_tokens":16,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}}]}]}`)
	heicBody := []byte(`{"model":"m","max_tokens":16,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/heic","data":"AAAA"}}]}]}`)

	if anthropicmessages.FitsEndpoint("xai.conversation.anthropic_messages.create", gifBody) {
		t.Errorf("xai 应拒绝 image/gif")
	}
	if !anthropicmessages.FitsEndpoint("xai.conversation.anthropic_messages.create", pngBody) {
		t.Errorf("xai 应接受 image/png")
	}
	if anthropicmessages.FitsEndpoint("ollama.conversation.anthropic_messages.create", urlBody) {
		t.Errorf("ollama 应拒绝 url 图片")
	}
	// 原来在转换期不检查图片的端点保持同格式透传：目录限制只用于图片预处理(§2.2)。
	if !anthropicmessages.FitsEndpoint("amazon_bedrock.conversation.anthropic_messages.create", urlBody) {
		t.Errorf("amazon_bedrock 在转换期不检查图片来源，url 图片应同格式透传")
	}
	if !anthropicmessages.FitsEndpoint("anthropic.conversation.anthropic_messages.create", heicBody) {
		t.Errorf("anthropic 在转换期不检查媒体类型，image/heic 应同格式透传")
	}
	if !anthropicmessages.FitsEndpoint(anthropicmessages.VertexAnthropicMessagesEndpoint, []byte(`{"anthropic_version":"vertex-2023-10-16","max_tokens":16,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"base64","media_type":"image/bmp","data":"Qk0="}}]}]}`)) {
		t.Errorf("vertex 在转换期只检查来源，base64 bmp 应满足")
	}
	if anthropicmessages.FitsEndpoint(anthropicmessages.VertexAnthropicMessagesEndpoint, []byte(`{"anthropic_version":"vertex-2023-10-16","max_tokens":16,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url","url":"https://example.com/a.png"}}]}]}`)) {
		t.Errorf("vertex 应拒绝 url 图片")
	}
}
