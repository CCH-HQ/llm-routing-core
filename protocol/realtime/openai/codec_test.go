package openai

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

func mustNew(t *testing.T, dialect, endpoint string) *Codec {
	t.Helper()
	var c *Codec
	var err error
	if endpoint == "" {
		c, err = New(dialect, nil)
	} else {
		c, err = New(dialect, catalog.MustEndpoint(endpoint).Usage)
	}
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func sides(t *testing.T, dialect, endpoint string) realtimetest.Sides {
	t.Helper()
	return realtimetest.Sides{
		Client:       mustNew(t, dialect, ""),
		Upstream:     mustNew(t, dialect, endpoint),
		ClientPeer:   mustNew(t, dialect, ""),
		UpstreamPeer: mustNew(t, dialect, ""),
	}
}

func TestGoldenOpenAIGA(t *testing.T) {
	realtimetest.Run(t, filepath.Join("testdata", "golden", "openai_ga.json"), sides(t, DialectOpenAI, "openai.realtime.session.connect"), *update)
}

func TestGoldenOpenAIBetaNames(t *testing.T) {
	realtimetest.Run(t, filepath.Join("testdata", "golden", "openai_beta.json"), sides(t, DialectOpenAI, "openai.realtime.session.connect"), *update)
}

func TestGoldenXAI(t *testing.T) {
	realtimetest.Run(t, filepath.Join("testdata", "golden", "xai.json"), sides(t, DialectXAI, "xai.realtime.session.connect"), *update)
}

func TestGoldenDashScope(t *testing.T) {
	realtimetest.Run(t, filepath.Join("testdata", "golden", "dashscope.json"), sides(t, DialectDashScope, "dashscope.realtime.session.connect"), *update)
}

func TestParseHandshakeQueryModel(t *testing.T) {
	cases := []struct {
		name, dialect, url string
		model              string
		kind               canonical.RealtimeSessionKind
		inRate             int
	}{
		{name: "openai", dialect: DialectOpenAI, url: "/v1/realtime?model=gpt-realtime", model: "gpt-realtime", kind: canonical.RealtimeSessionConversation, inRate: 24000},
		{name: "openai transcription intent", dialect: DialectOpenAI, url: "/v1/realtime?model=gpt-realtime&intent=transcription", model: "gpt-realtime", kind: canonical.RealtimeSessionTranscription, inRate: 24000},
		{name: "azure deployment", dialect: DialectOpenAI, url: "/openai/v1/realtime?model=my-realtime-deployment", model: "my-realtime-deployment", kind: canonical.RealtimeSessionConversation, inRate: 24000},
		{name: "xai", dialect: DialectXAI, url: "/v1/realtime?model=grok-voice-latest", model: "grok-voice-latest", kind: canonical.RealtimeSessionConversation, inRate: 24000},

		{name: "dashscope", dialect: DialectDashScope, url: "/api-ws/v1/realtime?model=qwen3-omni-flash-realtime", model: "qwen3-omni-flash-realtime", inRate: 16000},
		{name: "sideband without model", dialect: DialectOpenAI, url: "/v1/realtime?call_id=rtc_123", kind: canonical.RealtimeSessionConversation, inRate: 24000},

		{name: "openai bare url defers session kind", dialect: DialectOpenAI, url: "/v1/realtime", kind: "", inRate: 24000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			codec := mustNew(t, c.dialect, "")
			cfg, needFirst, err := codec.ParseHandshake(httptest.NewRequest("GET", c.url, nil), nil)
			if err != nil || needFirst {
				t.Fatalf("needFirstFrame=%v err=%v", needFirst, err)
			}
			if cfg.Model != c.model || cfg.SessionKind != c.kind || cfg.InputAudioFormat.SampleRate != c.inRate {
				t.Fatalf("cfg = %+v", cfg)
			}
		})
	}

	codec := mustNew(t, DialectOpenAI, "")
	if _, _, err := codec.ParseHandshake(httptest.NewRequest("GET", "/v1/realtime", nil), nil); err != nil {
		t.Fatal(err)
	}
	events, err := codec.DecodeClient(websocket.MessageText, []byte(`{"type":"session.update","session":{"type":"transcription","audio":{"input":{"transcription":{"model":"gpt-4o-transcribe"}}}}}`))
	if err != nil || len(events) != 1 || events[0].Config == nil || events[0].Config.SessionKind != canonical.RealtimeSessionTranscription || codec.SessionKind() != canonical.RealtimeSessionTranscription {
		t.Fatalf("events = %+v codec.SessionKind() = %q err = %v", events, codec.SessionKind(), err)
	}
}

func TestRewriteModel(t *testing.T) {
	c := mustNew(t, DialectOpenAI, "")
	got, err := c.RewriteModel([]byte(`{"type":"session.update","session":{"type":"realtime","model":"alias","instructions":"hi"}}`), "gpt-realtime-2")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != `{"session":{"instructions":"hi","model":"gpt-realtime-2","type":"realtime"},"type":"session.update"}` {
		t.Fatalf("rewritten = %s", got)
	}
	for _, frame := range []string{
		`{"type":"session.update","session":{"instructions":"hi"}}`,
		`{"type":"input_audio_buffer.append","audio":"AAAA"}`,
	} {
		same, err := c.RewriteModel([]byte(frame), "gpt-realtime-2")
		if err != nil || string(same) != frame {
			t.Fatalf("frame without model changed: %s err=%v", same, err)
		}
	}
	if _, err := c.RewriteModel([]byte(`{"type":"session.update","session":{"model":"a"},"x":}`), "m"); err == nil {
		t.Fatal("malformed session.update was accepted")
	}
}

func TestIsReady(t *testing.T) {
	for _, dialect := range []string{DialectOpenAI, DialectXAI, DialectDashScope} {
		c := mustNew(t, dialect, "")
		ready := []string{
			`{"type":"session.created","event_id":"e1","session":{"id":"sess_1"}}`,
			`{"type":"transcription_session.created","session":{"id":"sess_2"}}`,
		}
		notReady := []string{
			`{"type":"session.updated","session":{}}`,
			`{"type":"conversation.created"}`,
			`{"type":"error","error":{"message":"x"}}`,
			`{"type":"response.output_audio.delta","delta":"AAAA"}`,
			`{"session":{"type":"session.created"}}`,
		}
		for _, f := range ready {
			if !c.IsReady(websocket.MessageText, []byte(f)) {
				t.Errorf("%s: %s is not ready", dialect, f)
			}
		}
		for _, f := range notReady {
			if c.IsReady(websocket.MessageText, []byte(f)) {
				t.Errorf("%s: %s is ready", dialect, f)
			}
		}
		if c.IsReady(websocket.MessageBinary, []byte(ready[0])) {
			t.Errorf("%s: binary frame is ready", dialect)
		}
	}
}

func TestIsError(t *testing.T) {
	c := mustNew(t, DialectOpenAI, "")
	isErr, fatal := c.IsError(websocket.MessageText, []byte(`{"type":"error","error":{"type":"invalid_request_error","code":"invalid_value","message":"bad"}}`))
	if !isErr || fatal {
		t.Fatalf("error event: isError=%v fatal=%v", isErr, fatal)
	}
	for _, f := range []string{
		`{"type":"conversation.item.input_audio_transcription.failed","error":{"message":"x"}}`,
		`{"type":"response.done","response":{"status":"failed"}}`,
	} {
		if isErr, _ := c.IsError(websocket.MessageText, []byte(f)); isErr {
			t.Fatalf("%s is an error event", f)
		}
	}
	if isErr, _ := c.IsError(websocket.MessageBinary, []byte(`{"type":"error"}`)); isErr {
		t.Fatal("binary frame is an error event")
	}
}

func observeAll(t *testing.T, c *Codec, frames ...string) ([]canonical.Usage, canonical.Usage) {
	t.Helper()
	o := c.NewUsageObserver()
	var deltas []canonical.Usage
	for _, f := range frames {
		d, ok, err := o.Observe(websocket.MessageText, []byte(f))
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			deltas = append(deltas, d)
		}
	}
	return deltas, o.Total()
}

func TestUsageOpenAICacheByModalityAndTranscriptionTokens(t *testing.T) {
	c := mustNew(t, DialectOpenAI, "openai.realtime.session.connect")
	deltas, total := observeAll(t, c,
		`{"type":"response.done","response":{"id":"r1","status":"completed","usage":{"total_tokens":1200,"input_tokens":1100,"output_tokens":100,"input_token_details":{"text_tokens":300,"audio_tokens":500,"image_tokens":300,"cached_tokens":640,"cached_tokens_details":{"text_tokens":128,"audio_tokens":256,"image_tokens":256}},"output_token_details":{"text_tokens":40,"audio_tokens":60}}}}`,
		`{"type":"conversation.item.input_audio_transcription.completed","item_id":"i1","transcript":"hi","usage":{"type":"tokens","total_tokens":22,"input_tokens":16,"input_token_details":{"text_tokens":0,"audio_tokens":16},"output_tokens":6}}`,
	)
	if len(deltas) != 2 {
		t.Fatalf("deltas = %+v", deltas)
	}
	first := deltas[0]
	if first.InputTokens != 1100 || first.OutputTokens != 100 || first.InputAudioTokens != 500 || first.ImageInputTokens != 300 ||
		first.CachedInputTokens != 640 || first.AudioCacheReadTokens != 256 || first.ImageCacheReadTokens != 256 || first.OutputAudioTokens != 60 {
		t.Fatalf("response.done delta = %+v", first)
	}
	if second := deltas[1]; second.InputTokens != 16 || second.OutputTokens != 6 || second.InputAudioTokens != 16 || second.AudioInputMillis != 0 {
		t.Fatalf("transcription tokens delta = %+v", second)
	}
	if total.InputTokens != 1116 || total.OutputTokens != 106 {
		t.Fatalf("total = %+v", total)
	}
}

func TestUsageOpenAIIgnoresFramesWithoutUsage(t *testing.T) {
	c := mustNew(t, DialectOpenAI, "openai.realtime.session.connect")
	deltas, _ := observeAll(t, c,
		`{"type":"response.created","response":{"id":"r1","usage":null}}`,
		`{"type":"response.output_text.delta","delta":"usage"}`,
	)
	if len(deltas) != 0 {
		t.Fatalf("deltas = %+v", deltas)
	}
}

func TestUsageDashScopeOmni(t *testing.T) {
	c := mustNew(t, DialectDashScope, "dashscope.realtime.session.connect")
	deltas, total := observeAll(t, c,
		`{"event_id":"event_CSaxRRYLvbrfexDXAEuDG","type":"response.done","response":{"id":"resp_HaVOPdbmX6vifiV5pAfJY","object":"realtime.response","status":"completed","usage":{"total_tokens":377,"input_tokens":336,"output_tokens":41,"input_tokens_details":{"text_tokens":228,"audio_tokens":108},"output_tokens_details":{"text_tokens":9,"audio_tokens":32},"plugins":{"search":{"count":1,"strategy":"agent"}}}}}`,
		`{"event_id":"event_T1EFAJp43X2DWtDRmxTtx","type":"response.done","response":{"id":"resp_TucN5QgymL5MA8vkJvFlS","status":"completed","usage":{"total_tokens":567,"input_tokens":524,"output_tokens":43,"input_tokens_details":{"text_tokens":487,"audio_tokens":37},"output_tokens_details":{"text_tokens":43}}}}`,
	)
	if len(deltas) != 2 || deltas[0].WebSearchCalls != 1 || deltas[0].InputAudioTokens != 108 || deltas[0].OutputAudioTokens != 32 {
		t.Fatalf("deltas = %+v", deltas)
	}
	if total.InputTokens != 860 || total.OutputTokens != 84 || total.InputAudioTokens != 145 || total.OutputAudioTokens != 32 || total.WebSearchCalls != 1 {
		t.Fatalf("total = %+v", total)
	}
}

func TestUsageXAISumsResponses(t *testing.T) {
	c := mustNew(t, DialectXAI, "xai.realtime.session.connect")
	_, total := observeAll(t, c,
		`{"event_id":"event_3132","type":"response.done","response":{"id":"resp_001","object":"realtime.response","status":"completed","usage":{"input_tokens":120,"output_tokens":30,"total_tokens":150}}}`,
		`{"event_id":"event_3133","type":"response.done","response":{"id":"resp_002","object":"realtime.response","status":"completed","usage":{"input_tokens":200,"output_tokens":50,"total_tokens":250}}}`,
	)
	if total.InputTokens != 320 || total.OutputTokens != 80 {
		t.Fatalf("total = %+v", total)
	}
}

func TestDecodeResponseUsageSpellings(t *testing.T) {
	for _, frame := range []string{
		`{"type":"response.done","response":{"usage":{"input_tokens":10,"output_tokens":4,"input_token_details":{"audio_tokens":6,"cached_tokens":2,"cached_tokens_details":{"audio_tokens":2}},"output_token_details":{"audio_tokens":3}}}}`,
		`{"type":"response.done","response":{"usage":{"input_tokens":10,"output_tokens":4,"input_tokens_details":{"audio_tokens":6,"cached_tokens":2,"cached_tokens_details":{"audio_tokens":2}},"output_tokens_details":{"audio_tokens":3}}}}`,
	} {
		events, err := mustNew(t, DialectOpenAI, "").DecodeServer(websocket.MessageText, []byte(frame))
		if err != nil {
			t.Fatal(err)
		}
		u := events[0].Usage
		if !events[0].HasUsage || u.InputTokens != 10 || u.InputAudioTokens != 6 || u.AudioCacheReadTokens != 2 || u.OutputAudioTokens != 3 {
			t.Fatalf("usage = %+v", u)
		}
	}
}
