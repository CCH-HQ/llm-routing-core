// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	dashscopespeech "github.com/CCH-HQ/llm-routing-core/convert/dashscope_speech"
	minimaxspeech "github.com/CCH-HQ/llm-routing-core/convert/minimax_speech"
	mistralspeech "github.com/CCH-HQ/llm-routing-core/convert/mistral_speech"
	mistraltranscription "github.com/CCH-HQ/llm-routing-core/convert/mistral_transcription"
	openaispeech "github.com/CCH-HQ/llm-routing-core/convert/openai_speech"
	openaitranscription "github.com/CCH-HQ/llm-routing-core/convert/openai_transcription"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	volcspeechspeech "github.com/CCH-HQ/llm-routing-core/convert/volcspeech_speech"
)

var speechStreams = map[string]audioformat.SpeechStream{
	"dashscope_speech":  dashscopespeech.Stream(),
	"minimax_speech":    minimaxspeech.Stream(),
	"mistral_speech":    mistralspeech.Stream(),
	"openai_speech":     openaispeech.Stream(),
	"volcspeech_speech": volcspeechspeech.Stream(),
}

var transcriptionStreams = map[string]audioformat.TranscriptionStream{
	"mistral_transcription": mistraltranscription.Stream(),
	"openai_transcription":  openaitranscription.Stream(),
}

// SpeechStream handles speech stream.
func (c *Codec) SpeechStream() (audioformat.SpeechStream, bool) {
	s, ok := speechStreams[c.gen.ID]
	return s, ok
}

// TranscriptionStream handles transcription stream.
func (c *Codec) TranscriptionStream() (audioformat.TranscriptionStream, bool) {
	s, ok := transcriptionStreams[c.gen.ID]
	return s, ok
}

// SelectStreaming handles select streaming.
func (c *Codec) SelectStreaming(call structure.Call, wire *structure.Wire) error {
	return c.selectStreaming(call, wire)
}
