// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"bytes"
	"testing"
)

func makeMultimodalChatPayload(imageBytes int) []byte {
	b64 := bytes.Repeat([]byte("A"), imageBytes)
	var buf bytes.Buffer
	buf.Grow(imageBytes + 512)
	buf.WriteString(`{"model":"gpt-4o","stream":true,"max_tokens":1024,"temperature":0.7,"messages":[{"role":"system","content":"You are a helpful vision assistant."},{"role":"user","content":[{"type":"text","text":"Describe this image in detail."},{"type":"image_url","image_url":{"url":"data:image/jpeg;base64,`)
	buf.Write(b64)
	buf.WriteString(`","detail":"high"}}]}]}`)
	return buf.Bytes()
}

func BenchmarkFitsEndpoint_Multimodal(b *testing.B) {
	sizes := []struct {
		name  string
		bytes int
	}{
		{name: "1MB", bytes: 1 << 20},
		{name: "5MB", bytes: 5 << 20},
	}
	endpoints := []struct {
		name string
		ep   string
	}{
		{name: "OpenAI", ep: "openai.conversation.chat_completions.create"},
		{name: "DeepSeek", ep: "deepseek.conversation.chat_completions.create"},
		{name: "InfiniAI", ep: "infiniai.conversation.chat_completions.create"},
		{name: "Qianfan", ep: "qianfan.conversation.chat_completions.create"},
	}
	for _, sz := range sizes {
		body := makeMultimodalChatPayload(sz.bytes)
		for _, ep := range endpoints {
			b.Run(sz.name+"/"+ep.name, func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(body)))
				b.ResetTimer()
				for range b.N {
					_ = FitsEndpoint(ep.ep, body)
				}
			})
		}
	}
}
