// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import "testing"

// OpenAI Responses carries native audio and video input (official InputAudioParam, VideoReferenceParam and the
// video_read tool); the other Responses-format endpoints document image input only, so audio and video requests are
// never routed to them.
func TestResponsesAudioVideoCapabilities(t *testing.T) {
	for _, tc := range []struct {
		endpoint     string
		audio, video bool
	}{
		{"openai.conversation.responses.create", true, true},
		{"openai.conversation.responses.create~websocket", true, true},
		{"azure.conversation.responses.create", false, false},
		{"xai.conversation.responses.create", false, false},
		{"vllm.conversation.responses.create", false, false},
		{"zhipu.conversation.responses.create", false, false},
	} {
		r, ok := ResolveEndpoint(tc.endpoint)
		if !ok {
			t.Fatalf("%s not in the catalog", tc.endpoint)
		}
		caps, err := ProjectCapabilities(r)
		if err != nil {
			t.Fatal(err)
		}
		if caps.Supports(CapabilityAudio) != tc.audio || caps.Supports(CapabilityVideo) != tc.video || !caps.Supports(CapabilityImage) {
			t.Errorf("%s: image %v audio %v video %v, want image true audio %v video %v", tc.endpoint,
				caps.Supports(CapabilityImage), caps.Supports(CapabilityAudio), caps.Supports(CapabilityVideo), tc.audio, tc.video)
		}
	}
}
