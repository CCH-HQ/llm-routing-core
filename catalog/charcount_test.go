// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestCharCountRulesOnMixedScripts(t *testing.T) {
	cases := []struct {
		text      string
		runes     int64
		han       int64
		hanDouble int64
	}{
		{"hello", 5, 0, 5},
		{"你好", 2, 2, 4},
		{"你好,world。", 9, 2, 11},
		{"繁體中文", 4, 4, 8},
		{"東京へ行きます", 7, 3, 10},
		{"한국어 漢字", 6, 2, 8},
		{"Price: 42元 😀", 12, 1, 13},
		{"", 0, 0, 0},
	}
	for _, tc := range cases {
		require.Equal(t, tc.han, HanChars(tc.text), tc.text)
		n, ok := CharCount(catgen.RequestFeatureExtractCharCount, tc.text)
		require.True(t, ok)
		require.Equal(t, tc.runes, n, tc.text)
		n, ok = CharCount(catgen.RequestFeatureExtractCharCountHanDouble, tc.text)
		require.True(t, ok)
		require.Equal(t, tc.hanDouble, n, tc.text)
	}
	_, ok := CharCount(catgen.RequestFeatureExtractValue, "x")
	require.False(t, ok)
}

func TestSpeechEndpointsDeclareCharCountRules(t *testing.T) {
	for key, want := range map[string]catgen.RequestFeatureExtract{
		"dashscope.audio.speech":          catgen.RequestFeatureExtractCharCountHanDouble,
		"volcspeech.audio.speech":         catgen.RequestFeatureExtractCharCount,
		"volcspeech.audio.speech~chunked": catgen.RequestFeatureExtractCharCount,
		"openai.audio.speech":             catgen.RequestFeatureExtractCharCount,
		"minimax.audio.speech":            catgen.RequestFeatureExtractCharCount,
	} {
		rule, ok := CharCountRule(MustEndpoint(key), catgen.RequestFeatureFeatureTtsInputChars)
		require.True(t, ok, key)
		require.Equal(t, want, rule, key)
	}
	_, ok := CharCountRule(MustEndpoint("openai.audio.transcribe"), catgen.RequestFeatureFeatureTtsInputChars)
	require.False(t, ok)
}
