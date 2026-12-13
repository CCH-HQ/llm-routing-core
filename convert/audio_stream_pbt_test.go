// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var speechStreamCodecs = []string{"openai_speech", "mistral_speech", "minimax_speech", "dashscope_speech", "volcspeech_speech"}

func speechStreamOf(t testing.TB, eng *convert.Engine, id string) audioformat.SpeechStream {
	t.Helper()
	codec, err := eng.Codec(id)
	require.NoError(t, err)
	s, ok := codec.SpeechStream()
	require.True(t, ok, "%s has stream functions", id)
	return s
}

type decodedSpeech struct {
	chunks [][]byte
	usage  json.RawMessage

	done     int
	doneLast bool
}

func decodeSpeechFrames(rt *rapid.T, s audioformat.SpeechStream, frames []structure.Frame) decodedSpeech {
	dec := s.NewDecoder()
	var out decodedSpeech
	for i, f := range frames {
		ev, err := dec.Decode(f.Event, string(f.Data))
		if err != nil {
			rt.Fatalf("decode frame %d (%s %s): %v", i, f.Event, f.Data, err)
		}
		if len(ev.Audio) > 0 {
			out.chunks = append(out.chunks, ev.Audio)
		}
		if len(ev.Usage) > 0 {
			out.usage = ev.Usage
		}
		if ev.Done {
			out.done++
			out.doneLast = i == len(frames)-1
		}
	}
	return out
}

func encodeSpeechFrames(rt *rapid.T, s audioformat.SpeechStream, chunks [][]byte, usage json.RawMessage) []structure.Frame {
	enc := s.NewEncoder(structure.Call{})
	var frames []structure.Frame
	for _, chunk := range chunks {
		fs, err := enc.Audio(chunk)
		if err != nil {
			rt.Fatalf("encode audio: %v", err)
		}
		frames = append(frames, fs...)
	}
	fs, err := enc.Done(usage)
	if err != nil {
		rt.Fatalf("encode done: %v", err)
	}
	return append(frames, fs...)
}

func checkSpeechFrameShape(rt *rapid.T, codec string, frames []structure.Frame) {
	if len(frames) == 0 {
		rt.Fatalf("%s: the stream has no frames", codec)
	}
	for i, f := range frames {
		last := i == len(frames)-1
		if !gjson.ValidBytes(f.Data) || bytes.ContainsAny(f.Data, "\r\n") {
			rt.Fatalf("%s frame %d: data is not one line of JSON: %s", codec, i, f.Data)
		}
		d := gjson.ParseBytes(f.Data)
		integer := func(path string) {
			if v := d.Get(path); v.Type != gjson.Number || v.Float() != float64(v.Int()) {
				rt.Fatalf("%s frame %d: %s is not an integer: %s", codec, i, path, f.Data)
			}
		}
		switch codec {
		case "openai_speech":
			if f.Event != "" {
				rt.Fatalf("openai frame %d carries an SSE event name %q", i, f.Event)
			}
			switch d.Get("type").String() {
			case "speech.audio.delta":
				if _, err := base64.StdEncoding.DecodeString(d.Get("audio").String()); err != nil || d.Get("audio").Type != gjson.String || last {
					rt.Fatalf("openai delta frame %d: %s", i, f.Data)
				}
			case "speech.audio.done":
				integer("usage.input_tokens")
				integer("usage.output_tokens")
				integer("usage.total_tokens")
				if !last {
					rt.Fatalf("openai done frame %d is not last", i)
				}
			default:
				rt.Fatalf("openai frame %d has an undocumented type: %s", i, f.Data)
			}
		case "mistral_speech":
			if f.Event != d.Get("type").String() {
				rt.Fatalf("mistral frame %d: event %q differs from data.type: %s", i, f.Event, f.Data)
			}
			switch f.Event {
			case "speech.audio.delta":
				if _, err := base64.StdEncoding.DecodeString(d.Get("audio_data").String()); err != nil || d.Get("audio_data").Type != gjson.String || last {
					rt.Fatalf("mistral delta frame %d: %s", i, f.Data)
				}
			case "speech.audio.done":
				integer("usage.prompt_tokens")
				integer("usage.completion_tokens")
				integer("usage.total_tokens")
				if !last {
					rt.Fatalf("mistral done frame %d is not last", i)
				}
			default:
				rt.Fatalf("mistral frame %d has an undocumented event: %q", i, f.Event)
			}
		case "minimax_speech":
			if _, err := hex.DecodeString(d.Get("data.audio").String()); err != nil || d.Get("base_resp.status_code").Int() != 0 {
				rt.Fatalf("minimax frame %d: %s", i, f.Data)
			}
			want := int64(1)
			if last {
				want = 2
			}
			if d.Get("data.status").Int() != want || d.Get("extra_info").IsObject() != last {
				rt.Fatalf("minimax frame %d: status / extra_info do not match its position: %s", i, f.Data)
			}
		case "dashscope_speech":
			stop := d.Get("output.finish_reason").String() == "stop"
			audio := d.Get("output.audio.data").String()
			if _, err := base64.StdEncoding.DecodeString(audio); err != nil || stop != last || (audio == "") != last {
				rt.Fatalf("dashscope frame %d: %s", i, f.Data)
			}
		case "volcspeech_speech":
			switch f.Event {
			case "352":
				if _, err := base64.StdEncoding.DecodeString(d.Get("data").String()); err != nil || d.Get("data").Type != gjson.String || d.Get("code").Int() != 0 || last {
					rt.Fatalf("volcengine 352 frame %d: %s", i, f.Data)
				}
			case "152":
				if d.Get("code").Int() != 20000000 || !last {
					rt.Fatalf("volcengine 152 frame %d: %s", i, f.Data)
				}
			default:
				rt.Fatalf("volcengine frame %d has an undocumented event: %q", i, f.Event)
			}
		}
	}
}

func drawAudioChunks(rt *rapid.T) [][]byte {
	n := rapid.IntRange(1, 6).Draw(rt, "chunks")
	chunks := make([][]byte, n)
	for i := range chunks {
		chunks[i] = rapid.SliceOfN(rapid.Byte(), 1, 96).Draw(rt, fmt.Sprintf("chunk_%d", i))
	}
	return chunks
}

func TestPropertySpeechStreamTranslatesBetweenFormats(t *testing.T) {
	eng := convert.NewDefault()
	streams := map[string]audioformat.SpeechStream{}
	for _, id := range speechStreamCodecs {
		streams[id] = speechStreamOf(t, eng, id)
	}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(speechStreamCodecs).Draw(rt, "upstream")
		dst := rapid.SampledFrom(speechStreamCodecs).Draw(rt, "client")
		chunks := drawAudioChunks(rt)
		input := int64(rapid.IntRange(0, 500).Draw(rt, "input_tokens"))
		output := int64(rapid.IntRange(0, 500).Draw(rt, "output_tokens"))
		usage := json.RawMessage(fmt.Sprintf(`{"input_tokens":%d,"output_tokens":%d,"total_tokens":%d}`, input, output, input+output))

		upstreamFrames := encodeSpeechFrames(rt, streams[src], chunks, usage)
		checkSpeechFrameShape(rt, src, upstreamFrames)
		upstream := decodeSpeechFrames(rt, streams[src], upstreamFrames)
		if upstream.done != 1 || !upstream.doneLast {
			rt.Fatalf("%s upstream stream: %d terminal frames, last=%v", src, upstream.done, upstream.doneLast)
		}

		clientFrames := encodeSpeechFrames(rt, streams[dst], upstream.chunks, upstream.usage)
		checkSpeechFrameShape(rt, dst, clientFrames)
		client := decodeSpeechFrames(rt, streams[dst], clientFrames)
		if client.done != 1 || !client.doneLast {
			rt.Fatalf("%s client stream: %d terminal frames, last=%v", dst, client.done, client.doneLast)
		}
		if len(client.chunks) != len(chunks) {
			rt.Fatalf("%s → %s: %d audio frames, want %d", src, dst, len(client.chunks), len(chunks))
		}
		for i := range chunks {
			if !bytes.Equal(client.chunks[i], chunks[i]) {
				rt.Fatalf("%s → %s: audio chunk %d changed", src, dst, i)
			}
		}
		tokenFormats := map[string]bool{"openai_speech": true, "mistral_speech": true}
		if tokenFormats[src] && tokenFormats[dst] {
			in, out, total, ok := audioformat.TokenUsage(client.usage)
			if !ok || in != input || out != output || total != input+output {
				rt.Fatalf("%s → %s: token usage %s, want %d/%d", src, dst, client.usage, input, output)
			}
		}
	})
}

func TestPropertyMiniMaxStreamSkipsAggregatedAudio(t *testing.T) {
	s := speechStreamOf(t, convert.NewDefault(), "minimax_speech")
	rapid.Check(t, func(rt *rapid.T) {
		chunks := drawAudioChunks(rt)
		aggregated := rapid.Bool().Draw(rt, "aggregated")
		onlyFinal := rapid.Bool().Draw(rt, "only_final")
		all := bytes.Join(chunks, nil)
		frame := func(audio []byte, status int) structure.Frame {
			extra := ""
			if status == 2 {
				extra = `,"extra_info":{"audio_length":1200,"usage_characters":7,"audio_format":"mp3"}`
			}
			return structure.Frame{Data: []byte(fmt.Sprintf(`{"data":{"audio":%q,"status":%d}%s,"trace_id":"t","base_resp":{"status_code":0,"status_msg":""}}`, hex.EncodeToString(audio), status, extra))}
		}
		var frames []structure.Frame
		final := []byte(nil)
		switch {
		case onlyFinal:
			final = all
		case aggregated:
			final = all
			fallthrough
		default:
			for _, chunk := range chunks {
				frames = append(frames, frame(chunk, 1))
			}
		}
		frames = append(frames, frame(final, 2))
		got := decodeSpeechFrames(rt, s, frames)
		if !bytes.Equal(bytes.Join(got.chunks, nil), all) {
			rt.Fatalf("decoded %d bytes, want %d (aggregated=%v only_final=%v)", len(bytes.Join(got.chunks, nil)), len(all), aggregated, onlyFinal)
		}
		if got.done != 1 || !got.doneLast || gjson.GetBytes(got.usage, "usage_characters").Int() != 7 {
			rt.Fatalf("terminal frame: done=%d last=%v usage=%s", got.done, got.doneLast, got.usage)
		}
	})
}

var transcriptionStreamCodecs = []string{"openai_transcription", "mistral_transcription"}

func transcriptionClientCall(codec string) structure.Call {
	call := structure.Call{Model: "lamp-transcribe"}
	if codec == "openai_transcription" {
		call.Request = transcribeForm("model", "lamp-transcribe", "response_format", "diarized_json", "stream", "true")
	}
	return call
}

type decodedTranscript struct {
	text     string
	language string
	segments []audioformat.Span
	final    *audioformat.Transcript
	finals   int
	lastDone bool
}

func decodeTranscriptFrames(rt *rapid.T, s audioformat.TranscriptionStream, frames []structure.Frame) decodedTranscript {
	dec := s.NewDecoder()
	var out decodedTranscript
	for i, f := range frames {
		ev, err := dec.Decode(f.Event, string(f.Data))
		if err != nil {
			rt.Fatalf("decode frame %d (%s %s): %v", i, f.Event, f.Data, err)
		}
		out.text += ev.Delta
		if ev.Language != "" {
			out.language = ev.Language
		}
		out.segments = append(out.segments, ev.Segments...)
		if ev.Final != nil {
			out.final = ev.Final
			out.finals++
			out.lastDone = i == len(frames)-1
		}
	}
	return out
}

func encodeTranscriptFrames(rt *rapid.T, s audioformat.TranscriptionStream, codec, language string, deltas []string, segments []audioformat.Span, final audioformat.Transcript) []structure.Frame {
	enc := s.NewEncoder(transcriptionClientCall(codec))
	var frames []structure.Frame
	add := func(fs []structure.Frame, err error) {
		if err != nil {
			rt.Fatalf("encode %s frame: %v", codec, err)
		}
		frames = append(frames, fs...)
	}
	add(enc.Language(language))
	for _, delta := range deltas {
		add(enc.Delta(delta))
	}
	for _, segment := range segments {
		add(enc.Segment(segment))
	}
	add(enc.Done(final))
	return frames
}

func checkTranscriptFrameShape(rt *rapid.T, codec string, frames []structure.Frame) {
	for i, f := range frames {
		last := i == len(frames)-1
		if !gjson.ValidBytes(f.Data) || bytes.ContainsAny(f.Data, "\r\n") {
			rt.Fatalf("%s frame %d: data is not one line of JSON: %s", codec, i, f.Data)
		}
		d := gjson.ParseBytes(f.Data)
		kind := d.Get("type").String()
		switch codec {
		case "openai_transcription":
			if f.Event != "" {
				rt.Fatalf("openai frame %d carries an SSE event name %q", i, f.Event)
			}
			switch kind {
			case "transcript.text.delta":
				if d.Get("delta").Type != gjson.String {
					rt.Fatalf("openai delta frame %d: %s", i, f.Data)
				}
			case "transcript.text.segment":
				for _, field := range []string{"id", "text", "speaker"} {
					if d.Get(field).Type != gjson.String {
						rt.Fatalf("openai segment frame %d misses %s: %s", i, field, f.Data)
					}
				}
				if d.Get("start").Type != gjson.Number || d.Get("end").Type != gjson.Number {
					rt.Fatalf("openai segment frame %d: %s", i, f.Data)
				}
			case "transcript.text.done":
				if d.Get("text").Type != gjson.String || !last {
					rt.Fatalf("openai done frame %d: %s", i, f.Data)
				}
				if u := d.Get("usage"); u.Exists() && (u.Get("type").String() != "tokens" || u.Get("input_tokens").Type != gjson.Number || u.Get("output_tokens").Type != gjson.Number || u.Get("total_tokens").Type != gjson.Number) {
					rt.Fatalf("openai done usage is not the token variant: %s", f.Data)
				}
			default:
				rt.Fatalf("openai frame %d has an undocumented type: %s", i, f.Data)
			}
		case "mistral_transcription":
			if f.Event != kind {
				rt.Fatalf("mistral frame %d: event %q differs from data.type: %s", i, f.Event, f.Data)
			}
			if d.Get("message").Exists() || d.Get("detail").Exists() {
				rt.Fatalf("mistral frame %d carries an error field: %s", i, f.Data)
			}
			switch kind {
			case "transcription.language":
				if len(d.Get("audio_language").String()) != 2 {
					rt.Fatalf("mistral language frame %d: %s", i, f.Data)
				}
			case "transcription.text.delta":
				if d.Get("text").Type != gjson.String {
					rt.Fatalf("mistral delta frame %d: %s", i, f.Data)
				}
			case "transcription.segment":
				if d.Get("text").Type != gjson.String || d.Get("start").Type != gjson.Number || d.Get("end").Type != gjson.Number {
					rt.Fatalf("mistral segment frame %d: %s", i, f.Data)
				}
			case "transcription.done":
				lang := d.Get("language")
				if d.Get("model").Type != gjson.String || d.Get("text").Type != gjson.String || !d.Get("usage").IsObject() || !lang.Exists() ||
					(lang.Type != gjson.Null && len(lang.String()) != 2) || !last {
					rt.Fatalf("mistral done frame %d: %s", i, f.Data)
				}
				for _, field := range []string{"prompt_tokens", "completion_tokens", "total_tokens"} {
					if d.Get("usage."+field).Type != gjson.Number {
						rt.Fatalf("mistral done usage misses %s: %s", field, f.Data)
					}
				}
			default:
				rt.Fatalf("mistral frame %d has an undocumented event: %q", i, f.Event)
			}
		}
	}
}

func TestPropertyTranscriptionStreamTranslatesBetweenFormats(t *testing.T) {
	eng := convert.NewDefault()
	streams := map[string]audioformat.TranscriptionStream{}
	for _, id := range transcriptionStreamCodecs {
		codec, err := eng.Codec(id)
		require.NoError(t, err)
		s, ok := codec.TranscriptionStream()
		require.True(t, ok, id)
		streams[id] = s
	}
	words := []string{"teapot", "lamp", "book", "kettle", "shelf", "window"}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(transcriptionStreamCodecs).Draw(rt, "upstream")
		dst := rapid.SampledFrom(transcriptionStreamCodecs).Draw(rt, "client")
		n := rapid.IntRange(1, 5).Draw(rt, "segments")
		var deltas []string
		var segments []audioformat.Span
		for i := range n {
			word := rapid.SampledFrom(words).Draw(rt, fmt.Sprintf("word_%d", i))
			delta := word
			if i > 0 {
				delta = " " + word
			}
			deltas = append(deltas, delta)
			segments = append(segments, audioformat.Span{Text: word, Start: float64(i) * 1.5, End: float64(i)*1.5 + 1.25, Speaker: rapid.SampledFrom([]string{"A", "B"}).Draw(rt, fmt.Sprintf("speaker_%d", i))})
		}
		text := strings.Join(deltas, "")
		prompt := int64(rapid.IntRange(1, 300).Draw(rt, "prompt_tokens"))
		completion := int64(rapid.IntRange(1, 300).Draw(rt, "completion_tokens"))
		usage := json.RawMessage(fmt.Sprintf(`{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}`, prompt, completion, prompt+completion))

		upstreamFrames := encodeTranscriptFrames(rt, streams[src], src, "en", deltas, segments, audioformat.Transcript{Text: text, Language: "en", Segments: segments, Usage: usage})
		checkTranscriptFrameShape(rt, src, upstreamFrames)
		upstream := decodeTranscriptFrames(rt, streams[src], upstreamFrames)
		if upstream.finals != 1 || !upstream.lastDone {
			rt.Fatalf("%s upstream stream: finals=%d last=%v", src, upstream.finals, upstream.lastDone)
		}
		if upstream.text != text || upstream.final.Text != text {
			rt.Fatalf("%s upstream stream: text=%q final=%q, want %q", src, upstream.text, upstream.final.Text, text)
		}

		final := *upstream.final
		if len(final.Segments) == 0 {
			final.Segments = upstream.segments
		}
		clientFrames := encodeTranscriptFrames(rt, streams[dst], dst, upstream.language, deltas, upstream.segments, final)
		checkTranscriptFrameShape(rt, dst, clientFrames)
		client := decodeTranscriptFrames(rt, streams[dst], clientFrames)
		if client.finals != 1 || !client.lastDone {
			rt.Fatalf("%s → %s: finals=%d last=%v", src, dst, client.finals, client.lastDone)
		}
		if client.text != text || client.final.Text != text {
			rt.Fatalf("%s → %s: text=%q final=%q, want %q", src, dst, client.text, client.final.Text, text)
		}
		if len(client.segments) != len(segments) {
			rt.Fatalf("%s → %s: %d segment frames, want %d", src, dst, len(client.segments), len(segments))
		}
		for i, want := range segments {
			if client.segments[i] != want {
				rt.Fatalf("%s → %s: segment %d is %+v, want %+v", src, dst, i, client.segments[i], want)
			}
		}
		if src == "mistral_transcription" && dst == "openai_transcription" {
			in, out, total, ok := audioformat.TokenUsage(client.final.Usage)
			if !ok || in != prompt || out != completion || total != prompt+completion {
				rt.Fatalf("mistral → openai: usage %s, want %d/%d", client.final.Usage, prompt, completion)
			}
		}
	})
}

func TestOpenAITranscriptionStreamSegmentsOnlyForDiarizedJSON(t *testing.T) {
	codec := audioCodec(t, "openai_transcription")
	s, ok := codec.TranscriptionStream()
	require.True(t, ok)
	span := audioformat.Span{Text: "the lamp is on", Start: 0.5, End: 2, Speaker: "A"}

	plain := s.NewEncoder(structure.Call{Request: transcribeForm("model", "lamp-transcribe", "stream", "true")})
	frames, err := plain.Segment(span)
	require.NoError(t, err)
	require.Empty(t, frames)

	diarized := s.NewEncoder(structure.Call{Request: transcribeForm("model", "lamp-transcribe", "response_format", "diarized_json")})
	frames, err = diarized.Segment(span)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	require.JSONEq(t, `{"type":"transcript.text.segment","id":"seg_0","start":0.5,"end":2,"text":"the lamp is on","speaker":"A"}`, string(frames[0].Data))

	done, err := plain.Done(audioformat.Transcript{Text: "the lamp is on", Usage: json.RawMessage(`{"type":"duration","seconds":2}`)})
	require.NoError(t, err)
	require.Equal(t, `{"type":"transcript.text.done","text":"the lamp is on"}`, string(done[0].Data))
}

func TestAudioStreamDecodersReportUpstreamErrorFrames(t *testing.T) {
	eng := convert.NewDefault()
	for _, tc := range []struct {
		codec, event, data string
	}{
		{"openai_speech", "error", `{"type":"error","error":{"message":"the teapot is empty","type":"server_error"}}`},
		{"mistral_speech", "", `{"object":"error","message":"the lamp is off","type":"invalid_request_error"}`},
		{"minimax_speech", "", `{"base_resp":{"status_code":1004,"status_msg":"authentication failed"}}`},
		{"dashscope_speech", "error", `{"code":"InvalidParameter","message":"voice not found","request_id":"r"}`},
		{"volcspeech_speech", "153", `{"code":45000000,"message":"speaker permission denied","data":null}`},
	} {
		t.Run(tc.codec, func(t *testing.T) {
			_, err := speechStreamOf(t, eng, tc.codec).NewDecoder().Decode(tc.event, tc.data)
			require.Error(t, err)
		})
	}
	for _, tc := range []struct {
		codec, data string
	}{
		{"openai_transcription", `{"type":"error","error":{"message":"the book is closed"}}`},
		{"mistral_transcription", `{"detail":[{"msg":"the shelf is full"}]}`},
	} {
		t.Run(tc.codec, func(t *testing.T) {
			s, ok := audioCodec(t, tc.codec).TranscriptionStream()
			require.True(t, ok)
			_, err := s.NewDecoder().Decode("", tc.data)
			require.Error(t, err)
		})
	}
}

func TestSelectStreamingOnAudioRequests(t *testing.T) {
	client := jsonWire(`{"model":"lamp-tts","input":"the teapot is warm","voice":"alloy","response_format":"mp3"}`)
	streaming := func(codec, endpoint, model string) *structure.Wire {
		_, wire := speechHop(t, "volcspeech_speech", "volcspeech.audio.speech", jsonWire(`{"user":{"uid":"u"},"req_params":{"text":"the teapot is warm","speaker":"alloy","audio_params":{"format":"mp3"}}}`), codec, endpoint, model)
		require.NoError(t, audioCodec(t, codec).SelectStreaming(structure.Call{Model: model, Endpoint: endpoint, ClientCodec: "volcspeech_speech"}, wire))
		return wire
	}
	openai := streaming("openai_speech", "openai.audio.speech", "gpt-4o-mini-tts")
	require.Equal(t, "sse", gjson.GetBytes(openai.Body, "stream_format").String())
	require.Equal(t, "mp3", gjson.GetBytes(openai.Body, "response_format").String())

	minimax := streaming("minimax_speech", "minimax.audio.speech", "speech-2.8-hd")
	require.True(t, gjson.GetBytes(minimax.Body, "stream").Bool())
	require.True(t, gjson.GetBytes(minimax.Body, "stream_options.exclude_aggregated_audio").Bool())
	require.Equal(t, "hex", gjson.GetBytes(minimax.Body, "output_format").String(), "T2aV2Req.output_format: in streaming only hex is supported")

	mistral := streaming("mistral_speech", "mistral.audio.speech", "voxtral-mini-tts")
	require.True(t, gjson.GetBytes(mistral.Body, "stream").Bool())

	_, dashscope := speechHop(t, "openai_speech", "openai.audio.speech", client, "dashscope_speech", "dashscope.audio.speech", "qwen3-tts-flash")
	require.NoError(t, audioCodec(t, "dashscope_speech").SelectStreaming(structure.Call{Endpoint: "dashscope.audio.speech"}, dashscope))
	require.Equal(t, "enable", dashscope.Header.Get("X-DashScope-SSE"))

	_, volc := speechHop(t, "openai_speech", "openai.audio.speech", client, "volcspeech_speech", "volcspeech.audio.speech", "seed-tts-2.0")
	before := string(volc.Body)
	require.NoError(t, audioCodec(t, "volcspeech_speech").SelectStreaming(structure.Call{Endpoint: "volcspeech.audio.speech"}, volc))
	require.Equal(t, before, string(volc.Body))

	req := openAITranscription(t, false, "model", "lamp-transcribe", "stream", "true")
	for _, target := range []struct{ codec, endpoint string }{
		{"mistral_transcription", "mistral.audio.transcribe"},
		{"openai_transcription", "openai.audio.transcribe"},
	} {
		wire, _, err := encodeTranscription(t, target.codec, target.endpoint, "voxtral-mini", req)
		require.NoError(t, err)
		_, had := wire.Form.Value("stream")
		require.False(t, had, "the non-streaming request has no stream field")
		require.NoError(t, audioCodec(t, target.codec).SelectStreaming(structure.Call{Endpoint: target.endpoint}, wire))
		require.Equal(t, []string{"true"}, wire.Form.Values("stream"))
	}
}

func TestOpenAIAudioModelsThatDoNotStream(t *testing.T) {
	speech := speechStreamOf(t, convert.NewDefault(), "openai_speech")
	for model, want := range map[string]bool{"tts-1": false, "tts-1-hd": false, "tts-1-1106": false, "gpt-4o-mini-tts": true} {
		require.Equal(t, want, speech.Upstream(model), model)
	}
	transcription, ok := audioCodec(t, "openai_transcription").TranscriptionStream()
	require.True(t, ok)
	require.False(t, transcription.Upstream("whisper-1"))
	require.True(t, transcription.Upstream("gpt-4o-mini-transcribe"))
}

func TestAudioFormatsWithoutStreamForm(t *testing.T) {
	for _, id := range []string{"elevenlabs_speech", "deepgram_speech", "xai_speech", "polly_speech"} {
		_, ok := audioCodec(t, id).SpeechStream()
		require.False(t, ok, id)
	}
	for _, id := range []string{"elevenlabs_transcription", "deepgram_transcription", "xai_transcription", "assemblyai_transcription"} {
		_, ok := audioCodec(t, id).TranscriptionStream()
		require.False(t, ok, id)
	}
}
