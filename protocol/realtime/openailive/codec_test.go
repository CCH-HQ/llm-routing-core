package openailive

import (
	"flag"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/realtimetest"
)

var update = flag.Bool("update", false, "rewrite golden files")

func TestGoldenGPTLive(t *testing.T) {
	rule := catalog.MustEndpoint("openai.realtime.live.connect").Usage
	realtimetest.Run(t, filepath.Join("testdata", "golden", "gpt_live.json"), realtimetest.Sides{
		Client: New(nil), Upstream: New(rule), ClientPeer: New(nil), UpstreamPeer: New(nil),
	}, *update)
}

func TestParseHandshakeSessionStart(t *testing.T) {
	c := New(nil)
	r := httptest.NewRequest("GET", "/v1/live/sessions", nil)
	if _, needFirst, err := c.ParseHandshake(r, nil); err != nil || !needFirst {
		t.Fatalf("without first frame: needFirst=%v err=%v", needFirst, err)
	}
	cfg, needFirst, err := c.ParseHandshake(r, []byte(`{"type":"session.start","session":{"model":"gpt-live-1","audio":{"format":{"type":"audio/pcm","rate":16000},"output":{"voice":"marin"}}}}`))
	if err != nil || needFirst || cfg.Model != "gpt-live-1" || cfg.Voice != "marin" || cfg.InputAudioFormat.SampleRate != 16000 || cfg.OutputAudioFormat.SampleRate != 16000 {
		t.Fatalf("cfg=%+v needFirst=%v err=%v", cfg, needFirst, err)
	}
	if _, _, err := c.ParseHandshake(r, []byte(`{"type":"session.input_audio.append","audio":"AAAA"}`)); err == nil {
		t.Fatal("a first event other than session.start was accepted")
	}
}

func TestRewriteModel(t *testing.T) {
	c := New(nil)
	got, err := c.RewriteModel([]byte(`{"type":"session.start","event_id":"e1","session":{"model":"alias","instructions":"hi"}}`), "gpt-live-1")
	if err != nil {
		t.Fatal(err)
	}
	if gjson.GetBytes(got, "session.model").String() != "gpt-live-1" || gjson.GetBytes(got, "session.instructions").String() != "hi" || gjson.GetBytes(got, "event_id").String() != "e1" {
		t.Fatalf("rewritten = %s", got)
	}
	frame := `{"type":"session.update","session":{"model":"alias"}}`
	if same, err := c.RewriteModel([]byte(frame), "gpt-live-1"); err != nil || string(same) != frame {
		t.Fatalf("session.update changed: %s err=%v", same, err)
	}
}

func TestIsReadyAndIsError(t *testing.T) {
	c := New(nil)
	if !c.IsReady(websocket.MessageText, []byte(`{"type":"session.started","session":{"id":"s"}}`)) {
		t.Fatal("session.started is not ready")
	}
	for _, f := range []string{`{"type":"session.updated"}`, `{"type":"error","error":{}}`, `{"type":"session.output_audio.delta","delta":"AA=="}`} {
		if c.IsReady(websocket.MessageText, []byte(f)) {
			t.Fatalf("%s is ready", f)
		}
	}
	if c.IsReady(websocket.MessageBinary, []byte(`{"type":"session.started"}`)) {
		t.Fatal("binary frame is ready")
	}
	if isErr, fatal := c.IsError(websocket.MessageText, []byte(`{"type":"error","error":{"code":"immutable_field_update"}}`)); !isErr || fatal {
		t.Fatalf("error: isError=%v fatal=%v", isErr, fatal)
	}
	if isErr, _ := c.IsError(websocket.MessageText, []byte(`{"type":"session.closed","reason":"expired"}`)); isErr {
		t.Fatal("session.closed is an error")
	}
}

func TestUsageGPTLiveSessionDuration(t *testing.T) {
	c := New(catalog.MustEndpoint("openai.realtime.live.connect").Usage)
	o := c.NewUsageObserver()
	for _, f := range []string{
		`{"type":"session.usage.updated","usage":{"seconds":12}}`,
		`{"type":"session.closed","reason":"close_requested","usage":{"seconds":95}}`,
	} {
		if d, ok, err := o.Observe(websocket.MessageText, []byte(f)); err != nil || ok {
			t.Fatalf("%s produced %+v ok=%v err=%v", f, d, ok, err)
		}
	}
	events, err := c.DecodeServer(websocket.MessageText, []byte(`{"type":"session.usage.updated","usage":{"seconds":12.5}}`))
	if err != nil {
		t.Fatal(err)
	}
	if ev := events[0]; ev.Type != canonical.RealtimeServerUsageSnapshot || !ev.HasUsage || ev.Usage.SessionDurationMillis != 12500 {
		t.Fatalf("usage snapshot = %+v", ev)
	}
}

func TestDecodeServerPreservesSessionAudioFormat(t *testing.T) {
	r := httptest.NewRequest("GET", "/v1/live/sessions", nil)
	for _, tc := range []struct {
		name  string
		start string
		want  canonical.RealtimeAudioFormat
	}{
		{
			name:  "pcmu",
			start: `{"type":"session.start","session":{"model":"gpt-live-1","audio":{"format":{"type":"audio/pcmu"}}}}`,
			want:  canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ULaw, SampleRate: 8000, Channels: 1},
		},
		{
			name:  "pcma",
			start: `{"type":"session.start","session":{"model":"gpt-live-1","audio":{"format":{"type":"audio/pcma"}}}}`,
			want:  canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ALaw, SampleRate: 8000, Channels: 1},
		},
		{
			name:  "pcm_16k",
			start: `{"type":"session.start","session":{"model":"gpt-live-1","audio":{"format":{"type":"audio/pcm","rate":16000}}}}`,
			want:  canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 16000, Channels: 1},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New(nil)
			if _, _, err := c.ParseHandshake(r, []byte(tc.start)); err != nil {
				t.Fatal(err)
			}
			// session.update 仅带 delegation、不带 audio.format 时不应把音频格式覆盖回默认 24kHz PCM16。
			if _, err := c.DecodeClient(websocket.MessageText, []byte(`{"type":"session.update","session":{"delegation":{"mode":"auto"}}}`)); err != nil {
				t.Fatal(err)
			}
			if _, err := c.DecodeServer(websocket.MessageText, []byte(`{"type":"session.updated","session":{"delegation":{"mode":"auto"}}}`)); err != nil {
				t.Fatal(err)
			}
			evts, err := c.DecodeServer(websocket.MessageText, []byte(`{"type":"session.output_audio.delta","delta":"AAECAw=="}`))
			if err != nil || len(evts) != 1 || evts[0].AudioFormat != tc.want {
				t.Fatalf("audio delta = %+v err=%v, want format %+v", evts, err, tc.want)
			}

			up := New(nil)
			if _, err := up.EncodeSessionInit(canonical.RealtimeSessionConfig{
				Model:             "gpt-live-1",
				InputAudioFormat:  tc.want,
				OutputAudioFormat: tc.want,
			}); err != nil {
				t.Fatal(err)
			}
			upEvts, err := up.DecodeServer(websocket.MessageText, []byte(`{"type":"session.output_audio.delta","delta":"AAECAw=="}`))
			if err != nil || len(upEvts) != 1 || upEvts[0].AudioFormat != tc.want {
				t.Fatalf("upstream audio delta = %+v err=%v, want format %+v", upEvts, err, tc.want)
			}
		})
	}
}
