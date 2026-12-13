// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRequestShapeCompatible(t *testing.T) {
	cases := []struct {
		name               string
		inbound, outbound  string
		ownShape, outShape bool
		want               bool
	}{
		{name: "chat moderation to itself", inbound: "mistral.moderation.create~chat", outbound: "mistral.moderation.create~chat", ownShape: true, outShape: true, want: true},
		{name: "chat moderation to text moderation", inbound: "mistral.moderation.create~chat", outbound: "mistral.moderation.create", ownShape: true, want: false},
		{name: "text moderation to chat moderation", inbound: "mistral.moderation.create", outbound: "mistral.moderation.create~chat", outShape: true, want: false},
		{name: "openai moderation to chat moderation", inbound: "openai.moderation.create", outbound: "mistral.moderation.create~chat", outShape: true, want: false},
		{name: "openai moderation to mistral text moderation", inbound: "openai.moderation.create", outbound: "mistral.moderation.create", want: true},
		{name: "ark text embedding to multimodal embedding", inbound: "ark.embedding.create", outbound: "ark.embedding.create~multimodal", want: true},
		{name: "ark multimodal embedding to itself", inbound: "ark.embedding.create~multimodal", outbound: "ark.embedding.create~multimodal", want: true},
		{name: "gemini embedding to the vertex deployment", inbound: "google.embedding.create", outbound: "google.embedding.create~vertex", want: true},
		{name: "kling text to video to image to video", inbound: "kling.video.generate", outbound: "kling.video.generate~image2video", outShape: true, want: false},
		{name: "kling image to video to text to video", inbound: "kling.video.generate~image2video", outbound: "kling.video.generate", ownShape: true, want: false},
		{name: "kling image to video to itself", inbound: "kling.video.generate~image2video", outbound: "kling.video.generate~image2video", ownShape: true, outShape: true, want: true},
		{name: "kling image to video task query to the text to video query", inbound: "kling.video.get~image2video", outbound: "kling.video.get", ownShape: true, want: false},
		{name: "meshy text to 3d to image to 3d", inbound: "meshy.model3d.generate", outbound: "meshy.model3d.generate~image", outShape: true, want: false},
		{name: "meshy image to 3d to itself", inbound: "meshy.model3d.generate~image", outbound: "meshy.model3d.generate~image", ownShape: true, outShape: true, want: true},
		{name: "voyage text embedding to multimodal embedding", inbound: "voyage.embedding.create", outbound: "voyage.embedding.create~multimodal", want: true},
		{name: "voyage contextualized embedding to text embedding", inbound: "voyage.embedding.create~contextualized", outbound: "voyage.embedding.create", want: true},
		{name: "voyage multimodal embedding to contextualized embedding", inbound: "voyage.embedding.create~multimodal", outbound: "voyage.embedding.create~contextualized", want: true},
		{name: "voyage contextualized embedding to itself", inbound: "voyage.embedding.create~contextualized", outbound: "voyage.embedding.create~contextualized", want: true},
		{name: "openai embedding to voyage text embedding", inbound: "openai.embedding.create", outbound: "voyage.embedding.create", want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inbound, outbound := MustEndpoint(tc.inbound), MustEndpoint(tc.outbound)
			require.Equal(t, tc.ownShape, OwnRequestShape(inbound))
			require.Equal(t, tc.outShape, OwnRequestShape(outbound))
			require.Equal(t, tc.want, RequestShapeCompatible(inbound, outbound))
		})
	}
}

func TestResourceAddressCompatible(t *testing.T) {
	cases := []struct {
		name              string
		inbound, outbound string
		want              bool
	}{
		{name: "chat to the xai deferred completion query", inbound: "openai.conversation.chat_completions.create", outbound: "xai.conversation.deferred_completion.get", want: false},
		{name: "deferred completion query to itself", inbound: "xai.conversation.deferred_completion.get", outbound: "xai.conversation.deferred_completion.get", want: true},
		{name: "deferred completion query to chat", inbound: "xai.conversation.deferred_completion.get", outbound: "openai.conversation.chat_completions.create", want: false},
		{name: "images to the fal result query", inbound: "openai.image.generate", outbound: "fal.image.get", want: false},
		{name: "fal status query to the fal result query", inbound: "fal.image.get~status", outbound: "fal.image.get", want: true},
		{name: "chat to the stability result query", inbound: "openai.conversation.chat_completions.create", outbound: "stability.image.get", want: false},
		{name: "openai file query to the xai file query", inbound: "openai.file.get", outbound: "xai.file.get", want: true},
		{name: "chat to the gemini live connection with a default api version", inbound: "google.conversation.gemini_generate_content.create", outbound: "google.realtime.connect", want: true},
		{name: "openai embedding to the vertex deployment", inbound: "openai.embedding.create", outbound: "google.embedding.create~vertex", want: true},
		{name: "images to fal generation with a model path", inbound: "openai.image.generate", outbound: "fal.image.generate", want: true},
		{name: "images to the interactions cancel", inbound: "openai.image.generate", outbound: "google.conversation.interactions.cancel", want: false},
		{name: "embedding to the interactions cancel", inbound: "openai.embedding.create", outbound: "google.conversation.interactions.cancel", want: false},
		{name: "interactions cancel to itself", inbound: "google.conversation.interactions.cancel", outbound: "google.conversation.interactions.cancel", want: true},
		{name: "interactions cancel to interactions create", inbound: "google.conversation.interactions.cancel", outbound: "google.conversation.interactions.create", want: false},
		{name: "images to interactions create", inbound: "openai.image.generate", outbound: "google.conversation.interactions.create", want: true},
		{name: "speech to the elevenlabs stream-input session with the voice in the path", inbound: "openai.audio.speech", outbound: "elevenlabs.realtime.session.connect~stream_input", want: true},
		{name: "elevenlabs stream-input session to the volcano tts session", inbound: "elevenlabs.realtime.session.connect~stream_input", outbound: "volcspeech.realtime.session.connect~tts", want: true},
		{name: "realtime session to the gpt-live attach of an existing session", inbound: "openai.realtime.session.connect", outbound: "openai.realtime.live.attach", want: false},
		{name: "gemini v1 batch list with the fixed {name=batches} to the v1beta batch list", inbound: "google.batch.list~v1", outbound: "google.batch.list", want: true},
		{name: "gemini v1beta batch list to the v1 batch list", inbound: "google.batch.list", outbound: "google.batch.list~v1", want: true},
		{name: "gemini v1 batch list to the v1 batch query", inbound: "google.batch.list~v1", outbound: "google.batch.get~v1", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, tc.want, ResourceAddressCompatible(MustEndpoint(tc.inbound), MustEndpoint(tc.outbound)))
		})
	}
}
