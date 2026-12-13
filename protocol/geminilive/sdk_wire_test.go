// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package geminilive

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func withoutRaw(events []canonical.RealtimeClientEvent) []canonical.RealtimeClientEvent {
	out := make([]canonical.RealtimeClientEvent, len(events))
	for i, ev := range events {
		ev.Raw = nil
		out[i] = ev
	}
	return out
}

func describeEvents(events []canonical.RealtimeClientEvent) string {
	var b strings.Builder
	for _, ev := range events {
		raw, _ := json.Marshal(struct {
			Event  canonical.RealtimeClientEvent
			Config *canonical.RealtimeSessionConfig
			Item   *canonical.RealtimeItem
		}{ev, ev.Config, ev.Item})
		b.Write(raw)
		b.WriteByte('\n')
	}
	return b.String()
}

var liveProtoNames = map[string]string{
	"clientContent": "client_content", "realtimeInput": "realtime_input", "toolResponse": "tool_response",
	"mediaChunks": "media_chunks", "audioStreamEnd": "audio_stream_end", "activityStart": "activity_start", "activityEnd": "activity_end",
	"turnComplete": "turn_complete", "functionResponses": "function_responses",
	"generationConfig": "generation_config", "systemInstruction": "system_instruction", "realtimeInputConfig": "realtime_input_config",
	"sessionResumption": "session_resumption", "contextWindowCompression": "context_window_compression",
	"inputAudioTranscription": "input_audio_transcription", "outputAudioTranscription": "output_audio_transcription",
	"responseModalities": "response_modalities", "maxOutputTokens": "max_output_tokens", "speechConfig": "speech_config",
	"voiceConfig": "voice_config", "prebuiltVoiceConfig": "prebuilt_voice_config", "voiceName": "voice_name",
	"functionDeclarations": "function_declarations", "parametersJsonSchema": "parameters_json_schema",
	"automaticActivityDetection": "automatic_activity_detection", "prefixPaddingMs": "prefix_padding_ms", "silenceDurationMs": "silence_duration_ms",
	"slidingWindow": "sliding_window", "targetTokens": "target_tokens",
	"inlineData": "inline_data", "mimeType": "mime_type", "functionCall": "function_call", "functionResponse": "function_response",
}

var liveFrameTemplates = []string{
	`{"setup":{"model":"models/gemini-live-lamp","@generationConfig":{"@responseModalities":["AUDIO"],"temperature":0.4,"@maxOutputTokens":256,` +
		`"@speechConfig":{"@voiceConfig":{"@prebuiltVoiceConfig":{"@voiceName":"Kore"}}}},` +
		`"@systemInstruction":{"parts":[{"text":"Describe the brass_lamp."}]},` +
		`"tools":[{"@functionDeclarations":[{"name":"find_book","description":"Looks up a book.","@parametersJsonSchema":{"type":"object","properties":{"shelf_id":{"type":"string"}}}}]}],` +
		`"@realtimeInputConfig":{"@automaticActivityDetection":{"@prefixPaddingMs":20,"@silenceDurationMs":500}},` +
		`"@sessionResumption":{"handle":"handle_teapot"},"@contextWindowCompression":{"@slidingWindow":{"@targetTokens":"1024"}},` +
		`"@inputAudioTranscription":{},"@outputAudioTranscription":{},"labels":{"cost_center":"lamp_team"}}}`,
	`{"@realtimeInput":{"audio":{"@mimeType":"audio/pcm;rate=16000","data":"#0"}}}`,
	`{"@realtimeInput":{"video":{"@mimeType":"image/jpeg","data":"#0"}}}`,
	`{"@realtimeInput":{"@mediaChunks":[{"@mimeType":"audio/pcm;rate=24000","data":"#0"},{"@mimeType":"image/png","data":"#1"}]}}`,
	`{"@realtimeInput":{"text":"Which teapot is this?"}}`,
	`{"@realtimeInput":{"@audioStreamEnd":true}}`,
	`{"@realtimeInput":{"@activityStart":{}}}`,
	`{"@realtimeInput":{"@activityEnd":{}}}`,
	`{"@clientContent":{"turns":[{"role":"user","parts":[{"text":"Look at the lamp."},{"@inlineData":{"@mimeType":"image/png","data":"#0"}},{"@inlineData":{"@mimeType":"audio/pcm;rate=16000","data":"#1"}}]},` +
		`{"role":"model","parts":[{"@functionCall":{"id":"call_1","name":"find_book","args":{"shelf_id":"A_1","inline_data":{"mime_type":"x"}}}}]},` +
		`{"role":"user","parts":[{"@functionResponse":{"id":"call_1","name":"find_book","response":{"book_title":"Euclid","turn_complete":false}}}]}],"@turnComplete":true}}`,
	`{"@clientContent":{"@turnComplete":true}}`,
	`{"@toolResponse":{"@functionResponses":[{"id":"call_1","name":"find_book","response":{"book_title":"Euclid","realtime_input":{"media_chunks":[]}}}]}}`,
}

var liveTemplateKey = regexp.MustCompile(`"@([A-Za-z]+)"`)

func base64Spelling(data []byte, urlSafe, padded bool) string {
	enc := base64.StdEncoding
	if urlSafe {
		enc = base64.URLEncoding
	}
	if !padded {
		enc = enc.WithPadding(base64.NoPadding)
	}
	return enc.EncodeToString(data)
}

func TestPropertyLiveClientSpellingsDecodeAlike(t *testing.T) {
	c := NewCodec(nil)
	for _, tmpl := range liveFrameTemplates {
		for _, m := range liveTemplateKey.FindAllStringSubmatch(tmpl, -1) {
			if _, ok := liveProtoNames[m[1]]; !ok {
				t.Fatalf("template key %s has no official proto name listed", m[1])
			}
		}
	}
	rapid.Check(t, func(rt *rapid.T) {
		tmpl := rapid.SampledFrom(liveFrameTemplates).Draw(rt, "template")
		blobs := [2][]byte{
			rapid.SliceOfN(rapid.Byte(), 1, 48).Draw(rt, "blob0"),
			rapid.SliceOfN(rapid.Byte(), 1, 48).Draw(rt, "blob1"),
		}
		camel := liveTemplateKey.ReplaceAllString(tmpl, `"$1"`)
		mixed := liveTemplateKey.ReplaceAllStringFunc(tmpl, func(m string) string {
			name := m[2 : len(m)-1]
			if rapid.Bool().Draw(rt, "snake") {
				return `"` + liveProtoNames[name] + `"`
			}
			return `"` + name + `"`
		})
		for i, blob := range blobs {
			marker := "#" + string(rune('0'+i))
			camel = strings.ReplaceAll(camel, marker, base64Spelling(blob, false, true))
			for strings.Contains(mixed, marker) {
				mixed = strings.Replace(mixed, marker, base64Spelling(blob, rapid.Bool().Draw(rt, "urlSafe"), rapid.Bool().Draw(rt, "padded")), 1)
			}
		}
		if !json.Valid([]byte(camel)) || !json.Valid([]byte(mixed)) {
			rt.Fatalf("template is not valid JSON:\n%s\n%s", camel, mixed)
		}
		want, err := c.DecodeClient(websocket.MessageText, []byte(camel))
		if err != nil {
			rt.Fatalf("camelCase frame %s: %v", camel, err)
		}
		if len(want) == 0 || want[0].Type == canonical.RealtimeClientUnknown {
			rt.Fatalf("camelCase frame %s decoded to no known event", camel)
		}
		got, err := c.DecodeClient(websocket.MessageBinary, []byte(mixed))
		if err != nil {
			rt.Fatalf("frame %s: %v", mixed, err)
		}
		for _, ev := range got {
			if string(ev.Raw) != mixed {
				rt.Fatalf("Raw is %s, want the frame as sent %s", ev.Raw, mixed)
			}
		}
		if !reflect.DeepEqual(withoutRaw(got), withoutRaw(want)) {
			rt.Fatalf("frame %s\n got %s\nwant %s (from %s)", mixed, describeEvents(withoutRaw(got)), describeEvents(withoutRaw(want)), camel)
		}
		if gjson.Get(camel, "setup").Exists() {
			wantCfg, _, err := c.ParseHandshake(nil, []byte(camel))
			if err != nil {
				rt.Fatal(err)
			}
			gotCfg, needFirst, err := c.ParseHandshake(nil, []byte(mixed))
			if err != nil || needFirst || !reflect.DeepEqual(gotCfg, wantCfg) {
				rt.Fatalf("ParseHandshake(%s) = %+v needFirst=%v err=%v, want %+v", mixed, gotCfg, needFirst, err, wantCfg)
			}
		}
	})
}

func TestLiveTemplateFramesDecodeToExpectedEvents(t *testing.T) {
	c := NewCodec(nil)
	blob := []byte{0xFB, 0xFF, 0xFE, 0xBF}
	decode := func(tmpl string, urlSafe bool) []canonical.RealtimeClientEvent {
		t.Helper()
		frame := liveTemplateKey.ReplaceAllStringFunc(tmpl, func(m string) string {
			if urlSafe {
				return `"` + liveProtoNames[m[2:len(m)-1]] + `"`
			}
			return `"` + m[2:len(m)-1] + `"`
		})
		frame = strings.NewReplacer("#0", base64Spelling(blob, urlSafe, !urlSafe), "#1", base64Spelling(blob, urlSafe, !urlSafe)).Replace(frame)
		events, err := c.DecodeClient(websocket.MessageText, []byte(frame))
		if err != nil {
			t.Fatalf("%s: %v", frame, err)
		}
		return events
	}
	for _, snake := range []bool{false, true} {
		cfg := decode(liveFrameTemplates[0], snake)[0].Config
		if cfg == nil || cfg.Model != "gemini-live-lamp" || cfg.Voice != "Kore" || cfg.MaxOutputTokens != 256 || cfg.Instructions != "Describe the brass_lamp." ||
			!reflect.DeepEqual(cfg.OutputModalities, []string{"audio"}) || cfg.InputTranscription == nil || !cfg.OutputTranscription ||
			cfg.Resumption == nil || cfg.Resumption.Handle != "handle_teapot" ||
			cfg.TurnDetection == nil || cfg.TurnDetection.PrefixPaddingMillis != 20 || cfg.TurnDetection.SilenceMillis != 500 {
			t.Fatalf("snake=%v: setup decoded to %+v", snake, cfg)
		}
		if len(cfg.Tools) != 1 || !reflect.DeepEqual(cfg.Tools[0].Parameters, map[string]any{"type": "object", "properties": map[string]any{"shelf_id": map[string]any{"type": "string"}}}) {
			t.Fatalf("snake=%v: tools decoded to %+v", snake, cfg.Tools)
		}

		if string(cfg.Extras["contextWindowCompression"]) != `{"slidingWindow":{"targetTokens":"1024"}}` || string(cfg.Extras["labels"]) != `{"cost_center":"lamp_team"}` || len(cfg.Extras) != 2 {
			t.Fatalf("snake=%v: extras = %s", snake, cfg.Extras)
		}
		chunks := decode(liveFrameTemplates[3], snake)
		if len(chunks) != 2 || chunks[0].Type != canonical.RealtimeClientInputAudioAppend || !bytes.Equal(chunks[0].Audio, blob) || chunks[0].AudioFormat.SampleRate != 24000 ||
			chunks[1].Type != canonical.RealtimeClientInputImageAppend || !bytes.Equal(chunks[1].Image, blob) || chunks[1].ImageMIME != "image/png" {
			t.Fatalf("snake=%v: mediaChunks decoded to %s", snake, describeEvents(chunks))
		}
		for i, typ := range map[int]canonical.RealtimeClientEventType{6: canonical.RealtimeClientActivityStart, 7: canonical.RealtimeClientActivityEnd, 9: canonical.RealtimeClientResponseCreate} {
			if events := decode(liveFrameTemplates[i], snake); len(events) != 1 || events[0].Type != typ {
				t.Fatalf("snake=%v: template %d decoded to %s", snake, i, describeEvents(events))
			}
		}
		turns := decode(liveFrameTemplates[8], snake)
		if len(turns) != 3 || turns[0].TurnComplete || turns[1].TurnComplete || !turns[2].TurnComplete {
			t.Fatalf("snake=%v: clientContent decoded to %s", snake, describeEvents(turns))
		}
		if item := turns[0].Item; item.Text != "Look at the lamp." || !bytes.Equal(item.Image, blob) || item.ImageMIME != "image/png" || !bytes.Equal(item.Audio, blob) || item.AudioFormat.SampleRate != 16000 {
			t.Fatalf("snake=%v: user turn decoded to %+v", snake, item)
		}
		if call := turns[1].Item.ToolCall; turns[1].Item.Role != canonical.RealtimeRoleAssistant || call == nil || call.ID != "call_1" || call.Name != "find_book" || call.Arguments != `{"shelf_id":"A_1","inline_data":{"mime_type":"x"}}` {
			t.Fatalf("snake=%v: model turn decoded to %+v", snake, turns[1].Item)
		}
		if item := turns[2].Item; item.ToolCallID != "call_1" || item.ToolOutput != `{"book_title":"Euclid","turn_complete":false}` {
			t.Fatalf("snake=%v: tool result turn decoded to %+v", snake, item)
		}
		results := decode(liveFrameTemplates[10], snake)
		if len(results) != 1 || len(results[0].ToolResults) != 1 || results[0].ToolResults[0].Output != `{"book_title":"Euclid","realtime_input":{"media_chunks":[]}}` {
			t.Fatalf("snake=%v: toolResponse decoded to %s", snake, describeEvents(results))
		}
	}
}

func TestLiveClientRejectsBytesThatAreNotBase64(t *testing.T) {
	c := NewCodec(nil)
	for _, frame := range []string{
		`{"realtime_input":{"audio":{"mime_type":"audio/pcm","data":"not base64!"}}}`,
		`{"clientContent":{"turns":[{"parts":[{"inlineData":{"mimeType":"image/png","data":"a"}}]}]}}`,
	} {
		if _, err := c.DecodeClient(websocket.MessageText, []byte(frame)); err == nil {
			t.Fatalf("%s was accepted", frame)
		}
	}
}

func TestSetResumptionReplacesTheProtoNameSpelling(t *testing.T) {
	first := []byte(`{"setup":{"model":"models/gemini-live-lamp","session_resumption":null,"generation_config":{"response_modalities":["AUDIO"]}}}`)
	cfg, _, err := NewCodec(nil).ParseHandshake(nil, first)
	if err != nil || cfg.Resumption != nil {
		t.Fatalf("cfg.Resumption = %+v err=%v", cfg.Resumption, err)
	}
	out, err := SetResumption(first, "handle_teapot")
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"setup":{"generation_config":{"response_modalities":["AUDIO"]},"model":"models/gemini-live-lamp","sessionResumption":{"handle":"handle_teapot"}}}` {
		t.Fatalf("SetResumption wrote %s", out)
	}
}
