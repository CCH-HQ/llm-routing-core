package mistral

import (
	"flag"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/coder/websocket"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/realtimetest"
)

var update = flag.Bool("update", false, "rewrite golden files")

func TestGoldenRealtimeTranscription(t *testing.T) {
	rule := catalog.MustEndpoint("mistral.realtime.session.connect").Usage
	realtimetest.Run(t, filepath.Join("testdata", "golden", "realtime_transcription.json"), realtimetest.Sides{
		Client: New(nil), Upstream: New(rule), ClientPeer: New(nil), UpstreamPeer: New(nil),
	}, *update)
}

func TestParseHandshakeAndRewriteModel(t *testing.T) {
	c := New(nil)
	cfg, needFirst, err := c.ParseHandshake(httptest.NewRequest("GET", "/v1/audio/transcriptions/realtime?model=voxtral-mini-transcribe-realtime-2602", nil), nil)
	if err != nil || needFirst || cfg.Model != "voxtral-mini-transcribe-realtime-2602" || cfg.SessionKind != canonical.RealtimeSessionTranscription || cfg.InputAudioFormat.SampleRate != 16000 {
		t.Fatalf("cfg=%+v needFirst=%v err=%v", cfg, needFirst, err)
	}

	events, err := c.DecodeClient(websocket.MessageText, []byte(`{"type":"session.update","session":{"audio_format":{"encoding":"pcm_s16le","sample_rate":24000}}}`))
	if err != nil || events[0].Config.Model != "voxtral-mini-transcribe-realtime-2602" || events[0].Config.InputAudioFormat.SampleRate != 24000 {
		t.Fatalf("session.update config = %+v err=%v", events[0].Config, err)
	}
	frame := []byte(`{"type":"session.update","session":{"audio_format":{"encoding":"pcm_s16le","sample_rate":16000}}}`)
	if same, err := c.RewriteModel(frame, "voxtral-mini-transcribe-realtime-2603"); err != nil || string(same) != string(frame) {
		t.Fatalf("frame changed: %s err=%v", same, err)
	}
}

func TestIsReadyAndIsError(t *testing.T) {
	c := New(nil)
	if !c.IsReady(websocket.MessageText, []byte(`{"type":"session.created","session":{"request_id":"r"}}`)) {
		t.Fatal("session.created is not ready")
	}
	for _, f := range []string{`{"type":"session.updated","session":{}}`, `{"type":"transcription.text.delta","text":"session.created"}`} {
		if c.IsReady(websocket.MessageText, []byte(f)) {
			t.Fatalf("%s is ready", f)
		}
	}
	if isErr, fatal := c.IsError(websocket.MessageText, []byte(`{"type":"error","error":{"message":"x","code":1}}`)); !isErr || fatal {
		t.Fatalf("error: isError=%v fatal=%v", isErr, fatal)
	}
	if isErr, _ := c.IsError(websocket.MessageText, []byte(`{"type":"transcription.done","text":"error"}`)); isErr {
		t.Fatal("transcription.done is an error")
	}
}

func TestUsageTranscriptionDone(t *testing.T) {
	o := New(catalog.MustEndpoint("mistral.realtime.session.connect").Usage).NewUsageObserver()
	if _, ok, err := o.Observe(websocket.MessageText, []byte(`{"type":"transcription.text.delta","text":"usage"}`)); ok || err != nil {
		t.Fatalf("text delta produced usage ok=%v err=%v", ok, err)
	}
	d, ok, err := o.Observe(websocket.MessageText, []byte(`{"type":"transcription.done","model":"m","text":"hi","language":"en","usage":{"prompt_tokens":0,"completion_tokens":7,"total_tokens":7,"prompt_audio_seconds":2}}`))
	if err != nil || !ok || d.AudioInputMillis != 2000 || d.OutputTokens != 7 || d.InputTokens != 0 {
		t.Fatalf("delta = %+v ok=%v err=%v", d, ok, err)
	}
	if !o.Reported() || o.Total().AudioInputMillis != 2000 {
		t.Fatalf("total = %+v", o.Total())
	}
}
