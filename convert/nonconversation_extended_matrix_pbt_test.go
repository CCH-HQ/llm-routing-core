// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/retrieval"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var pbtExtendedEmbeddingSpecs = []pbtEndpointSpec{
	{codec: "ollama_embedding", endpoint: "ollama.embedding.create", model: "qwen3-embedding:0.6b"},
	{codec: "openai_embedding", endpoint: "ollama.embedding.create~compat", model: "qwen3-embedding:0.6b"},
	{codec: "openai_embedding", endpoint: "qianfan.embedding.create", model: "bge-large-zh", noDims: true},
	{codec: "openai_embedding", endpoint: "zhipu.embedding.create", model: "embedding-3"},
	{codec: "openai_embedding", endpoint: "siliconflow.embedding.create", model: "Qwen/Qwen3-Embedding-8B"},
	{codec: "openai_embedding", endpoint: "infiniai.embedding.create", model: "bge-large-zh-v1.5"},
	{codec: "openai_embedding", endpoint: "infiniai.embedding.create", model: "bge-m3", noDims: true},
	{codec: "openai_embedding", endpoint: "hunyuan.embedding.create", model: "hunyuan-embedding", noDims: true},
	{codec: "openai_embedding", endpoint: "tokenhub.embedding.create", model: "text-embedding-3-small", noDims: true},
	{codec: "openai_embedding", endpoint: "groq.embedding.create", model: "nomic-embed-text-v1_5", noDims: true},
	{codec: "openai_embedding", endpoint: "fireworks.embedding.create", model: "nomic-ai/nomic-embed-text-v1.5"},
	{codec: "openai_embedding", endpoint: "nvidia_nim.embedding.create", model: "nvidia/nv-embedqa-e5-v5"},
	{codec: "openai_embedding", endpoint: "openrouter.embedding.create", model: "openai/text-embedding-3-small"},
	{codec: "openai_embedding", endpoint: "together.embedding.create", model: "togethercomputer/m2-bert-80M-8k-retrieval", noDims: true},
	{codec: "openai_embedding", endpoint: "openai.embedding.create", model: "text-embedding-3-small"},
	{codec: "google_embedding", endpoint: "google.embedding.batch_create", model: "gemini-embedding-001"},
	{codec: "voyage_embedding", endpoint: "voyage.embedding.create", model: "voyage-3"},
	{codec: "cohere_embedding", endpoint: "cohere.embedding.create", model: "embed-v4.0"},
}

func TestPropertyExtendedEmbeddingMatrix(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		count := rapid.IntRange(1, 3).Draw(rt, "count")
		texts := make([]string, count)
		for i := range texts {
			texts[i] = pbtText(rt, fmt.Sprintf("ext_emb_%d", i))
		}
		dim := rapid.SampledFrom([]int{128, 256, 512, 1024}).Draw(rt, "dim")
		src := rapid.SampledFrom(pbtExtendedEmbeddingSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtExtendedEmbeddingSpecs).Draw(rt, "dst")

		srcEp, err := retrieval.ForEndpoint(src.endpoint)
		if err != nil {
			rt.Fatalf("ForEndpoint(%s): %v", src.endpoint, err)
		}
		var dimPtr *int
		if !src.noDims {
			dimPtr = &dim
		}
		rawBody, err := srcEp.EncodeEmbedding(&retrieval.EmbeddingRequest{
			Model: src.model, Inputs: retrieval.TextEmbeddingInputs(texts...), Dimensions: dimPtr,
		}, &structure.Exchange{})
		if err != nil {
			rt.Fatalf("seed %s: %v", src.endpoint, err)
		}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(rawBody))
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode %s: %v", src.endpoint, err)
		}
		outWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outWire)
		if err != nil || len(reReq.Embedding.Values) != len(texts) {
			rt.Fatalf("redecode %s: err=%v len=%d want=%d", dst.endpoint, err, len(reReq.Embedding.Values), len(texts))
		}
		for i := range texts {
			if reReq.Embedding.Values[i] != texts[i] {
				rt.Fatalf("%s -> %s value[%d] = %q, want %q", src.endpoint, dst.endpoint, i, reReq.Embedding.Values[i], texts[i])
			}
		}
		if !src.noDims && !dst.noDims {
			if reReq.Embedding.Ext == nil || reReq.Embedding.Ext.EmbeddingOptions == nil || reReq.Embedding.Ext.EmbeddingOptions.Dimensions == nil || *reReq.Embedding.Ext.EmbeddingOptions.Dimensions != int64(dim) {
				rt.Fatalf("%s -> %s dimensions lost: body=%s", src.endpoint, dst.endpoint, outWire.Body)
			}
		}

		vectors := make([]retrieval.EmbeddingVector, count)
		want32 := make([][]float32, count)
		for i := range count {
			f64 := make([]float64, 4)
			f32 := make([]float32, 4)
			for j := range 4 {
				v := float32(rapid.IntRange(-100, 100).Draw(rt, fmt.Sprintf("ev_%d_%d", i, j))) * 0.25
				f32[j], f64[j] = v, float64(v)
			}
			vectors[i] = retrieval.EmbeddingVector{Index: i, Float: f64}
			want32[i] = f32
		}
		toks := rapid.Int64Range(2, 300).Draw(rt, "toks")
		srcRespBody, err := srcEp.EncodeResponse(&retrieval.Response{
			ID: "emb-ext-1", Model: src.model,
			Embedding: &retrieval.EmbeddingResult{Vectors: vectors, WireEncoding: retrieval.WireFloat},
			Usage:     retrieval.Usage{InputTokens: toks},
		})
		if err != nil {
			rt.Fatalf("seed resp %s: %v", src.endpoint, err)
		}
		midResp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(srcRespBody))
		if err != nil || midResp.Validate() != nil {
			rt.Fatalf("decode resp %s: %v", src.endpoint, err)
		}
		dstRespWire, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, midResp)
		if err != nil {
			rt.Fatalf("encode resp %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		finalResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstRespWire)
		if err != nil || len(finalResp.Embedding.Embeddings) != count {
			rt.Fatalf("redecode resp %s: err=%v", dst.endpoint, err)
		}
		for i := range count {
			if fmt.Sprint(retrieval.Float32s(finalResp.Embedding.Embeddings[i])) != fmt.Sprint(want32[i]) {
				rt.Fatalf("resp vector[%d] mismatch %s -> %s", i, src.endpoint, dst.endpoint)
			}
		}

		b64Img := base64.StdEncoding.EncodeToString(pbtTinyPNG(rt))
		mmSeed, _ := json.Marshal(map[string]any{
			"model": "qwen2.5vl:7b",
			"input": map[string]any{"text": texts[0], "image": "data:image/png;base64," + b64Img},
		})
		mmReq, _, err := pbtCodec(rt, "ollama_embedding").DecodeRequest(structure.Call{Model: "qwen2.5vl:7b", Endpoint: "ollama.embedding.create", ClientCodec: "ollama_embedding"}, pbtWire(mmSeed))
		if err != nil {
			rt.Fatalf("decode ollama multimodal embed: %v", err)
		}
		mmOut, _, err := pbtCodec(rt, "voyage_embedding").EncodeRequest(structure.Call{Model: "voyage-multimodal-3", Endpoint: "voyage.embedding.create~multimodal", ClientCodec: "ollama_embedding"}, mmReq)
		if err != nil || !bytes.Contains(mmOut.Body, []byte(b64Img)) {
			rt.Fatalf("ollama -> voyage multimodal lost image bytes: err=%v body=%s", err, mmOut.Body)
		}
		if count > 1 {
			if _, _, qerr := pbtCodec(rt, "openai_embedding").EncodeRequest(structure.Call{Model: "tao-8k", Endpoint: "qianfan.embedding.create", ClientCodec: src.codec}, req); qerr == nil {
				rt.Fatalf("qianfan tao-8k with %d inputs expected rejection", count)
			}
		}
	})
}

var pbtExtendedRerankSpecs = []pbtEndpointSpec{
	{codec: "cohere_rerank", endpoint: "cohere.rerank.create", model: "rerank-v3.5"},
	{codec: "cohere_rerank", endpoint: "cohere.rerank.create~v1", model: "rerank-v3.5"},
	{codec: "cohere_rerank", endpoint: "openrouter.rerank.create", model: "cohere/rerank-v3.5"},
	{codec: "cohere_rerank", endpoint: "together.rerank.create", model: "Salesforce/Llama-Rank-V1"},
	{codec: "jina_rerank", endpoint: "jina.rerank.create", model: "jina-reranker-v2"},
	{codec: "jina_rerank", endpoint: "vllm.rerank.create", model: "BAAI/bge-reranker-v2-m3"},
	{codec: "voyage_rerank", endpoint: "voyage.rerank.create", model: "rerank-2"},
	{codec: "dashscope_rerank", endpoint: "dashscope.rerank.create", model: "gte-rerank"},
	{codec: "dashscope_rerank", endpoint: "dashscope.rerank.create~compatible", model: "gte-rerank"},
	{codec: "tei_rerank", endpoint: "tei.rerank.create", model: "bge-reranker"},
	{codec: "siliconflow_rerank", endpoint: "siliconflow.rerank.create", model: "Qwen/Qwen3-Reranker-8B"},
	{codec: "infiniai_rerank", endpoint: "infiniai.rerank.create", model: "bge-reranker-v2-m3"},
	{codec: "google_rank", endpoint: "google.rerank.create~discovery_engine", model: "semantic-ranker-default@latest"},
	{codec: "zhipu_rerank", endpoint: "zhipu.rerank.create", model: "rerank"},
	{codec: "qianfan_rerank", endpoint: "qianfan.rerank.create", model: "bce-reranker-base"},
}

func TestPropertyExtendedRerankMatrix(t *testing.T) {
	noTopN := map[string]bool{"tei_rerank": true, "infiniai_rerank": true}
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtExtendedRerankSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtExtendedRerankSpecs).Draw(rt, "dst")
		query := pbtText(rt, "rr_q")
		docCount := rapid.IntRange(2, 5).Draw(rt, "rr_docs")
		docs := make([]retrieval.RerankItem, docCount)
		for i := range docs {
			docs[i] = retrieval.TextRerankItem(pbtText(rt, fmt.Sprintf("rr_d_%d", i)))
		}
		topN := rapid.IntRange(1, docCount).Draw(rt, "rr_topN")
		srcEp, err := retrieval.ForEndpoint(src.endpoint)
		if err != nil {
			rt.Fatalf("ForEndpoint(%s): %v", src.endpoint, err)
		}
		reqBody, err := srcEp.EncodeRerank(&retrieval.RerankRequest{
			Model: src.model, Query: retrieval.TextRerankItem(query), Documents: docs, TopN: &topN, ReturnDocuments: true,
		}, &structure.Exchange{})
		if err != nil {
			rt.Fatalf("seed rerank %s: %v", src.endpoint, err)
		}
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(reqBody))
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode rerank %s: %v", src.endpoint, err)
		}
		outReqWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode rerank %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		if dst.codec == "google_rank" {
			recs := gjson.GetBytes(outReqWire.Body, "records").Array()
			if len(recs) != docCount || recs[0].Get("id").String() != "0" {
				rt.Fatalf("google_rank records mismatch: %s", outReqWire.Body)
			}
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outReqWire)
		if err != nil || reReq.Reranking.Query != query {
			rt.Fatalf("redecode rerank %s: err=%v query=%q", dst.endpoint, err, reReq.Reranking.Query)
		}
		if !noTopN[src.codec] && !noTopN[dst.codec] && (reReq.Reranking.TopN == nil || *reReq.Reranking.TopN != int64(topN)) {
			rt.Fatalf("%s -> %s topN = %v, want %d", src.endpoint, dst.endpoint, reReq.Reranking.TopN, topN)
		}

		hits := make([]retrieval.RerankHit, docCount)
		for i := range docCount {
			hits[i] = retrieval.RerankHit{Index: (i + 1) % docCount, Score: math.Round((0.96-float64(i)*0.12)*100) / 100}
		}
		respBody, err := srcEp.EncodeResponse(&retrieval.Response{
			ID: "rr-ext-1", Model: src.model,
			Rerank: &retrieval.RerankResult{ID: "rr-ext-1", Results: hits},
			Usage:  retrieval.Usage{InputTokens: 36, RerankSearchUnits: 1},
		})
		if err != nil {
			rt.Fatalf("seed rerank resp %s: %v", src.endpoint, err)
		}
		resp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(respBody))
		if err != nil || resp.Validate() != nil {
			rt.Fatalf("decode rerank resp %s: %v", src.endpoint, err)
		}
		outRespWire, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, resp)
		if err != nil {
			rt.Fatalf("encode rerank resp %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outRespWire)
		if err != nil || len(reResp.Reranking.Ranking) != docCount {
			rt.Fatalf("redecode rerank resp %s: err=%v len=%d", dst.endpoint, err, len(reResp.Reranking.Ranking))
		}
		for i, r := range reResp.Reranking.Ranking {
			if int(r.Index) != hits[i].Index || math.Abs(r.RelevanceScore-hits[i].Score) > 1e-6 {
				rt.Fatalf("%s -> %s hit[%d] = (%d,%v), want (%d,%v)", src.endpoint, dst.endpoint, i, r.Index, r.RelevanceScore, hits[i].Index, hits[i].Score)
			}
		}

		typoResp := []byte(`{"model":"bge-reranker-v2-m3","results":[{"index":1,"relavance_score":0.88},{"index":0,"relevance_score":0.42}],"usage":{"prompt_tokens":19}}`)
		infiniResp, _, err := pbtCodec(rt, "infiniai_rerank").DecodeResponse(structure.Call{Model: "bge-reranker-v2-m3", Endpoint: "infiniai.rerank.create", ClientCodec: "infiniai_rerank"}, pbtWire(typoResp))
		if err != nil || len(infiniResp.Reranking.Ranking) != 2 || math.Abs(infiniResp.Reranking.Ranking[0].RelevanceScore-0.88) > 1e-6 {
			rt.Fatalf("infiniai relavance_score typo decode failed: err=%v resp=%+v", err, infiniResp)
		}
	})
}

var pbtCloudAndCompatSpeechSpecs = []pbtEndpointSpec{
	{codec: "polly_speech", endpoint: "amazon_polly.audio.speech", model: "neural"},
	{codec: "google_cloud_tts", endpoint: "google.audio.speech~cloud_tts", model: "chirp_3"},
	{codec: "openai_speech", endpoint: "openai.audio.speech", model: "tts-1"},
	{codec: "openai_speech", endpoint: "groq.audio.speech", model: "playai-tts"},
	{codec: "openai_speech", endpoint: "together.audio.speech", model: "cartesia/sonic"},
	{codec: "openai_speech", endpoint: "deepinfra.audio.speech", model: "hexgrad/Kokoro-82M"},
	{codec: "openai_speech", endpoint: "ollama.audio.speech", model: "kokoro"},
	{codec: "openai_speech", endpoint: "vllm.audio.speech", model: "tts-1"},
	{codec: "openai_speech", endpoint: "azure.audio.speech", model: "gpt-4o-mini-tts"},
	{codec: "xai_speech", endpoint: "xai.audio.speech", model: "grok-tts"},
	{codec: "mistral_speech", endpoint: "mistral.audio.speech", model: "voxtral-mini-tts"},
}

func pbtBuildExtendedSpeechReqWire(spec pbtEndpointSpec, text, voice string, speed float64) *structure.Wire {
	switch spec.codec {
	case "polly_speech":
		b, _ := json.Marshal(map[string]any{"Text": text, "VoiceId": voice, "OutputFormat": "pcm", "SampleRate": "16000", "Engine": "neural", "LanguageCode": "en-US"})
		return pbtWire(b)
	case "google_cloud_tts":
		b, _ := json.Marshal(map[string]any{
			"input":       map[string]any{"text": text},
			"voice":       map[string]any{"languageCode": "en-US", "name": voice},
			"audioConfig": map[string]any{"audioEncoding": "PCM", "sampleRateHertz": 24000, "speakingRate": speed},
		})
		return pbtWire(b)
	default:
		return pbtBuildSpeechReqWire(spec, text, voice, speed)
	}
}

func pbtBuildExtendedSpeechRespWire(codec string, pcm []byte, charCount int) *structure.Wire {
	switch codec {
	case "polly_speech":
		return &structure.Wire{
			Binary:     pcm,
			Header:     http.Header{"Content-Type": {"audio/pcm"}, "X-Amzn-Requestcharacters": {strconv.Itoa(charCount)}},
			Query:      url.Values{},
			PathParams: map[string]string{},
		}
	case "google_cloud_tts":
		b, _ := json.Marshal(map[string]any{"audioContent": base64.StdEncoding.EncodeToString(pcm)})
		return pbtWire(b)
	default:
		return pbtBuildSpeechRespWire(codec, pcm)
	}
}

func TestPropertyExtendedSpeechAndCloudAudioMatrix(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(pbtCloudAndCompatSpeechSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(pbtCloudAndCompatSpeechSpecs).Draw(rt, "dst")
		text := pbtText(rt, "cloud_tts")
		voice := rapid.SampledFrom([]string{"Joanna", "Matthew", "Kore", "alloy"}).Draw(rt, "voice")
		speed := float64(rapid.IntRange(50, 180).Draw(rt, "speed")) / 100.0

		srcReqWire := pbtBuildExtendedSpeechReqWire(src, text, voice, speed)
		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcReqWire)
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode speech %s: %v", src.endpoint, err)
		}
		outWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode speech %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outWire)
		if err != nil || reReq.Speech.Text != text {
			rt.Fatalf("redecode speech %s: err=%v got=%q want=%q", dst.endpoint, err, reReq.Speech.Text, text)
		}

		pcm := make([]byte, rapid.IntRange(4, 16).Draw(rt, "pcm_n")*2)
		for i := range pcm {
			pcm[i] = byte(rapid.IntRange(1, 250).Draw(rt, fmt.Sprintf("b_%d", i)))
		}
		resp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Endpoint: src.endpoint, Request: srcReqWire}, pbtBuildExtendedSpeechRespWire(src.codec, pcm, len(text)))
		if err != nil || resp.Validate() != nil {
			rt.Fatalf("decode speech resp %s: %v", src.endpoint, err)
		}
		dstReqWire := pbtBuildExtendedSpeechReqWire(dst, text, voice, speed)
		outResp, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Endpoint: dst.endpoint, Request: dstReqWire}, resp)
		if err != nil {
			rt.Fatalf("encode speech resp %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Endpoint: dst.endpoint, Request: dstReqWire}, outResp)
		if err != nil || reResp.Speech.Audio != base64.StdEncoding.EncodeToString(pcm) {
			rt.Fatalf("speech audio payload mismatch %s -> %s: err=%v", src.endpoint, dst.endpoint, err)
		}

		zhLang := "zh"
		pollyLex, _ := json.Marshal(map[string]any{"LexiconNames": []string{"l1", "l2", "l3", "l4", "l5", "l6"}})
		pollyReq := &composite.Request{
			Kind:  composite.KindSpeech,
			Model: "neural",
			Speech: &composite.SpeechRequest{
				SpeechModelCallOptions: v4.SpeechModelCallOptions{
					Text:            text,
					Voice:           &voice,
					Language:        &zhLang,
					ProviderOptions: map[string]json.RawMessage{"polly": pollyLex},
				},
			},
		}
		pw, _, err := pbtCodec(rt, "polly_speech").EncodeRequest(structure.Call{Model: "neural", Endpoint: "amazon_polly.audio.speech", ClientCodec: "openai_speech"}, pollyReq)
		if err != nil || gjson.GetBytes(pw.Body, "LanguageCode").String() != "cmn-CN" || len(gjson.GetBytes(pw.Body, "LexiconNames").Array()) != 5 {
			rt.Fatalf("polly alias/lexicon failed: err=%v body=%s", err, pw.Body)
		}
		pollyJSONMeta, _ := json.Marshal(map[string]any{"OutputFormat": "json"})
		pollyReq.Speech.ProviderOptions = map[string]json.RawMessage{"polly": pollyJSONMeta}
		if _, _, jerr := pbtCodec(rt, "polly_speech").EncodeRequest(structure.Call{Model: "neural", Endpoint: "amazon_polly.audio.speech", ClientCodec: "polly_speech"}, pollyReq); jerr == nil {
			rt.Fatalf("polly OutputFormat=json must be rejected")
		}

		scriptLang := "zh-Hans-CN"
		fastSpeed := 3.5
		kVoice := "Kore"
		gReq := &composite.Request{
			Kind:  composite.KindSpeech,
			Model: "chirp_3",
			Speech: &composite.SpeechRequest{
				SpeechModelCallOptions: v4.SpeechModelCallOptions{
					Text:     text,
					Voice:    &kVoice,
					Language: &scriptLang,
					Speed:    &fastSpeed,
				},
			},
		}
		gw, _, err := pbtCodec(rt, "google_cloud_tts").EncodeRequest(structure.Call{Model: "chirp_3", Endpoint: "google.audio.speech~cloud_tts", ClientCodec: "openai_speech"}, gReq)
		if err != nil || gjson.GetBytes(gw.Body, "voice.languageCode").String() != "zh-CN" || gjson.GetBytes(gw.Body, "audioConfig.speakingRate").Float() != 2.0 {
			rt.Fatalf("google_cloud_tts script strip / speed clamp failed: err=%v body=%s", err, gw.Body)
		}
		overBytes := strings.Repeat("语", 1700) // 5100 UTF-8 bytes > 5000 limit, but 1700 runes < 6000
		gReq.Speech.Text = overBytes
		var unsup *structure.UnsupportedError
		if _, _, berr := pbtCodec(rt, "google_cloud_tts").EncodeRequest(structure.Call{Model: "chirp_3", Endpoint: "google.audio.speech~cloud_tts", ClientCodec: "openai_speech"}, gReq); !errors.As(berr, &unsup) {
			rt.Fatalf("google_cloud_tts >5000 UTF-8 bytes expected UnsupportedError, got %v", berr)
		}
	})
}

func TestPropertyExtendedTranscriptionAndDiarizationMatrix(t *testing.T) {
	syncSpecs := []pbtTranscriptionSpec{
		{codec: "google_cloud_stt", endpoint: "google.audio.transcribe~cloud_stt", model: "chirp_2"},
		{codec: "siliconflow_transcription", endpoint: "siliconflow.audio.transcribe", model: "FunAudioLLM/SenseVoiceSmall"},
		{codec: "openai_transcription", endpoint: "openai.audio.transcribe", model: "whisper-1"},
		{codec: "openai_transcription", endpoint: "groq.audio.transcribe", model: "whisper-large-v3"},
		{codec: "deepgram_transcription", endpoint: "deepgram.audio.transcribe", model: "nova-3"},
		{codec: "elevenlabs_transcription", endpoint: "elevenlabs.audio.transcribe", model: "scribe_v1"},
		{codec: "mistral_transcription", endpoint: "mistral.audio.transcribe", model: "voxtral-mini-transcribe"},
	}

	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(syncSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(syncSpecs).Draw(rt, "dst")
		wav := []byte(fmt.Sprintf("RIFF-stt-%d", rapid.IntRange(10, 999).Draw(rt, "wav_n")))

		var srcWire *structure.Wire
		switch src.codec {
		case "google_cloud_stt":
			b, _ := json.Marshal(map[string]any{
				"config":  map[string]any{"model": src.model, "languageCodes": []string{"en-US"}, "autoDecodingConfig": map[string]any{}, "features": map[string]any{"diarizationConfig": map[string]any{}}},
				"content": base64.StdEncoding.EncodeToString(wav),
			})
			srcWire = pbtWire(b)
		case "siliconflow_transcription":
			f := &structure.Form{}
			f.Add("model", src.model)
			f.AddFile("file", structure.FormFile{Filename: "clip.wav", MediaType: "audio/wav", Data: wav})
			srcWire = &structure.Wire{Form: f, Header: http.Header{}, Query: url.Values{}, PathParams: map[string]string{}}
		default:
			srcWire = pbtBuildTranscriptionReqWire(src, wav, "en")
		}

		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode stt %s: %v", src.endpoint, err)
		}
		outWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode stt %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outWire)
		if err != nil || reReq.Transcription.Audio != base64.StdEncoding.EncodeToString(wav) {
			rt.Fatalf("redecode stt %s: err=%v", dst.endpoint, err)
		}

		gsURI := fmt.Sprintf("gs://cchp-audio-bucket/clip_%d.wav", rapid.IntRange(1, 500).Draw(rt, "gs_id"))
		gsBody, _ := json.Marshal(map[string]any{
			"config": map[string]any{"model": "chirp_2", "languageCodes": []string{"en-US"}},
			"uri":    gsURI,
		})
		gsReq, _, err := pbtCodec(rt, "google_cloud_stt").DecodeRequest(structure.Call{Model: "chirp_2", Endpoint: "google.audio.transcribe~cloud_stt", ClientCodec: "google_cloud_stt"}, pbtWire(gsBody))
		if err != nil {
			rt.Fatalf("decode gs:// cloud_stt: %v", err)
		}
		gsOut, _, err := pbtCodec(rt, "google_cloud_stt").EncodeRequest(structure.Call{Model: "chirp_2", Endpoint: "google.audio.transcribe~cloud_stt", ClientCodec: "google_cloud_stt"}, gsReq)
		if err != nil || gjson.GetBytes(gsOut.Body, "uri").String() != gsURI {
			rt.Fatalf("roundtrip gs:// cloud_stt: err=%v body=%s", err, gsOut.Body)
		}
		httpsURL := "https://cdn.example.test/clip.wav"
		gsReq.Transcription.Ext.TranscriptionOptions.AudioURL = &httpsURL
		var unsup *structure.UnsupportedError
		if _, _, herr := pbtCodec(rt, "google_cloud_stt").EncodeRequest(structure.Call{Model: "chirp_2", Endpoint: "google.audio.transcribe~cloud_stt", ClientCodec: "google_cloud_stt"}, gsReq); !errors.As(herr, &unsup) {
			rt.Fatalf("cloud_stt https:// uri expected UnsupportedError, got %v", herr)
		}

		w1 := rapid.SampledFrom([]string{"hello", "sunny", "ceramic"}).Draw(rt, "w1")
		w2 := rapid.SampledFrom([]string{"world", "meadow", "teapot"}).Draw(rt, "w2")
		dur := float64(rapid.IntRange(3, 15).Draw(rt, "stt_dur"))
		sttRespRaw, _ := json.Marshal(map[string]any{
			"results": []any{map[string]any{
				"languageCode":    "en-US",
				"resultEndOffset": fmt.Sprintf("%.3fs", dur),
				"alternatives": []any{map[string]any{
					"transcript": w1 + " " + w2,
					"words": []any{
						map[string]any{"word": w1, "startOffset": "0.100s", "endOffset": "0.600s", "speakerLabel": "1"},
						map[string]any{"word": w2, "startOffset": "0.700s", "endOffset": fmt.Sprintf("%.3fs", dur), "speakerLabel": "2"},
					},
				}},
			}},
			"metadata": map[string]any{"totalBilledDuration": fmt.Sprintf("%.3fs", dur)},
		})
		sttMid, _, err := pbtCodec(rt, "google_cloud_stt").DecodeResponse(structure.Call{Model: "chirp_2", Endpoint: "google.audio.transcribe~cloud_stt"}, pbtWire(sttRespRaw))
		if err != nil || sttMid.Validate() != nil {
			rt.Fatalf("decode cloud_stt resp: %v", err)
		}
		verboseForm := &structure.Form{}
		verboseForm.Add("response_format", "verbose_json")
		var reqCtx *structure.Wire
		if dst.codec == "openai_transcription" {
			reqCtx = &structure.Wire{Form: verboseForm}
		}
		dstResp, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, Request: reqCtx}, sttMid)
		if err != nil {
			rt.Fatalf("encode cloud_stt resp -> %s: %v", dst.endpoint, err)
		}
		finalResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint}, dstResp)
		if err != nil || finalResp.Transcription.Text != w1+" "+w2 {
			rt.Fatalf("redecode stt resp %s: err=%v text=%q", dst.endpoint, err, finalResp.Transcription.Text)
		}
	})
}

func TestPropertyExtendedModerationAllFiveCodecsMatrix(t *testing.T) {
	allFive := []pbtEndpointSpec{
		{codec: "openai_moderation", endpoint: "openai.moderation.create", model: "omni-moderation-latest"},
		{codec: "mistral_moderation", endpoint: "mistral.moderation.create", model: "mistral-moderation-latest"},
		{codec: "mistral_chat_moderation", endpoint: "mistral.moderation.create~chat", model: "mistral-moderation-latest"},
		{codec: "google_model_armor", endpoint: "google.moderation.create~model_armor", model: "projects/p/locations/us/templates/t"},
		{codec: "azure_content_safety", endpoint: "azure_content_safety.moderation.create", model: "2024-09-01"},
	}

	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(allFive).Draw(rt, "src")
		dst := rapid.SampledFrom(allFive).Draw(rt, "dst")
		txt := pbtText(rt, "mod_txt")
		hit := rapid.Bool().Draw(rt, "mod_hit")

		var srcBody []byte
		switch src.codec {
		case "google_model_armor":
			srcBody, _ = json.Marshal(map[string]any{"userPromptData": map[string]any{"text": txt}})
		case "azure_content_safety":
			srcBody, _ = json.Marshal(map[string]any{"text": txt, "categories": []string{"Hate", "Violence"}})
		case "mistral_chat_moderation":
			srcBody, _ = json.Marshal(map[string]any{"model": src.model, "input": []any{map[string]any{"role": "user", "content": txt}}})
		case "mistral_moderation":
			if rapid.Bool().Draw(rt, "use_inputs_alias") {
				srcBody, _ = json.Marshal(map[string]any{"model": src.model, "inputs": txt, "metadata": map[string]any{"trace": "t1"}})
			} else {
				srcBody, _ = json.Marshal(map[string]any{"model": src.model, "input": txt})
			}
		default:
			srcBody, _ = json.Marshal(map[string]any{"model": src.model, "input": txt})
		}

		req, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(srcBody))
		if err != nil || req.Validate() != nil {
			rt.Fatalf("decode moderation %s: %v", src.codec, err)
		}
		outWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, req)
		if err != nil {
			rt.Fatalf("encode moderation %s -> %s: %v", src.codec, dst.codec, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outWire)
		if err != nil || len(reReq.Moderation.Inputs) != 1 || reReq.Moderation.Inputs[0] != txt {
			rt.Fatalf("redecode moderation %s: err=%v inputs=%v", dst.codec, err, reReq.Moderation.Inputs)
		}

		var respRaw []byte
		switch src.codec {
		case "google_model_armor":
			state := "NO_MATCH_FOUND"
			conf := "CONFIDENCE_LEVEL_UNSPECIFIED"
			if hit {
				state, conf = "MATCH_FOUND", "HIGH"
			}
			respRaw, _ = json.Marshal(map[string]any{
				"sanitizationResult": map[string]any{
					"filterMatchState": state,
					"invocationResult": "SUCCESS",
					"filterResults": map[string]any{
						"rai": map[string]any{"raiFilterResult": map[string]any{
							"executionState": "EXECUTION_SUCCESS",
							"matchState":     state,
							"raiFilterTypeResults": map[string]any{
								"hate_speech": map[string]any{"matchState": state, "confidenceLevel": conf},
							},
						}},
					},
				},
			})
		case "azure_content_safety":
			sev := 0
			if hit {
				sev = rapid.SampledFrom([]int{2, 4, 6}).Draw(rt, "az_sev")
			}
			respRaw, _ = json.Marshal(map[string]any{
				"categoriesAnalysis": []any{
					map[string]any{"category": "Hate", "severity": sev},
					map[string]any{"category": "Violence", "severity": 0},
				},
			})
		default:
			sc := 0.02
			if hit {
				sc = 0.92
			}
			catKey := "hate"
			if src.codec == "mistral_moderation" || src.codec == "mistral_chat_moderation" {
				catKey = "hate_and_discrimination"
			}
			item := map[string]any{
				"categories":      map[string]bool{catKey: hit},
				"category_scores": map[string]float64{catKey: sc},
			}
			if src.codec == "openai_moderation" {
				item["flagged"] = hit
			}
			respRaw, _ = json.Marshal(map[string]any{"id": "mod-5", "model": src.model, "results": []any{item}})
		}

		midResp, _, err := pbtCodec(rt, src.codec).DecodeResponse(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, pbtWire(respRaw))
		if err != nil || midResp.Validate() != nil {
			rt.Fatalf("decode moderation resp %s: %v", src.codec, err)
		}
		dstRespWire, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, midResp)
		if err != nil {
			rt.Fatalf("encode moderation resp %s -> %s: %v", src.codec, dst.codec, err)
		}
		finalResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstRespWire)
		if err != nil || len(finalResp.Moderation.Results) != 1 {
			rt.Fatalf("redecode moderation resp %s: err=%v", dst.codec, err)
		}
		anyHit := false
		for _, v := range finalResp.Moderation.Results[0].Categories {
			if v {
				anyHit = true
			}
		}
		if anyHit != hit {
			rt.Fatalf("moderation verdict %s -> %s got hit=%v, want %v (body=%s)", src.codec, dst.codec, anyHit, hit, dstRespWire.Body)
		}

		multiTurnBody, _ := json.Marshal(map[string]any{
			"model": "mistral-moderation-latest",
			"input": []any{map[string]any{"role": "user", "content": "hi"}, map[string]any{"role": "assistant", "content": "hello"}},
		})
		mtReq, _, err := pbtCodec(rt, "mistral_chat_moderation").DecodeRequest(structure.Call{Model: "mistral-moderation-latest", Endpoint: "mistral.moderation.create~chat", ClientCodec: "mistral_chat_moderation"}, pbtWire(multiTurnBody))
		if err != nil {
			rt.Fatalf("decode multi-turn mistral_chat_moderation: %v", err)
		}
		var unsup *structure.UnsupportedError
		if _, _, merr := pbtCodec(rt, "google_model_armor").EncodeRequest(structure.Call{Model: "t", Endpoint: "google.moderation.create~model_armor", ClientCodec: "mistral_chat_moderation"}, mtReq); !errors.As(merr, &unsup) {
			rt.Fatalf("contextual chat moderation -> model_armor expected UnsupportedError, got %v", merr)
		}

		emoji10001 := strings.Repeat("🚀", 10001) // 10001 Unicode code points (> 10000 rune limit per MOD-079)
		oaiEmojiBody, _ := json.Marshal(map[string]any{"model": "omni-moderation-latest", "input": emoji10001})
		emojiReq, _, err := pbtCodec(rt, "openai_moderation").DecodeRequest(structure.Call{Model: "omni-moderation-latest", Endpoint: "openai.moderation.create", ClientCodec: "openai_moderation"}, pbtWire(oaiEmojiBody))
		if err != nil {
			rt.Fatal(err)
		}
		if _, _, aerr := pbtCodec(rt, "azure_content_safety").EncodeRequest(structure.Call{Model: "2024-09-01", Endpoint: "azure_content_safety.moderation.create", ClientCodec: "openai_moderation"}, emojiReq); !errors.As(aerr, &unsup) {
			rt.Fatalf("azure_content_safety 10001 Unicode code points expected UnsupportedError, got %v", aerr)
		}
	})
}

func TestPropertyExtendedImageSiliconFlowMatrix(t *testing.T) {
	sfSpec := pbtEndpointSpec{codec: "siliconflow_image", endpoint: "siliconflow.image.generate", model: "Kwai-Kolors/Kolors", singleOnly: true}
	rapid.Check(t, func(rt *rapid.T) {
		peer := rapid.SampledFrom(pbtImageGenSpecs).Draw(rt, "peer")
		prompt := pbtText(rt, "sf_prompt")
		seed := rapid.Int64Range(1, 999999).Draw(rt, "sf_seed")
		ratio := rapid.SampledFrom([]string{"1:1", "16:9", "9:16", "4:3", "3:4"}).Draw(rt, "sf_ratio")
		wmFalse := false

		imgReq := &composite.Request{
			Kind:  composite.KindImage,
			Model: sfSpec.model,
			Image: &composite.ImageRequest{
				ImageModelCallOptions: v4.ImageModelCallOptions{
					Prompt:          &prompt,
					N:               1,
					Seed:            &seed,
					AspectRatio:     &ratio,
					ProviderOptions: map[string]json.RawMessage{},
				},
				Ext: &composite.RequestExt{
					ImageGenerationOptions: &ext.ImageGenerationOptions{Watermark: &wmFalse},
				},
			},
		}
		sfWire, _, err := pbtCodec(rt, sfSpec.codec).EncodeRequest(structure.Call{Model: sfSpec.model, Endpoint: sfSpec.endpoint, ClientCodec: peer.codec}, imgReq)
		if err != nil {
			rt.Fatalf("encode siliconflow_image: %v", err)
		}
		if sfWire.Header.Get("X-Enable-Watermark") != "0" || gjson.GetBytes(sfWire.Body, "image_size").String() == "" {
			rt.Fatalf("siliconflow_image watermark header / image_size missing: hdr=%v body=%s", sfWire.Header, sfWire.Body)
		}
		decodedSF, _, err := pbtCodec(rt, sfSpec.codec).DecodeRequest(structure.Call{Model: sfSpec.model, Endpoint: sfSpec.endpoint, ClientCodec: sfSpec.codec}, sfWire)
		if err != nil || decodedSF.Validate() != nil {
			rt.Fatalf("decode siliconflow_image: %v", err)
		}
		peerWire, _, err := pbtCodec(rt, peer.codec).EncodeRequest(structure.Call{Model: peer.model, Endpoint: peer.endpoint, ClientCodec: sfSpec.codec}, decodedSF)
		if err != nil {
			rt.Fatalf("siliconflow_image -> %s: %v", peer.endpoint, err)
		}
		rePeer, _, err := pbtCodec(rt, peer.codec).DecodeRequest(structure.Call{Model: peer.model, Endpoint: peer.endpoint, ClientCodec: peer.codec}, peerWire)
		if err != nil || rePeer.Image.Prompt == nil || *rePeer.Image.Prompt != prompt {
			rt.Fatalf("redecode %s: err=%v", peer.endpoint, err)
		}

		b64 := base64.StdEncoding.EncodeToString(pbtTinyPNG(rt))
		mt := "image/png"
		refCount := rapid.IntRange(1, 3).Draw(rt, "sf_refs")
		files := make([]v4.ImageModelFile, refCount)
		for i := range files {
			files[i] = v4.ImageModelFile{Type: v4.ImageModelFileTypeFile, Data: b64, MediaType: &mt}
		}
		editReq := &composite.Request{
			Kind:  composite.KindImage,
			Model: "Qwen/Qwen-Image-Edit-2509",
			Image: &composite.ImageRequest{
				ImageModelCallOptions: v4.ImageModelCallOptions{Prompt: &prompt, N: 1, Files: files, ProviderOptions: map[string]json.RawMessage{}},
			},
		}
		ew, _, err := pbtCodec(rt, sfSpec.codec).EncodeRequest(structure.Call{Model: "Qwen/Qwen-Image-Edit-2509", Endpoint: sfSpec.endpoint, ClientCodec: "openai_image"}, editReq)
		if err != nil || gjson.GetBytes(ew.Body, "image_size").Exists() {
			rt.Fatalf("Qwen-Image-Edit must omit image_size: err=%v body=%s", err, ew.Body)
		}
		reEdit, _, err := pbtCodec(rt, sfSpec.codec).DecodeRequest(structure.Call{Model: "Qwen/Qwen-Image-Edit-2509", Endpoint: sfSpec.endpoint, ClientCodec: sfSpec.codec}, ew)
		if err != nil || len(reEdit.Image.Files) != refCount {
			rt.Fatalf("redecode Qwen-Image-Edit refs: err=%v got=%d want=%d", err, len(reEdit.Image.Files), refCount)
		}

		editReq.Image.N = 2
		if _, _, nerr := pbtCodec(rt, sfSpec.codec).EncodeRequest(structure.Call{Model: sfSpec.model, Endpoint: sfSpec.endpoint, ClientCodec: "openai_image"}, editReq); nerr == nil {
			rt.Fatalf("siliconflow_image N=2 expected rejection")
		}
		editReq.Image.N = 1
		fourFiles := make([]v4.ImageModelFile, 4)
		for i := range fourFiles {
			fourFiles[i] = v4.ImageModelFile{Type: v4.ImageModelFileTypeFile, Data: b64, MediaType: &mt}
		}
		editReq.Image.Files = fourFiles
		if _, _, ferr := pbtCodec(rt, sfSpec.codec).EncodeRequest(structure.Call{Model: sfSpec.model, Endpoint: sfSpec.endpoint, ClientCodec: "openai_image"}, editReq); ferr == nil {
			rt.Fatalf("siliconflow_image 4 reference images expected rejection")
		}

		oaiRespRaw, _ := json.Marshal(map[string]any{"created": 1760000000, "data": []any{map[string]any{"b64_json": b64}}})
		baseResp, _, err := pbtCodec(rt, "openai_image").DecodeResponse(structure.Call{Endpoint: "openai.image.generate"}, pbtWire(oaiRespRaw))
		if err != nil {
			rt.Fatal(err)
		}
		sfRespWire, _, err := pbtCodec(rt, sfSpec.codec).EncodeResponse(structure.Call{Endpoint: sfSpec.endpoint, ClientCodec: sfSpec.codec}, baseResp)
		if err != nil || !strings.HasPrefix(gjson.GetBytes(sfRespWire.Body, "images.0.url").String(), "data:image/png;base64,") {
			rt.Fatalf("encode siliconflow_image b64 resp: err=%v body=%s", err, sfRespWire.Body)
		}
	})
}

func TestPropertyExtendedDecisionAndTokenCountMatrix(t *testing.T) {
	tokenSpecs := []pbtEndpointSpec{
		{codec: "anthropic_count_tokens", endpoint: "anthropic.token_count.create", model: "claude-sonnet-4-5"},
		{codec: "anthropic_count_tokens", endpoint: "amazon_bedrock.token_count.create~anthropic", model: "us.anthropic.claude-sonnet-4-5-20250929-v1:0"},
		{codec: "anthropic_count_tokens", endpoint: "amazon_bedrock.token_count.create~anthropic_sigv4", model: "us.anthropic.claude-sonnet-4-5-20250929-v1:0"},
		{codec: "anthropic_count_tokens", endpoint: "ark.token_count.create", model: "doubao-seed-1-6"},
		{codec: "anthropic_count_tokens", endpoint: "google.token_count.create~vertex_anthropic", model: "claude-sonnet-4-5@20250929"},
		{codec: "google_count_tokens", endpoint: "google.token_count.create", model: "gemini-2.5-pro"},
		{codec: "google_count_tokens", endpoint: "google.token_count.create~v1", model: "gemini-2.5-pro"},
		{codec: "google_count_tokens", endpoint: "google.token_count.create~vertex", model: "gemini-2.5-pro"},
		{codec: "openai_responses_count_tokens", endpoint: "openai.token_count.create", model: "gpt-4.1"},
		{codec: "openai_responses_count_tokens", endpoint: "azure.token_count.create", model: "gpt-4.1"},
		{codec: "bedrock_count_tokens", endpoint: "amazon_bedrock.token_count.create", model: "anthropic.claude-3-5-sonnet-20241022-v2:0"},
		{codec: "bedrock_count_tokens", endpoint: "amazon_bedrock.token_count.create~sigv4", model: "anthropic.claude-3-5-sonnet-20241022-v2:0"},
	}

	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(tokenSpecs).Draw(rt, "tc_src")
		dst := rapid.SampledFrom(tokenSpecs).Draw(rt, "tc_dst")
		msg := pbtText(rt, "tc_msg")
		total := rapid.Int64Range(1, 80000).Draw(rt, "tc_total")

		seedBytes, _ := json.Marshal(map[string]any{
			"messages": []any{map[string]any{"role": "user", "content": []any{map[string]string{"type": "text", "text": msg}}}},
		})
		seedReq, _, err := pbtCodec(rt, "anthropic_count_tokens").DecodeRequest(structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.token_count.create", ClientCodec: "anthropic_count_tokens"}, pbtWire(seedBytes))
		if err != nil {
			rt.Fatal(err)
		}
		srcWire, _, err := pbtCodec(rt, src.codec).EncodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: "anthropic_count_tokens"}, seedReq)
		if err != nil {
			rt.Fatalf("seed token_count %s: %v", src.endpoint, err)
		}
		midReq, _, err := pbtCodec(rt, src.codec).DecodeRequest(structure.Call{Model: src.model, Endpoint: src.endpoint, ClientCodec: src.codec}, srcWire)
		if err != nil || midReq.Validate() != nil {
			rt.Fatalf("decode token_count %s: %v", src.endpoint, err)
		}
		dstWire, _, err := pbtCodec(rt, dst.codec).EncodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: src.codec}, midReq)
		if err != nil {
			rt.Fatalf("encode token_count %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reReq, _, err := pbtCodec(rt, dst.codec).DecodeRequest(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, dstWire)
		if err != nil || !strings.Contains(string(reReq.Language.Ext.TokenCountRequest.Prompt), msg) {
			rt.Fatalf("redecode token_count %s: err=%v", dst.endpoint, err)
		}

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
			rt.Fatalf("decode token_count resp %s: %v", src.endpoint, err)
		}
		outResp, _, err := pbtCodec(rt, dst.codec).EncodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, resp)
		if err != nil {
			rt.Fatalf("encode token_count resp %s -> %s: %v", src.endpoint, dst.endpoint, err)
		}
		reResp, _, err := pbtCodec(rt, dst.codec).DecodeResponse(structure.Call{Model: dst.model, Endpoint: dst.endpoint, ClientCodec: dst.codec}, outResp)
		if err != nil || reResp.Language.Ext == nil || reResp.Language.Ext.TokenCountResult == nil || reResp.Language.Ext.TokenCountResult.TotalTokens != total {
			rt.Fatalf("token_count total %s -> %s: err=%v", src.endpoint, dst.endpoint, err)
		}

		decSeed, _ := json.Marshal(map[string]any{
			"model": "jev-1",
			"input": msg,
			"questions": []any{
				map[string]any{"name": "q_safe", "type": "predicate", "instructions": "Safe?"},
			},
		})
		dReq, _, err := pbtCodec(rt, "openai_decisions").DecodeRequest(structure.Call{Model: "jev-1", Endpoint: "openai.evaluation.create", ClientCodec: "openai_decisions"}, pbtWire(decSeed))
		if err != nil {
			rt.Fatal(err)
		}
		dsWire, _, err := pbtCodec(rt, "typesafe_systemone").EncodeRequest(structure.Call{Model: "jev-1", Endpoint: "dashscope.evaluation.create", ClientCodec: "openai_decisions"}, dReq)
		if err != nil {
			rt.Fatalf("encode dashscope.evaluation.create: %v", err)
		}
		if _, _, err := pbtCodec(rt, "typesafe_systemone").DecodeRequest(structure.Call{Model: "jev-1", Endpoint: "dashscope.evaluation.create", ClientCodec: "typesafe_systemone"}, dsWire); err != nil {
			rt.Fatalf("decode dashscope.evaluation.create: %v", err)
		}
		payload, _ := dReq.MarshalPayload()
		blockedRaw := []byte(`{"prompt_feedback":{"block_reason":"SAFETY"},"usage":{"total_input_tokens":5,"total_output_tokens":0}}`)
		bResp, _, berr := pbtCodec(rt, "google_decisions").DecodeResponse(structure.Call{Model: "gemini-decision-1", Endpoint: "google.evaluation.create", ClientCodec: "google_decisions", CanonicalRequest: payload}, pbtWire(blockedRaw))
		if berr != nil || bResp.Decision.Answers["q_safe"].Type != v4.DecisionModelAnswerTypeRefusal {
			rt.Fatalf("google_decisions HTTP 200 prompt_feedback.block_reason must map question to refusal: err=%v ans=%+v", berr, bResp)
		}
		reBlocked, _, berr := pbtCodec(rt, "google_decisions").EncodeResponse(structure.Call{Model: "gemini-decision-1", Endpoint: "google.evaluation.create", ClientCodec: "google_decisions", CanonicalRequest: payload}, bResp)
		if berr != nil || gjson.GetBytes(reBlocked.Body, "prompt_feedback.block_reason").String() == "" {
			rt.Fatalf("google_decisions refusal must re-encode prompt_feedback.block_reason: err=%v body=%s", berr, reBlocked.Body)
		}
	})
}
