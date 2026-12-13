// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package requestfacts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"mime/multipart"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestJSONFeatures(t *testing.T) {
	ep := catalog.MustEndpoint("openai.conversation.chat_completions.create")
	body := []byte(`{"model":"gpt-5","stream":true,"tools":[{"type":"function"}],"messages":[{"role":"user","content":[{"type":"text","text":"hi"},{"type":"image_url","image_url":{"url":"data:"}}]}]}`)
	res, err := Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Body: body}, Options{})
	require.NoError(t, err)
	model, ok := res.Facts.String(catgen.RequestFeatureFeatureModel)
	require.True(t, ok)
	require.Equal(t, "gpt-5", model)
	require.True(t, res.Facts.Bool(catgen.RequestFeatureFeatureStream))
	require.True(t, res.Facts.Bool(catgen.RequestFeatureFeatureTools))
	require.True(t, res.Stream)

	res, err = Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Body: []byte(`{"messages":[]}`)}, Options{})
	require.NoError(t, err)
	_, ok = res.Facts.String(catgen.RequestFeatureFeatureModel)
	require.False(t, ok)
	require.False(t, res.Stream)

	_, err = Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Body: []byte(`{`)}, Options{})
	require.ErrorIs(t, err, ErrMalformedRequest)
}

func TestEvaluationAndModerationFeatures(t *testing.T) {
	extract := func(t *testing.T, endpoint, body string) catalog.Facts {
		t.Helper()
		res, err := Extract(context.Background(), Request{Endpoint: catalog.MustEndpoint(endpoint), ContentType: "application/json", Body: []byte(body)}, Options{})
		require.NoError(t, err)
		return res.Facts
	}
	wantInt := func(t *testing.T, facts catalog.Facts, feature catgen.RequestFeatureFeature, want int64) {
		t.Helper()
		got, ok := facts.Int(feature)
		require.True(t, ok, feature)
		require.Equal(t, want, got, feature)
	}

	decisions := extract(t, "openai.evaluation.create", `{"model":"gpt-6-luna","input":[{"role":"user","content":[
		{"type":"input_text","text":"is this a cat"},{"type":"input_image","image_url":"data:image/png;base64,AAAA"},{"type":"input_image","image_url":"data:image/png;base64,BBBB"}]}],
		"questions":[{"type":"predicate","instructions":"a cat"},{"type":"choice","choices":[{"value":"a"},{"value":"b"}]},{"type":"score","levels":[{"label":"low"},{"label":"high"}]}]}`)
	model, ok := decisions.String(catgen.RequestFeatureFeatureModel)
	require.True(t, ok)
	require.Equal(t, "gpt-6-luna", model)
	require.True(t, decisions.Bool(catgen.RequestFeatureFeatureImageInput))
	wantInt(t, decisions, catgen.RequestFeatureFeatureDecisionImages, 2)
	wantInt(t, decisions, catgen.RequestFeatureFeatureDecisionQuestions, 3)

	textOnly := extract(t, "openai.evaluation.create", `{"model":"gpt-6-luna","input":"plain text","questions":[{"type":"predicate","instructions":"x"}]}`)
	require.False(t, textOnly.Bool(catgen.RequestFeatureFeatureImageInput))
	_, ok = textOnly.Int(catgen.RequestFeatureFeatureDecisionImages)
	require.False(t, ok)
	wantInt(t, textOnly, catgen.RequestFeatureFeatureDecisionQuestions, 1)

	systemOne := extract(t, "typesafe.evaluation.create", `{"model":"jev-latest","state":{"ticket":"refund"},
		"questions":{"urgent":{"type":"noul","instructions":"urgent?"},"topic":{"type":"choice","criteria":{"billing":"b","other":"o"}}}}`)
	model, ok = systemOne.String(catgen.RequestFeatureFeatureModel)
	require.True(t, ok)
	require.Equal(t, "jev-latest", model)
	wantInt(t, systemOne, catgen.RequestFeatureFeatureDecisionQuestions, 2)

	malformed := extract(t, "typesafe.evaluation.create", `{"model":"jev-latest","state":"x","questions":["a","b"]}`)
	_, ok = malformed.Int(catgen.RequestFeatureFeatureDecisionQuestions)
	require.False(t, ok)

	wantInt(t, extract(t, "openai.moderation.create", `{"input":"one text"}`), catgen.RequestFeatureFeatureModerationInputs, 1)
	multi := extract(t, "openai.moderation.create", `{"model":"omni-moderation-latest","input":[{"type":"text","text":"a"},{"type":"image_url","image_url":{"url":"https://x/y.png"}}]}`)
	wantInt(t, multi, catgen.RequestFeatureFeatureModerationInputs, 2)
	require.True(t, multi.Bool(catgen.RequestFeatureFeatureImageInput))
	wantInt(t, extract(t, "mistral.moderation.create", `{"model":"mistral-moderation-latest","input":["a","b","c"]}`), catgen.RequestFeatureFeatureModerationInputs, 3)
	chat := extract(t, "mistral.moderation.create~chat", `{"model":"mistral-moderation-latest","input":[{"role":"user","content":"hi"}]}`)
	model, ok = chat.String(catgen.RequestFeatureFeatureModel)
	require.True(t, ok)
	require.Equal(t, "mistral-moderation-latest", model)
}

func TestPathParamModel(t *testing.T) {
	ep := catalog.MustEndpoint("google.conversation.gemini_generate_content.create")
	res, err := Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Body: []byte(`{"contents":[]}`), PathVars: map[string]string{"model": "gemini-2.5-pro"}}, Options{})
	require.NoError(t, err)
	model, ok := res.Facts.String(catgen.RequestFeatureFeatureModel)
	require.True(t, ok)
	require.Equal(t, "gemini-2.5-pro", model)
}

func wav(millis int) []byte {
	const rate = 8000
	samples := rate * millis / 1000
	var buf bytes.Buffer
	data := make([]byte, samples*2)
	for i := 0; i < samples; i++ {
		v := int16(math.Sin(float64(i)/8) * 8000)
		binary.LittleEndian.PutUint16(data[i*2:], uint16(v))
	}
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36+len(data)))
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(rate))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(rate*2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(2))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	return buf.Bytes()
}

func ffprobeMillis(t *testing.T) Prober {
	path, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("ffprobe is not installed")
	}
	dir := t.TempDir()
	return func(ctx context.Context, data []byte) (int64, error) {
		f := filepath.Join(dir, "probe.bin")
		if err := os.WriteFile(f, data, 0o600); err != nil {
			return 0, err
		}
		out, err := exec.CommandContext(ctx, path, "-v", "error", "-print_format", "json", "-show_format", f).Output()
		if err != nil {
			return 0, err
		}
		var parsed struct {
			Format struct {
				Duration string `json:"duration"`
			} `json:"format"`
		}
		if err := json.Unmarshal(out, &parsed); err != nil {
			return 0, err
		}
		sec, err := strconv.ParseFloat(parsed.Format.Duration, 64)
		if err != nil {
			return 0, err
		}
		return int64(math.Round(sec * 1000)), nil
	}
}

func TestMultipartTranscription(t *testing.T) {
	prober := ffprobeMillis(t)
	ep := catalog.MustEndpoint("openai.audio.transcribe")
	audio := wav(1500)
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	require.NoError(t, w.WriteField("model", "whisper-1"))
	require.NoError(t, w.WriteField("stream", "true"))
	fw, err := w.CreateFormFile("file", "speech.wav")
	require.NoError(t, err)
	_, err = fw.Write(audio)
	require.NoError(t, err)
	require.NoError(t, w.Close())

	res, err := Extract(context.Background(), Request{Endpoint: ep, ContentType: w.FormDataContentType(), BodyStream: bytes.NewReader(body.Bytes())}, Options{MeasureMedia: true, Prober: prober})
	require.NoError(t, err)
	model, _ := res.Facts.String(catgen.RequestFeatureFeatureModel)
	require.Equal(t, "whisper-1", model)
	size, ok := res.Facts.Int(catgen.RequestFeatureFeatureAudioFileBytes)
	require.True(t, ok)
	require.Equal(t, int64(len(audio)), size)
	millis, ok := res.Facts.Int(catgen.RequestFeatureFeatureAudioInputMillis)
	require.True(t, ok)
	require.Equal(t, int64(1500), millis)
	require.Len(t, res.Files, 1)
	sum := sha256.Sum256(audio)
	require.Equal(t, hex.EncodeToString(sum[:]), res.Files[0].SHA256)
	require.Equal(t, "speech.wav", res.Files[0].Filename)
	require.True(t, res.Facts.Bool(catgen.RequestFeatureFeatureStream))

	_, err = Extract(context.Background(), Request{Endpoint: ep, ContentType: w.FormDataContentType(), Body: body.Bytes()}, Options{MeasureMedia: true})
	require.ErrorIs(t, err, ErrNoProber)

	res, err = Extract(context.Background(), Request{Endpoint: ep, ContentType: w.FormDataContentType(), Body: body.Bytes()}, Options{})
	require.NoError(t, err)
	_, ok = res.Facts.Int(catgen.RequestFeatureFeatureAudioInputMillis)
	require.False(t, ok)
	size, ok = res.Facts.Int(catgen.RequestFeatureFeatureAudioFileBytes)
	require.True(t, ok)
	require.Equal(t, int64(len(audio)), size)

	res, err = Extract(context.Background(), Request{Endpoint: ep, ContentType: w.FormDataContentType(), Body: body.Bytes()}, Options{MeasureMedia: true, Prober: prober, MaxProbeBytes: 100})
	require.NoError(t, err)
	_, ok = res.Facts.Int(catgen.RequestFeatureFeatureAudioInputMillis)
	require.False(t, ok)
	require.Error(t, res.Files[0].ProbeErr)

	_, err = Extract(context.Background(), Request{Endpoint: ep, ContentType: w.FormDataContentType(), Body: body.Bytes()}, Options{MaxFieldBytes: 2})
	require.ErrorIs(t, err, ErrFieldTooLarge)
}

func TestJSONOrMultipartFeatures(t *testing.T) {
	ep := catalog.MustEndpoint("openai.video.generate")
	want := map[catgen.RequestFeatureFeature]string{
		catgen.RequestFeatureFeatureModel:           "sora-2",
		catgen.RequestFeatureFeatureVideoDuration:   "8",
		catgen.RequestFeatureFeatureVideoResolution: "1280x720",
	}
	check := func(t *testing.T, res Result) {
		t.Helper()
		for feature, value := range want {
			got, ok := res.Facts.String(feature)
			require.True(t, ok, "feature %s", feature)
			require.Equal(t, value, got, "feature %s", feature)
		}
	}
	res, err := Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Body: []byte(`{"model":"sora-2","prompt":"a lighthouse","seconds":"8","size":"1280x720"}`)}, Options{})
	require.NoError(t, err)
	check(t, res)

	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	for _, field := range [][2]string{{"model", "sora-2"}, {"prompt", "a lighthouse"}, {"seconds", "8"}, {"size", "1280x720"}} {
		require.NoError(t, w.WriteField(field[0], field[1]))
	}
	fw, err := w.CreateFormFile("input_reference", "frame.png")
	require.NoError(t, err)
	_, err = fw.Write([]byte("\x89PNG frame"))
	require.NoError(t, err)
	require.NoError(t, w.Close())
	res, err = Extract(context.Background(), Request{Endpoint: ep, ContentType: w.FormDataContentType(), Body: body.Bytes()}, Options{})
	require.NoError(t, err)
	check(t, res)
}

func TestImageEditFeaturesMatchAcrossBodyKinds(t *testing.T) {
	ep := catalog.MustEndpoint("openai.image.edit")
	want := map[catgen.RequestFeatureFeature]string{
		catgen.RequestFeatureFeatureModel:        "gpt-image-2",
		catgen.RequestFeatureFeatureImageCount:   "2",
		catgen.RequestFeatureFeatureImageSize:    "1536x1024",
		catgen.RequestFeatureFeatureImageQuality: "high",
	}
	multipartBody := func(stream string) ([]byte, string) {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		fields := [][2]string{{"model", "gpt-image-2"}, {"prompt", "make it blue"}, {"n", "2"}, {"size", "1536x1024"}, {"quality", "high"}}
		if stream != "" {
			fields = append(fields, [2]string{"stream", stream})
		}
		for _, field := range fields {
			require.NoError(t, w.WriteField(field[0], field[1]))
		}
		fw, err := w.CreateFormFile("image[]", "cube.png")
		require.NoError(t, err)
		_, err = fw.Write([]byte("\x89PNG cube"))
		require.NoError(t, err)
		require.NoError(t, w.Close())
		return body.Bytes(), w.FormDataContentType()
	}
	jsonBody := func(stream string) ([]byte, string) {
		body := `{"model":"gpt-image-2","prompt":"make it blue","n":2,"size":"1536x1024","quality":"high","images":[{"image_url":"https://example.com/cube.png"},{"file_id":"file-abc123"}]`
		if stream != "" {
			body += `,"stream":` + stream
		}
		return []byte(body + "}"), "application/json"
	}
	for name, build := range map[string]func(string) ([]byte, string){"json": jsonBody, "multipart": multipartBody} {
		t.Run(name, func(t *testing.T) {
			for stream, streaming := range map[string]bool{"": false, "false": false, "true": true} {
				body, contentType := build(stream)
				res, err := Extract(context.Background(), Request{Endpoint: ep, ContentType: contentType, Body: body}, Options{})
				require.NoError(t, err)
				for feature, value := range want {
					got, ok := res.Facts.String(feature)
					require.True(t, ok, "feature %s", feature)
					require.Equal(t, value, got, "feature %s", feature)
				}
				require.Equal(t, streaming, res.Stream, "stream=%q", stream)
				require.Equal(t, streaming, res.Facts.Bool(catgen.RequestFeatureFeatureStream), "stream fact, stream=%q", stream)
			}
		})
	}
}

func TestBinaryBody(t *testing.T) {
	prober := ffprobeMillis(t)
	ep := catalog.MustEndpoint("deepgram.audio.transcribe")
	audio := wav(2000)
	res, err := Extract(context.Background(), Request{Endpoint: ep, ContentType: "audio/wav", Body: audio, Query: map[string][]string{"model": {"nova-3"}}}, Options{MeasureMedia: true, Prober: prober})
	require.NoError(t, err)
	size, ok := res.Facts.Int(catgen.RequestFeatureFeatureAudioFileBytes)
	require.True(t, ok)
	require.Equal(t, int64(len(audio)), size)
	millis, ok := res.Facts.Int(catgen.RequestFeatureFeatureAudioInputMillis)
	require.True(t, ok)
	require.Equal(t, int64(2000), millis)
	model, _ := res.Facts.String(catgen.RequestFeatureFeatureModel)
	require.Equal(t, "nova-3", model)
}

func TestBinaryEndpointJSONBodyHasNoFileFacts(t *testing.T) {
	ep := catalog.MustEndpoint("deepgram.audio.transcribe")
	res, err := Extract(context.Background(), Request{Endpoint: ep, ContentType: "application/json", Body: []byte(`{"url":"https://example.com/a.wav"}`), Query: map[string][]string{"model": {"nova-3"}}},
		Options{MeasureMedia: true, Prober: ffprobeMillis(t)})
	require.NoError(t, err)
	_, ok := res.Facts.Int(catgen.RequestFeatureFeatureAudioFileBytes)
	require.False(t, ok)
	_, ok = res.Facts.Int(catgen.RequestFeatureFeatureAudioInputMillis)
	require.False(t, ok)
	model, _ := res.Facts.String(catgen.RequestFeatureFeatureModel)
	require.Equal(t, "nova-3", model)
}

func TestEveryEndpointFeatureModeIsSupported(t *testing.T) {
	for i := range catgen.Endpoints {
		ep := &catgen.Endpoints[i]
		for j := range ep.RequestFeatures {
			f := &ep.RequestFeatures[j]
			switch f.Source {
			case catgen.RequestFeatureSourceBody:

				if ep.RequestBodyKind != catgen.EndpointRequestBodyKindBinary && slices.Contains([]catgen.RequestFeatureExtract{catgen.RequestFeatureExtractFileBytes, catgen.RequestFeatureExtractMediaDurationMillis}, f.Extract) {
					require.Equal(t, catgen.EndpointRequestBodyKindJSON, ep.RequestBodyKind, "%s %s", ep.Key, f.Feature)
					for _, p := range f.Paths {
						require.NotEqual(t, "$", p.Path, "%s %s", ep.Key, f.Feature)
					}
				}
			case catgen.RequestFeatureSourcePathParam, catgen.RequestFeatureSourceQuery, catgen.RequestFeatureSourceHeader:
				require.Contains(t, []catgen.RequestFeatureExtract{catgen.RequestFeatureExtractValue, catgen.RequestFeatureExtractExists, catgen.RequestFeatureExtractNonEmpty, catgen.RequestFeatureExtractTruthy, catgen.RequestFeatureExtractContains, catgen.RequestFeatureExtractCharCount, catgen.RequestFeatureExtractCharCountHanDouble}, f.Extract, "%s %s", ep.Key, f.Feature)
			}
		}
	}
}
