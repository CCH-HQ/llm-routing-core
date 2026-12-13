package openai_test

import (
	"encoding/base64"
	"errors"
	"testing"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/codecs"
)

func dashscopeCodec(t *testing.T, key string) realtime.Codec {
	t.Helper()
	codec, err := codecs.ForUpstream(catalog.MustEndpoint(key))
	if err != nil {
		t.Fatal(err)
	}
	return codec
}

func TestDashScopeTTSSessionEncodesTextBufferMessages(t *testing.T) {
	codec := dashscopeCodec(t, "dashscope.realtime.session.connect")
	init, err := codec.EncodeSessionInit(canonical.RealtimeSessionConfig{
		Model: "qwen3-tts-flash-realtime", Voice: "Cherry", SessionKind: canonical.RealtimeSessionTTS,
		OutputAudioFormat: canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 16000, Channels: 1},
	})
	if err != nil || len(init) != 1 {
		t.Fatalf("init = %v %v", init, err)
	}
	session := gjson.GetBytes(init[0].Data, "session")
	if gjson.GetBytes(init[0].Data, "type").String() != "session.update" || session.Get("voice").String() != "Cherry" ||
		session.Get("mode").String() != "commit" || session.Get("response_format").String() != "pcm" || session.Get("sample_rate").Int() != 16000 {
		t.Fatalf("session.update = %s", init[0].Data)
	}
	if in, out := codec.DefaultAudioFormats(); !in.IsZero() || out.SampleRate != 16000 {
		t.Fatalf("formats in=%+v out=%+v, want no input and 16 kHz output", in, out)
	}
	frames, err := codec.EncodeClient(canonical.RealtimeClientEvent{
		Type: canonical.RealtimeClientConversationItemCreate, Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: "你好"}, TurnComplete: true,
	})
	if err != nil || len(frames) != 2 {
		t.Fatalf("item = %v %v, want append + commit", frames, err)
	}
	if gjson.GetBytes(frames[0].Data, "type").String() != "input_text_buffer.append" || gjson.GetBytes(frames[0].Data, "text").String() != "你好" ||
		gjson.GetBytes(frames[1].Data, "type").String() != "input_text_buffer.commit" {
		t.Fatalf("frames = %s %s", frames[0].Data, frames[1].Data)
	}
	finish, err := codec.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientSessionClose})
	if err != nil || gjson.GetBytes(finish[0].Data, "type").String() != "session.finish" {
		t.Fatalf("finish = %v %v", finish, err)
	}
	if _, err := codec.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientInputAudioAppend, Audio: []byte{1}}); !errors.Is(err, realtime.ErrUnrepresentable) {
		t.Fatalf("audio append error = %v, want ErrUnrepresentable", err)
	}
}

func TestTTSSessionNeedsDashScopeAndAVoice(t *testing.T) {
	if _, err := dashscopeCodec(t, "dashscope.realtime.session.connect").EncodeSessionInit(canonical.RealtimeSessionConfig{Model: "m", SessionKind: canonical.RealtimeSessionTTS}); err == nil {
		t.Fatal("a text-to-speech session without a voice was accepted")
	}
	if _, err := dashscopeCodec(t, "openai.realtime.session.connect").EncodeSessionInit(canonical.RealtimeSessionConfig{Model: "m", Voice: "v", SessionKind: canonical.RealtimeSessionTTS}); !errors.Is(err, realtime.ErrUnrepresentable) {
		t.Fatalf("openai text-to-speech session error = %v, want ErrUnrepresentable", err)
	}
}

func TestDashScopeTTSServerEventsDecodeAudioAndUsage(t *testing.T) {
	codec := dashscopeCodec(t, "dashscope.realtime.session.connect")
	if _, err := codec.EncodeSessionInit(canonical.RealtimeSessionConfig{Model: "qwen3-tts-flash-realtime", Voice: "Cherry", SessionKind: canonical.RealtimeSessionTTS}); err != nil {
		t.Fatal(err)
	}
	observer := codec.NewUsageObserver()
	audio := []byte{1, 2, 3, 4}
	frames := []string{
		`{"event_id":"e1","type":"session.created","session":{"id":"sess_1","object":"realtime.session","mode":"server_commit","model":"qwen3-tts-flash-realtime","voice":"Cherry","response_format":"pcm","sample_rate":24000}}`,
		`{"event_id":"e2","type":"response.created","response":{"id":"resp_1","object":"realtime.response","status":"in_progress","voice":"Cherry","output":[]}}`,
		`{"event_id":"e3","type":"response.audio.delta","response_id":"resp_1","item_id":"item_1","output_index":0,"content_index":0,"delta":"` + base64.StdEncoding.EncodeToString(audio) + `"}`,
		`{"event_id":"e4","type":"response.audio.done","response_id":"resp_1","item_id":"item_1","output_index":0,"content_index":0}`,
		`{"event_id":"e5","type":"response.done","response":{"id":"resp_1","object":"realtime.response","status":"completed","voice":"Cherry","output":[],"usage":{"characters":25}}}`,
		`{"event_id":"e6","type":"session.finished"}`,
	}
	want := []canonical.RealtimeServerEventType{
		canonical.RealtimeServerSessionReady, canonical.RealtimeServerResponseCreated, canonical.RealtimeServerAudioDelta,
		canonical.RealtimeServerAudioDone, canonical.RealtimeServerResponseDone, canonical.RealtimeServerSessionClosed,
	}
	if !codec.IsReady(websocket.MessageText, []byte(frames[0])) {
		t.Fatal("session.created is not the ready frame")
	}
	for i, f := range frames {
		events, err := codec.DecodeServer(websocket.MessageText, []byte(f))
		if err != nil || len(events) != 1 || events[0].Type != want[i] {
			t.Fatalf("frame %d decoded to %+v %v, want %s", i, events, err, want[i])
		}
		if want[i] == canonical.RealtimeServerAudioDelta && (string(events[0].Audio) != string(audio) || events[0].AudioFormat.SampleRate != 24000) {
			t.Fatalf("audio %v %+v, want %v at 24 kHz", events[0].Audio, events[0].AudioFormat, audio)
		}
		if want[i] == canonical.RealtimeServerResponseDone && events[0].Usage.SpeechInputChars != 25 {
			t.Fatalf("response.done usage %+v, want 25 characters", events[0].Usage)
		}
		if _, _, err := observer.Observe(websocket.MessageText, []byte(f)); err != nil {
			t.Fatal(err)
		}
	}
	if got := observer.Total().SpeechInputChars; got != 25 {
		t.Fatalf("speech input chars %d, want 25", got)
	}
}
