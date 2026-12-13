// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package volcspeechspeech_test

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	volcspeechspeech "github.com/CCH-HQ/llm-routing-core/convert/volcspeech_speech"
)

func TestVolcSpeechChunkedNDJSONRoundTrip(t *testing.T) {
	t.Parallel()
	reqWire := &structure.Wire{
		Header: http.Header{"X-Control-Require-Usage-Tokens-Return": {"*"}},
		Body:   []byte(`{"user":{"uid":"u1"},"req_params":{"text":"你好世界","speaker":"zh_female_vv_uranus_bigtts","audio_params":{"format":"mp3","sample_rate":24000}}}`),
	}
	sampleAudio := []byte("ID3mockmp3bytes")
	canon := &structure.Doc{JSON: []byte("{}")}
	require.NoError(t, audioformat.SetSpeechAudio(canon, sampleAudio, "audio/mpeg"))
	require.NoError(t, canon.SetRaw("usage", []byte(`{"text_words":4}`)))

	encEx := &structure.Exchange{
		Call:      structure.Call{Model: "seed-tts-2.0", Endpoint: "volcspeech.audio.speech~chunked", Request: reqWire},
		Canonical: canon,
		Wire:      &structure.Wire{Header: http.Header{}},
	}
	require.NoError(t, volcspeechspeech.EncodeResponse(encEx))
	require.Equal(t, "application/x-ndjson", encEx.Wire.Header.Get("Content-Type"))

	rawLines := strings.Split(strings.TrimSpace(string(encEx.Wire.Binary)), "\n")
	require.Len(t, rawLines, 2, "expected 1 audio JSON line + 1 terminal JSON line")
	require.Equal(t, int64(0), gjson.Get(rawLines[0], "code").Int())
	require.NotEmpty(t, gjson.Get(rawLines[0], "data").String())
	require.Equal(t, int64(20000000), gjson.Get(rawLines[1], "code").Int())
	require.Equal(t, int64(4), gjson.Get(rawLines[1], "usage.text_words").Int())

	decEx := &structure.Exchange{
		Call:      structure.Call{Model: "seed-tts-2.0", Endpoint: "volcspeech.audio.speech~chunked", Request: reqWire},
		Canonical: &structure.Doc{JSON: []byte("{}")},
		Wire:      encEx.Wire,
	}
	require.NoError(t, volcspeechspeech.DecodeResponse(decEx))
	gotAudio, gotMedia, err := audioformat.SpeechAudio(decEx.Canonical)
	require.NoError(t, err)
	require.True(t, bytes.Equal(sampleAudio, gotAudio))
	require.Equal(t, "audio/mpeg", gotMedia)
	require.Equal(t, int64(4), decEx.Canonical.Get("usage.text_words").Int())
}
