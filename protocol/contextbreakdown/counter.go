// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package contextbreakdown

import (
	"context"
	"unicode/utf8"
)

// maxPreciseTextBytes caps single-block text passed to an exact BPE TokenCounter;
// larger blocks fall back to byte-heuristic estimation to bound CPU latency.
const maxPreciseTextBytes = 1 << 20

// TokenCounter estimates token counts for plain text and serialized JSON without
// coupling llm-routing-core to any concrete BPE tokenizer implementation.
type TokenCounter interface {
	ID() string
	CountText(ctx context.Context, model, text string) (int64, error)
}

// MediaTokenEstimator optionally overrides default image and document token formulas.
type MediaTokenEstimator interface {
	ImageTokens(base64Payload, mediaType, family string) int64
	DocumentTokens(base64Len int) int64
}

// Counter configures text and media token estimation for one request side.
type Counter struct {
	Tokenizer TokenCounter
	Media     MediaTokenEstimator
	Family    string
	Model     string
}

// Family maps a protocol adapter name to its provider media-token family.
func Family(protocol string) string {
	switch protocol {
	case "anthropic":
		return "anthropic"
	case "openai", "openaicompat", "openairesponses":
		return "openai"
	case "gemini", "google_gemini_live":
		return "gemini"
	default:
		return "generic"
	}
}

// HeuristicTokenCounter estimates token counts from UTF-8 character/byte length
// when no host BPE tokenizer is plugged in.
type HeuristicTokenCounter struct{}

func (HeuristicTokenCounter) ID() string { return "heuristic" }

func (HeuristicTokenCounter) CountText(_ context.Context, _, s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	baseTokens := (len(s) + 3) / 4
	runeCount := utf8.RuneCountInString(s)
	if runeCount == 0 {
		return int64(baseTokens), nil
	}
	highCodePoints := 0
	for _, r := range s {
		if r > 0x7FF {
			highCodePoints++
		}
	}
	if float64(highCodePoints)/float64(runeCount) > 0.3 {
		return int64(float64(baseTokens) * 1.8), nil
	}
	return int64(baseTokens), nil
}

var defaultHeuristic TokenCounter = HeuristicTokenCounter{}

func (c Counter) tokenizerID() string {
	if c.Tokenizer != nil {
		return c.Tokenizer.ID()
	}
	return defaultHeuristic.ID()
}

func (c Counter) text(ctx context.Context, s string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	tok := c.Tokenizer
	if tok == nil || len(s) > maxPreciseTextBytes {
		tok = defaultHeuristic
	}
	return tok.CountText(ctx, c.Model, s)
}

// CountText counts tokens for s using the configured TokenCounter (or heuristic fallback).
func (c Counter) CountText(ctx context.Context, s string) (int64, error) {
	return c.text(ctx, s)
}

func opaque(n int) int64 {
	return int64(n+3) / 4
}
