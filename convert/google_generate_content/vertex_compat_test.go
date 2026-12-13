// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/docrules"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}

func basicVertexPrompt() []composite.Message {
	txt := "Describe the porcelain teapot."
	return []composite.Message{{
		Role: v4.LanguageModelMessageRoleUser,
		User: []composite.UserPart{{
			LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
				Type: v4.LanguageModelMessageUserContentTypeText,
				Text: &txt,
			},
		}},
	}}
}

func TestVertexGenerateContentWireDifferences(t *testing.T) {
	eng := convert.NewDefault()
	gcCodec, err := eng.Codec("google_generate_content")
	if err != nil {
		t.Fatal(err)
	}

	t.Run("serviceTier maps to Vertex shared headers and never enters body", func(t *testing.T) {
		tier := "flex"
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "gemini-2.5-pro",
			Language: &composite.LanguageRequest{
				LanguageModelCallOptions: v4.LanguageModelCallOptions{
					ProviderOptions: map[string]json.RawMessage{
						"google": mustJSON(t, map[string]any{
							"serviceTier":                tier,
							"store":                      true,
							"enableEnhancedCivicAnswers": true,
							"labels": map[string]string{
								"team":       "teapot-lab",
								"BadKey":     "dropped",
								"valid_key2": "UpperCaseDropped",
							},
						}),
					},
				},
				Prompt: basicVertexPrompt(),
				Ext: &composite.RequestExt{
					GatewayFacts: &ext.GatewayFacts{ServiceTier: &tier},
				},
			},
		}
		wire, _, err := gcCodec.EncodeRequest(structure.Call{
			Model:    "gemini-2.5-pro",
			Endpoint: docrules.GeminiGenerateContentVertex,
		}, req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		body := gjson.ParseBytes(wire.Body)
		for _, forbidden := range []string{"model", "serviceTier", "store", "generationConfig.enableEnhancedCivicAnswers"} {
			if body.Get(forbidden).Exists() {
				t.Fatalf("Vertex body must not contain %s: %s", forbidden, wire.Body)
			}
		}
		if got := wire.Header.Get("X-Vertex-AI-LLM-Request-Type"); got != "shared" {
			t.Fatalf("X-Vertex-AI-LLM-Request-Type = %q, want shared", got)
		}
		if got := wire.Header.Get("X-Vertex-AI-LLM-Shared-Request-Type"); got != "flex" {
			t.Fatalf("X-Vertex-AI-LLM-Shared-Request-Type = %q, want flex", got)
		}
		if got := body.Get("labels.team").String(); got != "teapot-lab" {
			t.Fatalf("labels.team = %q, want teapot-lab; body=%s", got, wire.Body)
		}
		if body.Get("labels.BadKey").Exists() || body.Get("labels.valid_key2").Exists() {
			t.Fatalf("invalid Vertex labels were not filtered: %s", wire.Body)
		}
		if got := body.Get("contents.0.role").String(); got != "user" {
			t.Fatalf("contents[0].role = %q, want user", got)
		}
		if vs := docrules.CheckBody(docrules.GeminiGenerateContentVertex, "/v1beta1/projects/p/locations/us-central1/publishers/google/models/gemini-2.5-pro:generateContent", wire.Header, wire.Body); len(vs) > 0 {
			t.Fatalf("docrules violations:\n%s\nbody=%s", docrules.Join(vs), wire.Body)
		}
	})

	t.Run("fileData mimeType inferred for extension and YouTube on Vertex and rejected when unknown", func(t *testing.T) {
		imgURL := "https://example.com/assets/teapot.png?v=1"
		ytURL := "https://www.youtube.com/watch?v=dQw4w9WgXcQ"
		wildcard := "image/*"
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "gemini-2.5-pro",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{
						{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
							Type:      v4.LanguageModelMessageUserContentTypeFile,
							MediaType: &wildcard,
							Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &imgURL},
						}},
						{LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
							Type: v4.LanguageModelMessageUserContentTypeFile,
							Data: &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &ytURL},
						}},
					},
				}},
			},
		}
		wire, _, err := gcCodec.EncodeRequest(structure.Call{
			Model:    "gemini-2.5-pro",
			Endpoint: docrules.GeminiGenerateContentVertex,
		}, req)
		if err != nil {
			t.Fatalf("EncodeRequest: %v", err)
		}
		body := gjson.ParseBytes(wire.Body)
		if got := body.Get("contents.0.parts.0.fileData.mimeType").String(); got != "image/png" {
			t.Fatalf("part 0 mimeType = %q, want image/png", got)
		}
		if got := body.Get("contents.0.parts.1.fileData.mimeType").String(); got != "video/mp4" {
			t.Fatalf("part 1 mimeType = %q, want video/mp4", got)
		}

		unknownURL := "https://example.com/opaque-blob-no-ext"
		badReq := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "gemini-2.5-pro",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{
						LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
							Type:      v4.LanguageModelMessageUserContentTypeFile,
							MediaType: &wildcard,
							Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &unknownURL},
						},
					}},
				}},
			},
		}
		_, _, err = gcCodec.EncodeRequest(structure.Call{
			Model:    "gemini-2.5-pro",
			Endpoint: docrules.GeminiGenerateContentVertex,
		}, badReq)
		var unsup *structure.UnsupportedError
		if !errors.As(err, &unsup) {
			t.Fatalf("expected UnsupportedError for missing mimeType on Vertex, got %v", err)
		}
	})

	t.Run("gs:// rejected on Gemini API and Files API rejected on Vertex", func(t *testing.T) {
		gsURI := "gs://my-bucket/teapot.pdf"
		pdf := "application/pdf"
		gsReq := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "gemini-2.5-pro",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{
						LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
							Type:      v4.LanguageModelMessageUserContentTypeFile,
							MediaType: &pdf,
							Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &gsURI},
						},
					}},
				}},
			},
		}
		if _, _, err := gcCodec.EncodeRequest(structure.Call{Model: "gemini-2.5-pro", Endpoint: docrules.GeminiGenerateContent}, gsReq); err == nil {
			t.Fatal("expected gs:// URI to be rejected on Gemini Developer API")
		}
		if _, _, err := gcCodec.EncodeRequest(structure.Call{Model: "gemini-2.5-pro", Endpoint: docrules.GeminiGenerateContentVertex}, gsReq); err != nil {
			t.Fatalf("expected gs:// URI to succeed on Vertex AI, got %v", err)
		}

		filesURI := "https://generativelanguage.googleapis.com/v1beta/files/abc123"
		filesReq := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "gemini-2.5-pro",
			Language: &composite.LanguageRequest{
				Prompt: []composite.Message{{
					Role: v4.LanguageModelMessageRoleUser,
					User: []composite.UserPart{{
						LanguageModelMessageUserContent: v4.LanguageModelMessageUserContent{
							Type:      v4.LanguageModelMessageUserContentTypeFile,
							MediaType: &pdf,
							Data:      &v4.SharedFileData{Type: v4.SharedFileDataTypeURL, URL: &filesURI},
						},
					}},
				}},
			},
		}
		if _, _, err := gcCodec.EncodeRequest(structure.Call{Model: "gemini-2.5-pro", Endpoint: docrules.GeminiGenerateContentVertex}, filesReq); err == nil {
			t.Fatal("expected Gemini Files API URI to be rejected on Vertex AI")
		}
	})

	t.Run("modelArmorConfig mutual exclusion safetySettings filtering and thinkingLevel XHIGH clamp", func(t *testing.T) {
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "gemini-3-pro-preview",
			Language: &composite.LanguageRequest{
				LanguageModelCallOptions: v4.LanguageModelCallOptions{
					ProviderOptions: map[string]json.RawMessage{
						"google": mustJSON(t, map[string]any{
							"thinkingConfig": map[string]any{"thinkingLevel": "XHIGH"},
							"modelArmorConfig": map[string]any{
								"promptTemplateName": "projects/p/locations/us-central1/templates/t1",
							},
							"safetySettings": []map[string]any{
								{"category": "HARM_CATEGORY_HARASSMENT", "threshold": "BLOCK_ONLY_HIGH", "method": "PROBABILITY"},
							},
						}),
					},
				},
				Prompt: basicVertexPrompt(),
			},
		}
		// Toward Gemini API: modelArmorConfig is rejected.
		if _, _, err := gcCodec.EncodeRequest(structure.Call{Model: "gemini-3-pro-preview", Endpoint: docrules.GeminiGenerateContent}, req); err == nil {
			t.Fatal("expected modelArmorConfig to be rejected on Gemini Developer API")
		}
		// Toward Vertex AI: modelArmorConfig is written, safetySettings is omitted, XHIGH clamped to HIGH.
		wire, _, err := gcCodec.EncodeRequest(structure.Call{Model: "gemini-3-pro-preview", Endpoint: docrules.GeminiGenerateContentVertex}, req)
		if err != nil {
			t.Fatalf("EncodeRequest Vertex: %v", err)
		}
		body := gjson.ParseBytes(wire.Body)
		if !body.Get("modelArmorConfig").Exists() || body.Get("safetySettings").Exists() {
			t.Fatalf("modelArmorConfig and safetySettings mutual exclusion violated: %s", wire.Body)
		}
		if got := body.Get("generationConfig.thinkingConfig.thinkingLevel").String(); got != "HIGH" {
			t.Fatalf("thinkingLevel = %q, want HIGH", got)
		}
	})

	t.Run("Vertex response trafficType createTime MODEL_ARMOR and null stream candidate", func(t *testing.T) {
		vertexResp := []byte(`{
			"createTime": "2026-11-12T10:00:00Z",
			"candidates": [{
				"index": 0,
				"content": {"role": "model", "parts": [{"text": "Blocked by policy"}]},
				"finishReason": "MODEL_ARMOR"
			}],
			"usageMetadata": {
				"promptTokenCount": 12,
				"candidatesTokenCount": 4,
				"totalTokenCount": 16,
				"trafficType": "ON_DEMAND_FLEX"
			}
		}`)
		decoded, _, err := gcCodec.DecodeResponse(structure.Call{Model: "gemini-2.5-pro", Endpoint: docrules.GeminiGenerateContentVertex}, &structure.Wire{Body: vertexResp})
		if err != nil {
			t.Fatalf("DecodeResponse: %v", err)
		}
		if decoded.Language.FinishReason.Unified != v4.LanguageModelFinishReasonUnifiedContentFilter {
			t.Fatalf("FinishReason.Unified = %q, want content-filter", decoded.Language.FinishReason.Unified)
		}
		meta := gjson.ParseBytes(decoded.Language.ProviderMetadata["google"])
		if got := meta.Get("trafficType").String(); got != "ON_DEMAND_FLEX" {
			t.Fatalf("trafficType = %q, want ON_DEMAND_FLEX", got)
		}
		if got := meta.Get("serviceTier").String(); got != "flex" {
			t.Fatalf("serviceTier from trafficType = %q, want flex", got)
		}
		if got := meta.Get("createTime").String(); got != "2026-11-12T10:00:00Z" {
			t.Fatalf("createTime = %q, want 2026-11-12T10:00:00Z", got)
		}

		// Stream frame with {"candidates":[null]} must not fail (Test Property 15).
		streamDec, err := gcCodec.NewStreamDecoder(structure.Call{Model: "gemini-2.5-pro", Endpoint: docrules.GeminiGenerateContentVertex})
		if err != nil {
			t.Fatalf("NewStreamDecoder: %v", err)
		}
		if _, err := streamDec.Decode(structure.Frame{Data: []byte(`{"candidates":[null]}`)}); err != nil {
			t.Fatalf("null candidate stream frame failed: %v", err)
		}
		if _, err := streamDec.Decode(structure.Frame{Data: vertexResp}); err != nil {
			t.Fatalf("terminal stream frame failed: %v", err)
		}
		evs, err := streamDec.Close()
		if err != nil || len(evs) == 0 {
			t.Fatalf("Close: %v (events=%d)", err, len(evs))
		}
	})

	t.Run("Vertex countTokens flat request and totalBillableCharacters response", func(t *testing.T) {
		ctCodec, err := eng.Codec("google_count_tokens")
		if err != nil {
			t.Fatal(err)
		}
		sysMsg := composite.Message{Role: v4.LanguageModelMessageRoleSystem, System: "Count carefully."}
		req := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "gemini-2.5-pro",
			Language: &composite.LanguageRequest{
				Prompt: append([]composite.Message{sysMsg}, basicVertexPrompt()...),
			},
		}
		projected, err := convert.Project(req, convert.EndpointConversation, convert.EndpointTokenCount)
		if err != nil {
			t.Fatal(err)
		}
		wire, _, err := ctCodec.EncodeRequest(structure.Call{Model: "gemini-2.5-pro", Endpoint: docrules.GeminiCountTokensVertex}, projected)
		if err != nil {
			t.Fatalf("EncodeRequest countTokens Vertex: %v", err)
		}
		body := gjson.ParseBytes(wire.Body)
		if body.Get("generateContentRequest").Exists() {
			t.Fatalf("Vertex countTokens must not wrap generateContentRequest: %s", wire.Body)
		}
		if !body.Get("systemInstruction").Exists() || !body.Get("contents").Exists() {
			t.Fatalf("Vertex countTokens missing flat systemInstruction or contents: %s", wire.Body)
		}
		resp, _, err := ctCodec.DecodeResponse(structure.Call{Model: "gemini-2.5-pro", Endpoint: docrules.GeminiCountTokensVertex}, &structure.Wire{
			Body: []byte(`{"totalTokens":28,"totalBillableCharacters":96}`),
		})
		if err != nil {
			t.Fatalf("DecodeResponse countTokens Vertex: %v", err)
		}
		if resp.Language.Ext == nil || resp.Language.Ext.TokenCountResult == nil ||
			resp.Language.Ext.TokenCountResult.TotalTokens != 28 ||
			structure.Deref(resp.Language.Ext.TokenCountResult.BillableCharacters) != 96 {
			t.Fatalf("unexpected TokenCountResult: %+v", resp.Language.Ext)
		}
	})

	t.Run("FitsEndpoint detects cross-backend incompatibilities", func(t *testing.T) {
		if googlegeneratecontent.FitsEndpoint(docrules.GeminiGenerateContentVertex, []byte(`{"contents":[{"parts":[{"text":"no role"}]}]}`)) {
			t.Fatal("missing role must not fit Vertex")
		}
		if googlegeneratecontent.FitsEndpoint(docrules.GeminiGenerateContentVertex, []byte(`{"serviceTier":"flex","contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)) {
			t.Fatal("body serviceTier must not fit Vertex")
		}
		if !googlegeneratecontent.FitsEndpoint(docrules.GeminiGenerateContentVertex, []byte(`{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)) {
			t.Fatal("valid Vertex body should fit Vertex")
		}
		if googlegeneratecontent.FitsEndpoint(docrules.GeminiGenerateContent, []byte(`{"modelArmorConfig":{},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)) {
			t.Fatal("modelArmorConfig must not fit Gemini Developer API")
		}
		if googlegeneratecontent.FitsEndpoint(docrules.GeminiGenerateContent, []byte(`{"generationConfig":{"responseModalities":["TEXT","VIDEO"]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)) {
			t.Fatal("VIDEO responseModalities must not fit Gemini Developer API")
		}
		if !googlegeneratecontent.FitsEndpoint(docrules.GeminiGenerateContentVertex, []byte(`{"generationConfig":{"responseModalities":["TEXT","VIDEO"]},"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)) {
			t.Fatal("VIDEO responseModalities should fit Vertex AI")
		}
		videoReq := &composite.Request{
			Kind:  composite.KindLanguage,
			Model: "gemini-2.5-pro",
			Language: &composite.LanguageRequest{
				LanguageModelCallOptions: v4.LanguageModelCallOptions{
					ProviderOptions: map[string]json.RawMessage{
						"googleVertex": mustJSON(t, map[string]any{
							"responseModalities": []string{"TEXT", "VIDEO"},
						}),
					},
				},
				Prompt: basicVertexPrompt(),
			},
		}
		vertexWire, _, err := gcCodec.EncodeRequest(structure.Call{Model: "gemini-2.5-pro", Endpoint: docrules.GeminiGenerateContentVertex}, videoReq)
		if err != nil {
			t.Fatalf("EncodeRequest VIDEO on Vertex failed: %v", err)
		}
		if got := gjson.GetBytes(vertexWire.Body, "generationConfig.responseModalities.1").String(); got != "VIDEO" {
			t.Fatalf("Vertex responseModalities[1] = %q, want VIDEO; body=%s", got, vertexWire.Body)
		}
		_, _, err = gcCodec.EncodeRequest(structure.Call{Model: "gemini-2.5-pro", Endpoint: docrules.GeminiGenerateContent}, videoReq)
		var unsup *structure.UnsupportedError
		if !errors.As(err, &unsup) || unsup.Field != "generationConfig.responseModalities" {
			t.Fatalf("expected UnsupportedError(generationConfig.responseModalities) on Gemini API, got %v", err)
		}
		if !strings.Contains(docrules.GeminiGenerateContentVertex, "~vertex") {
			t.Fatal("unexpected constant")
		}
	})
}
