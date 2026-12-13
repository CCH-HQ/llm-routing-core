package dashscopeinference_test

import (
	"testing"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/codecs"
)

func TestSynthesisTaskEncodesTextAndDecodesBinaryAudio(t *testing.T) {
	codec, err := codecs.ForUpstream(catalog.MustEndpoint("dashscope.realtime.session.connect~inference"))
	if err != nil {
		t.Fatal(err)
	}
	init, err := codec.EncodeSessionInit(canonical.RealtimeSessionConfig{Model: "cosyvoice-v3-plus", Voice: "longanyang", SessionKind: canonical.RealtimeSessionTTS})
	if err != nil || len(init) != 1 {
		t.Fatalf("init = %v %v", init, err)
	}
	run := gjson.ParseBytes(init[0].Data)
	taskID := run.Get("header.task_id").String()
	if run.Get("header.action").String() != "run-task" || run.Get("payload.task").String() != "tts" || run.Get("payload.function").String() != "SpeechSynthesizer" ||
		run.Get("payload.parameters.voice").String() != "longanyang" || run.Get("payload.parameters.format").String() != "pcm" || taskID == "" {
		t.Fatalf("run-task = %s", init[0].Data)
	}
	text, err := codec.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientConversationItemCreate, Item: &canonical.RealtimeItem{Text: "你好。"}, TurnComplete: true})
	if err != nil || len(text) != 2 {
		t.Fatalf("text = %v %v, want continue-task + finish-task", text, err)
	}
	if gjson.GetBytes(text[0].Data, "header.action").String() != "continue-task" || gjson.GetBytes(text[0].Data, "payload.input.text").String() != "你好。" ||
		gjson.GetBytes(text[0].Data, "header.task_id").String() != taskID || gjson.GetBytes(text[1].Data, "header.action").String() != "finish-task" {
		t.Fatalf("frames = %s %s", text[0].Data, text[1].Data)
	}
	cancel, err := codec.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientResponseCancel})
	if err != nil || gjson.GetBytes(cancel[0].Data, "payload.input.directive").String() != "cancel" {
		t.Fatalf("cancel = %v %v", cancel, err)
	}

	observer := codec.NewUsageObserver()
	if !codec.IsReady(websocket.MessageText, []byte(`{"header":{"task_id":"t","event":"task-started","attributes":{}},"payload":{}}`)) {
		t.Fatal("task-started is not the ready frame")
	}
	audio, err := codec.DecodeServer(websocket.MessageBinary, []byte{9, 8, 7, 6})
	if err != nil || len(audio) != 1 || audio[0].Type != canonical.RealtimeServerAudioDelta || audio[0].AudioFormat.SampleRate != 24000 {
		t.Fatalf("binary frame = %+v %v, want a 24 kHz audio delta", audio, err)
	}
	end := []byte(`{"header":{"task_id":"t","event":"result-generated","attributes":{}},"payload":{"output":{"sentence":{"index":0,"words":[]},"type":"sentence-end","original_text":"你好。"},"usage":{"characters":3}}}`)
	events, err := codec.DecodeServer(websocket.MessageText, end)
	if err != nil || events[0].Type != canonical.RealtimeServerOutputTranscriptDelta || events[0].Delta != "你好。" {
		t.Fatalf("sentence-end = %+v %v", events, err)
	}
	finished := []byte(`{"header":{"task_id":"t","event":"task-finished","attributes":{"request_uuid":"r"}},"payload":{"usage":{"characters":3}}}`)
	events, err = codec.DecodeServer(websocket.MessageText, finished)
	if err != nil || len(events) != 2 || events[0].Type != canonical.RealtimeServerResponseDone || events[0].Usage.SpeechInputChars != 3 ||
		events[1].Type != canonical.RealtimeServerSessionClosed {
		t.Fatalf("task-finished = %+v %v, want response done with 3 characters then session closed", events, err)
	}
	for _, f := range [][]byte{end, finished} {
		if _, _, err := observer.Observe(websocket.MessageText, f); err != nil {
			t.Fatal(err)
		}
	}
	if got := observer.Total().SpeechInputChars; got != 3 {
		t.Fatalf("speech input chars %d, want 3 (task-finished only)", got)
	}
}
