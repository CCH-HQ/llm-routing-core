package openaicompat

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestSpeechAudioDoneUsage(t *testing.T) {
	done := []byte(`{"type":"speech.audio.done","usage":{"input_tokens":14,"output_tokens":101,"total_tokens":115}}`)
	want := canonical.Usage{InputTokens: 14, OutputTokens: 101, OutputAudioTokens: 101, TotalTokens: 115}

	events, err := NewAdapter().DecodeStreamEvent("", done)
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	if len(events) != 1 || events[0].Usage == nil || *events[0].Usage != want {
		t.Fatalf("decoded events = %+v, want one event with usage %+v", events, want)
	}

	read, ok := NewAdapter().NewStreamFrameReader().ReadStreamFrame("", done)
	if !ok || read.Usage == nil || *read.Usage != want {
		t.Fatalf("ReadStreamFrame = %+v (ok=%v), want usage %+v", read, ok, want)
	}

	if _, err := NewAdapter().DecodeStreamEvent("", []byte(`{"type":"speech.audio.done","usage":{"input_tokens":"14"}}`)); err == nil {
		t.Fatal("non-numeric usage accepted")
	}
}

func TestSpeechAudioDeltaCarriesNoUsage(t *testing.T) {
	events, err := NewAdapter().DecodeStreamEvent("", []byte(`{"type":"speech.audio.delta","audio":"SUQz"}`))
	if err != nil {
		t.Fatalf("DecodeStreamEvent: %v", err)
	}
	for _, evt := range events {
		if evt.Usage != nil && *evt.Usage != (canonical.Usage{}) {
			t.Fatalf("delta usage = %+v, want none", *evt.Usage)
		}
	}
}
