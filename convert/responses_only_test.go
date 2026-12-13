// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert

import (
	"errors"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const astraModel = "gpt-6.3-astra"

func decodeResponses(t *testing.T, body string) *composite.Request {
	t.Helper()
	c, err := New(Registry()).Codec(OpenAIResponsesCodec)
	if err != nil {
		t.Fatal(err)
	}
	req, _, err := c.DecodeRequest(structure.Call{Model: astraModel, ClientCodec: OpenAIResponsesCodec}, newWire([]byte(body), nil))
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return req
}

func encodeTo(t *testing.T, codec string, req *composite.Request) (gjson.Result, error) {
	t.Helper()
	c, err := New(Registry()).Codec(codec)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := c.EncodeRequest(structure.Call{Model: astraModel, ClientCodec: OpenAIResponsesCodec}, req)
	if err != nil {
		return gjson.Result{}, err
	}
	return gjson.ParseBytes(w.Body), nil
}

// Persistent reasoning (official ExperimentalReasoningParam + ClockToolParam), the effort Codex sends for it, video
// references, video_read and the video / clock / deadline items reach a Responses upstream unchanged and make every
// other format refuse the conversion (conversion_unsupported), never a silent rewrite or drop.
func TestResponsesOnlyFeaturesRoundTripAndRefuseOtherFormats(t *testing.T) {
	cases := map[string]struct {
		body      string
		field     string
		roundTrip map[string]string
	}{
		"persistent reasoning": {
			body:      `{"model":"gpt-6.3-astra","input":"hi","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}},"tools":[{"type":"clock"}]}`,
			field:     "reasoning.experimental",
			roundTrip: map[string]string{"reasoning.experimental.persistent.deadline": "24h", "tools.0.type": "clock"},
		},
		"codex persistent effort": {
			body:      `{"model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"disabled"}}`,
			field:     "reasoning.effort",
			roundTrip: map[string]string{"reasoning.effort": "disabled"},
		},
		"persistent effort name": {
			body:      `{"model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"persistent"}}`,
			field:     "reasoning.effort",
			roundTrip: map[string]string{"reasoning.effort": "persistent"},
		},
		"clock tool": {
			body:      `{"model":"gpt-6.3-astra","input":"hi","tools":[{"type":"clock"}]}`,
			field:     "tools[](type=clock)",
			roundTrip: map[string]string{"tools.0.type": "clock"},
		},
		"video reference": {
			body: `{"model":"gpt-6.3-astra","tools":[{"type":"video_read","execution":"server"}],"input":[{"role":"user","content":[` +
				`{"type":"input_video_reference","execution":"server","file_id":"file-abc"},{"type":"input_text","text":"what happens?"}]}]}`,
			field: "tools[](type=video_read)",
			roundTrip: map[string]string{
				"input.0.content.0.type": "input_video_reference", "input.0.content.0.execution": "server", "input.0.content.0.file_id": "file-abc",
				"tools.0.type": "video_read", "tools.0.execution": "server",
			},
		},
		"video reference without the tool": {
			body: `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[` +
				`{"type":"input_video_reference","execution":"client","video_id":"v1"}]}]}`,
			field: "input[].content[](type=input_video_reference)",
			roundTrip: map[string]string{
				"input.0.content.0.type": "input_video_reference", "input.0.content.0.execution": "client", "input.0.content.0.video_id": "v1",
			},
		},
		"video read call": {
			body: `{"model":"gpt-6.3-astra","store":false,"input":[{"role":"user","content":[{"type":"input_text","text":"go"}]},` +
				`{"type":"video_read_call","id":"vrc_1","call_id":"c1","status":"completed","execution":"client","video_id":"v1","start_seconds":0,"end_seconds":5,"modalities":["frames"],"frames":{"fps":2}}]}`,
			field:     "input[](type=video_read_call)",
			roundTrip: map[string]string{"input.1.type": "video_read_call", "input.1.frames.fps": "2"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			out, err := encodeTo(t, OpenAIResponsesCodec, decodeResponses(t, tc.body))
			if err != nil {
				t.Fatalf("responses: %v", err)
			}
			for path, want := range tc.roundTrip {
				if got := out.Get(path).String(); got != want {
					t.Errorf("responses %s = %q, want %q (%s)", path, got, want, out.Raw)
				}
			}
			for _, target := range []string{"openai_chat", "anthropic_messages", "google_generate_content", "xai_responses"} {
				_, err := encodeTo(t, target, decodeResponses(t, tc.body))
				var ue *UnsupportedError
				if !errors.As(err, &ue) || ue.Field != tc.field {
					t.Errorf("%s: err = %v, want conversion_unsupported on %s", target, err, tc.field)
				}
			}
		})
	}
}

// Ordinary requests are unaffected: no Responses-only feature, nothing refused.
func TestResponsesOnlyAdmissionIgnoresOrdinaryRequests(t *testing.T) {
	req := decodeResponses(t, `{"model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"high"},"tools":[{"type":"function","name":"f","parameters":{"type":"object"}}]}`)
	if _, err := encodeTo(t, "openai_chat", req); err != nil {
		t.Fatalf("chat: %v", err)
	}
	// An experimental object without persistent is not persistent reasoning (canonical.IsPersistentReasoning).
	if f := ResponsesOnlyFeatures(decodeResponses(t, `{"model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"high","experimental":{}}}`)); f != nil {
		t.Fatalf("empty experimental: %+v", f.AnyFormat)
	}
}

// Responses input_audio (audio_url data URL or file_id, official InputAudioParam) decodes to an audio file part and
// encodes back unchanged; Chat Completions gets input_audio for WAV / MP3 and refuses the formats it lacks.
func TestResponsesInputAudio(t *testing.T) {
	const wav = `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/wav;base64,UklGRg==","format":{"type":"audio/wav"}}]}]}`
	out, err := encodeTo(t, OpenAIResponsesCodec, decodeResponses(t, wav))
	if err != nil {
		t.Fatal(err)
	}
	part := out.Get("input.0.content.0")
	if part.Get("type").String() != "input_audio" || part.Get("audio_url").String() != "data:audio/wav;base64,UklGRg==" || part.Get("format.type").String() != "audio/wav" {
		t.Fatalf("responses part = %s", part.Raw)
	}
	chat, err := encodeTo(t, "openai_chat", decodeResponses(t, wav))
	if err != nil {
		t.Fatal(err)
	}
	if got := chat.Get("messages.0.content.0.input_audio.format").String(); got != "wav" {
		t.Fatalf("chat input_audio = %s", chat.Get("messages.0.content.0").Raw)
	}

	const pcm = `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","audio_url":"data:audio/pcm;base64,AAAA","format":{"type":"audio/pcm","sample_rate":24000}}]}]}`
	out, err = encodeTo(t, OpenAIResponsesCodec, decodeResponses(t, pcm))
	if err != nil {
		t.Fatal(err)
	}
	part = out.Get("input.0.content.0")
	if part.Get("audio_url").String() != "data:audio/pcm;base64,AAAA" || part.Get("format.sample_rate").Int() != 24000 {
		t.Fatalf("pcm part = %s", part.Raw)
	}
	_, err = encodeTo(t, "openai_chat", decodeResponses(t, pcm))
	var ue *UnsupportedError
	if !errors.As(err, &ue) {
		t.Fatalf("chat pcm err = %v, want conversion_unsupported", err)
	}

	const fileID = `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[{"type":"input_audio","file_id":"file-audio","format":{"type":"audio/mpeg"}}]}]}`
	out, err = encodeTo(t, OpenAIResponsesCodec, decodeResponses(t, fileID))
	if err != nil {
		t.Fatal(err)
	}
	part = out.Get("input.0.content.0")
	if part.Get("file_id").String() != "file-audio" || part.Get("format.type").String() != "audio/mpeg" {
		t.Fatalf("file part = %s", part.Raw)
	}
}

// Chat Completions input_audio reaches a Responses upstream as the official input_audio shape.
func TestChatInputAudioToResponses(t *testing.T) {
	chatCodec, err := New(Registry()).Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"gpt-6.3-astra","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"SUQz","format":"mp3"}}]}]}`
	req, _, err := chatCodec.DecodeRequest(structure.Call{Model: astraModel, ClientCodec: "openai_chat"}, newWire([]byte(body), nil))
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Registry()).Codec(OpenAIResponsesCodec)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := c.EncodeRequest(structure.Call{Model: astraModel, ClientCodec: "openai_chat"}, req)
	if err != nil {
		t.Fatal(err)
	}
	part := gjson.GetBytes(w.Body, "input.0.content.0")
	if part.Get("type").String() != "input_audio" || part.Get("audio_url").String() != "data:audio/mpeg;base64,SUQz" || part.Get("format.type").String() != "audio/mpeg" {
		t.Fatalf("responses part = %s", part.Raw)
	}
}

func encodeFor(t *testing.T, codec, endpoint, client string, req *composite.Request) (gjson.Result, error) {
	t.Helper()
	c, err := New(Registry()).Codec(codec)
	if err != nil {
		t.Fatal(err)
	}
	w, _, err := c.EncodeRequest(structure.Call{Model: astraModel, ClientCodec: client, Endpoint: endpoint}, req)
	if err != nil {
		return gjson.Result{}, err
	}
	return gjson.ParseBytes(w.Body), nil
}

// An effort "disabled" from a Chat Completions client is an ordinary unknown effort, as before persistent reasoning:
// it is not refused, Anthropic still gets it in output_config.effort and Ark still maps it to medium.
func TestChatDisabledEffortIsNotPersistentReasoning(t *testing.T) {
	chat, err := New(Registry()).Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"gpt-6.3-astra","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"disabled"}`
	decode := func() *composite.Request {
		req, _, err := chat.DecodeRequest(structure.Call{Model: astraModel, ClientCodec: "openai_chat"}, newWire([]byte(body), nil))
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	for _, target := range []struct{ codec, endpoint string }{
		{"anthropic_messages", "anthropic.conversation.anthropic_messages.create"},
		{"google_generate_content", "google.conversation.gemini_generate_content.create"},
		{OpenAIResponsesCodec, "openai.conversation.responses.create"},
		{OpenAIResponsesCodec, "ark.conversation.responses.create"},
	} {
		out, err := encodeFor(t, target.codec, target.endpoint, "openai_chat", decode())
		if err != nil {
			t.Fatalf("%s: %v", target.endpoint, err)
		}
		switch target.endpoint {
		case "anthropic.conversation.anthropic_messages.create":
			if got := out.Get("output_config.effort").String(); got != "disabled" {
				t.Errorf("anthropic output_config = %s", out.Get("output_config").Raw)
			}
		case "ark.conversation.responses.create":
			if got := out.Get("reasoning.effort").String(); got != "medium" {
				t.Errorf("ark reasoning = %s", out.Get("reasoning").Raw)
			}
		}
	}
}

// Responses-format endpoints of other vendors read their own providerOptions namespace and do not run the OpenAI
// Responses-only features, so an OpenAI Responses client's persistent reasoning or video reference is refused there.
func TestResponsesOnlyFeaturesRefusedOnOtherVendorResponsesEndpoints(t *testing.T) {
	bodies := map[string]string{
		"reasoning.experimental": `{"model":"gpt-6.3-astra","input":"hi","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`,
		"tools[](type=clock)":    `{"model":"gpt-6.3-astra","input":"hi","tools":[{"type":"clock"}]}`,
		"input[].content[](type=input_video_reference)": `{"model":"gpt-6.3-astra","input":[{"role":"user","content":[` +
			`{"type":"input_video_reference","execution":"client","video_id":"v1"}]}]}`,
	}
	for field, body := range bodies {
		for _, endpoint := range []string{"dashscope.conversation.responses.create", "ppio.conversation.responses.create", "tokenhub.conversation.responses.create", "ark.conversation.responses.create"} {
			_, err := encodeFor(t, OpenAIResponsesCodec, endpoint, OpenAIResponsesCodec, decodeResponses(t, body))
			var ue *UnsupportedError
			if !errors.As(err, &ue) || ue.Field != field {
				t.Errorf("%s %s: err = %v, want conversion_unsupported on %s", endpoint, field, err, field)
			}
		}
		for _, endpoint := range []string{"openai.conversation.responses.create", "azure.conversation.responses.create"} {
			if _, err := encodeFor(t, OpenAIResponsesCodec, endpoint, OpenAIResponsesCodec, decodeResponses(t, body)); err != nil {
				t.Errorf("%s %s: %v", endpoint, field, err)
			}
		}
	}
}

// Only Responses endpoints that carry audio (OpenAI's own) get input_audio; Responses-format endpoints of other vendors
// document no audio input, so audio is refused there as before.
func TestResponsesAudioOnlyOnEndpointsThatCarryIt(t *testing.T) {
	chat, err := New(Registry()).Codec("openai_chat")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"gpt-6.3-astra","messages":[{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"SUQz","format":"mp3"}}]}]}`
	decode := func() *composite.Request {
		req, _, err := chat.DecodeRequest(structure.Call{Model: astraModel, ClientCodec: "openai_chat"}, newWire([]byte(body), nil))
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	out, err := encodeFor(t, OpenAIResponsesCodec, "openai.conversation.responses.create", "openai_chat", decode())
	if err != nil || out.Get("input.0.content.0.type").String() != "input_audio" {
		t.Fatalf("openai: %v %s", err, out.Raw)
	}
	for _, endpoint := range []string{"amazon_bedrock.conversation.responses.create", "azure.conversation.responses.create", "vllm.conversation.responses.create"} {
		_, err := encodeFor(t, OpenAIResponsesCodec, endpoint, "openai_chat", decode())
		var ue *UnsupportedError
		if !errors.As(err, &ue) {
			t.Errorf("%s: err = %v, want conversion_unsupported", endpoint, err)
		}
	}
}
