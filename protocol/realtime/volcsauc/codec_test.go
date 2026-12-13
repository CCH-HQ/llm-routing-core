package volcsauc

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

const endpointKey = "volcspeech.realtime.session.connect~sauc"

const requestPayload = `{"user":{"uid":"388808088185088"},"audio":{"format":"wav","rate":16000,"bits":16,"channel":1,"language":"zh-CN"},"request":{"model_name":"bigmodel","enable_itn":false,"enable_ddc":false,"enable_punc":false}}`

func binaryFrame(t *testing.T, m volcspeech.Message) []byte {
	t.Helper()
	data, err := m.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func fullClientRequest(t *testing.T) []byte {
	return binaryFrame(t, volcspeech.Message{Type: volcspeech.FullClientRequest, Flags: volcspeech.FlagSequence, Serialization: volcspeech.SerializationJSON, Compression: volcspeech.CompressionGzip, Sequence: 1, Payload: []byte(requestPayload)})
}

func serverResponse(t *testing.T, seq int32, last bool, payload string) []byte {
	m := volcspeech.Message{Type: volcspeech.FullServerResponse, Flags: volcspeech.FlagSequence, Serialization: volcspeech.SerializationJSON, Compression: volcspeech.CompressionGzip, Sequence: seq, Payload: []byte(payload)}
	if last {
		m.Flags, m.Sequence = volcspeech.FlagLastSequence, -seq
	}
	return binaryFrame(t, m)
}

func handshake(model string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/api/v3/sauc/bigmodel", nil)
	r.Header.Set(volcspeech.HeaderResourceID, model)
	return r
}

func TestParseHandshake(t *testing.T) {
	c := New(nil, "sauc")
	if cfg, needFirst, err := c.ParseHandshake(handshake("volc.bigasr.sauc.duration"), nil); err != nil || !needFirst || cfg.Model != "volc.bigasr.sauc.duration" {
		t.Fatalf("cfg=%+v needFirst=%v err=%v", cfg, needFirst, err)
	}
	cfg, needFirst, err := c.ParseHandshake(handshake("volc.bigasr.sauc.duration"), fullClientRequest(t))
	if err != nil || needFirst || cfg.Model != "volc.bigasr.sauc.duration" || cfg.SessionKind != canonical.RealtimeSessionTranscription ||
		cfg.InputAudioFormat != (canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 16000, Channels: 1}) ||
		cfg.InputTranscription == nil || cfg.InputTranscription.Language != "zh-CN" || gjson.GetBytes(cfg.Extras[ExtraRequest], "model_name").String() != "bigmodel" {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
	audio := binaryFrame(t, volcspeech.Message{Type: volcspeech.AudioOnlyRequest, Flags: volcspeech.FlagSequence, Compression: volcspeech.CompressionGzip, Sequence: 2, Payload: []byte{1, 2}})
	if _, _, err := New(nil, "sauc").ParseHandshake(handshake("m"), audio); err == nil {
		t.Fatal("a first audio-only request was accepted")
	}
	if same, err := c.RewriteModel(fullClientRequest(t), "other"); err != nil || len(same) == 0 {
		t.Fatalf("RewriteModel: %v", err)
	}
}

func TestConfigureDial(t *testing.T) {
	d := &realtime.Dial{Model: "volc.seedasr.sauc.duration", PathParams: map[string]string{}, Query: url.Values{}, Header: http.Header{}}
	if err := New(nil, "sauc").ConfigureDial(d); err != nil {
		t.Fatal(err)
	}
	first := d.Header.Get(volcspeech.HeaderConnectID)
	if d.Header.Get(volcspeech.HeaderResourceID) != "volc.seedasr.sauc.duration" || first == "" || d.Header.Get(volcspeech.HeaderRequestID) == "" {
		t.Fatalf("headers = %v", d.Header)
	}
	if err := New(nil, "sauc").ConfigureDial(d); err != nil || d.Header.Get(volcspeech.HeaderConnectID) == first {
		t.Fatalf("the connect ID was reused: %v", err)
	}
}

func TestEncodeClientSequencesAudio(t *testing.T) {
	c := New(nil, VariantNoStream)
	init, err := c.EncodeSessionInit(canonical.RealtimeSessionConfig{InputTranscription: &canonical.RealtimeTranscription{Language: "en-US"},
		Extras: canonical.Extras{ExtraRequest: []byte(`{"enable_ddc":true,"model_name":"ignored"}`)}})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := volcspeech.Parse(init[0].Data)
	if err != nil || msg.Type != volcspeech.FullClientRequest || msg.Sequence != 1 || msg.Compression != volcspeech.CompressionGzip {
		t.Fatalf("init = %+v err=%v", msg, err)
	}
	doc := gjson.ParseBytes(msg.Payload)
	if doc.Get("audio.format").String() != "pcm" || doc.Get("audio.rate").Int() != 16000 || doc.Get("audio.language").String() != "en-US" ||
		doc.Get("request.model_name").String() != "bigmodel" || !doc.Get("request.enable_ddc").Bool() || !doc.Get("request.show_utterances").Bool() {
		t.Fatalf("payload = %s", msg.Payload)
	}
	var sent []*volcspeech.Message
	for _, audio := range [][]byte{{1}, {2}, {3}} {
		frames, err := c.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientInputAudioAppend, Audio: audio})
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range frames {
			m, err := volcspeech.Parse(f.Data)
			if err != nil {
				t.Fatal(err)
			}
			sent = append(sent, m)
		}
	}
	frames, err := c.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientActivityEnd})
	if err != nil {
		t.Fatal(err)
	}
	last, err := volcspeech.Parse(frames[0].Data)
	if err != nil {
		t.Fatal(err)
	}
	sent = append(sent, last)
	if len(sent) != 3 || sent[0].Sequence != 2 || sent[1].Sequence != 3 || sent[2].Sequence != -4 || !sent[2].Flags.IsLast() || sent[2].Payload[0] != 3 || sent[0].Flags.IsLast() {
		t.Fatalf("audio frames = %+v", sent)
	}
	if _, err := c.EncodeClient(canonical.RealtimeClientEvent{Type: canonical.RealtimeClientInputAudioAppend, Audio: []byte{4}}); err == nil {
		t.Fatal("audio after the last packet was accepted")
	}
	if frames, _ := New(nil, "sauc").EncodeSessionInit(canonical.RealtimeSessionConfig{InputTranscription: &canonical.RealtimeTranscription{Language: "en-US"}}); gjson.GetBytes(mustPayload(t, frames[0].Data), "audio.language").Exists() {
		t.Fatal("bigmodel does not take audio.language")
	}
	if _, err := New(nil, "sauc").EncodeSessionInit(canonical.RealtimeSessionConfig{InputAudioFormat: canonical.RealtimeAudioFormat{Encoding: canonical.RealtimeAudioPCM16, SampleRate: 24000}}); err == nil {
		t.Fatal("24 kHz input was accepted")
	}
}

func mustPayload(t *testing.T, data []byte) []byte {
	t.Helper()
	m, err := volcspeech.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return m.Payload
}

func TestDecodeClient(t *testing.T) {
	c := New(nil, "sauc")
	if _, _, err := c.ParseHandshake(handshake("volc.bigasr.sauc.duration"), nil); err != nil {
		t.Fatal(err)
	}
	events, err := c.DecodeClient(websocket.MessageBinary, fullClientRequest(t))
	if err != nil || events[0].Type != canonical.RealtimeClientSessionUpdate || events[0].Config.Model != "volc.bigasr.sauc.duration" {
		t.Fatalf("events = %+v err=%v", events, err)
	}
	last := binaryFrame(t, volcspeech.Message{Type: volcspeech.AudioOnlyRequest, Flags: volcspeech.FlagLastSequence, Compression: volcspeech.CompressionGzip, Sequence: -3, Payload: []byte{9, 9}})
	events, err = c.DecodeClient(websocket.MessageBinary, last)
	if err != nil || len(events) != 2 || events[0].Type != canonical.RealtimeClientInputAudioAppend || events[1].Type != canonical.RealtimeClientActivityEnd {
		t.Fatalf("last packet events = %+v err=%v", events, err)
	}
}

func TestDecodeServerUtterances(t *testing.T) {
	c := New(nil, "sauc")
	ready := serverResponse(t, 1, false, `{"audio_info":{"duration":0},"result":{"text":""}}`)
	if !c.IsReady(websocket.MessageBinary, ready) {
		t.Fatal("the first full server response is ready")
	}
	events, err := c.DecodeServer(websocket.MessageBinary, ready)
	if err != nil || events[0].Type != canonical.RealtimeServerSessionReady {
		t.Fatalf("ready events = %+v err=%v", events, err)
	}
	partial := serverResponse(t, 2, false, `{"audio_info":{"duration":1200},"result":{"text":"这是字节","utterances":[{"definite":false,"start_time":0,"end_time":1200,"text":"这是字节"}]}}`)
	events, err = c.DecodeServer(websocket.MessageBinary, partial)
	if err != nil || len(events) != 1 || events[0].Type != canonical.RealtimeServerInputTranscriptDelta || events[0].Delta != "这是字节" {
		t.Fatalf("partial events = %+v err=%v", events, err)
	}

	final := serverResponse(t, 3, true, `{"audio_info":{"duration":3696},"result":{"text":"这是字节跳动， 今日头条母公司。","utterances":[{"definite":true,"end_time":1705,"start_time":0,"text":"这是字节跳动，"},{"definite":true,"end_time":3696,"start_time":2110,"text":"今日头条母公司。"}]}}`)
	events, err = c.DecodeServer(websocket.MessageBinary, final)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].Type != canonical.RealtimeServerInputTranscriptDone || events[0].Text != "这是字节跳动，" || events[0].Usage.AudioInputMillis != 3696 ||
		events[1].Text != "今日头条母公司。" || events[1].HasUsage || events[2].Type != canonical.RealtimeServerSessionClosed {
		t.Fatalf("final events = %+v", events)
	}
	failure := binaryFrame(t, volcspeech.Message{Type: volcspeech.ErrorResponse, Serialization: volcspeech.SerializationJSON, ErrorCode: 45000151, Payload: []byte(`{"error":"audio format invalid"}`)})
	if isErr, fatal := c.IsError(websocket.MessageBinary, failure); !isErr || !fatal {
		t.Fatal("error frame is fatal")
	}
	events, err = c.DecodeServer(websocket.MessageBinary, failure)
	if err != nil || events[0].Type != canonical.RealtimeServerError || events[0].ErrorCode != "45000151" || events[0].ErrorMessage != "audio format invalid" {
		t.Fatalf("error events = %+v err=%v", events, err)
	}
}

func TestDecodeServerTextOnly(t *testing.T) {
	c := New(nil, "sauc")
	for _, step := range []struct{ text, delta string }{{"今天", "今天"}, {"今天天气", "天气"}} {
		events, err := c.DecodeServer(websocket.MessageBinary, serverResponse(t, 2, false, `{"result":{"text":"`+step.text+`"}}`))
		if err != nil {
			t.Fatal(err)
		}
		got := events[len(events)-1]
		if got.Type != canonical.RealtimeServerInputTranscriptDelta || got.Text != step.text || got.Delta != step.delta {
			t.Fatalf("events = %+v", events)
		}
	}
	events, err := c.DecodeServer(websocket.MessageBinary, serverResponse(t, 3, true, `{"result":{"text":"今天天气好"}}`))
	if err != nil || len(events) != 3 || events[1].Type != canonical.RealtimeServerInputTranscriptDone || events[1].Text != "今天天气好" || events[2].Type != canonical.RealtimeServerSessionClosed {
		t.Fatalf("last events = %+v err=%v", events, err)
	}
}

func TestEncodeServer(t *testing.T) {
	c := New(nil, "sauc")
	encode := func(ev canonical.RealtimeServerEvent) *volcspeech.Message {
		frames, err := c.EncodeServer(ev)
		if err != nil {
			t.Fatal(err)
		}
		m, err := volcspeech.Parse(frames[0].Data)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionReady}); m.Type != volcspeech.FullServerResponse || m.Sequence != 1 {
		t.Fatalf("ready = %+v", m)
	}
	encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerInputTranscriptDone, Text: "第一句。", HasUsage: true, Usage: canonical.Usage{AudioInputMillis: 1500}})
	m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerInputTranscriptDelta, Delta: "第二"})
	doc := gjson.ParseBytes(m.Payload)
	if doc.Get("result.text").String() != "第一句。第二" || doc.Get("audio_info.duration").Int() != 1500 || doc.Get("result.utterances.0.definite").Bool() != true || doc.Get("result.utterances.1.definite").Bool() {
		t.Fatalf("response = %s", m.Payload)
	}
	if m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerSessionClosed}); !m.Flags.IsLast() || m.Sequence != -4 {
		t.Fatalf("last = %+v", m)
	}
	if m := encode(canonical.RealtimeServerEvent{Type: canonical.RealtimeServerError, ErrorCode: "x", ErrorMessage: "boom"}); m.Type != volcspeech.ErrorResponse || m.ErrorCode != 55000000 {
		t.Fatalf("error = %+v", m)
	}
}

func TestUsageIsCumulativeDuration(t *testing.T) {
	observer := New(catalog.MustEndpoint(endpointKey).Usage, "sauc").NewUsageObserver()
	for i, d := range []string{"0", "1200", "3696"} {
		if _, _, err := observer.Observe(websocket.MessageBinary, serverResponse(t, int32(i+1), i == 2, `{"audio_info":{"duration":`+d+`},"result":{"text":"x"}}`)); err != nil {
			t.Fatal(err)
		}
	}
	if total := observer.Total(); total.AudioInputMillis != 3696 || !observer.Reported() {
		t.Fatalf("total = %+v", total)
	}
	gw, err := realtime.GatewayUsage(catalog.MustEndpoint(endpointKey).Usage, realtime.GatewayMeasures{AudioInputMillis: 4000, SessionMillis: 5000})
	if err != nil || realtime.MergeGatewayUsage(observer.Total(), gw).AudioInputMillis != 3696 || gw.SessionDurationMillis != 5000 {
		t.Fatalf("gateway = %+v err=%v", gw, err)
	}
}

func TestDecodeUtterancesMissingTimestampsAndTrailingSilenceDuration(t *testing.T) {
	// 1. 全量模式下 start_time/end_time 缺失或均为 0 时不因 "0-0"/"-" 碰撞丢弃后续确定句子,且句尾静音时长补齐到 SessionClosed。
	c := New(nil, "sauc")
	ev1, err := c.DecodeServer(websocket.MessageBinary, serverResponse(t, 2, false, `{"audio_info":{"duration":800},"result":{"utterances":[{"definite":true,"start_time":0,"end_time":0,"text":"第一句。"}]}}`))
	if err != nil || len(ev1) != 2 || ev1[0].Type != canonical.RealtimeServerSessionReady || ev1[1].Type != canonical.RealtimeServerInputTranscriptDone || ev1[1].Text != "第一句。" || ev1[1].Usage.AudioInputMillis != 800 {
		t.Fatalf("frame 1 = %+v err=%v", ev1, err)
	}
	ev2, err := c.DecodeServer(websocket.MessageBinary, serverResponse(t, 3, false, `{"audio_info":{"duration":1700},"result":{"utterances":[{"definite":true,"start_time":0,"end_time":0,"text":"第一句。"},{"definite":true,"text":"第二句。"}]}}`))
	if err != nil || len(ev2) != 1 || ev2[0].Type != canonical.RealtimeServerInputTranscriptDone || ev2[0].Text != "第二句。" || ev2[0].Usage.AudioInputMillis != 900 {
		t.Fatalf("frame 2 = %+v err=%v", ev2, err)
	}
	ev3, err := c.DecodeServer(websocket.MessageBinary, serverResponse(t, 4, true, `{"audio_info":{"duration":2500},"result":{"utterances":[{"definite":true,"start_time":0,"end_time":0,"text":"第一句。"},{"definite":true,"text":"第二句。"}]}}`))
	if err != nil || len(ev3) != 1 || ev3[0].Type != canonical.RealtimeServerSessionClosed || !ev3[0].HasUsage || ev3[0].Usage.AudioInputMillis != 800 {
		t.Fatalf("frame 3 trailing silence = %+v err=%v", ev3, err)
	}

	// 2. 客户端侧 EncodeServer 在 SessionClosed 上累加尾部静音毫秒数。
	enc := New(nil, "sauc")
	for _, step := range [][]canonical.RealtimeServerEvent{ev1, ev2, ev3} {
		for _, ev := range step {
			frames, encErr := enc.EncodeServer(ev)
			if encErr != nil {
				t.Fatal(encErr)
			}
			if ev.Type == canonical.RealtimeServerSessionClosed {
				m, parseErr := volcspeech.Parse(frames[0].Data)
				if parseErr != nil {
					t.Fatal(parseErr)
				}
				if got := gjson.GetBytes(m.Payload, "audio_info.duration").Int(); got != 2500 {
					t.Fatalf("encoded final duration = %d, want 2500", got)
				}
			}
		}
	}
}
