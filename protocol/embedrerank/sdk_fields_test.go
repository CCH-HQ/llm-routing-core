// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"reflect"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestPropertyJinaOfficialEmbeddingFieldsAreKnown(t *testing.T) {
	jina := mustEndpoint(t, "jina.embedding.create")
	rapid.Check(t, func(rt *rapid.T) {
		tokenized := rapid.Bool().Draw(rt, "return_tokenized_input")
		body := map[string]any{"model": "jina-embeddings-v4", "input": drawTexts(rt, "text", 1, 4), "return_tokenized_input": tokenized}
		role := rapid.SampledFrom([]string{"", "query", "document"}).Draw(rt, "input_type")
		if role != "" {
			body["model"], body["input_type"] = "jina-colbert-v2", role
		}
		req := &canonical.Request{}
		if err := jina.DecodeRequest(mustJSON(t, body), req); err != nil {
			rt.Fatalf("decode: %v", err)
		}
		if len(req.UnknownFields) != 0 {
			rt.Fatalf("official fields reported as unknown: %+v", req.UnknownFields)
		}
		want := map[string]canonical.EmbeddingInputType{"": "", "query": canonical.EmbeddingInputQuery, "document": canonical.EmbeddingInputDocument}[role]
		if req.Embedding.InputType != want {
			rt.Fatalf("input_type %q decoded as %q", role, req.Embedding.InputType)
		}
		req.Model = body["model"].(string)
		wire, err := jina.EncodeRequest(req)
		if err != nil {
			rt.Fatalf("encode for Jina: %v", err)
		}
		if got := gjson.GetBytes(wire, "return_tokenized_input"); got.Type != map[bool]gjson.Type{true: gjson.True, false: gjson.False}[tokenized] {
			rt.Fatalf("return_tokenized_input = %s, the client sent %v: %s", got.Raw, tokenized, wire)
		}
		if gjson.GetBytes(wire, "input_type").Str != role {
			rt.Fatalf("input_type = %s, the client sent %q: %s", gjson.GetBytes(wire, "input_type").Raw, role, wire)
		}
		other := &canonical.Request{}
		if err := jina.DecodeRequest(mustJSON(t, body), other); err != nil {
			rt.Fatal(err)
		}
		other.Model = "text-embedding-3-small"
		wire, err = mustEndpoint(t, "openai.embedding.create").EncodeRequest(other)
		if err != nil {
			rt.Fatalf("encode for OpenAI: %v", err)
		}
		if gjson.GetBytes(wire, "return_tokenized_input").Exists() || !hasAudit(other, auditLossy, "$.return_tokenized_input") {
			rt.Fatalf("OpenAI has no return_tokenized_input; it must be left out with an audit: %s %+v", wire, other.FieldAudit)
		}
	})
}

func TestPropertyVoyageMultimodalSDKFieldsDecode(t *testing.T) {
	voyage := mustEndpoint(t, "voyage.embedding.create~multimodal")
	dtypes := []string{"float", "int8", "uint8", "binary", "ubinary"}
	rapid.Check(t, func(rt *rapid.T) {
		body := map[string]any{
			"inputs": []map[string]any{{"content": []map[string]any{{"type": "text", "text": "a ceramic teapot on the shelf"}}}},
			"model":  "voyage-multimodal-3.5",
		}
		wantEncoding := canonical.EmbeddingWireEncoding("")
		switch rapid.SampledFrom([]string{"absent", "encoding_format", "output_encoding", "null"}).Draw(rt, "encoding") {
		case "encoding_format":
			body["encoding_format"], wantEncoding = "base64", canonical.EmbeddingWireBase64
		case "output_encoding":
			body["output_encoding"], wantEncoding = "base64", canonical.EmbeddingWireBase64
		case "null":
			body["encoding_format"] = nil
		}
		var wantDims *int
		switch rapid.SampledFrom([]string{"absent", "set", "null"}).Draw(rt, "output_dimension") {
		case "set":
			n := rapid.SampledFrom([]int{256, 512, 1024, 2048}).Draw(rt, "dimension")
			body["output_dimension"], wantDims = n, &n
		case "null":
			body["output_dimension"] = nil
		}
		var wantTypes []canonical.EmbeddingValueType
		switch rapid.SampledFrom([]string{"absent", "set", "null"}).Draw(rt, "output_dtype") {
		case "set":
			dtype := rapid.SampledFrom(dtypes).Draw(rt, "dtype")
			body["output_dtype"], wantTypes = dtype, []canonical.EmbeddingValueType{canonical.EmbeddingValueType(dtype)}
		case "null":
			body["output_dtype"] = nil
		}
		req := &canonical.Request{}
		if err := voyage.DecodeRequest(mustJSON(t, body), req); err != nil {
			rt.Fatalf("decode: %v\n%s", err, mustJSON(t, body))
		}
		emb := req.Embedding
		if len(req.UnknownFields) != 0 {
			rt.Fatalf("SDK fields reported as unknown: %+v", req.UnknownFields)
		}
		if emb.WireEncoding != wantEncoding || !reflect.DeepEqual(emb.Dimensions, wantDims) || !reflect.DeepEqual(emb.ValueTypes, wantTypes) {
			rt.Fatalf("decoded encoding %q dimensions %v types %v, want %q %v %v\n%s", emb.WireEncoding, emb.Dimensions, emb.ValueTypes, wantEncoding, wantDims, wantTypes, mustJSON(t, body))
		}
	})
}
