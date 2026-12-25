// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"bytes"
	"testing"
)

func makeMultimodalGeminiPayload(imageBytes int, snake bool) []byte {
	b64 := bytes.Repeat([]byte("A"), imageBytes)
	var buf bytes.Buffer
	buf.Grow(imageBytes + 512)
	if snake {
		buf.WriteString(`{"contents":[{"role":"user","parts":[{"text":"Describe this image."},{"inline_data":{"mime_type":"image/jpeg","data":"`)
		buf.Write(b64)
		buf.WriteString(`"}}]}],"generation_config":{"max_output_tokens":1024,"temperature":0.5}}`)
	} else {
		buf.WriteString(`{"contents":[{"role":"user","parts":[{"text":"Describe this image."},{"inlineData":{"mimeType":"image/jpeg","data":"`)
		buf.Write(b64)
		buf.WriteString(`"}}]}],"generationConfig":{"maxOutputTokens":1024,"temperature":0.5}}`)
	}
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
	cases := []struct {
		name  string
		ep    string
		snake bool
	}{
		{name: "GeminiCamel", ep: "google.conversation.generate_content.create", snake: false},
		{name: "GeminiSnake", ep: "google.conversation.generate_content.create", snake: true},
		{name: "VertexCamel", ep: "google.conversation.generate_content.create~vertex", snake: false},
		{name: "VertexSnake", ep: "google.conversation.generate_content.create~vertex", snake: true},
	}
	for _, sz := range sizes {
		for _, tc := range cases {
			body := makeMultimodalGeminiPayload(sz.bytes, tc.snake)
			b.Run(sz.name+"/"+tc.name, func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(body)))
				b.ResetTimer()
				for range b.N {
					_ = FitsEndpoint(tc.ep, body)
				}
			})
		}
	}
}
