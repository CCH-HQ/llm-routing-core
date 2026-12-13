// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	openaichat "github.com/CCH-HQ/llm-routing-core/convert/openai_chat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// TestImageInputURLRejectionFromCatalog 校验 openai_chat 转换器从目录 x-cchp-imageInput.sources
// 读取外链图片限制后，报错字段、文案与 FitsEndpoint 与原先 base64ImagesOnly 完全一致。
func TestImageInputURLRejectionFromCatalog(t *testing.T) {
	t.Parallel()

	base64OnlyEndpoints := []string{
		"cerebras.conversation.chat_completions.create",
		"ollama.conversation.chat_completions.create",
	}

	for _, ep := range base64OnlyEndpoints {
		t.Run(ep+"_rejects_http_url", func(t *testing.T) {
			t.Parallel()
			_, _, err := encodeChatRequest(t, ep, "test-model", map[string]any{
				"prompt": []map[string]any{
					{"role": "user", "content": []map[string]any{
						{"type": "file", "mediaType": "image/png", "data": map[string]any{"type": "url", "url": "https://example.com/a.png"}},
					}},
				},
			})
			var unsup *structure.UnsupportedError
			require.True(t, errors.As(err, &unsup), "want *structure.UnsupportedError, got %v", err)
			require.Equal(t, "image_url", unsup.Field)
			require.Equal(t, "external HTTP(S) image URLs are not supported on "+ep+"; use a base64 data URI", unsup.Reason)

			urlBody := []byte(`{"model":"test-model","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`)
			require.False(t, openaichat.FitsEndpoint(ep, urlBody))
		})

		// URI 协议名不区分大小写：大写与混合大小写的链接同样按外链拒绝，不能绕过目录的来源限制。
		for _, u := range []string{"HTTPS://example.com/a.png", "Http://example.com/a.png", "hTtPs://example.com/a.png"} {
			t.Run(ep+"_rejects_"+u[:5]+"_url", func(t *testing.T) {
				t.Parallel()
				_, _, err := encodeChatRequest(t, ep, "test-model", map[string]any{
					"prompt": []map[string]any{
						{"role": "user", "content": []map[string]any{
							{"type": "file", "mediaType": "image/png", "data": map[string]any{"type": "url", "url": u}},
						}},
					},
				})
				var unsup *structure.UnsupportedError
				require.True(t, errors.As(err, &unsup), "want *structure.UnsupportedError, got %v", err)
				require.Equal(t, "image_url", unsup.Field)

				urlBody := []byte(`{"model":"test-model","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"` + u + `"}}]}]}`)
				require.False(t, openaichat.FitsEndpoint(ep, urlBody))
			})
		}

		t.Run(ep+"_accepts_base64_data_uri", func(t *testing.T) {
			t.Parallel()
			_, _, err := encodeChatRequest(t, ep, "test-model", map[string]any{
				"prompt": []map[string]any{
					{"role": "user", "content": []map[string]any{
						{"type": "file", "mediaType": "image/png", "data": map[string]any{"type": "data", "data": "iVBORw0KGgo="}},
					}},
				},
			})
			require.NoError(t, err)

			b64Body := []byte(`{"model":"test-model","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}]}]}`)
			require.True(t, openaichat.FitsEndpoint(ep, b64Body))
		})
	}

	t.Run("openai_accepts_http_url", func(t *testing.T) {
		t.Parallel()
		_, _, err := encodeChatRequest(t, "openai.conversation.chat_completions.create", "gpt-4o", map[string]any{
			"prompt": []map[string]any{
				{"role": "user", "content": []map[string]any{
					{"type": "file", "mediaType": "image/png", "data": map[string]any{"type": "url", "url": "https://example.com/a.png"}},
				}},
			},
		})
		require.NoError(t, err)
		urlBody := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/a.png"}}]}]}`)
		require.True(t, openaichat.FitsEndpoint("openai.conversation.chat_completions.create", urlBody))
	})
}
