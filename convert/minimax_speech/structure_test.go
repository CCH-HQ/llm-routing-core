// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package minimaxspeech

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestMiniMaxSpeechNativeFormatsAndAsyncSampleRate(t *testing.T) {

	for _, tc := range []struct {
		name       string
		endpoint   string
		format     string
		sampleRate int
		wantFormat string
		rateField  string
		wantRate   int64
	}{
		{"sync_opus", "minimax.audio.speech", "opus", 0, "opus", "sample_rate", 24000},
		{"sync_mulaw", "minimax.audio.speech", "mulaw", 8000, "pcmu_raw", "sample_rate", 8000},
		{"async_pcm", AsyncEndpoint, "pcm", 24000, "pcm", "audio_sample_rate", 24000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &structure.Doc{}
			require.NoError(t, c.Set("text", "hello"))
			require.NoError(t, c.Set("voice", "male-qn-qingse"))
			require.NoError(t, audioformat.SetRequestedSpeech(c, audioformat.SpeechOutput{Format: tc.format, SampleRate: tc.sampleRate}))
			w := &structure.Wire{}
			x := &structure.Exchange{Canonical: c, Wire: w, Call: structure.Call{Endpoint: tc.endpoint, Model: "speech-02-hd"}}
			require.NoError(t, EncodeRequest(x))
			doc := gjson.ParseBytes(w.Body)
			require.Equal(t, tc.wantFormat, doc.Get("audio_setting.format").String())
			require.Equal(t, tc.wantRate, doc.Get("audio_setting."+tc.rateField).Int())
			if tc.endpoint == AsyncEndpoint {
				require.False(t, doc.Get("stream").Exists())
				require.False(t, doc.Get("output_format").Exists())
				require.False(t, doc.Get("audio_setting.sample_rate").Exists())
			}
		})
	}
}

func TestMiniMaxSpeechTimbreWeightsNormalization(t *testing.T) {

	inWire := &structure.Wire{Body: []byte(`{"model":"speech-02-hd","text":"hi","timber_weights":[{"voice_id":"male-qn-qingse","weight":100}]}`)}
	c := &structure.Doc{}
	require.NoError(t, DecodeRequest(&structure.Exchange{Wire: inWire, Canonical: c}))
	require.True(t, c.Get("providerOptions.minimax.timbre_weights").IsArray())
	require.False(t, c.Get("providerOptions.minimax.timber_weights").Exists())

	outWire := &structure.Wire{}
	require.NoError(t, EncodeRequest(&structure.Exchange{Canonical: c, Wire: outWire, Call: structure.Call{Endpoint: "minimax.audio.speech"}}))
	doc := gjson.ParseBytes(outWire.Body)
	require.True(t, doc.Get("timbre_weights").IsArray())
	require.False(t, doc.Get("timber_weights").Exists())
}

func TestMiniMaxSpeechResponseFailsOnNonZeroBaseResp(t *testing.T) {

	rapid.Check(t, func(rt *rapid.T) {
		code := rapid.Int64Range(1, 100000).Draw(rt, "status_code")
		msg := rapid.StringMatching(`[a-zA-Z0-9 _-]{1,24}`).Draw(rt, "status_msg")
		payload := fmt.Sprintf(`{"data":{"audio":"494433","status":2},"base_resp":{"status_code":%d,"status_msg":%q}}`, code, msg)

		err := DecodeResponse(&structure.Exchange{
			Wire:      &structure.Wire{Body: []byte(payload)},
			Canonical: &structure.Doc{},
		})
		require.Error(rt, err)
		require.Contains(rt, err.Error(), fmt.Sprintf("%d", code))

		dec := Stream().NewDecoder()
		_, streamErr := dec.Decode("", payload)
		require.Error(rt, streamErr)
	})
}

func TestMiniMaxSpeechHexAndStreamDeduplication(t *testing.T) {

	err := DecodeResponse(&structure.Exchange{
		Wire:      &structure.Wire{Body: []byte(`{"data":{"audio":"SUQzBAAAAAA=","status":2},"base_resp":{"status_code":0}}`)},
		Canonical: &structure.Doc{},
	})
	require.Error(t, err)

	rapid.Check(t, func(rt *rapid.T) {
		chunks := rapid.SliceOfN(rapid.SliceOfN(rapid.Byte(), 1, 32), 1, 6).Draw(rt, "chunks")
		aggregateFinal := rapid.Bool().Draw(rt, "aggregateFinal")

		dec := Stream().NewDecoder()
		var want, got []byte
		for _, ch := range chunks {
			want = append(want, ch...)
			frame := fmt.Sprintf(`{"data":{"audio":%q,"status":1},"base_resp":{"status_code":0}}`, hex.EncodeToString(ch))
			ev, decErr := dec.Decode("", frame)
			require.NoError(rt, decErr)
			require.False(rt, ev.Done)
			got = append(got, ev.Audio...)
		}
		finalHex := ""
		if aggregateFinal {
			finalHex = hex.EncodeToString(want)
		}
		doneFrame, marshalErr := json.Marshal(map[string]any{
			"data":       map[string]any{"audio": finalHex, "status": 2},
			"extra_info": map[string]any{"usage_characters": 5},
			"base_resp":  map[string]any{"status_code": 0, "status_msg": "success"},
		})
		require.NoError(rt, marshalErr)
		ev, decErr := dec.Decode("", string(doneFrame))
		require.NoError(rt, decErr)
		require.True(rt, ev.Done)
		got = append(got, ev.Audio...)
		require.True(rt, bytes.Equal(want, got), "stream yielded %x, want %x", got, want)
	})
}
