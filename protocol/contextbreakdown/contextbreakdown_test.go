// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package contextbreakdown

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/protocol/tracebuild"
)

func pngBase64(t *testing.T, w, h int) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, image.NewGray(image.Rect(0, 0, w, h))))
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestComputeStandaloneWithTokenCounterInterface(t *testing.T) {
	photo := pngBase64(t, 1024, 768)
	req := `{
	  "model": "claude-test",
	  "max_tokens": 2048,
	  "system": [{"type": "text", "text": "You are a careful assistant."}],
	  "tools": [{"name": "get_weather", "description": "Look up the weather.", "input_schema": {"type": "object"}}],
	  "messages": [
	    {"role": "user", "content": "What is the weather in Paris?"},
	    {"role": "assistant", "content": [{"type": "thinking", "thinking": "Need tool.", "signature": "abcd1234"}]},
	    {"role": "user", "content": [{"type": "image", "source": {"type": "base64", "media_type": "image/png", "data": "` + photo + `"}}, {"type": "text", "text": "And tomorrow?"}]}
	  ]
	}`

	tr, err := tracebuild.Build(tracebuild.Input{
		CatalogEndpointID:  "anthropic.conversation_anthropic_messages_create",
		Request:            []byte(req),
		RequestContentType: "application/json",
	})
	require.NoError(t, err)

	counter := Counter{Family: Family("anthropic"), Model: "claude-test"}
	out, err := Compute(context.Background(), Input{
		Format:        tr.Format,
		Request:       []byte(req),
		Blocks:        tr.Request,
		ReportedInput: 5000,
	}, counter)
	require.NoError(t, err)
	assert.Equal(t, "heuristic", out.Tokenizer)
	assert.True(t, out.Calibrated)
	assert.Equal(t, int64(5000), out.Total)
	assert.Positive(t, out.EstimatedTotal)
}

func TestLargestRemainderSumsToTarget(t *testing.T) {
	assert.Equal(t, []int64{4, 3, 3}, largestRemainder([]int64{1, 1, 1}, 10))
	assert.Equal(t, []int64{0, 7, 0}, largestRemainder([]int64{0, 5, 0}, 7))
	got := largestRemainder([]int64{333, 333, 334}, 1_000_000_007)
	assert.Equal(t, int64(1_000_000_007), got[0]+got[1]+got[2])
	assert.Panics(t, func() { largestRemainder([]int64{1, 2}, -1) })
	assert.Panics(t, func() { largestRemainder([]int64{3, -1}, 2) })
	assert.Panics(t, func() { largestRemainder([]int64{0, 0}, 5) })
}

func TestPathsMapToRequestBody(t *testing.T) {
	assert.Equal(t, "messages.3.content.0", gjsonPath("request.messages[3].content[0]"))
	assert.Equal(t, "", gjsonPath("request"))
	assert.Equal(t, "generationConfig.responseSchema", gjsonPath("request.generationConfig.responseSchema"))
	key, i, rest, ok := topArrayPath("request.input[12].summary[0]")
	assert.True(t, ok)
	assert.Equal(t, []any{"input", 12, "summary.0"}, []any{key, i, rest})
	_, _, _, ok = topArrayPath("request.config.tools[0]")
	assert.False(t, ok)

	// Malformed/truncated JSON snippets and huge array indices do not panic.
	assert.Equal(t, `{"truncated":`, jsonText([]byte(`{"truncated":`)))
	k, idx := messageOf("request.messages[999999999999999999999999999]")
	assert.Empty(t, k)
	assert.Equal(t, -1, idx)
	_, _, _, ok = topArrayPath("request.messages[999999999999999999999999999].content[0]")
	assert.False(t, ok)

	// MIME line-wrapped base64 > 4 KiB still decodes image header dimensions cleanly.
	rawPNG := pngBase64(t, 1600, 1200)
	var wrapped bytes.Buffer
	for i := 0; i < len(rawPNG); i += 76 {
		end := min(i+76, len(rawPNG))
		wrapped.WriteString(rawPNG[i:end])
		wrapped.WriteByte('\n')
	}
	for wrapped.Len() <= 4500 {
		wrapped.WriteString("AAAA\n")
	}
	assert.Equal(t, defaultImageTokens(rawPNG, "anthropic"), defaultImageTokens(wrapped.String(), "anthropic"))
}
