package canonical

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestRealtimeRequestRoundTripPreservesSessionConfig(t *testing.T) {
	createResponse := true
	temperature := 0.7
	original := RealtimeRequest{
		Format: "openai_realtime",
		Config: RealtimeSessionConfig{
			Model:             "gpt-realtime",
			Instructions:      "speak slowly",
			Voice:             "alloy",
			OutputModalities:  []string{"audio"},
			InputAudioFormat:  RealtimeAudioFormat{Encoding: RealtimeAudioPCM16, SampleRate: 24000, Channels: 1},
			OutputAudioFormat: RealtimeAudioFormat{Encoding: RealtimeAudioG711ULaw, SampleRate: 8000, Channels: 1},
			TurnDetection: &RealtimeTurnDetection{
				Mode: RealtimeTurnServerVAD, Threshold: 0.5, SilenceMillis: 500, CreateResponse: &createResponse,
			},
			InputTranscription: &RealtimeTranscription{Model: "gpt-4o-transcribe", Language: "zh"},
			Tools:              []Tool{{Type: "function", Name: "get_time"}},
			MaxOutputTokens:    4096,
			Temperature:        &temperature,
			SessionKind:        RealtimeSessionConversation,
			Resumption:         &RealtimeResumption{Handle: "h-1"},
			Extras:             Extras{"tracing": json.RawMessage(`"auto"`)},
		},
		FirstFrame: []byte(`{"type":"session.update"}`),
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var round RealtimeRequest
	if err := json.Unmarshal(data, &round); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(original, round) {
		t.Fatalf("round-trip diff:\n got %+v\nwant %+v", round, original)
	}
}

func TestRealtimeAudioFormatDuration(t *testing.T) {
	cases := []struct {
		name   string
		format RealtimeAudioFormat
		bytes  int
		millis int64
	}{
		{"pcm16 24k mono one second", RealtimeAudioFormat{Encoding: RealtimeAudioPCM16, SampleRate: 24000, Channels: 1}, 48000, 1000},
		{"pcm16 16k mono 100ms", RealtimeAudioFormat{Encoding: RealtimeAudioPCM16, SampleRate: 16000}, 3200, 100},
		{"pcm16 48k stereo 20ms", RealtimeAudioFormat{Encoding: RealtimeAudioPCM16, SampleRate: 48000, Channels: 2}, 3840, 20},
		{"g711 8k 250ms", RealtimeAudioFormat{Encoding: RealtimeAudioG711ALaw, SampleRate: 8000, Channels: 1}, 2000, 250},
		{"opus is variable bitrate", RealtimeAudioFormat{Encoding: RealtimeAudioOpus, SampleRate: 48000, Channels: 1}, 4000, 0},
		{"empty payload", RealtimeAudioFormat{Encoding: RealtimeAudioPCM16, SampleRate: 24000}, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.format.MillisOf(tc.bytes); got != tc.millis {
				t.Fatalf("MillisOf(%d) = %d, want %d", tc.bytes, got, tc.millis)
			}
		})
	}
	if !(RealtimeAudioFormat{}).IsZero() || (RealtimeAudioFormat{SampleRate: 8000}).IsZero() {
		t.Fatal("IsZero must report only an undeclared format")
	}
}
