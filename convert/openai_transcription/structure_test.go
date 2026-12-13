// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaitranscription_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	openaitranscription "github.com/CCH-HQ/llm-routing-core/convert/openai_transcription"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestGPTTranscribeProviderOptionsUsesLanguagesArrayAndJSONFormat(t *testing.T) {
	t.Parallel()
	x := &structure.Exchange{
		Call: structure.Call{Model: "gpt-transcribe", Endpoint: "openai.audio.transcribe"},
		Canonical: &structure.Doc{
			JSON: []byte(`{"audio":"UklGRg==","mediaType":"audio/wav","providerOptions":{"openai":{"language":"en","keywords":["cchp"]}}}`),
		},
		Wire: &structure.Wire{},
	}
	require.NoError(t, openaitranscription.EncodeRequest(x))
	require.NotNil(t, x.Wire.Form)

	fields := map[string][]string{}
	for _, f := range x.Wire.Form.Fields {
		fields[f.Name] = append(fields[f.Name], f.Value)
	}
	require.Empty(t, fields["language"], "gpt-transcribe forbids singular language")
	require.Equal(t, []string{"en"}, fields["languages[]"])
	require.Equal(t, []string{"cchp"}, fields["keywords[]"])
	require.Equal(t, []string{"json"}, fields["response_format"])
}

func TestDatedGPT4oTranscribeFallbacksAndWhisperGranularityGate(t *testing.T) {
	t.Parallel()
	// 1) Dated gpt-4o-transcribe-* snapshot with po omitting language/prompt and passing timestampGranularities.
	dated := &structure.Exchange{
		Call: structure.Call{Model: "gpt-4o-transcribe-2025-12-15", Endpoint: "openai.audio.transcribe"},
		Canonical: &structure.Doc{
			JSON: []byte(`{"audio":"UklGRg==","mediaType":"audio/wav","ext":{"TranscriptionOptions":{"language":"fr","prompt":"terminology"}},"providerOptions":{"openai":{"timestampGranularities":["word","segment"]}}}`),
		},
		Wire: &structure.Wire{},
	}
	require.NoError(t, openaitranscription.EncodeRequest(dated))
	require.NotNil(t, dated.Wire.Form)

	datedFields := map[string][]string{}
	for _, f := range dated.Wire.Form.Fields {
		datedFields[f.Name] = append(datedFields[f.Name], f.Value)
	}
	require.Equal(t, []string{"fr"}, datedFields["language"])
	require.Equal(t, []string{"terminology"}, datedFields["prompt"])
	require.Equal(t, []string{"json"}, datedFields["response_format"])
	require.Empty(t, datedFields["timestamp_granularities[]"], "GPT transcribe models reject timestamp_granularities[]")

	// 2) whisper-1 preserves timestampGranularities -> timestamp_granularities[].
	whisper := &structure.Exchange{
		Call: structure.Call{Model: "whisper-1", Endpoint: "openai.audio.transcribe"},
		Canonical: &structure.Doc{
			JSON: []byte(`{"audio":"UklGRg==","mediaType":"audio/wav","ext":{"TranscriptionOptions":{"language":"de"}},"providerOptions":{"openai":{"timestampGranularities":["word"]}}}`),
		},
		Wire: &structure.Wire{},
	}
	require.NoError(t, openaitranscription.EncodeRequest(whisper))
	whisperFields := map[string][]string{}
	for _, f := range whisper.Wire.Form.Fields {
		whisperFields[f.Name] = append(whisperFields[f.Name], f.Value)
	}
	require.Equal(t, []string{"de"}, whisperFields["language"])
	require.Equal(t, []string{"verbose_json"}, whisperFields["response_format"])
	require.Equal(t, []string{"word"}, whisperFields["timestamp_granularities[]"])

	// 3) Compat Whisper endpoints (groq.audio.transcribe + whisper-large-v3) preserve timestamp_granularities[] and set verbose_json in both po and non-po paths.
	for _, tc := range []struct {
		name string
		json string
	}{
		{
			name: "non_po",
			json: `{"audio":"UklGRg==","mediaType":"audio/wav","ext":{"TranscriptionOptions":{"language":"en","timestampGranularities":["word"]}}}`,
		},
		{
			name: "with_po",
			json: `{"audio":"UklGRg==","mediaType":"audio/wav","providerOptions":{"openai":{"language":"en","timestampGranularities":["word"]}}}`,
		},
	} {
		groqEx := &structure.Exchange{
			Call:      structure.Call{Model: "whisper-large-v3", Endpoint: "groq.audio.transcribe"},
			Canonical: &structure.Doc{JSON: []byte(tc.json)},
			Wire:      &structure.Wire{},
		}
		require.NoError(t, openaitranscription.EncodeRequest(groqEx), tc.name)
		groqFields := map[string][]string{}
		for _, f := range groqEx.Wire.Form.Fields {
			groqFields[f.Name] = append(groqFields[f.Name], f.Value)
		}
		require.Equal(t, []string{"en"}, groqFields["language"], tc.name)
		require.Equal(t, []string{"verbose_json"}, groqFields["response_format"], tc.name)
		require.Equal(t, []string{"word"}, groqFields["timestamp_granularities[]"], tc.name)
	}
}
