package minimax

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/realtimetest"
)

var update = flag.Bool("update", false, "rewrite golden files")

const endpointKey = "minimax.realtime.session.connect~ws"

const taskStart = `{"event":"task_start","model":"speech-2.8-hd","voice_setting":{"voice_id":"male-qn-qingse","speed":1,"vol":1,"pitch":0,"english_normalization":false},"audio_setting":{"sample_rate":32000,"bitrate":128000,"format":"mp3","channel":1}}`

func opened(t *testing.T, codec *Codec) *Codec {
	t.Helper()
	if _, _, err := codec.ParseHandshake(httptest.NewRequest(http.MethodGet, "/ws/v1/t2a_v2", nil), []byte(taskStart)); err != nil {
		t.Fatal(err)
	}
	return codec
}

func TestGoldenT2AWebSocket(t *testing.T) {
	rule := catalog.MustEndpoint(endpointKey).Usage
	realtimetest.Run(t, filepath.Join("testdata", "golden", "t2a_ws.json"), realtimetest.Sides{
		Client: opened(t, New(nil)), Upstream: New(rule), ClientPeer: opened(t, New(nil)), UpstreamPeer: New(nil),
	}, *update)
}

func TestParseHandshakeAndRewriteModel(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/ws/v1/t2a_v2", nil)
	if _, needFirst, err := New(nil).ParseHandshake(r, nil); err != nil || !needFirst {
		t.Fatalf("needFirst=%v err=%v", needFirst, err)
	}
	cfg, _, err := New(nil).ParseHandshake(r, []byte(taskStart))
	if err != nil || cfg.Model != "speech-2.8-hd" || cfg.Voice != "male-qn-qingse" ||
		cfg.OutputAudioFormat != (canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioMP3, SampleRate: 32000, Channels: 1}) {
		t.Fatalf("cfg = %+v err=%v", cfg, err)
	}
	if _, _, err := New(nil).ParseHandshake(r, []byte(`{"event":"task_continue","text":"x"}`)); err == nil {
		t.Fatal("a first message other than task_start was accepted")
	}
	got, err := New(nil).RewriteModel([]byte(taskStart), "speech-2.8-turbo")
	if err != nil || gjson.GetBytes(got, "model").String() != "speech-2.8-turbo" || gjson.GetBytes(got, "voice_setting.voice_id").String() != "male-qn-qingse" {
		t.Fatalf("rewritten = %s err=%v", got, err)
	}
	frame := `{"event":"task_continue","text":"x"}`
	if same, err := New(nil).RewriteModel([]byte(frame), "m"); err != nil || string(same) != frame {
		t.Fatalf("task_continue changed: %s", same)
	}
}

func TestEncodeSessionInit(t *testing.T) {
	frames, err := New(nil).EncodeSessionInit(canonical.RealtimeSessionConfig{Model: "speech-2.8-turbo", Voice: "female-shaonv"})
	if err != nil {
		t.Fatal(err)
	}
	doc := gjson.ParseBytes(frames[0].Data)
	if doc.Get("event").String() != "task_start" || doc.Get("audio_setting.format").String() != "pcm" || doc.Get("audio_setting.sample_rate").Int() != 24000 || doc.Get("voice_setting.voice_id").String() != "female-shaonv" {
		t.Fatalf("task_start = %s", frames[0].Data)
	}
	c := New(nil)
	frames, err = c.EncodeSessionInit(canonical.RealtimeSessionConfig{Voice: "v", OutputAudioFormat: canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ULaw, SampleRate: 8000}})
	if err != nil || gjson.GetBytes(frames[0].Data, "audio_setting.format").String() != "pcmu_raw" {
		t.Fatalf("pcmu: %s err=%v", frames[0].Data, err)
	}
	if _, out := c.DefaultAudioFormats(); out.Encoding != canonical.RealtimeAudioG711ULaw || out.SampleRate != 8000 {
		t.Fatalf("output format = %+v", out)
	}
	if _, err := New(nil).EncodeSessionInit(canonical.RealtimeSessionConfig{Voice: "v", OutputAudioFormat: canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 48000}}); err == nil {
		t.Fatal("pcm at 48 kHz has no audio_setting")
	}
	if _, err := New(nil).EncodeSessionInit(canonical.RealtimeSessionConfig{}); err == nil {
		t.Fatal("a task without a voice was accepted")
	}
}

func TestGreeting(t *testing.T) {
	c := New(nil)
	greeting := c.Greeting()
	if len(greeting) != 1 || !c.IsGreeting(greeting[0].Type, greeting[0].Data) || gjson.GetBytes(greeting[0].Data, "base_resp.status_code").Int() != 0 {
		t.Fatalf("greeting = %s", greeting[0].Data)
	}
	if c.IsGreeting(websocket.MessageText, []byte(`{"event":"task_started"}`)) {
		t.Fatal("task_started is not a greeting")
	}
}

func TestReadinessAndErrors(t *testing.T) {
	c := New(nil)
	if !c.IsReady(websocket.MessageText, []byte(`{"event":"task_started","base_resp":{"status_code":0}}`)) {
		t.Fatal("task_started is ready")
	}
	if c.IsReady(websocket.MessageText, []byte(`{"event":"task_started","base_resp":{"status_code":2202,"status_msg":"illegal event"}}`)) {
		t.Fatal("a failed task_started is ready")
	}
	for frame, want := range map[string][2]bool{
		`{"event":"task_failed","base_resp":{"status_code":1004,"status_msg":"auth"}}`:          {true, true},
		`{"event":"connected_success","base_resp":{"status_code":1004,"status_msg":"auth"}}`:    {true, true},
		`{"event":"task_continued","base_resp":{"status_code":2203,"status_msg":"empty text"}}`: {true, false},
		`{"event":"task_continued","data":{"audio":"00"},"base_resp":{"status_code":0}}`:        {false, false},
	} {
		isErr, fatal := c.IsError(websocket.MessageText, []byte(frame))
		if isErr != want[0] || fatal != want[1] {
			t.Fatalf("%s: isError=%v fatal=%v, want %v", frame, isErr, fatal, want)
		}
	}
}

func TestUsageSumsSegments(t *testing.T) {
	rule := catalog.MustEndpoint(endpointKey).Usage
	observer := New(rule).NewUsageObserver()
	frames := []string{
		`{"event":"task_continued","data":{"audio":"00"},"is_final":false,"base_resp":{"status_code":0}}`,
		`{"data":{"audio":""},"extra_info":{"usage_characters":158,"audio_length":9914},"is_final":true,"base_resp":{"status_code":0}}`,
		`{"event":"task_continued","data":{"audio":"01"},"is_final":false,"base_resp":{"status_code":0}}`,
		`{"event":"task_continued","data":{"audio":""},"extra_info":{"usage_characters":12,"audio_length":800},"is_final":true,"base_resp":{"status_code":0}}`,
	}
	for _, f := range frames {
		if _, _, err := observer.Observe(websocket.MessageText, []byte(f)); err != nil {
			t.Fatal(err)
		}
	}
	if total := observer.Total(); total.SpeechInputChars != 170 || total.AudioOutputMillis != 10714 || !observer.Reported() {
		t.Fatalf("total = %+v reported=%v", total, observer.Reported())
	}
	gw, err := realtime.GatewayUsage(rule, realtime.GatewayMeasures{SpeechInputChars: 33, SessionMillis: 900})
	if err != nil || gw.SpeechInputChars != 33 || gw.SessionDurationMillis != 900 {
		t.Fatalf("gateway usage = %+v err=%v", gw, err)
	}
	merged := realtime.MergeGatewayUsage(observer.Total(), gw)
	if merged.SpeechInputChars != 170 || merged.SessionDurationMillis != 900 {
		t.Fatalf("merged = %+v", merged)
	}
}
