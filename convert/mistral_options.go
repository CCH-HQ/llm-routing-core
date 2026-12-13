// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
)

func admitMistralAudioOptions(codec string, req *composite.Request) error {
	var options gjson.Result
	var fields []string
	switch {
	case req.Speech != nil && codec != "mistral_speech":
		options = gjson.ParseBytes(req.Speech.ProviderOptions["mistral"])
		fields = []string{"watermarking", "conversation_history", "phoneme_hints", "expressiveness", "prompt_cache_key", "metadata"}
	case req.Transcription != nil && codec != "mistral_transcription":
		options = gjson.ParseBytes(req.Transcription.ProviderOptions["mistral"])
		fields = []string{"speaker_references"}
	default:
		return nil
	}
	for _, field := range fields {
		if value := options.Get(field); value.Exists() && value.Type != gjson.Null {
			return &UnsupportedError{Field: field, Reason: codec + " cannot preserve the Mistral " + field + " setting"}
		}
	}
	return nil
}
