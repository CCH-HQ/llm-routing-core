// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestfacts

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestBetweenToolsAcceptedOnlyForClaudeSonnet55(t *testing.T) {
	ep := catalog.MustEndpoint("anthropic.conversation.anthropic_messages.create")
	extract := func(model, thinking string) (Result, error) {
		body := []byte(`{"model":"` + model + `","max_tokens":64,"thinking":{"type":"` + thinking + `"},"messages":[{"role":"user","content":"hi"}]}`)
		return Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Body: body}, Options{})
	}
	for _, model := range []string{
		"claude-sonnet-5-5",
		"claude-sonnet-5-5-20260115",
		"anthropic.claude-sonnet-5-5-20260115-v1:0",
		"us.anthropic.claude-sonnet-5-5-v1:0",
		"claude-sonnet-5-5@20260115",
		"Claude-Sonnet-5-5",
	} {
		res, err := extract(model, "between_tools")
		require.NoError(t, err, model)
		mode, ok := res.Facts.String(catgen.RequestFeatureFeatureReasoningMode)
		require.True(t, ok, model)
		require.Equal(t, "between_tools", mode, model)
	}
	for _, model := range []string{"claude-opus-5-5", "claude-haiku-5-5", "claude-sonnet-5", "claude-sonnet-5-5-preview", "my-gateway-alias"} {
		_, err := extract(model, "between_tools")
		var ve *FieldValueError
		require.True(t, errors.As(err, &ve), "%s: %v", model, err)
		require.Equal(t, "thinking.type", ve.Path, model)
		require.Equal(t, []string{"enabled", "disabled", "adaptive"}, ve.Allowed, model)
		require.ErrorIs(t, err, ErrMalformedRequest, model)
	}

	for _, model := range []string{"claude-sonnet-5-5", "claude-opus-5-5"} {
		_, err := extract(model, "adaptive")
		require.NoError(t, err, model)
	}

	for model, allowed := range map[string][]string{
		"claude-sonnet-5-5": {"enabled", "disabled", "adaptive", "between_tools"},
		"claude-opus-5-5":   {"enabled", "disabled", "adaptive"},
		"claude-sonnet-4-5": {"enabled", "disabled", "adaptive"},
	} {
		_, err := extract(model, "sometimes")
		var ve *FieldValueError
		require.True(t, errors.As(err, &ve), "%s: %v", model, err)
		require.Equal(t, "thinking.type", ve.Path, model)
		require.Equal(t, allowed, ve.Allowed, model)
		require.ErrorIs(t, err, ErrMalformedRequest, model)
	}
}
