// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestOpenAIImageUsageRules(t *testing.T) {
	for _, key := range []string{"openai.image.generate", "openai.image.edit"} {
		ep := MustEndpoint(key)
		completed := "image_generation.completed"
		if key == "openai.image.edit" {
			completed = "image_edit.completed"
		}
		t.Run(key+"/gpt-image body", func(t *testing.T) {
			body := `{"created":1,"data":[{"b64_json":"AA=="},{"b64_json":"AA=="}],"size":"1024x1536","quality":"medium",` +
				`"usage":{"input_tokens":333,"input_tokens_details":{"text_tokens":10,"image_tokens":323},` +
				`"output_tokens":3424,"output_tokens_details":{"text_tokens":256,"image_tokens":3168},"total_tokens":3757}}`
			got, err := EvaluateBody(ep.Usage, []byte(body), UsageSources{})
			require.NoError(t, err)
			require.Equal(t, int64(333), got.Values[catgen.UsageTargetInputTokens])
			require.Equal(t, int64(3424), got.Values[catgen.UsageTargetOutputTokens])
			require.Equal(t, int64(3168), got.Values[catgen.UsageTargetImageOutputTokens])
			require.Equal(t, int64(323), got.Values[catgen.UsageTargetImageInputTokens])
			require.Equal(t, int64(2), got.Values[catgen.UsageTargetImageOutputCount])
			require.Equal(t, int64(2), got.Values[catgen.UsageTargetImageOutputCount2048px])
			require.Equal(t, int64(2), got.Values[catgen.UsageTargetImageOutputCountMedium])
			require.Equal(t, map[string]int64{"1024x1536_medium": 2}, got.BySizeQuality)
		})
		t.Run(key+"/gpt-image-1 body without output details", func(t *testing.T) {
			body := `{"data":[{"b64_json":"AA=="}],"size":"1024x1024","quality":"high","usage":{"input_tokens":10,"output_tokens":4160}}`
			got, err := EvaluateBody(ep.Usage, []byte(body), UsageSources{})
			require.NoError(t, err)
			require.Equal(t, int64(4160), got.Values[catgen.UsageTargetImageOutputTokens])
		})
		t.Run(key+"/dall-e body takes size and quality from the request", func(t *testing.T) {
			body := `{"created":1,"data":[{"b64_json":"AA==","revised_prompt":"a boat"}]}`
			src := UsageSources{Request: Facts{
				catgen.RequestFeatureFeatureImageSize:    FactString("1024x1792"),
				catgen.RequestFeatureFeatureImageQuality: FactString("hd"),
			}}
			got, err := EvaluateBody(ep.Usage, []byte(body), src)
			require.NoError(t, err)
			require.Equal(t, int64(1), got.Values[catgen.UsageTargetImageOutputCount])
			require.Equal(t, int64(1), got.Values[catgen.UsageTargetImageOutputCount2048px])
			require.Equal(t, int64(1), got.Values[catgen.UsageTargetImageOutputCountHd])
			require.Equal(t, map[string]int64{"1024x1792_hd": 1}, got.BySizeQuality)
			_, hasTokens := got.Values[catgen.UsageTargetImageOutputTokens]
			require.False(t, hasTokens)
		})
		t.Run(key+"/stream", func(t *testing.T) {
			acc := NewStreamUsage(ep.Usage, UsageSources{Streaming: true})
			partial := `{"type":"` + key[len("openai.image."):] + `.partial_image","b64_json":"AA==","partial_image_index":0}`
			require.NoError(t, acc.AddFrame("", "", []byte(partial)))
			frame := `{"type":"` + completed + `","b64_json":"AA==","size":"1024x1024","quality":"high","output_format":"png",` +
				`"usage":{"input_tokens":10,"input_tokens_details":{"text_tokens":10,"image_tokens":0},"output_tokens":4160,"total_tokens":4170}}`
			require.NoError(t, acc.AddFrame(completed, "", []byte(frame)))
			require.NoError(t, acc.AddFrame(completed, "", []byte(frame)))
			got := acc.Result()
			require.Equal(t, int64(20), got.Values[catgen.UsageTargetInputTokens])
			require.Equal(t, int64(8320), got.Values[catgen.UsageTargetImageOutputTokens])
			require.Equal(t, int64(2), got.Values[catgen.UsageTargetImageOutputCount])
		})
	}
}
