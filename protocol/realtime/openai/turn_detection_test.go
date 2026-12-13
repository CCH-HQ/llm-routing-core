package openai_test

import (
	"testing"

	"github.com/coder/websocket"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol/realtime/openai"
)

func TestTurnDetectionNoneIsNull(t *testing.T) {
	cases := map[string]string{openai.DialectOpenAI: "session.audio.input.turn_detection", openai.DialectDashScope: "session.turn_detection", openai.DialectXAI: "session.turn_detection"}
	for dialect, path := range cases {
		codec, err := openai.New(dialect, nil)
		if err != nil {
			t.Fatal(err)
		}
		frames, err := codec.EncodeSessionInit(canonical.RealtimeSessionConfig{Model: "m", TurnDetection: &canonical.RealtimeTurnDetection{Mode: canonical.RealtimeTurnNone}})
		if err != nil {
			t.Fatal(err)
		}
		if v := gjson.GetBytes(frames[0].Data, path); !v.Exists() || v.Type != gjson.Null {
			t.Fatalf("%s: %s = %s in %s, want null", dialect, path, v.Raw, frames[0].Data)
		}
		events, err := codec.DecodeClient(websocket.MessageText, frames[0].Data)
		if err != nil {
			t.Fatal(err)
		}
		if td := events[0].Config.TurnDetection; td == nil || td.Mode != canonical.RealtimeTurnNone {
			t.Fatalf("%s: decoded turn detection %+v, want none", dialect, td)
		}
	}
}
