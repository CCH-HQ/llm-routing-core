// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/gemini"
	"github.com/CCH-HQ/llm-routing-core/protocol/openaicompat"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func audioResponse() *canonical.Response {
	return &canonical.Response{
		ID:      "resp_audio",
		Model:   "gpt-realtime",
		Choices: []canonical.Choice{{Index: 0, Message: canonical.Message{Role: canonical.RoleAssistant}}},
		AudioOutput: &canonical.AudioOutput{
			ID: "audio_1", Data: "AAEC", MediaType: "audio/pcm;rate=24000", Transcript: "hello there",
		},
		StopReason: canonical.StopReasonEnd,
		Usage:      canonical.Usage{InputTokens: 3, OutputTokens: 5, OutputAudioTokens: 4, TotalTokens: 8},
	}
}

func TestAudioOutputEncodesIntoChatCompletionMessage(t *testing.T) {
	body, err := bindTo(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create").EncodeResponse(audioResponse())
	if err != nil {
		t.Fatal(err)
	}
	msg := gjson.GetBytes(body, "choices.0.message")
	if msg.Get("audio.data").String() != "AAEC" || msg.Get("audio.transcript").String() != "hello there" || msg.Get("audio.id").String() != "audio_1" {
		t.Fatalf("message.audio = %s, want the audio data, transcript and id", msg.Get("audio").Raw)
	}
	if v := msg.Get("content"); v.Type != gjson.Null {
		t.Fatalf("message.content = %s, want null for an audio answer", v.Raw)
	}
}

func TestAudioOutputEncodesIntoResponsesOutputItem(t *testing.T) {
	body, err := bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create").EncodeResponse(audioResponse())
	if err != nil {
		t.Fatal(err)
	}
	part := gjson.GetBytes(body, `output.#(type=="message").content.0`)
	if part.Get("type").String() != "output_audio" || part.Get("data").String() != "AAEC" || part.Get("transcript").String() != "hello there" {
		t.Fatalf("output = %s, want a message item with an output_audio part", gjson.GetBytes(body, "output").Raw)
	}
}

func TestAudioOutputEncodesIntoGeminiInlineData(t *testing.T) {
	body, err := bindTo(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create").EncodeResponse(audioResponse())
	if err != nil {
		t.Fatal(err)
	}
	parts := gjson.GetBytes(body, "candidates.0.content.parts")
	if parts.Get("0.inlineData.data").String() != "AAEC" || parts.Get("0.inlineData.mimeType").String() != "audio/pcm;rate=24000" || parts.Get("1.text").String() != "hello there" {
		t.Fatalf("parts = %s, want the audio as inlineData and the transcript as text", parts.Raw)
	}
}

func TestUpstreamAudioDecodesToAudioDelta(t *testing.T) {
	collect := func(adapter *Adapter, frames ...string) []*canonical.AudioOutput {
		dec := adapter.NewStreamDecoder()
		var out []*canonical.AudioOutput
		for _, f := range frames {
			evts, err := dec.DecodeStreamEvent("", []byte(f))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range evts {
				if e.AudioDelta != nil {
					out = append(out, e.AudioDelta)
				}
			}
		}
		return out
	}
	chat := collect(bindTo(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create"),
		`{"id":"c1","object":"chat.completion.chunk","model":"gpt-4o-audio","choices":[{"index":0,"delta":{"role":"assistant","audio":{"id":"audio_1","transcript":"hi"}}}]}`,
		`{"id":"c1","object":"chat.completion.chunk","model":"gpt-4o-audio","choices":[{"index":0,"delta":{"audio":{"id":"audio_1","data":"AAEC"}}}]}`,
	)
	if len(chat) != 2 || chat[0].Transcript != "hi" || chat[1].Data != "AAEC" || chat[1].ID != "audio_1" {
		t.Fatalf("chat audio deltas %+v", chat)
	}
	gem := collect(bindTo(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create"),
		`{"candidates":[{"content":{"role":"model","parts":[{"inlineData":{"mimeType":"audio/L16;codec=pcm;rate=24000","data":"AAEC"}}]},"index":0}],"modelVersion":"gemini-audio"}`,
	)
	if len(gem) != 1 || gem[0].Data != "AAEC" || gem[0].MediaType != "audio/L16;codec=pcm;rate=24000" {
		t.Fatalf("gemini audio deltas %+v", gem)
	}
}

func encodeStream(t *testing.T, adapter *Adapter, events ...*canonical.StreamEvent) []protocol.EncodedStreamEvent {
	t.Helper()
	session := adapter.NewStreamEncoder()
	var out []protocol.EncodedStreamEvent
	for _, evt := range events {
		encoded, err := protocol.EncodePreparedStreamEvents(session, evt)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, encoded...)
	}
	return out
}

func audioStreamEvents() []*canonical.StreamEvent {
	return []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, ResponseID: "resp_audio", Model: "gpt-realtime"},
		{Type: canonical.StreamEventDelta, AudioDelta: &canonical.AudioOutput{ID: "audio_1", Data: "AAEC", MediaType: "audio/pcm;rate=24000"}},
		{Type: canonical.StreamEventDelta, AudioDelta: &canonical.AudioOutput{ID: "audio_1", Transcript: "hello"}},
		{Type: canonical.StreamEventDone, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonEnd}, Usage: &canonical.Usage{InputTokens: 3, OutputTokens: 5}},
	}
}

func TestAudioDeltaStreamsAsChatCompletionDeltaAudio(t *testing.T) {
	frames := encodeStream(t, bindTo(t, openaicompat.NewAdapter(), "openai.conversation.chat_completions.create"), audioStreamEvents()...)
	var data, transcript string
	for _, f := range frames {
		a := gjson.GetBytes(f.Data, "choices.0.delta.audio")
		data += a.Get("data").String()
		transcript += a.Get("transcript").String()
	}
	if data != "AAEC" || transcript != "hello" {
		t.Fatalf("delta.audio data=%q transcript=%q, want AAEC and hello", data, transcript)
	}
}

func TestAudioDeltaStreamsAsResponsesAudioEvents(t *testing.T) {
	frames := encodeStream(t, bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create"), audioStreamEvents()...)
	names := make([]string, 0, len(frames))
	var completed gjson.Result
	for _, f := range frames {
		names = append(names, f.EventName)
		if f.EventName == "response.completed" {
			completed = gjson.GetBytes(f.Data, "response")
		}
	}
	joined := strings.Join(names, ",")
	for _, want := range []string{"response.audio.delta", "response.audio.transcript.delta", "response.audio.done", "response.audio.transcript.done", "response.completed"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("events %s, want %s", joined, want)
		}
	}
	part := completed.Get(`output.#(type=="message").content.0`)
	if part.Get("type").String() != "output_audio" || part.Get("data").String() != "AAEC" || part.Get("transcript").String() != "hello" {
		t.Fatalf("completed output = %s, want the output_audio part", completed.Get("output").Raw)
	}
}

func TestAudioDeltaStreamsAsGeminiInlineData(t *testing.T) {
	frames := encodeStream(t, bindTo(t, gemini.NewAdapter(), "google.conversation.gemini_generate_content.create"), audioStreamEvents()...)
	var inline, text string
	for _, f := range frames {
		for _, p := range gjson.GetBytes(f.Data, "candidates.0.content.parts").Array() {
			inline += p.Get("inlineData.data").String()
			text += p.Get("text").String()
		}
	}
	if inline != "AAEC" || text != "hello" {
		t.Fatalf("gemini inlineData=%q text=%q, want the audio as inlineData and the transcript as text", inline, text)
	}
}
