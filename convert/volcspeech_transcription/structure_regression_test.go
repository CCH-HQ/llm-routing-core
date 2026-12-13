// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package volcspeechtranscription_test

import (
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// BE-058(1): boundary zero-duration words are not duplicated across adjacent utterances, and
// words slightly straddling segment boundaries / float rounding are retained instead of dropped.
func TestWordAssignmentAvoidsBoundaryDuplicationAndFloatRoundingDrops(t *testing.T) {
	doc := &structure.Doc{JSON: []byte(`{}`)}
	dur := 3.0
	err := audioformat.SetTranscript(doc, audioformat.Transcript{
		Text:     "hello. world",
		Duration: &dur,
		Segments: []audioformat.Span{
			{Text: "hello.", Start: 0.0, End: 1.5, Speaker: "speaker_1"},
			{Text: "world", Start: 1.5, End: 3.0, Speaker: "speaker_2"},
		},
		Words: []audioformat.Span{
			{Text: "hello", Start: 0.0, End: 1.5000001, Speaker: "speaker_1"}, // float rounding slightly > 1.5
			{Text: ".", Start: 1.5, End: 1.5},                                 // zero-duration boundary token without speaker
			{Text: "world", Start: 1.4999999, End: 3.0, Speaker: "speaker_2"}, // float rounding slightly < 1.5
		},
	})
	require.NoError(t, err)

	eng := convert.NewDefault()
	resp, err := eng.Codec("volcspeech_transcription")
	require.NoError(t, err)
	canonResp, err := composite.DecodeResponse(composite.KindTranscription, doc.JSON)
	require.NoError(t, err)

	volcWire, _, err := resp.EncodeResponse(structure.Call{Endpoint: "volcspeech.audio.transcribe~flash"}, canonResp)
	require.NoError(t, err)

	u0 := gjson.GetBytes(volcWire.Body, "result.utterances.0.words").Array()
	u1 := gjson.GetBytes(volcWire.Body, "result.utterances.1.words").Array()
	require.Len(t, u0, 1, "first utterance should keep float-rounded 'hello': %s", volcWire.Body)
	require.Equal(t, "hello", u0[0].Get("text").String())
	require.Len(t, u1, 2, "second utterance should get boundary '.' once and 'world': %s", volcWire.Body)
	require.Equal(t, ".", u1[0].Get("text").String())
	require.Equal(t, "world", u1[1].Get("text").String())

	// Sibling dashscope_transcription shares the same word-assignment guarantee.
	dash, err := eng.Codec("dashscope_transcription")
	require.NoError(t, err)
	dashWire, _, err := dash.EncodeResponse(structure.Call{Endpoint: "dashscope.audio.transcribe"}, canonResp)
	require.NoError(t, err)
	s0 := gjson.GetBytes(dashWire.Body, "transcripts.0.sentences.0.words").Array()
	s1 := gjson.GetBytes(dashWire.Body, "transcripts.0.sentences.1.words").Array()
	require.Len(t, s0, 1)
	require.Len(t, s1, 2)
}

// BE-058(2): ToMillis uses math.Round(seconds * 1000), rounding negative values away from zero instead of +0.5 bias.
func TestToMillisRoundsNegativeAndPositiveSecondsSymmetrically(t *testing.T) {
	require.Equal(t, int64(1500), audioformat.ToMillis(1.4996))
	require.Equal(t, int64(-2), audioformat.ToMillis(-0.0016))
	require.Equal(t, int64(-1), audioformat.ToMillis(-0.0006))
	require.Equal(t, int64(0), audioformat.ToMillis(0))
}

// BE-058(3): DecodeRequest with audio.data and omitted audio.format produces filename "audio" (never trailing-dot "audio.").
func TestDecodeRequestWithoutAudioFormatProducesCleanFilename(t *testing.T) {
	eng := convert.NewDefault()
	volc, err := eng.Codec("volcspeech_transcription")
	require.NoError(t, err)
	oai, err := eng.Codec("openai_transcription")
	require.NoError(t, err)

	audioBytes := []byte("RIFF\x00\x00\x00\x00WAVEfmt ")
	wire := &structure.Wire{
		Header: http.Header{"Content-Type": {"application/json"}},
		Body:   []byte(`{"audio":{"data":"` + base64.StdEncoding.EncodeToString(audioBytes) + `"},"request":{"model_name":"bigmodel"}}`),
	}
	req, _, err := volc.DecodeRequest(structure.Call{Endpoint: "volcspeech.audio.transcribe~flash", Model: "volc.bigasr.auc_turbo"}, wire)
	require.NoError(t, err)

	outWire, _, err := oai.EncodeRequest(structure.Call{Endpoint: "openai.audio.transcribe", Model: "whisper-1", ClientCodec: "volcspeech_transcription"}, req)
	require.NoError(t, err)
	require.NotNil(t, outWire.Form)

	var gotFilename string
	for _, f := range outWire.Form.Fields {
		if f.Name == "file" && f.File != nil {
			gotFilename = f.File.Filename
		}
	}
	require.Equal(t, "audio", gotFilename)
}
