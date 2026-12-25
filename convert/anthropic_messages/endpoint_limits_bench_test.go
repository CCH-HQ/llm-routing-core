// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"bytes"
	"testing"
)

func makeMultimodalAnthropicPayload(imageBytes int) []byte {
	b64 := bytes.Repeat([]byte("A"), imageBytes)
	var buf bytes.Buffer
	buf.Grow(imageBytes + 512)
	buf.WriteString(`{"model":"claude-sonnet-4-20250514","max_tokens":1024,"stream":true,"system":"You are a helpful vision assistant.","messages":[{"role":"user","content":[{"type":"text","text":"Describe this image."},{"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"`)
	buf.Write(b64)
	buf.WriteString(`"}}]}]}`)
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
		{name: "Vertex", ep: VertexAnthropicMessagesEndpoint},
		{name: "XAI", ep: "xai.conversation.anthropic_messages.create"},
	}
	for _, sz := range sizes {
		body := makeMultimodalAnthropicPayload(sz.bytes)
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
