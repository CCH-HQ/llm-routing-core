package realtime

import (
	"testing"

	"github.com/coder/websocket"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
)

func TestRuleObserverSumsOpenAIResponseUsage(t *testing.T) {
	rule := catalog.MustEndpoint("openai.realtime.session.connect").Usage
	o := NewRuleObserver(rule, nil)
	frames := []string{
		`{"type":"response.output_audio.delta","delta":"AAAA"}`,
		`{"type":"response.done","response":{"usage":{"input_tokens":10,"output_tokens":4,"input_token_details":{"audio_tokens":6,"cached_tokens":2,"cached_tokens_details":{"audio_tokens":2}},"output_token_details":{"audio_tokens":3}}}}`,
		`{"type":"response.done","response":{"usage":{"input_tokens":20,"output_tokens":6,"input_token_details":{"audio_tokens":8,"cached_tokens":10,"cached_tokens_details":{"audio_tokens":4}},"output_token_details":{"audio_tokens":5}}}}`,
		`{"type":"conversation.item.input_audio_transcription.completed","usage":{"type":"duration","seconds":2.5}}`,
	}
	var deltas []canonical.Usage
	for _, f := range frames {
		delta, ok, err := o.Observe(websocket.MessageText, []byte(f))
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			deltas = append(deltas, delta)
		}
	}
	if len(deltas) != 3 {
		t.Fatalf("deltas = %+v, want one per usage frame", deltas)
	}
	if deltas[1].InputTokens != 20 || deltas[1].OutputAudioTokens != 5 {
		t.Fatalf("second response delta = %+v", deltas[1])
	}
	total := o.Total()
	if total.InputTokens != 30 || total.OutputTokens != 10 || total.InputAudioTokens != 14 || total.CachedInputTokens != 12 ||
		total.AudioCacheReadTokens != 6 || total.OutputAudioTokens != 8 || total.AudioInputMillis != 2500 || !o.Reported() {
		t.Fatalf("total = %+v", total)
	}
}

func TestRuleObserverDiffsGeminiCumulativeSnapshots(t *testing.T) {
	rule := catalog.MustEndpoint("google.realtime.connect").Usage
	o := NewRuleObserver(rule, func([]byte) string { return "" })
	first := `{"usageMetadata":{"promptTokenCount":100,"responseTokenCount":40,"toolUsePromptTokenCount":10,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":80}],"cacheTokensDetails":[{"modality":"AUDIO","tokenCount":30}],"cachedContentTokenCount":30}}`
	second := `{"usageMetadata":{"promptTokenCount":250,"responseTokenCount":90,"toolUsePromptTokenCount":10,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":200}],"cacheTokensDetails":[{"modality":"AUDIO","tokenCount":60}],"cachedContentTokenCount":60}}`
	d1, ok, err := o.Observe(websocket.MessageBinary, []byte(first))
	if err != nil || !ok || d1.InputTokens != 110 || d1.OutputTokens != 40 || d1.InputAudioTokens != 80 || d1.AudioCacheReadTokens != 30 {
		t.Fatalf("first delta = %+v ok=%v err=%v", d1, ok, err)
	}
	d2, ok, err := o.Observe(websocket.MessageBinary, []byte(second))
	if err != nil || !ok || d2.InputTokens != 150 || d2.OutputTokens != 50 || d2.InputAudioTokens != 120 || d2.AudioCacheReadTokens != 30 {
		t.Fatalf("second delta = %+v ok=%v err=%v", d2, ok, err)
	}
	if total := o.Total(); total.InputTokens != 260 || total.OutputTokens != 90 {
		t.Fatalf("total = %+v", total)
	}

	if _, ok, err := o.Observe(websocket.MessageText, []byte(`{"serverContent":{"modelTurn":{"parts":[{"text":"hi"}]}}}`)); ok || err != nil {
		t.Fatalf("content frame produced usage ok=%v err=%v", ok, err)
	}
}

func TestGatewayUsageFillsMeasuredFields(t *testing.T) {
	rule := catalog.MustEndpoint("openai.realtime.session.connect").Usage
	measured, err := GatewayUsage(rule, GatewayMeasures{AudioInputMillis: 4000, AudioOutputMillis: 3000, SessionMillis: 60_000})
	if err != nil {
		t.Fatal(err)
	}
	if measured.SessionDurationMillis != 60_000 || measured.AudioInputMillis != 4000 {
		t.Fatalf("measured = %+v", measured)
	}
	merged := MergeGatewayUsage(canonical.Usage{AudioInputMillis: 2500, InputTokens: 9}, measured)
	if merged.AudioInputMillis != 2500 || merged.SessionDurationMillis != 60_000 || merged.InputTokens != 9 {
		t.Fatalf("merged = %+v", merged)
	}
	live := catalog.MustEndpoint("openai.realtime.live.connect").Usage
	liveUsage, err := GatewayUsage(live, GatewayMeasures{SessionMillis: 90_000, AudioOutputMillis: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if liveUsage.SessionDurationMillis != 90_000 || liveUsage.AudioInputMillis != 90_000 || liveUsage.AudioOutputMillis != 1000 {
		t.Fatalf("GPT-Live usage = %+v", liveUsage)
	}
}
