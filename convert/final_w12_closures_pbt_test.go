// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/protocol/embedrerank"
)

func TestPropertyVolcSpeechChunkedAndSSECrossVariantMatrix(t *testing.T) {
	epChunked, ok := catalog.ResolveEndpoint("volcspeech.audio.speech~chunked")
	if !ok || epChunked.Endpoint.Path != "/api/v3/tts/unidirectional" {
		t.Fatalf("missing or unexpected volcspeech.audio.speech~chunked catalog path: %+v", epChunked)
	}
	epSSE, ok := catalog.ResolveEndpoint("volcspeech.audio.speech")
	if !ok || epSSE.Endpoint.Path != "/api/v3/tts/unidirectional/sse" {
		t.Fatalf("missing or unexpected volcspeech.audio.speech catalog path: %+v", epSSE)
	}

	rapid.Check(t, func(rt *rapid.T) {
		volcCodec := pbtCodec(rt, "volcspeech_speech")
		oaiCodec := pbtCodec(rt, "openai_speech")

		audioLen := rapid.IntRange(8, 256).Draw(rt, "audio_len")
		rawAudio := make([]byte, audioLen)
		for i := range rawAudio {
			rawAudio[i] = byte(rapid.IntRange(0, 255).Draw(rt, fmt.Sprintf("ab_%d", i)))
		}
		textWords := int64(rapid.IntRange(1, 1500).Draw(rt, "text_words"))
		txt := pbtText(rt, "volc_txt")

		oaiReqBytes, _ := json.Marshal(map[string]any{
			"model":           "gpt-4o-mini-tts",
			"input":           txt,
			"voice":           "alloy",
			"response_format": "mp3",
		})
		canonReq, _, err := oaiCodec.DecodeRequest(
			structure.Call{Model: "gpt-4o-mini-tts", Endpoint: "openai.audio.speech", ClientCodec: "openai_speech"},
			newEmptyWire(oaiReqBytes),
		)
		if err != nil {
			rt.Fatalf("DecodeRequest openai_speech: %v", err)
		}
		chunkedReqCall := structure.Call{Model: "seed-tts-2.0", Endpoint: "volcspeech.audio.speech~chunked", ClientCodec: "openai_speech"}
		chunkedReqWire, _, err := volcCodec.EncodeRequest(chunkedReqCall, canonReq)
		if err != nil {
			rt.Fatalf("EncodeRequest volcspeech~chunked: %v", err)
		}
		chunkedReqWire.Header.Set("X-Control-Require-Usage-Tokens-Return", "*")

		seedCall := structure.Call{Model: "gpt-4o-mini-tts", Endpoint: "openai.audio.speech", Request: newEmptyWire(oaiReqBytes)}
		canonResp, _, err := oaiCodec.DecodeResponse(seedCall, &structure.Wire{
			Binary: rawAudio,
			Header: http.Header{"Content-Type": {"audio/mpeg"}},
		})
		if err != nil {
			rt.Fatalf("seed DecodeResponse: %v", err)
		}
		if canonResp.Speech.ProviderMetadata == nil {
			canonResp.Speech.ProviderMetadata = map[string]json.RawMessage{}
		}
		usageRaw, _ := json.Marshal(map[string]any{"text_words": textWords})
		chunkedCall := structure.Call{Model: "seed-tts-2.0", Endpoint: "volcspeech.audio.speech~chunked", Request: chunkedReqWire}
		ndjsonWire, _, err := volcCodec.EncodeResponse(chunkedCall, canonResp)
		if err != nil {
			rt.Fatalf("EncodeResponse volcspeech~chunked: %v", err)
		}
		if gotCT := ndjsonWire.Header.Get("Content-Type"); gotCT != "application/x-ndjson" {
			rt.Fatalf("volcspeech~chunked Content-Type = %q, want application/x-ndjson", gotCT)
		}
		lines := strings.Split(strings.TrimSpace(string(ndjsonWire.Binary)), "\n")
		if len(lines) < 2 {
			rt.Fatalf("expected >=2 NDJSON lines, got %d: %s", len(lines), ndjsonWire.Binary)
		}

		termLine, _ := json.Marshal(map[string]any{"code": 20000000, "message": "OK", "usage": json.RawMessage(usageRaw)})
		lines[len(lines)-1] = string(termLine)
		ndjsonWire.Binary = []byte(strings.Join(lines, "\n") + "\n")

		decChunked, _, err := volcCodec.DecodeResponse(chunkedCall, ndjsonWire)
		if err != nil {
			rt.Fatalf("DecodeResponse volcspeech~chunked: %v", err)
		}
		sseCall := structure.Call{Model: "seed-tts-2.0", Endpoint: "volcspeech.audio.speech", Request: chunkedReqWire}
		sseWire, _, err := volcCodec.EncodeResponse(sseCall, decChunked)
		if err != nil {
			rt.Fatalf("EncodeResponse volcspeech SSE: %v", err)
		}
		decSSE, _, err := volcCodec.DecodeResponse(sseCall, sseWire)
		if err != nil {
			rt.Fatalf("DecodeResponse volcspeech SSE: %v", err)
		}
		oaiOut, _, err := oaiCodec.EncodeResponse(seedCall, decSSE)
		if err != nil {
			rt.Fatalf("EncodeResponse openai_speech: %v", err)
		}
		if !bytes.Equal(oaiOut.Binary, rawAudio) {
			rt.Fatalf("volcspeech~chunked <-> SSE <-> openai_speech binary mismatch: got %d bytes, want %d", len(oaiOut.Binary), len(rawAudio))
		}
	})
}

func TestPropertyDashScopeKF2VAndFalApp4NewEndpoints(t *testing.T) {
	kfEP, ok := catalog.ResolveEndpoint("dashscope.video.generate~kf2v")
	if !ok || kfEP.Endpoint.Path != "/api/v1/services/aigc/image2video/video-synthesis" {
		t.Fatalf("unexpected dashscope.video.generate~kf2v catalog path: %+v", kfEP)
	}
	falEP, ok := catalog.ResolveEndpoint("fal.image.generate~app4")
	if !ok {
		t.Fatal("missing fal.image.generate~app4 endpoint in catalog")
	}
	_ = falEP

	rapid.Check(t, func(rt *rapid.T) {
		dsCodec := pbtCodec(rt, "dashscope_video")
		firstURL := "https://cdn.example.com/first_" + rapid.StringMatching(`[a-z0-9]{4,8}`).Draw(rt, "f1") + ".png"
		lastURL := "https://cdn.example.com/last_" + rapid.StringMatching(`[a-z0-9]{4,8}`).Draw(rt, "f2") + ".png"
		res := rapid.SampledFrom([]string{"480P", "720P", "1080P"}).Draw(rt, "res")
		prompt := pbtText(rt, "kf2v_prompt")

		inMap := map[string]any{
			"input": map[string]any{
				"prompt":          prompt,
				"first_frame_url": firstURL,
			},
			"parameters": map[string]any{"resolution": res},
		}
		hasLast := rapid.Bool().Draw(rt, "has_last")
		if hasLast {
			inMap["input"].(map[string]any)["last_frame_url"] = lastURL
		}
		inRaw, _ := json.Marshal(inMap)
		kfCall := structure.Call{Model: "wan2.2-kf2v-flash", Endpoint: "dashscope.video.generate~kf2v", ClientCodec: "dashscope_video"}
		dec, _, err := dsCodec.DecodeRequest(kfCall, newEmptyWire(inRaw))
		if err != nil {
			rt.Fatalf("DecodeRequest dashscope~kf2v: %v", err)
		}
		outWire, _, err := dsCodec.EncodeRequest(kfCall, dec)
		if err != nil {
			rt.Fatalf("EncodeRequest dashscope~kf2v: %v", err)
		}
		doc := gjson.ParseBytes(outWire.Bytes())
		if doc.Get("input.first_frame_url").String() != firstURL {
			rt.Fatalf("dashscope~kf2v first_frame_url = %q, want %q", doc.Get("input.first_frame_url").String(), firstURL)
		}
		if hasLast && doc.Get("input.last_frame_url").String() != lastURL {
			rt.Fatalf("dashscope~kf2v last_frame_url = %q, want %q", doc.Get("input.last_frame_url").String(), lastURL)
		}

		falCodec := pbtCodec(rt, "fal_image")
		app4Model := "fal-ai/" + rapid.SampledFrom([]string{"recraft/v3/text-to-image", "flux-pro/v1.1/ultra", "ideogram/v2/turbo"}).Draw(rt, "app4")
		falCall := structure.Call{Model: app4Model, Endpoint: "fal.image.generate~app4", ClientCodec: "fal_image"}
		falIn, _ := json.Marshal(map[string]any{"prompt": prompt, "num_images": rapid.IntRange(1, 4).Draw(rt, "num_img")})
		falDec, _, err := falCodec.DecodeRequest(falCall, newEmptyWire(falIn))
		if err != nil {
			rt.Fatalf("DecodeRequest fal~app4: %v", err)
		}
		falOut, _, err := falCodec.EncodeRequest(falCall, falDec)
		if err != nil {
			rt.Fatalf("EncodeRequest fal~app4: %v", err)
		}
		if gjson.GetBytes(falOut.Bytes(), "prompt").String() != prompt {
			rt.Fatalf("fal~app4 lost prompt: %s", falOut.Bytes())
		}
	})
}

func TestPropertyDiscoveryEngineRankRecordIDBijection(t *testing.T) {
	rtEp, err := embedrerank.ForEndpoint("google.rerank.create~discovery_engine")
	if err != nil {
		t.Fatal(err)
	}

	rapid.Check(t, func(rt *rapid.T) {
		rankCodec := pbtCodec(rt, "google_rank")
		n := rapid.IntRange(2, 6).Draw(rt, "n_records")
		ids := make([]string, n)
		records := make([]map[string]any, n)
		for i := range n {
			ids[i] = fmt.Sprintf("rec-%d-%s", i, rapid.StringMatching(`[a-zA-Z0-9:_-]{4,10}`).Draw(rt, fmt.Sprintf("id_%d", i)))
			records[i] = map[string]any{
				"id":      ids[i],
				"content": fmt.Sprintf("document body %d %s", i, pbtText(rt, fmt.Sprintf("doc_%d", i))),
			}
		}
		reqBody, _ := json.Marshal(map[string]any{
			"model":   "semantic-ranker-default@latest",
			"query":   pbtText(rt, "rank_q"),
			"records": records,
			"topN":    n,
		})

		call := structure.Call{Model: "semantic-ranker-default@latest", Endpoint: "google.rerank.create~discovery_engine", ClientCodec: "google_rank"}
		compReq, _, err := rankCodec.DecodeRequest(call, newEmptyWire(reqBody))
		if err != nil {
			rt.Fatalf("DecodeRequest google_rank: %v", err)
		}
		reqPayload, err := compReq.MarshalPayload()
		if err != nil {
			rt.Fatal(err)
		}
		outReqWire, _, err := rankCodec.EncodeRequest(call, compReq)
		if err != nil {
			rt.Fatalf("EncodeRequest google_rank: %v", err)
		}
		for i, wantID := range ids {
			if got := gjson.GetBytes(outReqWire.Bytes(), fmt.Sprintf("records.%d.id", i)).String(); got != wantID {
				rt.Fatalf("EncodeRequest records[%d].id = %q, want %q", i, got, wantID)
			}
		}

		perm := make([]int, n)
		for i := range n {
			perm[i] = i
		}
		rng := rand.New(rand.NewPCG(rapid.Uint64().Draw(rt, "seed1"), rapid.Uint64().Draw(rt, "seed2")))
		rng.Shuffle(n, func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })

		upRecords := make([]map[string]any, n)
		for rankPos, origIdx := range perm {
			upRecords[rankPos] = map[string]any{
				"id":      ids[origIdx],
				"score":   0.99 - float64(rankPos)*0.1,
				"content": records[origIdx]["content"],
			}
		}
		upBytes, _ := json.Marshal(map[string]any{"records": upRecords})

		respCall := call
		respCall.CanonicalRequest = reqPayload
		compResp, _, err := rankCodec.DecodeResponse(respCall, newEmptyWire(upBytes))
		if err != nil {
			rt.Fatalf("DecodeResponse google_rank: %v", err)
		}
		for rankPos, origIdx := range perm {
			if int(compResp.Reranking.Ranking[rankPos].Index) != origIdx {
				rt.Fatalf("Ranking[%d].Index = %d, want %d", rankPos, compResp.Reranking.Ranking[rankPos].Index, origIdx)
			}
		}
		clientWire, _, err := rankCodec.EncodeResponse(respCall, compResp)
		if err != nil {
			rt.Fatalf("EncodeResponse google_rank: %v", err)
		}
		for rankPos, origIdx := range perm {
			if gotID := gjson.GetBytes(clientWire.Bytes(), fmt.Sprintf("records.%d.id", rankPos)).String(); gotID != ids[origIdx] {
				rt.Fatalf("EncodeResponse records[%d].id = %q, want %q", rankPos, gotID, ids[origIdx])
			}
		}

		rtReq := &canonical.Request{}
		if err := rtEp.DecodeRequest(reqBody, rtReq); err != nil {
			rt.Fatalf("embedrerank.DecodeRequest: %v", err)
		}
		rtResp, err := rtEp.DecodeResponse(upBytes)
		if err != nil {
			rt.Fatalf("embedrerank.DecodeResponse: %v", err)
		}
		embedrerank.ResolveRerankRecordIDs(rtReq.Rerank.RecordIDs, rtResp.Rerank)
		rtClient, err := rtEp.EncodeResponse(rtResp)
		if err != nil {
			rt.Fatalf("embedrerank.EncodeResponse: %v", err)
		}
		for rankPos, origIdx := range perm {
			if gotID := gjson.GetBytes(rtClient, fmt.Sprintf("records.%d.id", rankPos)).String(); gotID != ids[origIdx] {
				rt.Fatalf("embedrerank records[%d].id = %q, want %q", rankPos, gotID, ids[origIdx])
			}
		}
	})
}

func TestPropertyReversibleToolNameSanitizationConverseAndMistral(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		oaiChat := pbtCodec(rt, "openai_chat")
		converse := pbtCodec(rt, "bedrock_converse")
		mistral := pbtCodec(rt, "mistral_chat")

		srv := rapid.StringMatching(`[a-z]{3,8}`).Draw(rt, "mcp_srv")
		act := rapid.StringMatching(`[a-z]{4,10}`).Draw(rt, "mcp_act")
		mcpName := "mcp." + srv + ":" + act + ".v1"
		longName := "codex_ns_" + rapid.StringMatching(`[a-z0-9_]{60,80}`).Draw(rt, "long_suffix")

		reqBytes, _ := json.Marshal(map[string]any{
			"model":    "gpt-4o",
			"messages": []any{map[string]any{"role": "user", "content": "invoke tools"}},
			"tools": []any{
				map[string]any{"type": "function", "function": map[string]any{"name": mcpName, "parameters": map[string]any{"type": "object", "properties": map[string]any{}}}},
				map[string]any{"type": "function", "function": map[string]any{"name": longName, "parameters": map[string]any{"type": "object", "properties": map[string]any{}}}},
			},
		})
		req, _, err := oaiChat.DecodeRequest(structure.Call{Model: "gpt-4o", Endpoint: "openai.conversation.chat_completions.create"}, newEmptyWire(reqBytes))
		if err != nil {
			rt.Fatalf("DecodeRequest: %v", err)
		}
		canonPayload, err := req.MarshalPayload()
		if err != nil {
			rt.Fatal(err)
		}

		// 1) Bedrock Converse encode -> decode restoration
		convWire, _, err := converse.EncodeRequest(structure.Call{Model: "us.anthropic.claude-sonnet-4-5-20250929-v1:0", Endpoint: "amazon_bedrock.conversation.converse.create"}, req)
		if err != nil {
			rt.Fatalf("converse EncodeRequest: %v", err)
		}
		san0 := gjson.GetBytes(convWire.Bytes(), "toolConfig.tools.0.toolSpec.name").String()
		san1 := gjson.GetBytes(convWire.Bytes(), "toolConfig.tools.1.toolSpec.name").String()
		if len(san0) == 0 || len(san0) > 64 || strings.ContainsAny(san0, ".:") || len(san1) == 0 || len(san1) > 64 {
			rt.Fatalf("converse sanitized tool names invalid: %q, %q", san0, san1)
		}
		convRespRaw, _ := json.Marshal(map[string]any{
			"output": map[string]any{"message": map[string]any{"role": "assistant", "content": []any{
				map[string]any{"toolUse": map[string]any{"toolUseId": "t1", "name": san0, "input": map[string]any{}}},
				map[string]any{"toolUse": map[string]any{"toolUseId": "t2", "name": san1, "input": map[string]any{}}},
			}}},
			"stopReason": "tool_use",
			"usage":      map[string]any{"inputTokens": 10, "outputTokens": 5, "totalTokens": 15},
		})
		convResp, _, err := converse.DecodeResponse(structure.Call{
			Model:            "us.anthropic.claude-sonnet-4-5-20250929-v1:0",
			Endpoint:         "amazon_bedrock.conversation.converse.create",
			CanonicalRequest: canonPayload,
		}, newEmptyWire(convRespRaw))
		if err != nil {
			rt.Fatalf("converse DecodeResponse: %v", err)
		}
		if structure.Deref(convResp.Language.Content[0].ToolName) != mcpName || structure.Deref(convResp.Language.Content[1].ToolName) != longName {
			rt.Fatalf("converse failed to restore tool names: got (%q, %q), want (%q, %q)",
				structure.Deref(convResp.Language.Content[0].ToolName), structure.Deref(convResp.Language.Content[1].ToolName), mcpName, longName)
		}

		// 2) Mistral Chat encode -> stream decode restoration
		misWire, _, err := mistral.EncodeRequest(structure.Call{Model: "mistral-large-latest", Endpoint: "mistral.conversation.chat_completions.create"}, req)
		if err != nil {
			rt.Fatalf("mistral EncodeRequest: %v", err)
		}
		misSan0 := gjson.GetBytes(misWire.Bytes(), "tools.0.function.name").String()
		misSan1 := gjson.GetBytes(misWire.Bytes(), "tools.1.function.name").String()
		misDec, err := mistral.NewStreamDecoder(structure.Call{
			Model:            "mistral-large-latest",
			Endpoint:         "mistral.conversation.chat_completions.create",
			Streaming:        true,
			CanonicalRequest: canonPayload,
		})
		if err != nil {
			rt.Fatalf("mistral NewStreamDecoder: %v", err)
		}
		chunkRaw, _ := json.Marshal(map[string]any{
			"id": "cmpl-1", "model": "mistral-large-latest",
			"choices": []any{map[string]any{
				"index": 0, "finish_reason": "tool_calls",
				"delta": map[string]any{"tool_calls": []any{
					map[string]any{"index": 0, "id": "AbCdEf101", "type": "function", "function": map[string]any{"name": misSan0, "arguments": "{}"}},
					map[string]any{"index": 1, "id": "AbCdEf102", "type": "function", "function": map[string]any{"name": misSan1, "arguments": "{}"}},
				}},
			}},
		})
		evs, err := misDec.Decode(structure.Frame{Data: chunkRaw})
		if err != nil {
			rt.Fatalf("mistral stream Decode: %v", err)
		}
		tail, err := misDec.Close()
		if err != nil {
			rt.Fatalf("mistral stream Close: %v", err)
		}
		var gotStreamNames []string
		for _, ev := range append(evs, tail...) {
			if ev.Type == v4.LanguageModelStreamPartTypeToolCall {
				gotStreamNames = append(gotStreamNames, structure.Deref(ev.ToolName))
			}
		}
		if len(gotStreamNames) != 2 || gotStreamNames[0] != mcpName || gotStreamNames[1] != longName {
			rt.Fatalf("mistral stream tool name restoration mismatch: got %v, want [%s %s]", gotStreamNames, mcpName, longName)
		}
	})
}

func TestPropertyClineEmptyTextCacheControlAndVertexCountTokens(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		oaiChat := pbtCodec(rt, "openai_chat")
		anth := pbtCodec(rt, "anthropic_messages")
		anthCT := pbtCodec(rt, "anthropic_count_tokens")

		txt := pbtText(rt, "cline_txt")
		chatBytes, _ := json.Marshal(map[string]any{
			"model": "claude-sonnet-4-5",
			"messages": []any{
				map[string]any{
					"role": "user",
					"content": []any{
						map[string]any{"type": "text", "text": txt},
						map[string]any{"type": "text", "cache_control": map[string]any{"type": "ephemeral"}},
					},
				},
			},
		})
		decReq, _, err := oaiChat.DecodeRequest(structure.Call{Model: "claude-sonnet-4-5", Endpoint: "openai.conversation.chat_completions.create"}, newEmptyWire(chatBytes))
		if err != nil {
			rt.Fatalf("DecodeRequest Cline chat: %v", err)
		}
		anthWire, _, err := anth.EncodeRequest(structure.Call{
			Model:       "claude-sonnet-4-5",
			Endpoint:    "anthropic.conversation.anthropic_messages.create",
			ClientCodec: "openai_chat",
			WriteModel:  true,
		}, decReq)
		if err != nil {
			rt.Fatalf("EncodeRequest Anthropic from Cline chat: %v", err)
		}
		if violations := docrules.CheckBody("anthropic.conversation.anthropic_messages.create", "/v1/messages", anthWire.Header, anthWire.Bytes()); len(violations) > 0 {
			rt.Fatalf("Cline -> Anthropic violated docrules:\n%s\nbody=%s", docrules.Join(violations), anthWire.Bytes())
		}
		for _, blk := range gjson.GetBytes(anthWire.Bytes(), "messages.0.content").Array() {
			if blk.Get("type").String() == "text" && blk.Get("text").String() == "" {
				rt.Fatalf("Cline -> Anthropic emitted illegal empty text block: %s", anthWire.Bytes())
			}
		}

		ctIn, _ := json.Marshal(map[string]any{
			"model":    "claude-sonnet-4-5",
			"messages": []any{map[string]any{"role": "user", "content": txt}},
		})
		ctReq, _, err := anthCT.DecodeRequest(structure.Call{Model: "claude-sonnet-4-5", Endpoint: "anthropic.token_count.create", ClientCodec: "anthropic_count_tokens"}, newEmptyWire(ctIn))
		if err != nil {
			rt.Fatalf("DecodeRequest anthropic_count_tokens: %v", err)
		}
		vertexCTWire, _, err := anthCT.EncodeRequest(structure.Call{
			Model:       "claude-sonnet-4-5",
			Endpoint:    "google.token_count.create~vertex_anthropic",
			ClientCodec: "anthropic_count_tokens",
		}, ctReq)
		if err != nil {
			rt.Fatalf("EncodeRequest google.token_count.create~vertex_anthropic: %v", err)
		}
		vDoc := gjson.ParseBytes(vertexCTWire.Bytes())
		if vDoc.Get("anthropic_version").String() != "vertex-2023-10-16" {
			rt.Fatalf("vertex count_tokens anthropic_version = %q, want vertex-2023-10-16 (%s)", vDoc.Get("anthropic_version").String(), vertexCTWire.Bytes())
		}

		if vDoc.Get("model").String() != "claude-sonnet-4-5" {
			rt.Fatalf("vertex count_tokens model = %q, want claude-sonnet-4-5 (%s)", vDoc.Get("model").String(), vertexCTWire.Bytes())
		}
	})
}
