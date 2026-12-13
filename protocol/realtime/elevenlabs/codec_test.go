package elevenlabs

import (
	"flag"
	"net/http"
	"net/http/httptest"
	"net/url"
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

const endpointKey = "elevenlabs.realtime.session.connect~stream_input"

const handshake = "/v1/text-to-speech/21m00Tcm4TlvDq8ikWAM/stream-input?model_id=eleven_flash_v2_5&output_format=mp3_44100_128"

func opened(t *testing.T, codec *Codec) *Codec {
	t.Helper()
	if _, _, err := codec.ParseHandshake(httptest.NewRequest(http.MethodGet, handshake, nil), nil); err != nil {
		t.Fatal(err)
	}
	return codec
}

func TestGoldenStreamInput(t *testing.T) {
	rule := catalog.MustEndpoint(endpointKey).Usage
	realtimetest.Run(t, filepath.Join("testdata", "golden", "stream_input.json"), realtimetest.Sides{
		Client: opened(t, New(nil)), Upstream: opened(t, New(rule)), ClientPeer: opened(t, New(nil)), UpstreamPeer: opened(t, New(nil)),
	}, *update)
}

func TestParseHandshake(t *testing.T) {
	c := New(nil)
	cfg, needFirst, err := c.ParseHandshake(httptest.NewRequest(http.MethodGet, handshake, nil), nil)
	if err != nil || !needFirst || cfg.Voice != "21m00Tcm4TlvDq8ikWAM" || cfg.Model != "eleven_flash_v2_5" ||
		cfg.OutputAudioFormat != (canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioMP3, SampleRate: 44100, Channels: 1}) || cfg.SessionKind != canonical.RealtimeSessionTTS {
		t.Fatalf("cfg=%+v needFirst=%v err=%v", cfg, needFirst, err)
	}
	cfg, needFirst, err = New(nil).ParseHandshake(httptest.NewRequest(http.MethodGet, "/v1/text-to-speech/v1/stream-input", nil), []byte(`{"text":" ","voice_settings":{"speed":1.1}}`))
	if err != nil || needFirst || cfg.Model != DefaultModel || cfg.OutputAudioFormat.Encoding != canonical.RealtimeAudioMP3 || string(cfg.Extras[ExtraVoiceSettings]) != `{"speed":1.1}` {
		t.Fatalf("default cfg=%+v needFirst=%v err=%v", cfg, needFirst, err)
	}
	if _, _, err := New(nil).ParseHandshake(httptest.NewRequest(http.MethodGet, "/v1/text-to-speech/v1/stream-input?output_format=aac_44100", nil), nil); err == nil {
		t.Fatal("an unknown output_format was accepted")
	}
	if _, _, err := New(nil).ParseHandshake(httptest.NewRequest(http.MethodGet, "/v1/text-to-speech/v1/stream-input", nil), []byte(`[1]`)); err == nil {
		t.Fatal("a first message without text was accepted")
	}
}

func TestRewriteModelDropsClientCredential(t *testing.T) {
	c := New(nil)
	got, err := c.RewriteModel([]byte(`{"text":" ","xi-api-key":"sk-gw","voice_settings":{"stability":0.5}}`), "eleven_multilingual_v2")
	if err != nil || gjson.GetBytes(got, `xi-api-key`).Exists() || gjson.GetBytes(got, "voice_settings.stability").Float() != 0.5 || gjson.GetBytes(got, "text").String() != " " {
		t.Fatalf("rewritten = %s err=%v", got, err)
	}
	frame := []byte(`{"text":"hello "}`)
	if same, err := c.RewriteModel(frame, "x"); err != nil || string(same) != string(frame) {
		t.Fatalf("frame without credentials changed: %s", same)
	}
}

func TestClientCredentialFromInitMessage(t *testing.T) {
	c := New(nil)
	for _, tc := range []struct{ frame, want string }{
		{`{"text":" ","xi-api-key":"cch_key_1","voice_settings":{"stability":0.5}}`, "cch_key_1"},
		{`{"text":" ","xi_api_key":"cch_key_2"}`, "cch_key_2"},
		{`{"text":" ","authorization":"Bearer cch_key_3"}`, "cch_key_3"},
		{`{"text":" ","authorization":"cch_key_4"}`, "cch_key_4"},
	} {
		got, cleaned, err := c.ClientCredential(websocket.MessageText, []byte(tc.frame))
		if err != nil || got != tc.want {
			t.Fatalf("%s: credential %q err=%v, want %q", tc.frame, got, err, tc.want)
		}
		for _, field := range []string{"xi-api-key", "xi_api_key", "authorization"} {
			if gjson.GetBytes(cleaned, field).Exists() {
				t.Fatalf("%s: cleaned message %s still has %s", tc.frame, cleaned, field)
			}
		}
		if gjson.GetBytes(cleaned, "text").String() != " " {
			t.Fatalf("%s: cleaned message %s lost its text", tc.frame, cleaned)
		}
	}
	frame := []byte(`{"text":" "}`)
	if got, cleaned, err := c.ClientCredential(websocket.MessageText, frame); err != nil || got != "" || string(cleaned) != string(frame) {
		t.Fatalf("no credential: %q %s %v", got, cleaned, err)
	}
	if got, cleaned, err := c.ClientCredential(websocket.MessageBinary, []byte{1, 2}); err != nil || got != "" || len(cleaned) != 2 {
		t.Fatalf("binary frame: %q %v %v", got, cleaned, err)
	}
}

func TestConfigureDial(t *testing.T) {
	d := &realtime.Dial{Config: &canonical.RealtimeSessionConfig{Voice: "pNInz6obpgDQGcFmaJgB"}, PathParams: map[string]string{}, Query: url.Values{}, Header: http.Header{}}
	if err := New(nil).ConfigureDial(d); err != nil {
		t.Fatal(err)
	}
	if d.PathParams["voice_id"] != "pNInz6obpgDQGcFmaJgB" || d.Query.Get("output_format") != "pcm_24000" {
		t.Fatalf("dial = %+v", d)
	}
	d.Config.OutputAudioFormat = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioG711ULaw, SampleRate: 8000, Channels: 1}
	if err := New(nil).ConfigureDial(d); err != nil || d.Query.Get("output_format") != "ulaw_8000" {
		t.Fatalf("ulaw: %v %v", d.Query, err)
	}
	d.Config.OutputAudioFormat = canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 32000, Channels: 1}
	if err := New(nil).ConfigureDial(d); err == nil {
		t.Fatal("pcm at 32 kHz has no output_format")
	}
	if err := New(nil).ConfigureDial(&realtime.Dial{Config: &canonical.RealtimeSessionConfig{}, PathParams: map[string]string{}, Query: url.Values{}}); err == nil {
		t.Fatal("a session without a voice was accepted")
	}
	same := &realtime.Dial{PathParams: map[string]string{"voice_id": "client"}, Query: url.Values{"output_format": {"mp3_22050_32"}}}
	if err := New(nil).ConfigureDial(same); err != nil || same.PathParams["voice_id"] != "client" || same.Query.Get("output_format") != "mp3_22050_32" {
		t.Fatalf("same-format dial changed: %+v err=%v", same, err)
	}
}

func TestTextFramesAndKeepAlive(t *testing.T) {
	c := opened(t, New(nil))
	frames, err := c.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientConversationItemCreate, TurnComplete: true, Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: "你好"}})
	if err != nil || len(frames) != 2 || string(frames[0].Data) != `{"text":"你好"}` || string(frames[1].Data) != `{"text":""}` {
		t.Fatalf("frames = %v err=%v", frames, err)
	}
	if _, err := c.DecodeClient(websocket.MessageText, []byte(`{"text":" "}`)); err != nil {
		t.Fatal(err)
	}
	events, err := c.DecodeClient(websocket.MessageText, []byte(`{"text":" "}`))
	if err != nil || len(events) != 1 || events[0].Type != canonical.RealtimeClientUnknown {
		t.Fatalf("keep-alive = %+v err=%v", events, err)
	}
	if _, err := c.DecodeClient(websocket.MessageBinary, []byte{1}); err == nil {
		t.Fatal("a binary client frame was accepted")
	}
}

func TestReadinessAndErrors(t *testing.T) {
	c := New(nil)
	var _ realtime.ReadyOnOpen = c
	if c.IsReady(websocket.MessageText, []byte(`{"audio":"AAA="}`)) {
		t.Fatal("stream-input has no ready event")
	}
	if isErr, fatal := c.IsError(websocket.MessageText, []byte(`{"message":"quota exceeded","error":"quota_exceeded"}`)); !isErr || !fatal {
		t.Fatal("error message is not fatal")
	}
	for _, frame := range []string{`{"audio":"AAA=","isFinal":null}`, `{"isFinal":true,"audio":null}`} {
		if isErr, _ := c.IsError(websocket.MessageText, []byte(frame)); isErr {
			t.Fatalf("%s is an error", frame)
		}
	}
}

func TestUsageComesFromGatewayCounts(t *testing.T) {
	rule := catalog.MustEndpoint(endpointKey).Usage
	got, err := realtime.GatewayUsage(rule, realtime.GatewayMeasures{SpeechInputChars: 42, SessionMillis: 1500})
	if err != nil || got.SpeechInputChars != 42 || got.SessionDurationMillis != 1500 {
		t.Fatalf("usage = %+v err=%v", got, err)
	}
	observer := New(rule).NewUsageObserver()
	if _, ok, err := observer.Observe(websocket.MessageText, []byte(`{"audio":"AAA=","isFinal":true}`)); ok || err != nil {
		t.Fatalf("upstream frame reported usage: ok=%v err=%v", ok, err)
	}
}

func TestClientCredentialCaseInsensitiveAndFirstFrameEvents(t *testing.T) {
	c := New(nil)
	for _, tc := range []struct {
		frame string
		want  string
	}{
		{`{"text":"Hello ","Authorization":"Bearer sk-cchp-upper"}`, "sk-cchp-upper"},
		{`{"text":"Hello ","XI-API-KEY":"sk-cchp-xi-upper","authorization":"Bearer fallback"}`, "sk-cchp-xi-upper"},
		{`{"text":"Hello ","Xi_Api_Key":"sk-cchp-mixed"}`, "sk-cchp-mixed"},
	} {
		got, cleaned, err := c.ClientCredential(websocket.MessageText, []byte(tc.frame))
		if err != nil || got != tc.want {
			t.Fatalf("%s: got %q err=%v, want %q", tc.frame, got, err, tc.want)
		}
		doc := gjson.ParseBytes(cleaned)
		doc.ForEach(func(k, _ gjson.Result) bool {
			if k.String() != "text" {
				t.Fatalf("%s: unexpected remaining credential field %q in %s", tc.frame, k.String(), cleaned)
			}
			return true
		})
	}

	evts, err := c.FirstFrameEvents(websocket.MessageText, []byte(`{"text":"Synthesize immediately","flush":true}`))
	if err != nil || len(evts) != 2 ||
		evts[0].Type != canonical.RealtimeClientConversationItemCreate || evts[0].Item.Text != "Synthesize immediately" ||
		evts[1].Type != canonical.RealtimeClientResponseCreate {
		t.Fatalf("FirstFrameEvents = %+v err=%v", evts, err)
	}
	blankEvts, err := c.FirstFrameEvents(websocket.MessageText, []byte(`{"text":" "}`))
	if err != nil || len(blankEvts) != 0 {
		t.Fatalf("blank FirstFrameEvents = %+v err=%v, want empty", blankEvts, err)
	}
}
