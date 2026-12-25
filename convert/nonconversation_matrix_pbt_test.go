// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/audioformat"
	"github.com/CCH-HQ/llm-routing-core/convert/mediatask"
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type pbtEndpointSpec struct {
	codec, endpoint, model string
	singleOnly, noDims     bool

	dimValues []int
}

var pbtBenignPhrases = []string{
	"sunny alpine meadow", "ceramic teapot sketch", "cosine wave integral",
	"gentle autumn breeze", "granite mountain ridge", "fibonacci spiral curve",
}

func pbtText(rt *rapid.T, label string) string {
	phrase := rapid.SampledFrom(pbtBenignPhrases).Draw(rt, label+"_phrase")
	n := rapid.IntRange(1, 999).Draw(rt, label+"_num")
	return fmt.Sprintf("%s %d", phrase, n)
}

func pbtCodec(rt *rapid.T, id string) *convert.Codec {
	c, err := convert.Default().Codec(id)
	if err != nil {
		rt.Fatalf("codec %s: %v", id, err)
	}
	return c
}

func pbtWire(body []byte) *structure.Wire {
	return &structure.Wire{Body: body, Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}}
}

var pbtEmbeddingSpecs = []pbtEndpointSpec{
	{codec: "openai_embedding", endpoint: "openai.embedding.create", model: "text-embedding-3-small"},
	{codec: "azure_inference_embedding", endpoint: "azure_inference.embedding.create", model: "text-embedding-3-small"},
	{codec: "google_embedding", endpoint: "google.embedding.batch_create", model: "gemini-embedding-001"},
	{codec: "google_embedding", endpoint: "google.embedding.batch_create~v1", model: "gemini-embedding-001"},
	{codec: "google_embedding", endpoint: "google.embedding.create", model: "gemini-embedding-001", singleOnly: true},
	{codec: "google_embedding", endpoint: "google.embedding.create~v1", model: "gemini-embedding-001", singleOnly: true},
	{codec: "google_embedding", endpoint: "google.embedding.create~vertex", model: "gemini-embedding-001", singleOnly: true},
	{codec: "google_embedding", endpoint: "google.embedding.create~vertex_predict", model: "text-embedding-005"},
	{codec: "mistral_embedding", endpoint: "mistral.embedding.create", model: "mistral-embed"},
	{codec: "jina_embedding", endpoint: "jina.embedding.create", model: "jina-embeddings-v3"},
	{codec: "voyage_embedding", endpoint: "voyage.embedding.create", model: "voyage-3"},
	{codec: "voyage_embedding", endpoint: "voyage.embedding.create~multimodal", model: "voyage-multimodal-3", noDims: true},
	{codec: "voyage_embedding", endpoint: "voyage.embedding.create~contextualized", model: "voyage-context-3"},
	{codec: "ark_embedding", endpoint: "ark.embedding.create", model: "doubao-embedding"},

	{codec: "ark_embedding", endpoint: "ark.embedding.create~multimodal", model: "doubao-embedding-vision", singleOnly: true, dimValues: []int{1024, 2048}},
	{codec: "dashscope_embedding", endpoint: "dashscope.embedding.create", model: "text-embedding-v3"},
	{codec: "dashscope_embedding", endpoint: "dashscope.embedding.create~multimodal", model: "multimodal-embedding-v1"},
	{codec: "cohere_embedding", endpoint: "cohere.embedding.create", model: "embed-v4.0"},
}

func TestPropertyEmbeddingRequestMatrix(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		count := rapid.IntRange(1, 3).Draw(rt, "count")
		texts := make([]string, count)
		for i := range texts {
			texts[i] = pbtText(rt, fmt.Sprintf("text_%d", i))
		}
		dim := rapid.SampledFrom([]int{128, 256, 512, 1024}).Draw(rt, "dim")
		src := rapid.SampledFrom(pbtEmbeddingSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtEmbeddingSpecs).Draw(rt, "dst")
		if count > 1 && (src.singleOnly || dst.singleOnly) {
			texts = texts[:1]
		}
		srcEp, err := retrieval.ForEndpoint(src.endpoint)
		if err != nil {
			rt.Fatal(err)
		}
		rawBody, err := srcEp.EncodeEmbedding(&retrieval.EmbeddingRequest{
			Model: src.model, Inputs: retrieval.TextEmbeddingInputs(texts...), Dimensions: &dim,
		}, &structure.Exchange{})
		if err != nil {
			rt.Fatalf("seed %s: %v", src.endpoint, err)
		}
		srcCall := structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(srcCall, pbtWire(rawBody))
		if err != nil {
			rt.Fatalf("decode %s: %v", src.endpoint, err)
		}
		if err := req.Validate(); err != nil {
			rt.Fatalf("validate %s: %v", src.endpoint, err)
		}
		dstCall := structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}
		outWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(dstCall, req)
		if err != nil {
			rt.Fatalf("encode %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outWire)
		if err != nil {
			rt.Fatalf("redecode %s: %v", dst.endpoint, err)
		}
		if len(reReq.Embedding.Values) != len(texts) {
			rt.Fatalf("values len %d != %d", len(reReq.Embedding.Values), len(texts))
		}
		for i := range texts {
			if reReq.Embedding.Values[i] != texts[i] {
				rt.Fatalf("value[%d] = %q, want %q", i, reReq.Embedding.Values[i], texts[i])
			}
		}
		if !src.noDims && !dst.noDims {
			want := pbtNearestDim(pbtNearestDim(dim, src.dimValues), dst.dimValues)
			if reReq.Embedding.Ext == nil || reReq.Embedding.Ext.EmbeddingOptions == nil || reReq.Embedding.Ext.EmbeddingOptions.Dimensions == nil || *reReq.Embedding.Ext.EmbeddingOptions.Dimensions != int64(want) {
				rt.Fatalf("%s -> %s: dimensions %d must arrive as %d", src.endpoint, dst.endpoint, dim, want)
			}
		}
	})
}

func pbtNearestDim(dim int, allowed []int) int {
	best := dim
	for i, v := range allowed {
		if i == 0 || max(v-dim, dim-v) < max(best-dim, dim-best) {
			best = v
		}
	}
	return best
}

func TestPropertyEmbeddingResponseMatrix(t *testing.T) {
	base64Capable := map[string]bool{"openai_embedding": true, "azure_inference_embedding": true, "mistral_embedding": true, "voyage_embedding": true, "ark_embedding": true, "cohere_embedding": true}
	rapid.Check(t, func(rt *rapid.T) {
		count := rapid.IntRange(1, 3).Draw(rt, "count")
		dim := rapid.IntRange(2, 5).Draw(rt, "dim")
		src := rapid.SampledFrom(pbtEmbeddingSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtEmbeddingSpecs).Draw(rt, "dst")
		if count > 1 && (src.singleOnly || dst.singleOnly) {
			count = 1
		}
		vectors := make([]retrieval.EmbeddingVector, count)
		want32 := make([][]float32, count)
		for i := range count {
			f64 := make([]float64, dim)
			f32 := make([]float32, dim)
			for j := range dim {
				v := float32(rapid.IntRange(-200, 200).Draw(rt, fmt.Sprintf("v_%d_%d", i, j))) * 0.125
				f32[j], f64[j] = v, float64(v)
			}
			vectors[i] = retrieval.EmbeddingVector{Index: i, Float: f64}
			want32[i] = f32
		}
		tokens := rapid.Int64Range(1, 600).Draw(rt, "tokens")
		useB64 := rapid.Bool().Draw(rt, "b64")
		srcEnc := retrieval.WireFloat
		if useB64 && base64Capable[src.codec] {
			srcEnc = retrieval.WireBase64
		}
		srcEp, _ := retrieval.ForEndpoint(src.endpoint)
		srcBody, err := srcEp.EncodeResponse(&retrieval.Response{
			ID: "emb-01", Model: src.model, Timestamp: "1760000000",
			Embedding: &retrieval.EmbeddingResult{Vectors: vectors, WireEncoding: srcEnc},
			Usage:     retrieval.Usage{InputTokens: tokens},
		})
		if err != nil {
			rt.Fatalf("seed response %s: %v", src.endpoint, err)
		}
		resp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(srcBody))
		if err != nil {
			rt.Fatalf("decode response %s: %v", src.endpoint, err)
		}
		if err := resp.Validate(); err != nil {
			rt.Fatalf("validate response %s: %v", src.endpoint, err)
		}
		if useB64 && base64Capable[dst.codec] {
			view, err := retrieval.ResponseFromComposite(resp)
			if err != nil {
				rt.Fatal(err)
			}
			view.Embedding.WireEncoding = retrieval.WireBase64
			resp, err = retrieval.ResponseToComposite(view, retrieval.OperationEmbeddingCreate)
			if err != nil {
				rt.Fatal(err)
			}
		}
		outWire, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, resp)
		if err != nil {
			rt.Fatalf("encode response %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		if useB64 && dst.codec == "openai_embedding" {
			gotB64, err := retrieval.DecodeFloat32Base64(gjson.GetBytes(outWire.Body, "data.0.embedding").String())
			if err != nil || fmt.Sprint(gotB64) != fmt.Sprint(want32[0]) {
				rt.Fatalf("base64 vector mismatch: %v vs %v (err=%v)", gotB64, want32[0], err)
			}
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outWire)
		if err != nil {
			rt.Fatalf("redecode response %s: %v", dst.endpoint, err)
		}
		usage, err := reResp.Usage()
		if err != nil || usage.Tokens.InputTokens.Total == nil || *usage.Tokens.InputTokens.Total != tokens {
			rt.Fatalf("%s -> %s tokens = %+v, want %d", src.endpoint, dst.endpoint, usage.Tokens.InputTokens.Total, tokens)
		}
		for i := range count {
			if fmt.Sprint(retrieval.Float32s(reResp.Embedding.Embeddings[i])) != fmt.Sprint(want32[i]) {
				rt.Fatalf("vector[%d] mismatch on %s -> %s", i, src.endpoint, dst.endpoint)
			}
		}
	})
}

var pbtRerankSpecs = []pbtEndpointSpec{
	{codec: "cohere_rerank", endpoint: "cohere.rerank.create", model: "rerank-v3.5"},
	{codec: "cohere_rerank", endpoint: "cohere.rerank.create~v1", model: "rerank-v3.5"},
	{codec: "cohere_rerank", endpoint: "cohere.rerank.create~unversioned", model: "rerank-v3.5"},
	{codec: "jina_rerank", endpoint: "jina.rerank.create", model: "jina-reranker-v2"},
	{codec: "voyage_rerank", endpoint: "voyage.rerank.create", model: "rerank-2"},
	{codec: "dashscope_rerank", endpoint: "dashscope.rerank.create", model: "gte-rerank"},
	{codec: "dashscope_rerank", endpoint: "dashscope.rerank.create~compatible", model: "gte-rerank"},
	{codec: "tei_rerank", endpoint: "tei.rerank.create", model: "bge-reranker"},
}

func TestPropertyRerankRequestAndResponseMatrix(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtRerankSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtRerankSpecs).Draw(rt, "dst")
		query := pbtText(rt, "query")
		docCount := rapid.IntRange(2, 4).Draw(rt, "docs")
		docs := make([]retrieval.RerankItem, docCount)
		for i := range docs {
			docs[i] = retrieval.TextRerankItem(pbtText(rt, fmt.Sprintf("doc_%d", i)))
		}
		topN := rapid.IntRange(1, docCount).Draw(rt, "topN")
		srcEp, _ := retrieval.ForEndpoint(src.endpoint)
		reqBody, err := srcEp.EncodeRerank(&retrieval.RerankRequest{Model: src.model, Query: retrieval.TextRerankItem(query), Documents: docs, TopN: &topN}, &structure.Exchange{})
		if err != nil {
			rt.Fatal(err)
		}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(reqBody))
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode rerank %s: %v", src.endpoint, err)
		}
		outReqWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode rerank %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outReqWire)
		if err != nil || reReq.Reranking.Query != query {
			rt.Fatalf("redecode rerank %s: err=%v query=%q", dst.endpoint, err, reReq.Reranking.Query)
		}
		if src.codec != "tei_rerank" && dst.codec != "tei_rerank" && (reReq.Reranking.TopN == nil || *reReq.Reranking.TopN != int64(topN)) {
			rt.Fatalf("%s -> %s topN = %v, want %d", src.endpoint, dst.endpoint, reReq.Reranking.TopN, topN)
		}
		hits := make([]retrieval.RerankHit, docCount)
		for i := range docCount {
			hits[i] = retrieval.RerankHit{Index: i, Score: math.Round((0.95-float64(i)*0.15)*100) / 100}
		}
		respBody, err := srcEp.EncodeResponse(&retrieval.Response{ID: "rr-1", Model: src.model, Rerank: &retrieval.RerankResult{ID: "rr-1", Results: hits}, Usage: retrieval.Usage{InputTokens: 42, RerankSearchUnits: 1}})
		if err != nil {
			rt.Fatal(err)
		}
		if src.codec == "tei_rerank" && (len(respBody) == 0 || respBody[0] != '[') {
			rt.Fatalf("expected TEI bare array, got %s", respBody)
		}
		resp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(respBody))
		if err != nil || resp.Validate() != nil {
			rt.Fatalf("decode rerank resp %s: %v", src.endpoint, err)
		}
		outRespWire, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, resp)
		if err != nil {
			rt.Fatalf("encode rerank resp %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		if dst.codec == "tei_rerank" && (len(bytes.TrimSpace(outRespWire.Body)) == 0 || bytes.TrimSpace(outRespWire.Body)[0] != '[') {
			rt.Fatalf("expected TEI bare array output, got %s", outRespWire.Body)
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outRespWire)
		if err != nil || len(reResp.Reranking.Ranking) != docCount {
			rt.Fatalf("redecode rerank resp %s: err=%v len=%d", dst.endpoint, err, len(reResp.Reranking.Ranking))
		}
		for i, r := range reResp.Reranking.Ranking {
			if int(r.Index) != hits[i].Index || math.Abs(r.RelevanceScore-hits[i].Score) > 1e-6 {
				rt.Fatalf("hit[%d] = (%d,%v), want (%d,%v)", i, r.Index, r.RelevanceScore, hits[i].Index, hits[i].Score)
			}
		}
	})
}

var pbtSpeechSpecs = []pbtEndpointSpec{
	{codec: "openai_speech", endpoint: "openai.audio.speech", model: "tts-1"},
	{codec: "xai_speech", endpoint: "xai.audio.speech", model: "grok-tts"},
	{codec: "elevenlabs_speech", endpoint: "elevenlabs.audio.speech", model: "eleven_multilingual_v2"},
	{codec: "deepgram_speech", endpoint: "deepgram.audio.speech", model: "aura-2-thalia-en"},
	{codec: "minimax_speech", endpoint: "minimax.audio.speech", model: "speech-2.8-hd"},
	{codec: "mistral_speech", endpoint: "mistral.audio.speech", model: "voxtral-mini-tts"},
	{codec: "dashscope_speech", endpoint: "dashscope.audio.speech", model: "qwen3-tts-flash"},
	{codec: "volcspeech_speech", endpoint: "volcspeech.audio.speech", model: "seed-tts-2.0"},
}

func pbtBuildSpeechReqWire(spec pbtEndpointSpec, text, voice string, speed float64) *structure.Wire {
	switch spec.codec {
	case "openai_speech":
		b, _ := json.Marshal(map[string]any{"input": text, "voice": voice, "response_format": "pcm", "speed": speed})
		return pbtWire(b)
	case "xai_speech":
		b, _ := json.Marshal(map[string]any{"text": text, "voice_id": voice, "output_format": map[string]any{"codec": "pcm", "sample_rate": 24000}})
		return pbtWire(b)
	case "elevenlabs_speech":
		b, _ := json.Marshal(map[string]any{"text": text, "voice_settings": map[string]any{"speed": speed}})
		w := pbtWire(b)
		w.PathParams["voice_id"] = voice
		w.Query.Set("output_format", "pcm_24000")
		return w
	case "deepgram_speech":
		b, _ := json.Marshal(map[string]any{"text": text})
		w := pbtWire(b)
		w.Query.Set("encoding", "linear16")
		w.Query.Set("container", "none")
		w.Query.Set("sample_rate", "24000")
		return w
	case "minimax_speech":
		b, _ := json.Marshal(map[string]any{"text": text, "voice_setting": map[string]any{"voice_id": voice, "speed": speed}, "audio_setting": map[string]any{"format": "pcm", "sample_rate": 24000}, "output_format": "hex"})
		return pbtWire(b)
	case "mistral_speech":
		b, _ := json.Marshal(map[string]any{"input": text, "voice_id": voice, "response_format": "pcm"})
		return pbtWire(b)
	case "dashscope_speech":
		b, _ := json.Marshal(map[string]any{"input": map[string]any{"text": text, "voice": voice}})
		w := pbtWire(b)
		w.Header.Set("X-DashScope-SSE", "enable")
		return w
	default:
		b, _ := json.Marshal(map[string]any{"user": map[string]any{"uid": "u1"}, "req_params": map[string]any{"text": text, "speaker": voice, "audio_params": map[string]any{"format": "pcm", "sample_rate": 24000, "speech_rate": int(math.Round((speed - 1) * 100))}}})
		return pbtWire(b)
	}
}

func pbtBuildSpeechRespWire(codec string, pcm []byte) *structure.Wire {
	b64 := base64.StdEncoding.EncodeToString(pcm)
	switch codec {
	case "minimax_speech":
		return pbtWire([]byte(fmt.Sprintf(`{"data":{"audio":%q,"status":2},"extra_info":{"audio_format":"pcm","audio_sample_rate":24000,"usage_characters":5},"base_resp":{"status_code":0,"status_msg":"success"}}`, hex.EncodeToString(pcm))))
	case "mistral_speech":
		return pbtWire([]byte(fmt.Sprintf(`{"audio_data":%q}`, b64)))
	case "dashscope_speech":
		raw, _ := audioformat.WriteSSE([]structure.Frame{{Data: []byte(fmt.Sprintf(`{"output":{"audio":{"data":%q}}}`, b64))}, {Data: []byte(`{"output":{"finish_reason":"stop"},"usage":{"characters":5}}`)}})
		return &structure.Wire{Binary: raw, Header: http.Header{"Content-Type": {audioformat.SSEMediaType}}, Query: url.Values{}, PathParams: map[string]string{}}
	case "volcspeech_speech":
		raw, _ := audioformat.WriteSSE([]structure.Frame{{Event: "352", Data: []byte(fmt.Sprintf(`{"code":0,"data":%q}`, b64))}, {Event: "152", Data: []byte(`{"code":20000000,"usage":{"text_words":5}}`)}})
		return &structure.Wire{Binary: raw, Header: http.Header{"Content-Type": {audioformat.SSEMediaType}}, Query: url.Values{}, PathParams: map[string]string{}}
	default:
		return &structure.Wire{Binary: pcm, Header: http.Header{"Content-Type": {"audio/pcm;rate=24000"}}, Query: url.Values{}, PathParams: map[string]string{}}
	}
}

func TestPropertyAudioSpeechMatrix(t *testing.T) {
	speedCodecs := map[string]bool{"openai_speech": true, "elevenlabs_speech": true, "minimax_speech": true, "volcspeech_speech": true}
	voiceReq := map[string]bool{"elevenlabs_speech": true, "minimax_speech": true, "mistral_speech": true, "dashscope_speech": true, "volcspeech_speech": true}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtSpeechSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtSpeechSpecs).Draw(rt, "dst")
		text := pbtText(rt, "speech")
		voice := rapid.SampledFrom([]string{"alloy", "coral", "Cherry", "v_calm"}).Draw(rt, "voice")
		speed := float64(rapid.IntRange(75, 150).Draw(rt, "speed")) / 100.0
		srcReqWire := pbtBuildSpeechReqWire(src, text, voice, speed)
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcReqWire)
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode speech %s: %v", src.codec, err)
		}
		if src.codec == "deepgram_speech" && voiceReq[dst.codec] {
			_, _, rejErr := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
			var unsup *structure.UnsupportedError
			if !errors.As(rejErr, &unsup) {
				rt.Fatalf("deepgram -> %s without voice expected UnsupportedError, got %v", dst.codec, rejErr)
			}
			req.Speech.Voice = &voice
		}
		outWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode speech %s -> %s: %v", src.codec, dst.codec, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outWire)
		if err != nil || reReq.Speech.Text != text {
			rt.Fatalf("redecode speech %s: err=%v text=%q", dst.codec, err, reReq.Speech.Text)
		}
		if src.codec != "deepgram_speech" && dst.codec != "deepgram_speech" && (reReq.Speech.Voice == nil || *reReq.Speech.Voice != voice) {
			rt.Fatalf("%s -> %s voice = %v, want %q", src.codec, dst.codec, reReq.Speech.Voice, voice)
		}
		if speedCodecs[src.codec] && speedCodecs[dst.codec] && (reReq.Speech.Speed == nil || math.Abs(*reReq.Speech.Speed-speed) > 0.02) {
			rt.Fatalf("%s -> %s speed = %v, want %v", src.codec, dst.codec, reReq.Speech.Speed, speed)
		}
		nSamples := rapid.IntRange(2, 8).Draw(rt, "samples")
		pcm := make([]byte, nSamples*2)
		for i := range pcm {
			pcm[i] = byte(rapid.IntRange(1, 250).Draw(rt, fmt.Sprintf("pcm_%d", i)))
		}
		resp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Endpoint: src.endpoint, Request: srcReqWire}, pbtBuildSpeechRespWire(src.codec, pcm))
		if err != nil || resp.Validate() != nil {
			rt.Fatalf("decode speech resp %s: %v", src.codec, err)
		}
		dstReqWire := pbtBuildSpeechReqWire(dst, text, voice, speed)
		outResp, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Endpoint: dst.endpoint, Request: dstReqWire}, resp)
		if err != nil {
			rt.Fatalf("encode speech resp %s -> %s: %v", src.codec, dst.codec, err)
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Endpoint: dst.endpoint, Request: dstReqWire}, outResp)
		if err != nil || reResp.Speech.Audio != base64.StdEncoding.EncodeToString(pcm) {
			rt.Fatalf("speech audio mismatch %s -> %s: err=%v", src.codec, dst.codec, err)
		}
	})
}

type pbtTranscriptionSpec struct {
	codec, endpoint, model string
	asyncURL               bool
}

var pbtTranscriptionSpecs = []pbtTranscriptionSpec{
	{codec: "openai_transcription", endpoint: "openai.audio.transcribe", model: "whisper-1"},
	{codec: "xai_transcription", endpoint: "xai.audio.transcribe", model: "grok-stt"},
	{codec: "elevenlabs_transcription", endpoint: "elevenlabs.audio.transcribe", model: "scribe_v1"},
	{codec: "deepgram_transcription", endpoint: "deepgram.audio.transcribe", model: "nova-3"},
	{codec: "mistral_transcription", endpoint: "mistral.audio.transcribe", model: "voxtral-mini-transcribe"},
	{codec: "volcspeech_transcription", endpoint: "volcspeech.audio.transcribe~flash", model: "volc.bigasr.auc_turbo"},
	{codec: "dashscope_transcription", endpoint: "dashscope.audio.transcribe", model: "paraformer-v2", asyncURL: true},
	{codec: "volcspeech_transcription", endpoint: "volcspeech.audio.transcribe", model: "volc.bigasr.auc", asyncURL: true},
	{codec: "assemblyai_transcription", endpoint: "assemblyai.audio.transcribe", model: "universal-3-pro", asyncURL: true},
}

func pbtBuildTranscriptionReqWire(spec pbtTranscriptionSpec, wav []byte, lang string) *structure.Wire {
	switch spec.codec {
	case "deepgram_transcription":
		w := &structure.Wire{Binary: wav, Header: http.Header{"Content-Type": {"audio/wav"}}, Query: url.Values{"language": {lang}}, PathParams: map[string]string{}}
		return w
	case "volcspeech_transcription":
		b, _ := json.Marshal(map[string]any{"user": map[string]any{"uid": "u1"}, "audio": map[string]any{"data": base64.StdEncoding.EncodeToString(wav), "format": "wav", "language": "en-US"}, "request": map[string]any{"model_name": "bigmodel"}})
		return pbtWire(b)
	default:
		f := &structure.Form{}
		langKey := "language"
		if spec.codec == "elevenlabs_transcription" {
			langKey = "language_code"
		}
		f.Add(langKey, lang)
		f.AddFile("file", structure.FormFile{Filename: "sample.wav", MediaType: "audio/wav", Data: wav})
		return &structure.Wire{Form: f, Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}}
	}
}

func TestPropertyAudioTranscriptionMatrix(t *testing.T) {
	inboundSpecs := pbtTranscriptionSpecs[:6]
	rapid.Check(t, func(rt *rapid.T) {
		inSpec := rapid.SampledFrom(inboundSpecs).Draw(rt, "in")
		outSpec := rapid.SampledFrom(pbtTranscriptionSpecs).Draw(rt, "out")
		wav := []byte(fmt.Sprintf("RIFF-wave-%d", rapid.IntRange(10, 999).Draw(rt, "wav")))
		req, _, err := pbtCodec(rt, inSpec.codec).DecodeRequest(structure.Call{Model: inSpec.model, Endpoint: inSpec.endpoint, ClientCodec: inSpec.codec}, pbtBuildTranscriptionReqWire(inSpec, wav, "en"))
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode transcription %s: %v", inSpec.endpoint, err)
		}
		if outSpec.asyncURL {
			_, _, uerr := pbtCodec(rt, outSpec.codec).EncodeRequest(structure.Call{Model: outSpec.model, Endpoint: outSpec.endpoint, ClientCodec: inSpec.codec}, req)
			var unsup *structure.UnsupportedError
			if !errors.As(uerr, &unsup) {
				rt.Fatalf("expected UnsupportedError without staged audioUrl on %s, got %v", outSpec.endpoint, uerr)
			}
			if req.Transcription.Ext == nil {
				req.Transcription.Ext = &composite.RequestExt{}
			}
			if req.Transcription.Ext.TranscriptionOptions == nil {
				req.Transcription.Ext.TranscriptionOptions = &ext.TranscriptionOptions{}
			}
			addr := "https://storage.example.test/staged/clip.wav"
			req.Transcription.Ext.TranscriptionOptions.AudioURL = &addr
		}
		encWire, _, err := pbtCodec(rt, outSpec.codec).EncodeRequest(structure.Call{Model: outSpec.model, Endpoint: outSpec.endpoint, ClientCodec: inSpec.codec}, req)
		if err != nil {
			rt.Fatalf("encode transcription %s -> %s: %v", inSpec.endpoint, outSpec.endpoint, err)
		}
		if outSpec.codec == "xai_transcription" {
			if encWire.Form == nil || len(encWire.Form.Fields) < 2 || encWire.Form.Fields[len(encWire.Form.Fields)-1].File == nil || encWire.Form.Fields[len(encWire.Form.Fields)-1].Name != "file" {
				rt.Fatalf("xai_transcription must place file last, got %+v", encWire.Form)
			}
		}
		if !outSpec.asyncURL {
			reReq, _, err := pbtCodec(rt, outSpec.codec).DecodeRequest(structure.Call{Model: outSpec.model, Endpoint: outSpec.endpoint, ClientCodec: outSpec.codec}, encWire)
			if err != nil || reReq.Transcription.Audio != base64.StdEncoding.EncodeToString(wav) {
				rt.Fatalf("redecode transcription %s: err=%v", outSpec.endpoint, err)
			}
		}
		srcRespSpec := rapid.SampledFrom(pbtTranscriptionSpecs).Draw(rt, "srcResp")
		txt := pbtText(rt, "transcript")
		dur := float64(rapid.IntRange(2, 18).Draw(rt, "dur"))
		seedJSON, _ := json.Marshal(map[string]any{"task": "transcribe", "language": "english", "duration": dur, "text": txt, "segments": []map[string]any{{"id": 0, "start": 0.0, "end": dur, "text": txt}}})
		seedResp, _, err := pbtCodec(rt, "openai_transcription").DecodeResponse(structure.Call{Endpoint: "openai.audio.transcribe"}, pbtWire(seedJSON))
		if err != nil {
			rt.Fatal(err)
		}
		verboseForm := &structure.Form{}
		verboseForm.Add("response_format", "verbose_json")
		reqFor := func(c string) *structure.Wire {
			if c == "openai_transcription" {
				return &structure.Wire{Form: verboseForm}
			}
			return nil
		}
		srcRespWire, _, err := pbtCodec(rt, srcRespSpec.codec).EncodeResponse(structure.Call{Model: srcRespSpec.model, Endpoint: srcRespSpec.endpoint, Request: reqFor(srcRespSpec.codec)}, seedResp)
		if err != nil {
			rt.Fatalf("seed transcription resp %s: %v", srcRespSpec.endpoint, err)
		}
		midResp, _, err := pbtCodec(rt, srcRespSpec.codec).DecodeResponse(structure.Call{Model: srcRespSpec.model, Endpoint: srcRespSpec.endpoint}, srcRespWire)
		if err != nil || midResp.Validate() != nil {
			rt.Fatalf("decode transcription resp %s: %v", srcRespSpec.endpoint, err)
		}
		dstRespWire, _, err := pbtCodec(rt, outSpec.codec).EncodeResponse(structure.Call{Model: outSpec.model, Endpoint: outSpec.endpoint, Request: reqFor(outSpec.codec)}, midResp)
		if err != nil {
			rt.Fatalf("encode transcription resp %s -> %s: %v", srcRespSpec.endpoint, outSpec.endpoint, err)
		}
		finalResp, _, err := pbtCodec(rt, outSpec.codec).DecodeResponse(structure.Call{Model: outSpec.model, Endpoint: outSpec.endpoint}, dstRespWire)
		if err != nil || finalResp.Transcription.Text != txt || len(finalResp.Transcription.Segments) == 0 || finalResp.Transcription.DurationInSeconds == nil || math.Abs(*finalResp.Transcription.DurationInSeconds-dur) > 0.01 {
			rt.Fatalf("transcription resp %s -> %s: err=%v got=%+v", srcRespSpec.endpoint, outSpec.endpoint, err, finalResp.Transcription)
		}
	})
}

func TestPropertyModerationMatrix(t *testing.T) {
	specs := []pbtEndpointSpec{
		{codec: "openai_moderation", endpoint: "openai.moderation.create", model: "omni-moderation-latest"},
		{codec: "mistral_moderation", endpoint: "mistral.moderation.create", model: "mistral-moderation-latest"},
	}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(specs).Draw(rt, "src")
		dst := rapid.SampledFrom(specs).Draw(rt, "dst")
		single := rapid.Bool().Draw(rt, "single")
		var input any = pbtText(rt, "mod_one")
		var wantInputs []string
		if single {
			wantInputs = []string{input.(string)}
		} else {
			wantInputs = []string{pbtText(rt, "mod_a"), pbtText(rt, "mod_b")}
			input = wantInputs
		}
		reqBody, _ := json.Marshal(map[string]any{"model": src.model, "input": input})
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(reqBody))
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode moderation %s: %v", src.codec, err)
		}
		outWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode moderation %s -> %s: %v", src.codec, dst.codec, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outWire)
		if err != nil || fmt.Sprint(reReq.Moderation.Inputs) != fmt.Sprint(wantInputs) {
			rt.Fatalf("moderation inputs %v != %v (err=%v)", reReq.Moderation.Inputs, wantInputs, err)
		}
		hit := rapid.Bool().Draw(rt, "hit")
		score := float64(rapid.IntRange(1, 99).Draw(rt, "score")) / 100.0
		inTok := rapid.Int64Range(3, 120).Draw(rt, "tok")
		resItem := map[string]any{"categories": map[string]bool{"topic_alpha": hit, "topic_beta": false}, "category_scores": map[string]float64{"topic_alpha": score, "topic_beta": 0.01}}
		if src.codec == "openai_moderation" {
			resItem["flagged"] = hit
		}
		respBody, _ := json.Marshal(map[string]any{"id": "mod-1", "model": src.model, "results": []any{resItem}, "usage": map[string]any{"prompt_tokens": inTok, "completion_tokens": 0, "total_tokens": inTok}})
		resp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(respBody))
		if err != nil || resp.Validate() != nil {
			rt.Fatalf("decode moderation resp %s: %v", src.codec, err)
		}
		outResp, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, resp)
		if err != nil {
			rt.Fatalf("encode moderation resp %s -> %s: %v", src.codec, dst.codec, err)
		}
		if dst.codec == "openai_moderation" && gjson.GetBytes(outResp.Body, "results.0.flagged").Bool() != hit {
			rt.Fatalf("expected flagged=%v in %s", hit, outResp.Body)
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outResp)
		if err != nil || reResp.Moderation.Results[0].Categories["topic_alpha"] != hit {
			rt.Fatalf("redecode moderation resp %s: err=%v", dst.codec, err)
		}
	})
}

func TestPropertyDecisionMatrix(t *testing.T) {
	specs := []pbtEndpointSpec{
		{codec: "openai_decisions", endpoint: "openai.evaluation.create", model: "decision-m"},
		{codec: "typesafe_systemone", endpoint: "typesafe.evaluation.create", model: "jev-m"},
		{codec: "google_decisions", endpoint: "google.evaluation.create", model: "gemini-decision-1"},
		{codec: "cloudflare_clef", endpoint: "cloudflare.evaluation.create", model: "@cf/cloudflare/clef"},
	}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(specs).Draw(rt, "src")
		dst := rapid.SampledFrom(specs).Draw(rt, "dst")
		state := pbtText(rt, "state")
		prob := float64(rapid.IntRange(5, 95).Draw(rt, "prob")) / 100.0
		choice := rapid.SampledFrom([]string{"spring", "autumn"}).Draw(rt, "choice")
		inTok := rapid.Int64Range(10, 400).Draw(rt, "tok")
		seedReqJSON, _ := json.Marshal(map[string]any{
			"model": "decision-m", "input": state,
			"questions": []any{
				map[string]any{"name": "q_bool", "type": "predicate", "instructions": "Sunny?"},
				map[string]any{"name": "q_choice", "type": "choice", "instructions": "Season?", "choices": []any{map[string]string{"value": "spring", "description": "warm"}, map[string]string{"value": "autumn", "description": "crisp"}}},
			},
		})
		seedReq, _, err := pbtCodec(rt, "openai_decisions").DecodeRequest(structure.Call{Model: "decision-m", Endpoint: "openai.evaluation.create", ClientCodec: "openai_decisions"}, pbtWire(seedReqJSON))
		if err != nil {
			rt.Fatal(err)
		}
		srcReqWire, _, err := pbtCodec(rt, src.codec).EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: "openai_decisions"}, seedReq)
		if err != nil {
			rt.Fatal(err)
		}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcReqWire)
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode decision %s: %v", src.codec, err)
		}
		dstReqWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode decision %s -> %s: %v", src.codec, dst.codec, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstReqWire)
		if err != nil || len(reReq.Decision.Questions) != 2 {
			rt.Fatalf("redecode decision %s: err=%v", dst.codec, err)
		}
		reqPayload, _ := req.MarshalPayload()
		var respBody []byte
		switch src.codec {
		case "openai_decisions":
			respBody, _ = json.Marshal(map[string]any{"model": src.model, "answers": []any{map[string]any{"type": "predicate", "name": "q_bool", "probability": prob}, map[string]any{"type": "choice", "name": "q_choice", "choice": choice, "probabilities": []any{map[string]any{"value": "spring", "probability": 0.6}, map[string]any{"value": "autumn", "probability": 0.4}}, "confidence": 0.8}}, "usage": map[string]any{"input_tokens": inTok, "output_tokens": 0, "total_tokens": inTok}})
		case "typesafe_systemone":
			respBody, _ = json.Marshal(map[string]any{"model": src.model, "answers": map[string]any{"q_bool": map[string]any{"type": "noul", "noul": prob}, "q_choice": map[string]any{"type": "choice", "choice": choice, "confidence": 0.8, "probabilities": map[string]float64{"spring": 0.6, "autumn": 0.4}}}, "usage": map[string]any{"input_tokens": inTok, "output_tokens": 0}})
		case "cloudflare_clef":
			respBody, _ = json.Marshal(map[string]any{"result": map[string]any{"model": "clef", "answers": map[string]any{"q_bool": map[string]any{"type": "noul", "noul": prob}, "q_choice": map[string]any{"type": "choice", "choice": choice, "confidence": 0.8, "probabilities": map[string]float64{"spring": 0.6, "autumn": 0.4}}}, "usage": map[string]any{"input_tokens": inTok, "output_tokens": 0}}, "success": true, "errors": []any{}, "messages": []any{}})
		default:

			respBody, _ = json.Marshal(map[string]any{"answers": map[string]any{"q_bool": map[string]any{"type": "noul", "noul": prob, "confidence": math.Max(prob, 1-prob)}, "q_choice": map[string]any{"type": "choice", "choice": choice, "confidence": 0.6, "probabilities": map[string]float64{"autumn": 0.4, "spring": 0.6}}}, "usage": map[string]any{"total_input_tokens": inTok, "total_output_tokens": 0, "total_tokens": inTok}})
		}
		resp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec, CanonicalRequest: reqPayload}, pbtWire(respBody))
		if err != nil || resp.Validate() != nil {
			rt.Fatalf("decode decision resp %s: %v", src.codec, err)
		}
		outResp, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec, CanonicalRequest: reqPayload}, resp)
		if err != nil {
			rt.Fatalf("encode decision resp %s -> %s: %v", src.codec, dst.codec, err)
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec, CanonicalRequest: reqPayload}, outResp)
		if err != nil || math.Abs(*reResp.Decision.Answers["q_bool"].Probability-prob) > 1e-6 || *reResp.Decision.Answers["q_choice"].Choice != choice {
			rt.Fatalf("decision answer mismatch %s -> %s: err=%v", src.codec, dst.codec, err)
		}
	})
}

func TestPropertyTokenCountMatrix(t *testing.T) {
	specs := []pbtEndpointSpec{
		{codec: "anthropic_count_tokens", endpoint: "anthropic.token_count.create", model: "claude-sonnet-4-5"},
		{codec: "google_count_tokens", endpoint: "google.token_count.create", model: "gemini-2.5-pro"},
		{codec: "google_count_tokens", endpoint: "google.token_count.create~v1", model: "gemini-2.5-pro"},
		{codec: "openai_responses_count_tokens", endpoint: "openai.token_count.create", model: "gpt-4.1"},
		{codec: "openai_responses_count_tokens", endpoint: "azure.token_count.create", model: "gpt-4.1"},
		{codec: "bedrock_count_tokens", endpoint: "amazon_bedrock.token_count.create", model: "anthropic.claude-3-5-sonnet-20241022-v2:0"},
		{codec: "bedrock_count_tokens", endpoint: "amazon_bedrock.token_count.create~sigv4", model: "anthropic.claude-3-5-sonnet-20241022-v2:0"},
	}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(specs).Draw(rt, "src")
		dst := rapid.SampledFrom(specs).Draw(rt, "dst")
		msg := pbtText(rt, "msg")
		withSys := rapid.Bool().Draw(rt, "sys")
		seedMap := map[string]any{"messages": []any{map[string]any{"role": "user", "content": []any{map[string]string{"type": "text", "text": msg}}}}}
		if withSys {
			seedMap["system"] = []any{map[string]string{"type": "text", "text": "helpful guide"}}
			seedMap["tools"] = []any{map[string]any{"name": "calc_area", "input_schema": map[string]any{"type": "object", "properties": map[string]any{"r": map[string]string{"type": "number"}}}}}
		}
		seedBytes, _ := json.Marshal(seedMap)
		seedReq, _, err := pbtCodec(rt, "anthropic_count_tokens").DecodeRequest(structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.token_count.create", ClientCodec: "anthropic_count_tokens"}, pbtWire(seedBytes))
		if err != nil {
			rt.Fatal(err)
		}
		srcWire, _, err := pbtCodec(rt, src.codec).EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: "anthropic_count_tokens"}, seedReq)
		if err != nil {
			rt.Fatal(err)
		}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode count_tokens %s: %v", src.endpoint, err)
		}
		dstWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode count_tokens %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		if dst.codec == "google_count_tokens" && withSys && !gjson.GetBytes(dstWire.Body, "generateContentRequest").Exists() {
			rt.Fatalf("expected generateContentRequest on %s: %s", dst.endpoint, dstWire.Body)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
		if err != nil || !strings.Contains(string(reReq.Language.Ext.TokenCountRequest.Prompt), msg) {
			rt.Fatalf("redecode count_tokens %s: err=%v", dst.endpoint, err)
		}
		total := rapid.Int64Range(1, 50000).Draw(rt, "total")
		var respRaw []byte
		switch src.codec {
		case "anthropic_count_tokens":
			respRaw, _ = json.Marshal(map[string]any{"input_tokens": total})
		case "openai_responses_count_tokens":
			respRaw, _ = json.Marshal(map[string]any{"object": "response.input_tokens", "input_tokens": total})
		case "bedrock_count_tokens":
			respRaw, _ = json.Marshal(map[string]any{"inputTokens": total})
		default:
			respRaw, _ = json.Marshal(map[string]any{"totalTokens": total})
		}
		resp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(respRaw))
		if err != nil {
			rt.Fatalf("decode count_tokens resp %s: %v", src.endpoint, err)
		}
		outResp, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, resp)
		if err != nil {
			rt.Fatalf("encode count_tokens resp %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outResp)
		if err != nil || reResp.Language.Ext == nil || reResp.Language.Ext.TokenCountResult == nil || reResp.Language.Ext.TokenCountResult.TotalTokens != total {
			rt.Fatalf("count_tokens total %s -> %s: err=%v", src.endpoint, dst.endpoint, err)
		}
	})
}

func pbtTinyPNG(rt *rapid.T) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 64, 64))
	c := uint8(rapid.IntRange(10, 240).Draw(rt, "px"))
	img.Set(0, 0, color.NRGBA{R: c, G: 120, B: 200, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		rt.Fatal(err)
	}
	return buf.Bytes()
}

var pbtImageGenSpecs = []pbtEndpointSpec{
	{codec: "openai_image", endpoint: "openai.image.generate", model: "gpt-image-1"},
	{codec: "xai_image", endpoint: "xai.image.generate", model: "grok-imagine-image"},
	{codec: "google_image", endpoint: "google.image.generate~vertex", model: "imagen-3.0-generate-002"},
	{codec: "ark_image", endpoint: "ark.image.generate", model: "doubao-seedream-3-0-t2i"},
	{codec: "dashscope_image", endpoint: "dashscope.image.generate", model: "qwen-image"},
	{codec: "dashscope_image", endpoint: "dashscope.image.generate~async", model: "wanx2.1-t2i-turbo"},
	{codec: "fal_image", endpoint: "fal.image.generate", model: "fal-ai/flux/dev"},
	{codec: "fal_image", endpoint: "fal.image.generate~app", model: "fal-ai/flux"},
	{codec: "kling_image", endpoint: "kling.image.generate", model: "kling-v2"},
	{codec: "minimax_image", endpoint: "minimax.image.generate", model: "image-01"},
	{codec: "replicate_image", endpoint: "replicate.image.generate", model: "black-forest-labs/flux-dev"},
	{codec: "runway_image", endpoint: "runway.image.generate", model: "gen4_image", singleOnly: true},
	{codec: "stability_image", endpoint: "stability.image.generate", model: "sd3.5-large", singleOnly: true},
	{codec: "stability_image", endpoint: "stability.image.generate~sd3", model: "sd3.5-large", singleOnly: true},
	{codec: "stability_image", endpoint: "stability.image.generate~ultra", model: "ultra", singleOnly: true},
}

func TestPropertyImageGenerateAndEditMatrix(t *testing.T) {
	seedCapable := map[string]bool{"google_image": true, "ark_image": true, "dashscope_image": true, "fal_image": true, "minimax_image": true, "replicate_image": true, "runway_image": true, "stability_image": true}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtImageGenSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtImageGenSpecs).Draw(rt, "dst")
		prompt := pbtText(rt, "img_prompt")
		n := rapid.Int64Range(1, 3).Draw(rt, "n")
		seed := rapid.Int64Range(1, 99999).Draw(rt, "seed")
		useRatio := rapid.Bool().Draw(rt, "useRatio")
		imgCall := v4.ImageModelCallOptions{Prompt: &prompt, N: n, Seed: &seed, ProviderOptions: map[string]json.RawMessage{}}
		if useRatio || src.codec == "xai_image" {
			ratio := rapid.SampledFrom([]string{"1:1", "16:9"}).Draw(rt, "ratio")
			imgCall.AspectRatio = &ratio
		} else {
			sz := "1024x1024"
			imgCall.Size = &sz
		}
		seedReq := &composite.Request{Kind: composite.KindImage, Model: src.model, Image: &composite.ImageRequest{ImageModelCallOptions: imgCall}}
		srcWire, _, err := pbtCodec(rt, src.codec).EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, seedReq)
		if err != nil {
			rt.Fatalf("seed image %s: %v", src.endpoint, err)
		}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode image %s: %v", src.endpoint, err)
		}
		dstWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode image %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
		if err != nil || reReq.Image.Prompt == nil || *reReq.Image.Prompt != prompt {
			rt.Fatalf("redecode image %s: err=%v prompt=%v", dst.endpoint, err, reReq.Image.Prompt)
		}
		if seedCapable[src.codec] && seedCapable[dst.codec] && (reReq.Image.Seed == nil || *reReq.Image.Seed != seed) {
			rt.Fatalf("%s -> %s seed = %v, want %d", src.endpoint, dst.endpoint, reReq.Image.Seed, seed)
		}
		if !src.singleOnly && !dst.singleOnly && reReq.Image.N != n {
			rt.Fatalf("%s -> %s N = %d, want %d", src.endpoint, dst.endpoint, reReq.Image.N, n)
		}
		pngBytes := pbtTinyPNG(rt)
		mt := "image/png"
		editOp := ext.ImageGenerationOptionsOperationEdit
		editReq := &composite.Request{Kind: composite.KindImage, Model: "gpt-image-1", Image: &composite.ImageRequest{
			ImageModelCallOptions: v4.ImageModelCallOptions{Prompt: &prompt, N: 1, Files: []v4.ImageModelFile{{Type: v4.ImageModelFileTypeFile, Data: base64.StdEncoding.EncodeToString(pngBytes), MediaType: &mt}}, ProviderOptions: map[string]json.RawMessage{}},
			Ext:                   &composite.RequestExt{ImageGenerationOptions: &ext.ImageGenerationOptions{Operation: &editOp}},
		}}
		if _, _, xerr := pbtCodec(rt, "xai_image").EncodeRequest(structure.Call{Model: "grok-imagine-image", Endpoint: "xai.image.generate", ClientCodec: "openai_image"}, editReq); xerr == nil {
			rt.Fatalf("expected xai.image.generate to reject reference images")
		}
		editEp := dst.endpoint
		switch dst.codec {
		case "openai_image":
			editEp = "openai.image.edit"
		case "xai_image":
			editEp = "xai.image.edit"
		case "stability_image":
			editEp = "stability.image.edit"
		}
		editWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: editEp, ClientCodec: "openai_image"}, editReq)
		if err != nil {
			rt.Fatalf("encode image edit -> %s: %v", editEp, err)
		}
		reEdit, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: editEp, ClientCodec: dst.codec}, editWire)
		if err != nil || len(reEdit.Image.Files) == 0 {
			rt.Fatalf("redecode image edit %s: err=%v files=%d", editEp, err, len(reEdit.Image.Files))
		}
	})
}

func TestPropertyImageResponseMatrix(t *testing.T) {
	inlineSources := []pbtEndpointSpec{
		{codec: "openai_image", endpoint: "openai.image.generate", model: "gpt-image-1"},
		{codec: "xai_image", endpoint: "xai.image.generate", model: "grok-imagine-image"},
		{codec: "google_image", endpoint: "google.image.generate~vertex", model: "imagen-3.0-generate-002"},
		{codec: "ark_image", endpoint: "ark.image.generate", model: "doubao-seedream-3-0-t2i"},
		{codec: "fal_image", endpoint: "fal.image.generate", model: "fal-ai/flux/dev"},
		{codec: "minimax_image", endpoint: "minimax.image.generate", model: "image-01"},
		{codec: "stability_image", endpoint: "stability.image.generate", model: "sd3.5-large", singleOnly: true},
	}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(inlineSources).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtImageGenSpecs).Draw(rt, "dst")
		b64 := base64.StdEncoding.EncodeToString(pbtTinyPNG(rt))
		inTok := rapid.Int64Range(5, 80).Draw(rt, "inTok")
		outTok := rapid.Int64Range(100, 600).Draw(rt, "outTok")
		oaiSeed, _ := json.Marshal(map[string]any{
			"created": 1760000000, "data": []any{map[string]any{"b64_json": b64}},
			"usage": map[string]any{"input_tokens": inTok, "output_tokens": outTok, "total_tokens": inTok + outTok, "input_tokens_details": map[string]int64{"text_tokens": inTok, "image_tokens": 0}},
		})
		baseResp, _, err := pbtCodec(rt, "openai_image").DecodeResponse(structure.Call{Endpoint: "openai.image.generate"}, pbtWire(oaiSeed))
		if err != nil || baseResp.Validate() != nil {
			rt.Fatalf("seed image resp: %v", err)
		}
		srcWire, _, err := pbtCodec(rt, src.codec).EncodeResponse(structure.Call{Endpoint: src.endpoint, ClientCodec: src.codec}, baseResp)
		if err != nil {
			rt.Fatalf("encode seed -> %s: %v", src.endpoint, err)
		}
		midResp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil || midResp.Validate() != nil {
			rt.Fatalf("decode image resp %s: %v", src.endpoint, err)
		}
		dstWire, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Endpoint: dst.endpoint, ClientCodec: dst.codec}, midResp)
		if err != nil {
			rt.Fatalf("encode image resp %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
		if err != nil {
			rt.Fatalf("redecode image resp %s: %v", dst.endpoint, err)
		}
		usage, err := reResp.Usage()
		if err != nil || usage.Ext.ImageOutputCount == nil || *usage.Ext.ImageOutputCount != 1 {
			rt.Fatalf("%s -> %s image output count = %v (err=%v)", src.endpoint, dst.endpoint, usage.Ext.ImageOutputCount, err)
		}
		if src.codec == "openai_image" && dst.codec == "ark_image" && (usage.Tokens.OutputTokens.Total == nil || *usage.Tokens.OutputTokens.Total != outTok) {
			rt.Fatalf("openai -> ark output tokens = %v, want %d", usage.Tokens.OutputTokens.Total, outTok)
		}
		urlSeed, _ := json.Marshal(map[string]any{"created": 1760000000, "data": []any{map[string]any{"url": "https://cdn.example.test/meadow.png"}}})
		urlResp, _, err := pbtCodec(rt, "openai_image").DecodeResponse(structure.Call{Endpoint: "openai.image.generate"}, pbtWire(urlSeed))
		if err != nil {
			rt.Fatal(err)
		}
		if dst.codec == "stability_image" || dst.codec == "google_image" {
			if _, _, serr := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Endpoint: dst.endpoint, ClientCodec: dst.codec}, urlResp); serr == nil {
				rt.Fatalf("expected %s to reject https URL-only response", dst.codec)
			}
			if dst.codec == "google_image" {
				gsSeed, _ := json.Marshal(map[string]any{"predictions": []any{map[string]any{"gcsUri": "gs://bucket/meadow.png", "mimeType": "image/png"}}})
				gsResp, _, gerr := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Endpoint: dst.endpoint}, pbtWire(gsSeed))
				if gerr != nil {
					rt.Fatalf("decode gs:// imagen resp: %v", gerr)
				}
				gsWire, _, gerr := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Endpoint: dst.endpoint, ClientCodec: dst.codec}, gsResp)
				if gerr != nil || gjson.GetBytes(gsWire.Body, "predictions.0.gcsUri").String() != "gs://bucket/meadow.png" {
					rt.Fatalf("round-trip gs:// imagen resp: err=%v body=%s", gerr, gsWire.Body)
				}
			}
		} else {
			uWire, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Endpoint: dst.endpoint, ClientCodec: dst.codec}, urlResp)
			if err != nil {
				rt.Fatalf("encode url image resp -> %s: %v", dst.endpoint, err)
			}
			uReResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Endpoint: dst.endpoint, ClientCodec: dst.codec}, uWire)
			if err != nil || uReResp.Image.Ext == nil || len(uReResp.Image.Ext.MediaAsset) != 1 {
				rt.Fatalf("redecode url image resp %s: err=%v", dst.endpoint, err)
			}
		}
	})
}

type pbtMediaReqSpec struct {
	codec, endpoint, model string
	t2Cap, i2Cap           bool
}

var pbtVideoSpecs = []pbtMediaReqSpec{
	{codec: "openai_video", endpoint: "openai.video.generate", model: "sora-2", t2Cap: true, i2Cap: true},
	{codec: "google_video", endpoint: "google.video.generate", model: "veo-3.1-generate-preview", t2Cap: true, i2Cap: true},
	{codec: "google_video", endpoint: "google.video.generate~vertex", model: "veo-3.1-generate-preview", t2Cap: true, i2Cap: true},
	{codec: "google_interactions_video", endpoint: "google.video.generate~interactions", model: "gemini-2.5-flash", t2Cap: true, i2Cap: true},
	{codec: "google_interactions_video", endpoint: "google.video.generate~v1_interactions", model: "gemini-2.5-flash", t2Cap: true, i2Cap: true},
	{codec: "xai_video", endpoint: "xai.video.generate", model: "grok-imagine-video", t2Cap: true, i2Cap: true},
	{codec: "dashscope_video", endpoint: "dashscope.video.generate", model: "wan2.5-i2v-preview", t2Cap: true, i2Cap: true},
	{codec: "ark_video", endpoint: "ark.video.generate", model: "doubao-seedance-1-0-pro", t2Cap: true, i2Cap: true},
	{codec: "fal_video", endpoint: "fal.video.generate", model: "fal-ai/veo3", t2Cap: true, i2Cap: true},
	{codec: "fal_video", endpoint: "fal.video.generate~app", model: "fal-ai/veo3", t2Cap: true, i2Cap: true},
	{codec: "kling_video", endpoint: "kling.video.generate", model: "kling-v2-1", t2Cap: true, i2Cap: false},
	{codec: "kling_video", endpoint: "kling.video.generate~image2video", model: "kling-v2-1", t2Cap: false, i2Cap: true},
	{codec: "minimax_video", endpoint: "minimax.video.generate", model: "MiniMax-Hailuo-02", t2Cap: true, i2Cap: true},
	{codec: "minimax_video_v2", endpoint: "minimax.video.generate~v2", model: "MiniMax-H3", t2Cap: true, i2Cap: true},
	{codec: "runway_video", endpoint: "runway.video.generate", model: "gen4.5", t2Cap: false, i2Cap: true},
	{codec: "luma_video", endpoint: "luma.video.generate", model: "ray-2", t2Cap: true, i2Cap: true},
	{codec: "replicate_video", endpoint: "replicate.video.generate", model: "owner/model", t2Cap: true, i2Cap: true},
}

func TestPropertyVideoRequestMatrix(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtVideoSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtVideoSpecs).Draw(rt, "dst")
		withImg := rapid.Bool().Draw(rt, "withImg")
		if (!withImg && !src.t2Cap) || (withImg && !src.i2Cap) {
			withImg = src.i2Cap
		}
		prompt := pbtText(rt, "vid_prompt")
		vCall := v4.VideoModelCallOptions{Prompt: &prompt, N: 1, ProviderOptions: map[string]json.RawMessage{}}
		if withImg {
			if src.codec == "luma_video" || dst.codec == "luma_video" {
				u := "https://cdn.example.test/frame.png"
				mt := "image/png"
				vCall.Image = &v4.VideoModelFile{Type: v4.VideoModelFileTypeURL, URL: &u, MediaType: &mt}
			} else {
				mt := "image/png"
				vCall.Image = &v4.VideoModelFile{Type: v4.VideoModelFileTypeFile, Data: base64.StdEncoding.EncodeToString(pbtTinyPNG(rt)), MediaType: &mt}
			}
		}
		seedReq := &composite.Request{Kind: composite.KindVideo, Model: src.model, Video: &composite.VideoRequest{VideoModelCallOptions: vCall}}
		srcWire, _, err := pbtCodec(rt, src.codec).EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: "openai_video"}, seedReq)
		if err != nil {
			rt.Fatalf("seed video %s: %v", src.endpoint, err)
		}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode video %s: %v", src.endpoint, err)
		}
		dstWire, _, encErr := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if (!withImg && !dst.t2Cap) || (withImg && !dst.i2Cap) {
			var unsup *structure.UnsupportedError
			if !errors.As(encErr, &unsup) {
				rt.Fatalf("%s -> %s (withImg=%v) expected UnsupportedError, got %v", src.endpoint, dst.endpoint, withImg, encErr)
			}
			return
		}
		if encErr != nil {
			rt.Fatalf("encode video %s -> %s: %v", src.endpoint, dst.endpoint, encErr)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
		if err != nil || reReq.Video.Prompt == nil || *reReq.Video.Prompt != prompt {
			rt.Fatalf("redecode video %s: err=%v prompt=%v", dst.endpoint, err, reReq.Video.Prompt)
		}
	})
}

var pbtModel3DSpecs = []pbtMediaReqSpec{
	{codec: "tripo_model3d", endpoint: "tripo.model3d.generate", model: "v2.5", t2Cap: true, i2Cap: false},
	{codec: "meshy_model3d", endpoint: "meshy.model3d.generate", model: "meshy-6", t2Cap: true, i2Cap: false},
	{codec: "meshy_model3d", endpoint: "meshy.model3d.generate~image", model: "meshy-6", t2Cap: false, i2Cap: true},
	{codec: "fal_model3d", endpoint: "fal.model3d.generate", model: "fal-ai/trellis", t2Cap: true, i2Cap: true},
	{codec: "replicate_model3d", endpoint: "replicate.model3d.generate", model: "firtoz/trellis", t2Cap: true, i2Cap: true},
	{codec: "hunyuan3d", endpoint: "hunyuan3d.model3d.generate", model: "3.0", t2Cap: true, i2Cap: true},
	{codec: "rodin", endpoint: "rodin.model3d.generate", model: "Gen-2", t2Cap: true, i2Cap: true},
	{codec: "stability_model3d", endpoint: "stability.model3d.generate", model: "stable-fast-3d", t2Cap: false, i2Cap: true},
}

func TestPropertyModel3DRequestMatrix(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtModel3DSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtModel3DSpecs).Draw(rt, "dst")
		withImg := rapid.Bool().Draw(rt, "withImg")
		if (!withImg && !src.t2Cap) || (withImg && !src.i2Cap) {
			withImg = src.i2Cap
		}
		m3d := &composite.Model3DRequest{}
		prompt := pbtText(rt, "m3d_prompt")
		if withImg {
			mt := "image/png"
			m3d.Task = ext.Model3DRequestTaskImageToModel
			m3d.Images = []ext.Model3DImage{{Data: base64.StdEncoding.EncodeToString(pbtTinyPNG(rt)), MediaType: &mt}}
		} else {
			m3d.Task = ext.Model3DRequestTaskTextToModel
			m3d.Prompt = &prompt
		}
		seedReq := &composite.Request{Kind: composite.KindModel3D, Model: src.model, Model3D: m3d}
		srcWire, _, err := pbtCodec(rt, src.codec).EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, seedReq)
		if err != nil {
			rt.Fatalf("seed model3d %s: %v", src.endpoint, err)
		}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode model3d %s: %v", src.endpoint, err)
		}
		dstWire, _, encErr := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if (!withImg && !dst.t2Cap) || (withImg && !dst.i2Cap) {
			var unsup *structure.UnsupportedError
			if !errors.As(encErr, &unsup) {
				rt.Fatalf("%s -> %s (withImg=%v) expected UnsupportedError, got %v", src.endpoint, dst.endpoint, withImg, encErr)
			}
			return
		}
		if encErr != nil {
			rt.Fatalf("encode model3d %s -> %s: %v", src.endpoint, dst.endpoint, encErr)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
		if err != nil || (!withImg && (reReq.Model3D.Prompt == nil || *reReq.Model3D.Prompt != prompt)) || (withImg && len(reReq.Model3D.Images) != 1) {
			rt.Fatalf("redecode model3d %s: err=%v got=%+v", dst.endpoint, err, reReq.Model3D)
		}
	})
}

func TestPropertyModel3DURLImageMatrix(t *testing.T) {
	urlSpecs := []pbtMediaReqSpec{
		{codec: "tripo_model3d", endpoint: "tripo.model3d.generate", model: "v2.5", i2Cap: true},
		{codec: "meshy_model3d", endpoint: "meshy.model3d.generate~image", model: "meshy-6", i2Cap: true},
		{codec: "fal_model3d", endpoint: "fal.model3d.generate", model: "fal-ai/trellis", i2Cap: true},
		{codec: "replicate_model3d", endpoint: "replicate.model3d.generate", model: "firtoz/trellis", i2Cap: true},
		{codec: "hunyuan3d", endpoint: "hunyuan3d.model3d.generate", model: "3.0", i2Cap: true},
		{codec: "hunyuan3d", endpoint: "hunyuan3d.model3d.generate~rapid", model: "3.0", i2Cap: true},
	}
	rejectSpecs := []pbtMediaReqSpec{
		{codec: "rodin", endpoint: "rodin.model3d.generate", model: "Gen-2"},
		{codec: "stability_model3d", endpoint: "stability.model3d.generate", model: "stable-fast-3d"},
		{codec: "meshy_model3d", endpoint: "meshy.model3d.generate", model: "meshy-6"},
	}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(urlSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(urlSpecs).Draw(rt, "dst")
		imgURL := fmt.Sprintf("https://cdn.example.test/teapot_%d.png", rapid.IntRange(1, 500).Draw(rt, "id"))
		mt := "image/png"
		seed := &composite.Request{Kind: composite.KindModel3D, Model: src.model, Model3D: &composite.Model3DRequest{
			Model3DRequest: ext.Model3DRequest{Task: ext.Model3DRequestTaskImageToModel, Images: []ext.Model3DImage{{URL: &imgURL, MediaType: &mt}}},
		}}
		srcWire, _, err := pbtCodec(rt, src.codec).EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, seed)
		if err != nil {
			rt.Fatalf("seed url model3d %s: %v", src.endpoint, err)
		}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode url model3d %s: %v", src.endpoint, err)
		}
		dstWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode url model3d %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
		if err != nil || len(reReq.Model3D.Images) != 1 || reReq.Model3D.Images[0].URL == nil || *reReq.Model3D.Images[0].URL != imgURL {
			rt.Fatalf("redecode url model3d %s: err=%v got=%+v", dst.endpoint, err, reReq.Model3D)
		}
		rej := rapid.SampledFrom(rejectSpecs).Draw(rt, "rej")
		_, _, rejErr := pbtCodec(rt, rej.codec).EncodeRequest(structure.Call{Model: rej.model, Endpoint: rej.endpoint, ClientCodec: src.codec}, req)
		var unsup *structure.UnsupportedError
		if !errors.As(rejErr, &unsup) {
			rt.Fatalf("%s -> %s expected UnsupportedError, got %v", src.endpoint, rej.endpoint, rejErr)
		}
	})
}

func TestPropertyMediaTaskClientCodecMatrix(t *testing.T) {
	var keys []string
	for i := range catgen.Endpoints {
		if _, err := mediatask.LookupClient(catgen.Endpoints[i].Key); err == nil {
			keys = append(keys, catgen.Endpoints[i].Key)
		}
	}
	states := []ext.TaskStatusState{
		ext.TaskStatusStateQueued, ext.TaskStatusStateRunning, ext.TaskStatusStateSucceeded,
		ext.TaskStatusStateFailed, ext.TaskStatusStateCancelled, ext.TaskStatusStateExpired,
	}
	roles := []mediatask.AnswerRole{mediatask.AnswerSubmit, mediatask.AnswerGet, mediatask.AnswerCancel}
	rapid.Check(t, func(rt *rapid.T) {
		key := rapid.SampledFrom(keys).Draw(rt, "endpoint")
		state := rapid.SampledFrom(states).Draw(rt, "state")
		created := time.Date(2026, 10, 15, 8, rapid.IntRange(0, 59).Draw(rt, "min"), 0, 0, time.UTC)
		pubID, err := mediatask.NewTaskID(created)
		if err != nil {
			rt.Fatal(err)
		}
		model := "veo-3.1-generate-preview"
		c, err := mediatask.LookupClient(key)
		if err != nil {
			rt.Fatal(err)
		}
		clientID := c.ClientTaskID(pubID, model)
		if parsed, ok := mediatask.ParseTaskID(clientID); !ok || parsed != pubID {
			rt.Fatalf("%s ClientTaskID(%q) = %q, Parse = (%q,%v)", key, pubID, clientID, parsed, ok)
		}
		prompt := pbtText(rt, "task_prompt")
		durMs := int64(8000)
		res := "1280x720"
		op := "video.generate"
		kind := ext.MediaTaskKindVideo
		switch {
		case strings.Contains(key, ".model3d."):
			kind, op = ext.MediaTaskKindModel3d, "model3d.generate"
		case strings.Contains(key, ".image."):
			kind, op = ext.MediaTaskKindImage, "image.generate"
		case strings.Contains(key, ".audio.speech"):
			kind, op = ext.MediaTaskKindAudio, "audio.speech"
		case strings.Contains(key, ".audio.transcribe"):
			kind, op = ext.MediaTaskKindAudio, "audio.transcribe"
		case key == "minimax.video.prompt":
			kind, op = ext.MediaTaskKindText, "video.prompt"
		}
		task := composite.MediaTask{
			Task:   ext.MediaTask{TaskID: &pubID, Model: &model, Prompt: &prompt, CreatedAt: &created, DeliveryMode: ext.MediaTaskDeliveryModeAsync, Kind: kind, Operation: &op, RequestedDurationMillis: &durMs, RequestedResolution: &res},
			Status: ext.TaskStatus{State: state},
		}
		terminal := state == ext.TaskStatusStateSucceeded || state == ext.TaskStatusStateFailed || state == ext.TaskStatusStateCancelled || state == ext.TaskStatusStateExpired
		if terminal {
			doneAt := created.Add(2 * time.Minute)
			task.Task.CompletedAt = &doneAt
		}
		const upstreamHost = "internal-origin.example.invalid"
		switch state {
		case ext.TaskStatusStateSucceeded:
			idx0 := int64(0)
			upURL := "https://" + upstreamHost + "/out.bin"
			switch kind {
			case ext.MediaTaskKindModel3d:
				fmtGLB, mt := "glb", "model/gltf-binary"
				task.Assets = []ext.MediaAsset{{Index: &idx0, Role: ext.MediaAssetRoleMesh, Format: &fmtGLB, MIMEType: &mt, UpstreamURL: &upURL}}
			case ext.MediaTaskKindImage:
				mt := "image/png"
				task.Assets = []ext.MediaAsset{{Index: &idx0, Role: ext.MediaAssetRoleImage, MIMEType: &mt, Data: base64.StdEncoding.EncodeToString(pbtTinyPNG(rt)), UpstreamURL: &upURL}}
			case ext.MediaTaskKindAudio:
				if op == "audio.speech" {
					mt := "audio/mpeg"
					task.Assets = []ext.MediaAsset{{Index: &idx0, Role: ext.MediaAssetRoleAudio, MIMEType: &mt, UpstreamURL: &upURL}}
				} else {
					mt := "application/json"
					trJSON := base64.StdEncoding.EncodeToString([]byte(`{"text":"sunny alpine meadow","words":[],"utterances":[]}`))
					task.Assets = []ext.MediaAsset{{Index: &idx0, Role: ext.MediaAssetRoleTranscript, MIMEType: &mt, Data: trJSON, UpstreamURL: &upURL}}
				}
			case ext.MediaTaskKindText:
				task.Assets = []ext.MediaAsset{mediatask.TextAsset(prompt)}
			default:
				mt := "video/mp4"
				task.Assets = []ext.MediaAsset{{Index: &idx0, Role: ext.MediaAssetRoleVideo, MIMEType: &mt, DurationMillis: &durMs, UpstreamURL: &upURL}}
			}
		case ext.TaskStatusStateFailed:
			msg := "upstream timeout"
			task.Status.ErrorMessage = &msg
		}
		links := mediatask.ClientLinks{
			TaskID: clientID,
			ContentURL: func(i int) string {
				return fmt.Sprintf("https://gw.example.test/v1/cchp/tasks/%s/files/%d/content", pubID, i)
			},
			PreviewURL: func(int) string { return "" },
		}
		for _, role := range roles {
			ans, err := c.EncodeTask(role, task, links)
			if role == mediatask.AnswerCancel && errors.Is(err, mediatask.ErrUnsupported) {
				continue
			}
			if err != nil || strings.Contains(string(ans.Body), upstreamHost) {
				rt.Fatalf("%s %s %s: err=%v status=%d body=%s", key, role, state, err, ans.Status, ans.Body)
			}
			if role == mediatask.AnswerCancel && strings.HasPrefix(key, "fal.") &&
				(state == ext.TaskStatusStateSucceeded || state == ext.TaskStatusStateFailed || state == ext.TaskStatusStateExpired) {
				if ans.Status != http.StatusBadRequest || gjson.GetBytes(ans.Body, "status").String() != "ALREADY_COMPLETED" {
					rt.Fatalf("%s %s %s: expected 400 ALREADY_COMPLETED, got status=%d body=%s", key, role, state, ans.Status, ans.Body)
				}
				continue
			}
			if ans.Status < 200 || ans.Status >= 300 {
				rt.Fatalf("%s %s %s: status=%d body=%s", key, role, state, ans.Status, ans.Body)
			}
		}
		cb, cbErr := c.EncodeCallback(task, links)
		if !errors.Is(cbErr, mediatask.ErrUnsupported) {
			if !terminal && cbErr == nil {
				rt.Fatalf("%s %s: expected non-terminal callback error", key, state)
			}
			if terminal && (cbErr != nil || !gjson.ValidBytes(cb.Body) || strings.Contains(string(cb.Body), upstreamHost)) {
				rt.Fatalf("%s %s callback: err=%v body=%s", key, state, cbErr, cb.Body)
			}
		}
	})
}
