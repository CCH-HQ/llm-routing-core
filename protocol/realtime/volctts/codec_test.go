package volctts

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime"
	"github.com/CCH-HQ/llm-routing-core/protocol/volcspeech"
)

const endpointKey = "volcspeech.realtime.session.connect~tts"

func event(t *testing.T, typ volcspeech.MessageType, e volcspeech.Event, id string, payload string) []byte {
	t.Helper()
	m := volcspeech.Message{Type: typ, Flags: volcspeech.FlagEvent, Serialization: volcspeech.SerializationJSON, Event: e, Payload: []byte(payload)}
	if e == volcspeech.EventConnectionStarted || e == volcspeech.EventConnectionFailed || e == volcspeech.EventConnectionFinished {
		m.ConnectID = id
	} else {
		m.SessionID = id
	}
	data, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func parse(t *testing.T, data []byte) *volcspeech.Message {
	t.Helper()
	m, err := volcspeech.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

const startSession = `{"user":{"uid":"12345"},"event":100,"namespace":"BidirectionalTTS","req_params":{"speaker":"zh_female_shuangkuaisisi_moon_bigtts","audio_params":{"format":"mp3","sample_rate":24000}}}`

func TestHandshakeAndClientSession(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/v3/tts/bidirection", nil)
	r.Header.Set(volcspeech.HeaderResourceID, "seed-tts-2.0")
	c := New(nil)
	var _ realtime.DeferredConfig = c
	if cfg, needFirst, err := c.ParseHandshake(r, nil); err != nil || !needFirst || cfg.Model != "seed-tts-2.0" {
		t.Fatalf("cfg=%+v needFirst=%v err=%v", cfg, needFirst, err)
	}
	if _, needFirst, err := c.ParseHandshake(r, event(t, volcspeech.FullClientRequest, volcspeech.EventStartConnection, "", `{}`)); err != nil || needFirst {
		t.Fatalf("StartConnection: needFirst=%v err=%v", needFirst, err)
	}
	if _, _, err := New(nil).ParseHandshake(r, event(t, volcspeech.FullClientRequest, volcspeech.EventStartSession, "s1", startSession)); err == nil {
		t.Fatal("a first StartSession was accepted")
	}
	events, err := c.DecodeClient(websocket.MessageBinary, event(t, volcspeech.FullClientRequest, volcspeech.EventStartSession, "nxckjoejnkegf", startSession))
	if err != nil || len(events) != 1 || events[0].Type != canonical.RealtimeClientSessionUpdate {
		t.Fatalf("events = %+v err=%v", events, err)
	}
	cfg := events[0].Config
	if cfg.Model != "seed-tts-2.0" || cfg.Voice != "zh_female_shuangkuaisisi_moon_bigtts" || cfg.OutputAudioFormat != (canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioMP3, SampleRate: 24000, Channels: 1}) {
		t.Fatalf("cfg = %+v", cfg)
	}
	text := event(t, volcspeech.FullClientRequest, volcspeech.EventTaskRequest, "nxckjoejnkegf", `{"event":200,"namespace":"BidirectionalTTS","req_params":{"text":"明朝开国皇帝朱元璋"}}`)
	events, err = c.DecodeClient(websocket.MessageBinary, text)
	if err != nil || events[0].Type != canonical.RealtimeClientConversationItemCreate || events[0].Item.Text != "明朝开国皇帝朱元璋" {
		t.Fatalf("TaskRequest events = %+v err=%v", events, err)
	}
	for e, want := range map[volcspeech.Event]canonical.RealtimeClientEventType{
		volcspeech.EventFinishSession: canonical.RealtimeClientActivityEnd, volcspeech.EventCancelSession: canonical.RealtimeClientResponseCancel, volcspeech.EventFinishConnection: canonical.RealtimeClientSessionClose,
	} {
		events, err := c.DecodeClient(websocket.MessageBinary, event(t, volcspeech.FullClientRequest, e, "nxckjoejnkegf", `{}`))
		if err != nil || events[0].Type != want {
			t.Fatalf("event %d: %+v err=%v", e, events, err)
		}
	}
}

func TestDrivenSession(t *testing.T) {
	c := New(catalog.MustEndpoint(endpointKey).Usage)
	init, err := c.EncodeSessionInit(canonical.RealtimeSessionConfig{Model: "seed-tts-2.0", Voice: "zh_female_vv_uranus_bigtts", SessionKind: canonical.RealtimeSessionTTS,
		Extras: canonical.Extras{ExtraReqParams: []byte(`{"additions":"{\"disable_markdown_filter\":true}","text":"dropped"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	if m := parse(t, init[0].Data); m.Event != volcspeech.EventStartConnection || string(m.Payload) != `{}` {
		t.Fatalf("init = %+v", m)
	}
	connected := event(t, volcspeech.FullServerResponse, volcspeech.EventConnectionStarted, "bxnweiu", `{}`)
	if c.IsReady(websocket.MessageBinary, connected) {
		t.Fatal("ConnectionStarted is not ready when the gateway drives the session")
	}
	frames, err := c.RespondBeforeReady(websocket.MessageBinary, connected)
	if err != nil || len(frames) != 1 {
		t.Fatalf("respond = %v err=%v", frames, err)
	}
	start := parse(t, frames[0].Data)
	doc := gjson.ParseBytes(start.Payload)
	if start.Event != volcspeech.EventStartSession || start.SessionID == "" || doc.Get("namespace").String() != "BidirectionalTTS" ||
		doc.Get("req_params.speaker").String() != "zh_female_vv_uranus_bigtts" || doc.Get("req_params.audio_params.format").String() != "pcm" ||
		doc.Get("req_params.audio_params.sample_rate").Int() != 24000 || doc.Get("req_params.text").Exists() || doc.Get("req_params.additions").String() == "" {
		t.Fatalf("StartSession = %s", start.Payload)
	}
	if again, _ := c.RespondBeforeReady(websocket.MessageBinary, connected); again != nil {
		t.Fatal("StartSession was sent twice")
	}
	started := event(t, volcspeech.FullServerResponse, volcspeech.EventSessionStarted, start.SessionID, `{}`)
	if !c.IsReady(websocket.MessageBinary, started) {
		t.Fatal("SessionStarted is ready")
	}
	frames, err = c.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientConversationItemCreate, TurnComplete: true, Item: &canonical.RealtimeItem{Role: canonical.RealtimeRoleUser, Text: "你好"}})
	if err != nil || len(frames) != 2 {
		t.Fatalf("frames = %v err=%v", frames, err)
	}
	task, finish := parse(t, frames[0].Data), parse(t, frames[1].Data)
	if task.Event != volcspeech.EventTaskRequest || gjson.GetBytes(task.Payload, "req_params.text").String() != "你好" || task.SessionID != start.SessionID || finish.Event != volcspeech.EventFinishSession {
		t.Fatalf("task = %+v finish = %+v", task, finish)
	}
	audio, err := (&volcspeech.Message{Type: volcspeech.AudioOnlyResponse, Flags: volcspeech.FlagEvent, Event: volcspeech.EventTTSResponse, SessionID: start.SessionID, Payload: []byte{1, 2, 3, 4}}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	events, err := c.DecodeServer(websocket.MessageBinary, audio)
	if err != nil || events[0].Type != canonical.RealtimeServerAudioDelta || events[0].AudioFormat.Encoding != canonical.RealtimeAudioPCM16 || len(events[0].Audio) != 4 {
		t.Fatalf("audio events = %+v err=%v", events, err)
	}
	finished := event(t, volcspeech.FullServerResponse, volcspeech.EventSessionFinished, start.SessionID, `{"status_code":20000000,"message":"ok","usage":{"text_words":4}}`)
	events, err = c.DecodeServer(websocket.MessageBinary, finished)
	if err != nil || len(events) != 2 || events[0].Type != canonical.RealtimeServerResponseDone || events[0].Usage.SpeechInputChars != 4 || events[1].Type != canonical.RealtimeServerSessionClosed {
		t.Fatalf("finished events = %+v err=%v", events, err)
	}
}

func TestPassthroughReadiness(t *testing.T) {
	c := New(nil)
	if !c.IsReady(websocket.MessageBinary, event(t, volcspeech.FullServerResponse, volcspeech.EventConnectionStarted, "bxnweiu", `{}`)) {
		t.Fatal("ConnectionStarted is ready on passthrough")
	}
	events, err := c.DecodeServer(websocket.MessageBinary, event(t, volcspeech.FullServerResponse, volcspeech.EventSessionFinished, "s", `{"status_code":20000000,"message":"ok"}`))
	if err != nil || len(events) != 1 || events[0].Type != canonical.RealtimeServerResponseDone || events[0].HasUsage {
		t.Fatalf("events = %+v err=%v", events, err)
	}
	if frames, err := c.RespondBeforeReady(websocket.MessageBinary, event(t, volcspeech.FullServerResponse, volcspeech.EventConnectionStarted, "x", `{}`)); err != nil || frames != nil {
		t.Fatalf("passthrough responded: %v %v", frames, err)
	}
}

func TestErrors(t *testing.T) {
	c := New(nil)
	for _, frame := range [][]byte{
		event(t, volcspeech.FullServerResponse, volcspeech.EventConnectionFailed, "bxnweiu", `{"status_code":45000000,"message":"unauthorized"}`),
		event(t, volcspeech.FullServerResponse, volcspeech.EventSessionFailed, "s", `{"status_code":55000001,"message":"session error"}`),
	} {
		if isErr, fatal := c.IsError(websocket.MessageBinary, frame); !isErr || !fatal {
			t.Fatalf("%x is not a fatal error", frame)
		}
		events, err := c.DecodeServer(websocket.MessageBinary, frame)
		if err != nil || events[0].Type != canonical.RealtimeServerError || events[0].ErrorMessage == "" || events[0].ErrorCode == "" {
			t.Fatalf("events = %+v err=%v", events, err)
		}
	}
	errFrame, err := (&volcspeech.Message{Type: volcspeech.ErrorResponse, Serialization: volcspeech.SerializationJSON, ErrorCode: 45000001, Payload: []byte(`{"error":"bad"}`)}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if isErr, fatal := c.IsError(websocket.MessageBinary, errFrame); !isErr || !fatal {
		t.Fatal("error frame is fatal")
	}
}

func TestEncodeServer(t *testing.T) {
	c := New(nil)
	encode := func(ev canonical.RealtimeServerEvent) *volcspeech.Message {
		frames, err := c.EncodeServer(ev)
		if err != nil {
			t.Fatal(err)
		}
		return parse(t, frames[0].Data)
	}
	if m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionReady}); m.Event != volcspeech.EventConnectionStarted || m.ConnectID == "" {
		t.Fatalf("ready = %+v", m)
	}
	if _, err := c.DecodeClient(websocket.MessageBinary, event(t, volcspeech.FullClientRequest, volcspeech.EventStartSession, "client-session", startSession)); err != nil {
		t.Fatal(err)
	}
	if m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionUpdated}); m.Event != volcspeech.EventSessionStarted || m.SessionID != "client-session" {
		t.Fatalf("session started = %+v", m)
	}
	if m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerAudioDelta, Audio: []byte{7}}); m.Type != volcspeech.AudioOnlyResponse || m.Event != volcspeech.EventTTSResponse || m.Payload[0] != 7 {
		t.Fatalf("audio = %+v", m)
	}
	if m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerError, ErrorCode: "1004", ErrorMessage: "upstream failed"}); m.Event != volcspeech.EventSessionFailed || gjson.GetBytes(m.Payload, "status_code").Int() != 1004 {
		t.Fatalf("error = %+v", m)
	}
	m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerResponseDone, HasUsage: true, Usage: canonical.Usage{SpeechInputChars: 9}})
	if m.Event != volcspeech.EventSessionFinished || gjson.GetBytes(m.Payload, "usage.text_words").Int() != 9 {
		t.Fatalf("finished = %+v %s", m, m.Payload)
	}
	if m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionClosed}); m.Event != volcspeech.EventConnectionFinished {
		t.Fatalf("closed = %+v", m)
	}
}

func TestConfigureDialRequestsUsage(t *testing.T) {
	d := &realtime.Dial{Model: "seed-tts-2.0", PathParams: map[string]string{}, Query: url.Values{}, Header: http.Header{}}
	d.Header.Set(volcspeech.HeaderUsageReturn, "other")
	if err := New(nil).ConfigureDial(d); err != nil {
		t.Fatal(err)
	}
	if d.Header.Get(volcspeech.HeaderResourceID) != "seed-tts-2.0" || d.Header.Get(volcspeech.HeaderUsageReturn) != "other,text_words" || d.Header.Get(volcspeech.HeaderConnectID) == "" {
		t.Fatalf("headers = %v", d.Header)
	}
	star := &realtime.Dial{Header: http.Header{volcspeech.HeaderUsageReturn: {"*"}}}
	if err := New(nil).ConfigureDial(star); err != nil || star.Header.Get(volcspeech.HeaderUsageReturn) != "*" {
		t.Fatalf("star = %v", star.Header)
	}
}

func TestUsageSumsSessions(t *testing.T) {
	rule := catalog.MustEndpoint(endpointKey).Usage
	observer := New(rule).NewUsageObserver()
	for _, words := range []string{"4", "6"} {
		if _, _, err := observer.Observe(websocket.MessageBinary, event(t, volcspeech.FullServerResponse, volcspeech.EventSessionFinished, "s", `{"status_code":20000000,"message":"ok","usage":{"text_words":`+words+`}}`)); err != nil {
			t.Fatal(err)
		}
	}
	audio, err := (&volcspeech.Message{Type: volcspeech.AudioOnlyResponse, Flags: volcspeech.FlagEvent, Event: volcspeech.EventTTSResponse, SessionID: "s", Payload: []byte(`{"usage":{"text_words":99}}`)}).Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := observer.Observe(websocket.MessageBinary, audio); ok || err != nil {
		t.Fatalf("audio frame reported usage: ok=%v err=%v", ok, err)
	}
	if total := observer.Total(); total.SpeechInputChars != 10 {
		t.Fatalf("total = %+v", total)
	}
	gw, err := realtime.GatewayUsage(rule, realtime.GatewayMeasures{SpeechInputChars: 12})
	if err != nil || gw.SpeechInputChars != 12 {
		t.Fatalf("gateway = %+v err=%v", gw, err)
	}
	if got := EventName(volcspeech.EventUsageResponse); got != "UsageResponse" {
		t.Fatalf("EventName(EventUsageResponse) = %q, want UsageResponse", got)
	}
}
