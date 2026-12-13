// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	EndpointSpeech        = "audio.speech"
	EndpointTranscription = "audio.transcribe"
)

// ConversationToSpeech handles conversation to speech.
func ConversationToSpeech(req *composite.Request) (*composite.Request, error) {
	lang, err := language(req)
	if err != nil {
		return nil, err
	}
	text := lastUserText(lang.Prompt)
	if text == "" {
		return nil, &ProjectionError{Reason: "conversation has no user text to synthesize"}
	}
	x := carriedExt(lang.Ext)
	auditConversationLoss(lang, x, EndpointSpeech)
	if len(userImages(lang.Prompt)) > 0 {
		lossy(x, "$.messages[].image", "speech endpoint cannot consume images")
	}
	return &composite.Request{Kind: composite.KindSpeech, Model: req.Model, Speech: &composite.SpeechRequest{
		SpeechModelCallOptions: v4.SpeechModelCallOptions{Text: text, ProviderOptions: map[string]json.RawMessage{}, Headers: lang.Headers},
		Ext:                    x,
	}}, nil
}

// SpeechToConversation handles speech to conversation.
func SpeechToConversation(req *composite.Request) (*composite.Request, error) {
	sp := req.Speech
	if req.Kind != composite.KindSpeech || sp == nil {
		return nil, &ProjectionError{Reason: "speech request has no speech payload"}
	}
	if strings.TrimSpace(sp.Text) == "" {
		return nil, &ProjectionError{Reason: "speech request has no text"}
	}
	params := map[string]any{}
	if sp.Voice != nil {
		params["voice"] = *sp.Voice
	}
	if sp.Speed != nil {
		params["speed"] = *sp.Speed
	}
	if sp.Instructions != nil {
		params["instructions"] = *sp.Instructions
	}
	if sp.OutputFormat != nil {
		params["output_format"] = *sp.OutputFormat
	}
	if sp.Language != nil {
		params["language"] = *sp.Language
	}
	if err := providerParams(sp.ProviderOptions, params); err != nil {
		return nil, err
	}
	system, err := paramsMessage("speech", params)
	if err != nil {
		return nil, err
	}
	return conversation(req, system, []composite.UserPart{textPart(sp.Text)}, carriedExt(sp.Ext), sp.Headers), nil
}

// TranscriptionToConversation handles transcription to conversation.
func TranscriptionToConversation(req *composite.Request) (*composite.Request, error) {
	tr := req.Transcription
	if req.Kind != composite.KindTranscription || tr == nil {
		return nil, &ProjectionError{Reason: "transcription request has no transcription payload"}
	}
	if tr.Audio == "" && tr.AudioRef == nil {
		return nil, &ProjectionError{Reason: "transcription request has no audio"}
	}
	params := map[string]any{}
	if err := providerParams(tr.ProviderOptions, params); err != nil {
		return nil, err
	}
	system, err := paramsMessage("transcription", params)
	if err != nil {
		return nil, err
	}
	mediaType := tr.MediaType
	if mediaType == "" {
		mediaType = "audio/wav"
	}
	audio := composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
		Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr(mediaType),
		Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: tr.Audio, DataRef: tr.AudioRef},
	}}
	return conversation(req, system, []composite.UserPart{audio}, carriedExt(tr.Ext), tr.Headers), nil
}

func userAudios(prompt []composite.Message) []composite.UserPart {
	for i := len(prompt) - 1; i >= 0; i-- {
		if prompt[i].Role != v4.LanguageModelMessageRoleUser {
			continue
		}
		var out []composite.UserPart
		for _, p := range prompt[i].User {
			if p.Type == v4.LanguageModelMessageUserContentTypeFile && structure.TopLevelMediaType(structure.Deref(p.MediaType)) == "audio" && p.Data != nil {
				out = append(out, p)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// ConversationToTranscription handles conversation to transcription.
func ConversationToTranscription(req *composite.Request) (*composite.Request, error) {
	lang, err := language(req)
	if err != nil {
		return nil, err
	}
	audios := userAudios(lang.Prompt)
	if len(audios) == 0 {
		return nil, &ProjectionError{Reason: "conversation has no user audio to transcribe"}
	}
	first := audios[0]
	if first.Data.Type == v4.SharedFileDataTypeURL {
		return nil, &ProjectionError{Reason: "conversation audio is a URL; the transcription endpoint needs the audio bytes"}
	}
	x := carriedExt(lang.Ext)
	auditConversationLoss(lang, x, EndpointTranscription)
	if len(audios) > 1 {
		lossy(x, "$.messages[].audio[1+]", fmt.Sprintf("transcription endpoint accepts one audio file; dropped %d extra audio parts", len(audios)-1))
	}
	if lastUserText(lang.Prompt) != "" {
		lossy(x, "$.messages[].text", "transcription endpoint cannot consume user text")
	}
	return &composite.Request{Kind: composite.KindTranscription, Model: req.Model, Transcription: &composite.TranscriptionRequest{
		TranscriptionModelCallOptions: v4.TranscriptionModelCallOptions{
			Audio: first.Data.Data, AudioRef: first.Data.DataRef, MediaType: structure.Deref(first.MediaType),
			ProviderOptions: map[string]json.RawMessage{}, Headers: lang.Headers,
		},
		Ext: x,
	}}, nil
}
