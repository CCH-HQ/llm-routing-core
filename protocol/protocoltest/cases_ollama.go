// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func ollamaCases() []ConversionCase {
	const p = "ollama"
	return []ConversionCase{
		{
			Name: p + "/decode_request/chat_default_stream_true", Protocol: p, Endpoint: "ollama.conversation.ollama_chat.create", Direction: DirDecodeRequest,
			Field: "model / stream 默认 true", SourceRef: "ollama/adapter.go DecodeRequest",
			WireBody: `{"model":"qwen3:8b","messages":[{"role":"user","content":"hi"}]}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "qwen3:8b", req.Model)
				assert.True(t, req.Stream)
				assert.Equal(t, canonical.FormatOllama, req.ClientFormat)
			},
		},
		{
			Name: p + "/decode_request/embed_multimodal", Protocol: p, Endpoint: "ollama.embedding.create", Direction: DirDecodeRequest,
			Field: "input / dimensions / truncate", SourceRef: "embedrerank/ollama.go",
			WireBody: `{"model":"nomic-embed-text","input":["hello","world"],"dimensions":256,"truncate":false}`,
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				require.NotNil(t, req.Embedding)
				assert.Len(t, req.Embedding.Inputs, 2)
				require.NotNil(t, req.Embedding.Dimensions)
				assert.Equal(t, 256, *req.Embedding.Dimensions)
				assert.Equal(t, canonical.EmbeddingTruncateNone, req.Embedding.Truncate)
			},
		},
	}
}
