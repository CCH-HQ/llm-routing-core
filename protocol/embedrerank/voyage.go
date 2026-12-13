// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

var voyageMultimodalEmbedding = &codec{
	id:             "voyage_multimodal_embedding",
	operation:      OperationEmbeddingCreate,
	maxInputs:      1000,
	inputTypes:     true,
	decodeRequest:  decodeVoyageMultimodal,
	encodeRequest:  encodeVoyageMultimodal,
	decodeResponse: voyageDialect.decodeResponse,
	encodeResponse: encodeVoyageMultimodalResponse,
}

var voyageMultimodalKnown = keySet("inputs", "model", "input_type", "truncation", "output_encoding", "encoding_format", "output_dtype", "output_dimension")

func decodeVoyageMultimodal(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	inputs := root.Get("inputs")
	if !inputs.IsArray() || len(inputs.Array()) == 0 {
		return fmt.Errorf("inputs must be a non-empty array")
	}
	emb := &canonical.EmbeddingRequest{}
	for i, item := range inputs.Array() {
		var input canonical.EmbeddingInput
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
		emb.Truncate = canonical.EmbeddingTruncateEnd
		if !truncation.Bool() {
			emb.Truncate = canonical.EmbeddingTruncateNone
		}
	}
	if root.Get("output_encoding").Str == "base64" || root.Get("encoding_format").Str == "base64" {
		emb.WireEncoding = canonical.EmbeddingWireBase64
	}
	if dims := root.Get("output_dimension"); dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	if err := voyageDialect.decodeValueTypes(root.Get("output_dtype"), emb); err != nil {
		return err
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "inputs")
	recordUnknownFields(req, body, "voyage", "embedding", OperationEmbeddingCreate, voyageMultimodalKnown)
	return nil
}

func voyageContentPart(content gjson.Result) (canonical.ContentBlock, error) {
	switch content.Get("type").Str {
	case "text":
		return textPart(content.Get("text").Str), nil
	case "image_url":
		return imagePart(content.Get("image_url").Str), nil
	case "image_base64":
		return imagePart(content.Get("image_base64").Str), nil
	case "video_url":
		return mediaPart(content.Get("video_url").Str, "video/mp4"), nil
	case "video_base64":
		return mediaPart(content.Get("video_base64").Str, "video/mp4"), nil
	}
	return canonical.ContentBlock{}, fmt.Errorf("unsupported content type %q", content.Get("type").Str)
}

func encodeVoyageMultimodal(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
	inputs := make([]map[string]any, 0, len(emb.Inputs))
	for _, input := range emb.Inputs {
		if len(input.TokenIDs) > 0 {
			return nil, unprocessable("Voyage embeddings do not accept token id input")
		}
		content := make([]map[string]any, 0, len(input.Parts))
		for _, part := range input.Parts {
			switch part.Type {
			case canonical.ContentTypeText:
				content = append(content, map[string]any{"type": "text", "text": part.Text})
			case canonical.ContentTypeImage:
				if part.Image.Data != "" {
					content = append(content, map[string]any{"type": "image_base64", "image_base64": imageRef(part.Image)})
				} else {
					content = append(content, map[string]any{"type": "image_url", "image_url": part.Image.URL})
				}
			case canonical.ContentTypeDocument:
				if mediaKind(part.Document) != "video" {
					return nil, unprocessable("Voyage multimodal embeddings accept text, image and video input; the request has a " + part.Document.MediaType + " part")
				}
				if part.Document.Data != "" {
					content = append(content, map[string]any{"type": "video_base64", "video_base64": documentRef(part.Document)})
				} else {
					content = append(content, map[string]any{"type": "video_url", "video_url": part.Document.URL})
				}
			default:
				return nil, unsupportedContent("Voyage multimodal embeddings", part.Type)
			}
		}
		inputs = append(inputs, map[string]any{"content": content})
	}
	out := map[string]any{"inputs": inputs, "model": req.Model}
	if emb.InputType != "" {
		voyageDialect.encodeInputType(req, out)
	}
	switch emb.Truncate {
	case "":
	case canonical.EmbeddingTruncateNone:
		out["truncation"] = false
	default:
		out["truncation"] = true
	}

	if emb.Dimensions != nil {
		auditLossyField(req, "$.dimensions", "the Voyage multimodal embeddings reference documents no dimension field")
	}
	if emb.User != "" {
		auditLossyField(req, "$.user", "Voyage has no end-user field")
	}
	if err := encodeExtras(req, out, "voyage", map[string]bool{}); err != nil {
		return nil, err
	}
	return marshal(out)
}

const (
	voyagePixelsPerImageToken = 560
	voyagePixelsPerVideoToken = 1120
)

func encodeVoyageMultimodalResponse(resp *canonical.Response) ([]byte, error) {
	result := resp.Embedding
	types := (&canonical.EmbeddingRequest{ValueTypes: result.ValueTypes}).RequestedValueTypes()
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
		"text_tokens":  u.InputTokens - u.ImageInputTokens - u.InputAudioTokens - u.VideoInputTokens - u.DocumentInputTokens,
		"image_pixels": u.ImageInputPixels,
		"total_tokens": u.InputTokens + u.ImageInputPixels/voyagePixelsPerImageToken + u.VideoInputPixels/voyagePixelsPerVideoToken,
	}
	if resp.Usage.VideoInputPixels > 0 {
		usage["video_pixels"] = resp.Usage.VideoInputPixels
	}
	return marshal(map[string]any{"object": "list", "data": data, "model": resp.Model, "usage": usage})
}

func voyageVectorValue(v canonical.EmbeddingVector, t canonical.EmbeddingValueType, wire canonical.EmbeddingWireEncoding) (any, error) {
	if t == canonical.EmbeddingValueFloat {
		return floatsOrBase64(v, wire), nil
	}
	if !v.HasValueType(t) {
		return nil, fmt.Errorf("vector %d has no %s values", v.Index, t)
	}
	if wire != canonical.EmbeddingWireBase64 {
		return typedValues(v, t), nil
	}
	var raw []byte
	switch t {
	case canonical.EmbeddingValueInt8:
		raw = signedBytes(v.Int8)
	case canonical.EmbeddingValueBinary:
		raw = signedBytes(v.Binary)
	case canonical.EmbeddingValueUint8:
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
	decodeRequest:  decodeVoyageRerank,
	encodeRequest:  encodeVoyageRerank,
	decodeResponse: decodeVoyageRerankResponse,
	encodeResponse: encodeVoyageRerankResponse,
}

var voyageRerankKnown = keySet("query", "documents", "model", "top_k", "return_documents", "truncation")

const voyageRerankMaxDocuments = 1000

const voyageInstructionModel = "rerank-2.5"

func decodeVoyageRerank(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	rerank, err := decodeRerankCommon(root, "query", "documents", "top_k", "return_documents")
	if err != nil {
		return err
	}
	if truncation := root.Get("truncation"); truncation.IsBool() {
		v := truncation.Bool()
		rerank.Truncate = &v
	}
	req.Rerank = rerank
	markPresent(req, body, "rerank.query", "query")
	markPresent(req, body, "rerank.documents", "documents")
	recordUnknownFields(req, body, "voyage", "rerank", OperationRerankCreate, voyageRerankKnown)
	return nil
}

func encodeVoyageRerank(req *canonical.Request) ([]byte, error) {
	rerank := req.Rerank
	query, err := requireText(rerank.Query.Parts, "Voyage rerank query")
	if err != nil {
		return nil, err
	}
	docs, err := rerankTexts(rerank, "Voyage rerank documents")
	if err != nil {
		return nil, err
	}
	if err := rerankDocumentLimit(rerank, "Voyage rerank", voyageRerankMaxDocuments); err != nil {
		return nil, err
	}
	switch {
	case rerank.Instruction == "":
	case strings.HasPrefix(req.Model, voyageInstructionModel):
		query = rerank.Instruction + "\n" + query
		auditTransformedField(req, "$.instruct", "Voyage has no instruction field; the instruction is prepended to the query")
	default:
		auditLossyField(req, "$.instruct", "Voyage model "+req.Model+" takes no rerank instruction")
	}
	out := map[string]any{"query": query, "documents": docs, "model": req.Model}
	if rerank.TopN != nil {
		out["top_k"] = *rerank.TopN
	}
	if rerank.ReturnDocuments {
		out["return_documents"] = true
	}
	if rerank.Truncate != nil {
		out["truncation"] = *rerank.Truncate
	}
	if rerank.MaxTokensPerDoc != nil {
		auditLossyField(req, "$.max_tokens_per_doc", "Voyage rerank has no per-document token limit")
	}
	auditRerankLossy(req, "Voyage")
	encodeRerankExtras(req, out, "voyage", map[string]bool{})
	return marshal(out)
}

func decodeVoyageRerankResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &canonical.Response{Model: root.Get("model").Str}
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

func encodeVoyageRerankResponse(resp *canonical.Response) ([]byte, error) {
	return marshal(map[string]any{
		"object": "list",
		"data":   rerankHitsJSON(resp.Rerank, "relevance_score", false),
		"model":  resp.Model,
		"usage":  map[string]any{"total_tokens": resp.Usage.InputTokens},
	})
}
