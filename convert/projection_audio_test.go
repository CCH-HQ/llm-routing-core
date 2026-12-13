// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func audioPart(data, mediaType string) composite.UserPart {
	return composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
		Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr(mediaType),
		Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeData, Data: data},
	}}
}

func TestConversationToSpeechAndBack(t *testing.T) {
	req := conversationRequest(userMsg(textPart("old")), userMsg(textPart("read this aloud"), imgPart("AAAA")))
	sp, err := Project(req, EndpointConversation, EndpointSpeech)
	if err != nil {
		t.Fatal(err)
	}
	if err := sp.Validate(); err != nil {
		t.Fatal(err)
	}
	if sp.Kind != composite.KindSpeech || sp.Speech.Text != "read this aloud" {
		t.Fatalf("speech request %+v", sp.Speech)
	}
	paths := strings.Join(auditPaths(sp.Speech.Ext), ",")
	for _, want := range []string{"$.messages", "$.messages[].image"} {
		if !strings.Contains(paths, want) {
			t.Fatalf("lossy audit %s missing %s", paths, want)
		}
	}

	sp.Speech.Voice = structure.Ptr("alloy")
	sp.Speech.OutputFormat = structure.Ptr("mp3")
	back, err := Project(sp, EndpointSpeech, EndpointConversation)
	if err != nil {
		t.Fatal(err)
	}
	if err := back.Validate(); err != nil {
		t.Fatal(err)
	}
	prompt := back.Language.Prompt
	if len(prompt) != 2 || prompt[0].System != "[speech params]\n```json\n{\"output_format\":\"mp3\",\"voice\":\"alloy\"}\n```" ||
		structure.Deref(prompt[1].User[0].Text) != "read this aloud" {
		t.Fatalf("conversation %+v", prompt)
	}
}

func TestTranscriptionToConversationAndBack(t *testing.T) {
	opts, _ := json.Marshal(map[string]any{"language": "en"})
	req := &composite.Request{Kind: composite.KindTranscription, Model: "m", Transcription: &composite.TranscriptionRequest{
		TranscriptionModelCallOptions: v4.TranscriptionModelCallOptions{Audio: "UklGRg==", MediaType: "audio/wav", ProviderOptions: map[string]json.RawMessage{"openai": opts}},
	}}
	conv, err := Project(req, EndpointTranscription, EndpointConversation)
	if err != nil {
		t.Fatal(err)
	}
	if err := conv.Validate(); err != nil {
		t.Fatal(err)
	}
	prompt := conv.Language.Prompt
	if len(prompt) != 2 || prompt[0].System != "[transcription params]\n```json\n{\"language\":\"en\"}\n```" {
		t.Fatalf("params message %+v", prompt)
	}
	audio := prompt[1].User[0]
	if structure.Deref(audio.MediaType) != "audio/wav" || audio.Data.Data != "UklGRg==" {
		t.Fatalf("audio part %+v", audio)
	}

	conv.Language.Prompt = append(conv.Language.Prompt, userMsg(textPart("and this"), audioPart("AAAA", "audio/mpeg"), audioPart("BBBB", "audio/mpeg")))
	tr, err := Project(conv, EndpointConversation, EndpointTranscription)
	if err != nil {
		t.Fatal(err)
	}
	if err := tr.Validate(); err != nil {
		t.Fatal(err)
	}
	if tr.Transcription.Audio != "AAAA" || tr.Transcription.MediaType != "audio/mpeg" {
		t.Fatalf("transcription request %+v", tr.Transcription)
	}
	paths := strings.Join(auditPaths(tr.Transcription.Ext), ",")
	for _, want := range []string{"$.messages[].audio[1+]", "$.messages[].text", "$.system_instruction"} {
		if !strings.Contains(paths, want) {
			t.Fatalf("lossy audit %s missing %s", paths, want)
		}
	}
}

func TestAudioProjectionsNeedTheirInput(t *testing.T) {
	cases := []struct {
		req      *composite.Request
		from, to string
	}{
		{conversationRequest(userMsg(imgPart("AAAA"))), EndpointConversation, EndpointSpeech},
		{conversationRequest(userMsg(textPart("no audio here"))), EndpointConversation, EndpointTranscription},
		{&composite.Request{Kind: composite.KindSpeech, Speech: &composite.SpeechRequest{SpeechModelCallOptions: v4.SpeechModelCallOptions{Text: " "}}}, EndpointSpeech, EndpointConversation},
		{&composite.Request{Kind: composite.KindTranscription, Transcription: &composite.TranscriptionRequest{}}, EndpointTranscription, EndpointConversation},
	}
	for _, tc := range cases {
		_, err := Project(tc.req, tc.from, tc.to)
		var pe *ProjectionError
		if !errors.As(err, &pe) {
			t.Fatalf("%s -> %s: err = %v", tc.from, tc.to, err)
		}
	}
	url := conversationRequest(userMsg(composite.UserPart{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
		Type: v4.LanguageModelMessageUserContentTypeFile, MediaType: structure.Ptr("audio/wav"),
		Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: structure.Ptr("https://example.com/a.wav")},
	}}))
	var pe *ProjectionError
	if _, err := Project(url, EndpointConversation, EndpointTranscription); !errors.As(err, &pe) {
		t.Fatalf("URL audio err = %v", err)
	}
}
