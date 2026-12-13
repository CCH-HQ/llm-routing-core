// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package geminilive

import (
	"flag"
	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/realtimetest"
	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

var update = flag.Bool("update", false, "rewrite golden files")

func sides(endpoint string) realtimetest.Sides {
	return realtimetest.Sides{
		Client:       NewCodec(nil),
		Upstream:     NewCodec(catalog.MustEndpoint(endpoint).Usage),
		ClientPeer:   NewCodec(nil),
		UpstreamPeer: NewCodec(nil),
	}
}

func TestGoldenAIStudio(t *testing.T) {
	realtimetest.Run(t, filepath.Join("testdata", "golden", "aistudio.json"), sides("google.realtime.connect"), *update)
}

func TestGoldenVertex(t *testing.T) {
	realtimetest.Run(t, filepath.Join("testdata", "golden", "vertex.json"), sides("google.realtime.connect~vertex"), *update)
}

func TestParseHandshakeSetupModel(t *testing.T) {
	c := NewCodec(nil)
	r := httptest.NewRequest("GET", "/ws/google.ai.generativelanguage.v1beta.GenerativeService.BidiGenerateContent", nil)
	cfg, needFirst, err := c.ParseHandshake(r, nil)
	if err != nil || !needFirst || cfg.InputAudioFormat.SampleRate != 16000 || cfg.OutputAudioFormat.SampleRate != 24000 {
		t.Fatalf("without first frame: cfg=%+v needFirst=%v err=%v", cfg, needFirst, err)
	}
	for first, want := range map[string]string{
		`{"setup":{"model":"models/gemini-3.8-live"}}`:                                                           "gemini-3.8-live",
		`{"setup":{"model":"projects/p1/locations/us-central1/publishers/google/models/gemini-live-2.5-flash"}}`: "gemini-live-2.5-flash",
		`{"setup":{"model":"gemini-3.8-live","generationConfig":{"responseModalities":["AUDIO"]}}}`:              "gemini-3.8-live",
	} {
		cfg, needFirst, err := c.ParseHandshake(r, []byte(first))
		if err != nil || needFirst || cfg.Model != want {
			t.Fatalf("%s: model=%q needFirst=%v err=%v", first, cfg.Model, needFirst, err)
		}
	}
	if _, _, err := c.ParseHandshake(r, []byte(`{"clientContent":{"turnComplete":true}}`)); err == nil {
		t.Fatal("a first message other than setup was accepted")
	}
}

func TestRewriteModel(t *testing.T) {
	c := NewCodec(nil)
	cases := []struct{ frame, upstream, want string }{
		{`{"setup":{"model":"models/alias","generationConfig":{"responseModalities":["AUDIO"]}}}`, "gemini-3.8-live", "models/gemini-3.8-live"},
		{`{"setup":{"model":"alias"}}`, "gemini-3.8-live", "models/gemini-3.8-live"},
		{`{"setup":{"model":"projects/p1/locations/europe-west4/publishers/google/models/alias"}}`, "gemini-live-2.5-flash", "projects/p1/locations/europe-west4/publishers/google/models/gemini-live-2.5-flash"},
		{`{"setup":{"model":"models/alias"}}`, VertexModelResource("p2", "us-central1", "gemini-live-2.5-flash"), "projects/p2/locations/us-central1/publishers/google/models/gemini-live-2.5-flash"},
	}
	for _, tc := range cases {
		got, err := c.RewriteModel([]byte(tc.frame), tc.upstream)
		if err != nil {
			t.Fatal(err)
		}
		if model := gjson.GetBytes(got, "setup.model").String(); model != tc.want {
			t.Fatalf("%s → %q, want %q", tc.frame, model, tc.want)
		}
		if gjson.Get(tc.frame, "setup.generationConfig").Exists() && gjson.GetBytes(got, "setup.generationConfig.responseModalities.0").String() != "AUDIO" {
			t.Fatalf("other setup fields changed: %s", got)
		}
	}
	for _, frame := range []string{`{"realtimeInput":{"audioStreamEnd":true}}`, `{"setup":{"model":"models/x"}}`} {
		upstream := "gemini-3.8-live"
		if frame == `{"setup":{"model":"models/x"}}` {
			upstream = ""
		}
		same, err := c.RewriteModel([]byte(frame), upstream)
		if err != nil || string(same) != frame {
			t.Fatalf("%s changed to %s (err %v)", frame, same, err)
		}
	}
}

func TestIsReady(t *testing.T) {
	c := NewCodec(nil)
	for _, typ := range []websocket.MessageType{websocket.MessageText, websocket.MessageBinary} {
		if !c.IsReady(typ, []byte(`{"setupComplete":{}}`)) {
			t.Fatalf("setupComplete (type %v) is not ready", typ)
		}
	}
	for _, f := range []string{
		`{"serverContent":{"turnComplete":true}}`,
		`{"usageMetadata":{"promptTokenCount":1}}`,
		`{"sessionResumptionUpdate":{"newHandle":"h","resumable":true}}`,
		`{"serverContent":{"modelTurn":{"parts":[{"text":"setupComplete"}]}}}`,
	} {
		if c.IsReady(websocket.MessageText, []byte(f)) {
			t.Fatalf("%s is ready", f)
		}
	}
}

func TestIsError(t *testing.T) {
	c := NewCodec(nil)
	isErr, fatal := c.IsError(websocket.MessageBinary, []byte(`{"error":{"code":400,"message":"bad","status":"INVALID_ARGUMENT"}}`))
	if !isErr || !fatal {
		t.Fatalf("error message: isError=%v fatal=%v", isErr, fatal)
	}
	for _, f := range []string{`{"goAway":{"timeLeft":"10s"}}`, `{"serverContent":{"interrupted":true}}`} {
		if isErr, _ := c.IsError(websocket.MessageText, []byte(f)); isErr {
			t.Fatalf("%s is an error", f)
		}
	}
}

func observe(t *testing.T, o interface {
	Observe(websocket.MessageType, []byte) (canonical.Usage, bool, error)
}, frame string) (canonical.Usage, bool) {
	t.Helper()
	d, ok, err := o.Observe(websocket.MessageBinary, []byte(frame))
	if err != nil {
		t.Fatal(err)
	}
	return d, ok
}

func TestUsageVertexCandidatesSnapshot(t *testing.T) {
	o := NewCodec(catalog.MustEndpoint("google.realtime.connect~vertex").Usage).NewUsageObserver()
	d1, ok := observe(t, o, `{"usageMetadata":{"promptTokenCount":120,"candidatesTokenCount":40,"thoughtsTokenCount":5,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":100}]}}`)
	if !ok || d1.InputTokens != 120 || d1.OutputTokens != 45 || d1.ReasoningTokens != 5 || d1.InputAudioTokens != 100 {
		t.Fatalf("first delta = %+v ok=%v", d1, ok)
	}
	d2, ok := observe(t, o, `{"usageMetadata":{"promptTokenCount":300,"candidatesTokenCount":100,"thoughtsTokenCount":5,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":260}]}}`)
	if !ok || d2.InputTokens != 180 || d2.OutputTokens != 60 || d2.ReasoningTokens != 0 || d2.InputAudioTokens != 160 {
		t.Fatalf("second delta = %+v ok=%v", d2, ok)
	}
	if total := o.Total(); total.InputTokens != 300 || total.OutputTokens != 105 {
		t.Fatalf("total = %+v", total)
	}
}

func TestUsageRepeatedSnapshotAndToolUseModalities(t *testing.T) {
	o := NewCodec(catalog.MustEndpoint("google.realtime.connect").Usage).NewUsageObserver()
	frame := `{"usageMetadata":{"promptTokenCount":50,"responseTokenCount":10,"toolUsePromptTokenCount":20,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":30},{"modality":"IMAGE","tokenCount":20}],"toolUsePromptTokensDetails":[{"modality":"IMAGE","tokenCount":20}]}}`
	d, ok := observe(t, o, frame)
	if !ok || d.InputTokens != 70 || d.ImageInputTokens != 40 || d.InputAudioTokens != 30 {
		t.Fatalf("delta = %+v ok=%v", d, ok)
	}
	if d, ok := observe(t, o, frame); ok {
		t.Fatalf("a repeated snapshot produced %+v", d)
	}
	if !o.Reported() {
		t.Fatal("observer did not report usage")
	}
}

func TestDecodeUsageMetadataMatchesRule(t *testing.T) {
	frame := `{"usageMetadata":{"promptTokenCount":250,"cachedContentTokenCount":60,"responseTokenCount":90,"toolUsePromptTokenCount":10,"thoughtsTokenCount":12,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":200}],"cacheTokensDetails":[{"modality":"AUDIO","tokenCount":60}],"responseTokensDetails":[{"modality":"AUDIO","tokenCount":90}]}}`
	events, err := NewCodec(nil).DecodeServer(websocket.MessageText, []byte(frame))
	if err != nil {
		t.Fatal(err)
	}
	ruled, _ := observe(t, NewCodec(catalog.MustEndpoint("google.realtime.connect").Usage).NewUsageObserver(), frame)
	u := events[0].Usage
	if u.InputTokens != ruled.InputTokens || u.OutputTokens != ruled.OutputTokens || u.CachedInputTokens != ruled.CachedInputTokens ||
		u.InputAudioTokens != ruled.InputAudioTokens || u.AudioCacheReadTokens != ruled.AudioCacheReadTokens || u.OutputAudioTokens != ruled.OutputAudioTokens {
		t.Fatalf("decoded %+v differs from the usage rule %+v", u, ruled)
	}
}

func TestDecodeServerVoiceActivityAndInterimInputTranscription(t *testing.T) {
	t.Parallel()
	c := NewCodec(nil)

	evs, err := c.DecodeServer(websocket.MessageText, []byte(`{"voiceActivity":{"voiceActivityType":"ACTIVITY_START"}}`))
	require.NoError(t, err)
	require.Len(t, evs, 1)
	require.Equal(t, canonical.RealtimeServerSpeechStarted, evs[0].Type)

	evs, err = c.DecodeServer(websocket.MessageText, []byte(`{"voiceActivity":{"voiceActivityType":"ACTIVITY_END"}}`))
	require.NoError(t, err)
	require.Len(t, evs, 1)
	require.Equal(t, canonical.RealtimeServerSpeechStopped, evs[0].Type)

	evs, err = c.DecodeServer(websocket.MessageText, []byte(`{"serverContent":{"interimInputTranscription":{"text":"hel"}}}`))
	require.NoError(t, err)
	require.Len(t, evs, 1)
	require.Equal(t, canonical.RealtimeServerInputTranscriptDelta, evs[0].Type)
	require.Equal(t, "hel", evs[0].Delta)
}

func TestHistoryFunctionResponsePreservesName(t *testing.T) {
	c := NewCodec(nil)
	const input = `{"clientContent":{"turns":[{"role":"user","parts":[{"functionResponse":{"id":"call_1","name":"lookup","response":{"value":1}}}]}]}}`
	events, err := c.DecodeClient(websocket.MessageText, []byte(input))
	if err != nil || len(events) != 1 {
		t.Fatalf("decode tool history: events=%+v err=%v", events, err)
	}
	frames, err := c.EncodeClient(events[0])
	if err != nil || len(frames) != 1 {
		t.Fatalf("encode tool history: frames=%+v err=%v", frames, err)
	}
	if !strings.Contains(string(frames[0].Data), `"name":"lookup"`) {
		t.Fatalf("history dropped the tool name: %s", frames[0].Data)
	}
}
