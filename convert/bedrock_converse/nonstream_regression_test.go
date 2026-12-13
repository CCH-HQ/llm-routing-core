// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bedrockconverse_test

import (
	"math"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestBedrockDecodeInferenceConfigClampsMaxTokensOverflowAndIgnoresNonNumber(t *testing.T) {
	c, err := convert.NewDefault().Codec("bedrock_converse")
	if err != nil {
		t.Fatal(err)
	}
	call := structure.Call{
		Model:    "anthropic.claude-sonnet-4-5-v1:0",
		Endpoint: "amazon_bedrock.conversation.converse.create",
	}

	reqOverflow, _, err := c.DecodeRequest(call, &structure.Wire{
		Body: []byte(`{
			"messages": [{"role": "user", "content": [{"text": "hi"}]}],
			"inferenceConfig": {"maxTokens": 1e30}
		}`),
	})
	if err != nil {
		t.Fatalf("DecodeRequest overflow maxTokens: %v", err)
	}
	if reqOverflow.Language.MaxOutputTokens == nil || *reqOverflow.Language.MaxOutputTokens != math.MaxInt64 {
		t.Fatalf("MaxOutputTokens = %v, want MaxInt64", reqOverflow.Language.MaxOutputTokens)
	}

	reqString, _, err := c.DecodeRequest(call, &structure.Wire{
		Body: []byte(`{
			"messages": [{"role": "user", "content": [{"text": "hi"}]}],
			"inferenceConfig": {"maxTokens": "not-a-number"}
		}`),
	})
	if err != nil {
		t.Fatalf("DecodeRequest string maxTokens: %v", err)
	}
	if reqString.Language.MaxOutputTokens != nil {
		t.Fatalf("expected nil MaxOutputTokens on non-number, got %v", *reqString.Language.MaxOutputTokens)
	}
}
