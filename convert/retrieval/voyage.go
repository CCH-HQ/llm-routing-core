// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

var voyageMultimodalEmbedding = &codec{
	id:              "voyage_multimodal_embedding",
	operation:       OperationEmbeddingCreate,
	maxInputs:       1000,
	inputTypes:      true,
	decodeEmbedding: decodeVoyageMultimodal,
	encodeEmbedding: encodeVoyageMultimodal,
	decodeResponse:  voyageDialect.decodeResponse,
	encodeResponse:  encodeVoyageMultimodalResponse,
}

var voyageMultimodalKnown = keySet("inputs", "model", "input_type", "truncation", "output_encoding", "encoding_format", "output_dtype", "output_dimension")

func decodeVoyageMultimodal(body []byte, emb *EmbeddingRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	inputs := root.Get("inputs")
	if !inputs.IsArray() || len(inputs.Array()) == 0 {
		return fmt.Errorf("inputs must be a non-empty array")
	}
	for i, item := range inputs.Array() {
		var input EmbeddingInput
		for j, content := range item.Get("content").Array() {
			part, err := voyageContentPart(content)
			if err != nil {
				return fmt.Errorf("inputs[%d].content[%d]: %w", i, j, err)
			}
			input.Parts = append(input.Parts, part)
		}
		emb.Inputs = append(emb.Inputs, input)
	}
	if t := root.Get("input_type").Str; t != "" {
		emb.InputType = voyageDialect.inputTypeOf(t)
		if emb.InputType == "" {
			return fmt.Errorf("input_type %q is not supported", t)
		}
	}
	if truncation := root.Get("truncation"); truncation.IsBool() {
		emb.Truncate = TruncateEnd
		if !truncation.Bool() {
			emb.Truncate = TruncateNone
		}
	}
	if root.Get("output_encoding").Str == "base64" || root.Get("encoding_format").Str == "base64" {
		emb.WireEncoding = WireBase64
	}
	if dims := root.Get("output_dimension"); dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	if err := voyageDialect.decodeValueTypes(root.Get("output_dtype"), emb); err != nil {
		return err
	}
	audit.markPresent(body, "embedding.input", "inputs")
	audit.recordUnknownFields(body, voyageMultimodalKnown)
	return nil
}

func voyageContentPart(content gjson.Result) (Part, error) {
	switch content.Get("type").Str {
	case "text":
		return TextPart(content.Get("text").Str), nil
	case "image_url":
		return imagePart(content.Get("image_url").Str), nil
	case "image_base64":
		return imagePart(content.Get("image_base64").Str), nil
	case "video_url":
		return mediaPart(content.Get("video_url").Str, "video/mp4"), nil
	case "video_base64":
		return mediaPart(content.Get("video_base64").Str, "video/mp4"), nil
	}
	return Part{}, fmt.Errorf("unsupported content type %q", content.Get("type").Str)
}

func encodeVoyageMultimodal(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
	inputs := make([]map[string]any, 0, len(emb.Inputs))
	for _, input := range emb.Inputs {
		if len(input.TokenIDs) > 0 {
			return nil, unprocessable("Voyage embeddings do not accept token id input")
		}
		content := make([]map[string]any, 0, len(input.Parts))
		for _, part := range input.Parts {
			switch part.Type {
			case PartText:
				content = append(content, map[string]any{"type": "text", "text": part.Text})
			case PartImage:
				if part.Data != "" {
					content = append(content, map[string]any{"type": "image_base64", "image_base64": imageRef(part)})
				} else {
					content = append(content, map[string]any{"type": "image_url", "image_url": part.URL})
				}
			case PartDocument:
				if mediaKind(part) != "video" {
					return nil, unprocessable("Voyage multimodal embeddings accept text, image and video input; the request has a " + part.MediaType + " part")
				}
				if part.Data != "" {
					content = append(content, map[string]any{"type": "video_base64", "video_base64": documentRef(part)})
				} else {
					content = append(content, map[string]any{"type": "video_url", "video_url": part.URL})
				}
			default:
				return nil, unsupportedContent("Voyage multimodal embeddings", part.Type)
			}
		}
		inputs = append(inputs, map[string]any{"content": content})
	}
	out := map[string]any{"inputs": inputs, "model": emb.Model}
	if emb.InputType != "" {
		voyageDialect.encodeInputType(emb, out, audit)
	}
	switch emb.Truncate {
	case "":
	case TruncateNone:
		out["truncation"] = false
	default:
		out["truncation"] = true
	}

	if emb.Dimensions != nil {
		audit.AuditLossy("$.dimensions", "the Voyage multimodal embeddings reference documents no dimension field")
	}
	if emb.User != "" {
		audit.AuditLossy("$.user", "Voyage has no end-user field")
	}
	if err := encodeExtras(emb.Extras, out, "voyage", map[string]bool{}, audit); err != nil {
		return nil, err
	}
	return marshal(out)
}

const (
	voyagePixelsPerImageToken = 560
	voyagePixelsPerVideoToken = 1120
)

func encodeVoyageMultimodalResponse(resp *Response) ([]byte, error) {
	result := resp.Embedding
	types := (&EmbeddingRequest{ValueTypes: result.ValueTypes}).RequestedValueTypes()
	data := make([]map[string]any, 0, len(result.Vectors))
	for _, v := range result.Vectors {
		value, err := voyageVectorValue(v, types[0], result.WireEncoding)
		if err != nil {
			return nil, err
		}
		data = append(data, map[string]any{"object": "embedding", "index": v.Index, "embedding": value})
	}

	u := resp.Usage
	usage := map[string]any{
		"text_tokens":  u.InputTokens - u.ImageInputTokens - u.AudioInputTokens - u.VideoInputTokens - u.DocumentInputTokens,
		"image_pixels": u.ImageInputPixels,
		"total_tokens": u.InputTokens + u.ImageInputPixels/voyagePixelsPerImageToken + u.VideoInputPixels/voyagePixelsPerVideoToken,
	}
	if resp.Usage.VideoInputPixels > 0 {
		usage["video_pixels"] = resp.Usage.VideoInputPixels
	}
	return marshal(map[string]any{"object": "list", "data": data, "model": resp.Model, "usage": usage})
}

func voyageVectorValue(v EmbeddingVector, t ValueType, wire WireEncoding) (any, error) {
	if t == ValueFloat {
		return floatsOrBase64(v, wire), nil
	}
	if !v.HasValueType(t) {
		return nil, fmt.Errorf("vector %d has no %s values", v.Index, t)
	}
	if wire != WireBase64 {
		return typedValues(v, t), nil
	}
	var raw []byte
	switch t {
	case ValueInt8:
		raw = signedBytes(v.Int8)
	case ValueBinary:
		raw = signedBytes(v.Binary)
	case ValueUint8:
		raw = v.Uint8
	default:
		raw = v.Ubinary
	}
	return base64.StdEncoding.EncodeToString(raw), nil
}

func signedBytes(values []int8) []byte {
	out := make([]byte, len(values))
	for i, n := range values {
		out[i] = byte(n) // #nosec G115 -- validated or intentional usage
	}
	return out
}

var voyageRerank = &codec{
	id:             "voyage_rerank",
	operation:      OperationRerankCreate,
	decodeRerank:   decodeVoyageRerank,
	encodeRerank:   encodeVoyageRerank,
	decodeResponse: decodeVoyageRerankResponse,
	encodeResponse: encodeVoyageRerankResponse,
}

var voyageRerankKnown = keySet("query", "documents", "model", "top_k", "return_documents", "truncation")

const voyageRerankMaxDocuments = 1000

const voyageInstructionModel = "rerank-2.5"

func decodeVoyageRerank(body []byte, rr *RerankRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	if err := decodeRerankCommon(rr, root, "query", "documents", "top_k", "return_documents"); err != nil {
		return err
	}
	if truncation := root.Get("truncation"); truncation.IsBool() {
		v := truncation.Bool()
		rr.Truncate = &v
	}
	audit.markPresent(body, "rerank.query", "query")
	audit.markPresent(body, "rerank.documents", "documents")
	audit.recordUnknownFields(body, voyageRerankKnown)
	return nil
}

func encodeVoyageRerank(rr *RerankRequest, audit Auditor) ([]byte, error) {
	query, err := requireText(rr.Query.Parts, "Voyage rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rr, "Voyage rerank documents")
	if err != nil {
		return nil, err
	}
	if err := rerankDocumentLimit(rr, "Voyage rerank", voyageRerankMaxDocuments); err != nil {
		return nil, err
	}
	switch {
	case rr.Instruction == "":
	case strings.HasPrefix(rr.Model, voyageInstructionModel):
		query = rr.Instruction + "\n" + query
		audit.AuditTransformed("$.instruct", "Voyage has no instruction field; the instruction is prepended to the query")
	default:
		audit.AuditLossy("$.instruct", "Voyage model "+rr.Model+" takes no rerank instruction")
	}
	out := map[string]any{"query": query, "documents": docs, "model": rr.Model}
	if rr.TopN != nil {
		out["top_k"] = *rr.TopN
	}
	if rr.ReturnDocuments {
		out["return_documents"] = true
	}
	if rr.Truncate != nil {
		out["truncation"] = *rr.Truncate
	}
	if rr.MaxTokensPerDoc != nil {
		audit.AuditLossy("$.max_tokens_per_doc", "Voyage rerank has no per-document token limit")
	}
	auditRerankLossy(rr, audit, "Voyage")
	encodeRerankExtras(rr, out, "voyage", map[string]bool{}, audit)
	return marshal(out)
}

func decodeVoyageRerankResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &Response{Model: root.Get("model").Str}
	if !full {
		return resp, nil
	}
	result, err := decodeRerankResults(root.Get("data"), "relevance_score")
	if err != nil {
		return nil, err
	}
	resp.Rerank = result
	return resp, nil
}

func encodeVoyageRerankResponse(resp *Response) ([]byte, error) {
	return marshal(map[string]any{
		"object": "list",
		"data":   rerankHitsJSON(resp.Rerank, "relevance_score", false),
		"model":  resp.Model,
		"usage":  map[string]any{"total_tokens": resp.Usage.InputTokens},
	})
}
