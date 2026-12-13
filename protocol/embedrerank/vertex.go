// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func multimodalVertexModel(model string) bool {
	return strings.HasPrefix(model, "multimodalembedding")
}

var vertexPredictEmbedding = &codec{
	id:        "vertex_predict_embedding",
	operation: OperationEmbeddingCreate,
	maxInputs: 5,
	maxInputsByModel: []modelLimit{
		{prefix: "gemini-embedding-001", limit: 1},
		{prefix: "multimodalembedding", limit: 1},
	},
	inputTypes:     true,
	perInputTypes:  true,
	decodeRequest:  decodeVertexPredict,
	encodeRequest:  encodeVertexPredict,
	decodeResponse: decodeVertexPredictResponse,
	encodeResponse: encodeVertexPredictResponse,
	responseUsage:  vertexVideoEmbeddingUsage,
}

func decodeVertexPredict(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	instances := root.Get("instances")
	if !instances.IsArray() || len(instances.Array()) == 0 {
		return fmt.Errorf("instances must be a non-empty array")
	}
	emb := &canonical.EmbeddingRequest{}
	for i, inst := range instances.Array() {
		if inst.Get("content").Exists() {
			input := canonical.EmbeddingInput{Parts: []canonical.ContentBlock{textPart(inst.Get("content").Str)}}
			var inputType canonical.EmbeddingInputType
			if task := inst.Get("task_type").Str; task != "" {
				for t, wire := range geminiTaskTypes {
					if wire == task {
						inputType = t
					}
				}
				if inputType == "" {
					return fmt.Errorf("instances[%d]: task_type %q is not supported", i, task)
				}
			}

			if i == 0 {
				emb.InputType = inputType
				emb.Title = inst.Get("title").Str
			} else if inputType != emb.InputType {
				input.InputType = inputType
			}
			if i > 0 && inst.Get("title").Str != emb.Title {
				auditLossyField(req, fmt.Sprintf("$.instances[%d].title", i), "instances carry different titles; the first instance's title applies to every input")
			}
			emb.Inputs = append(emb.Inputs, input)
			continue
		}
		input, err := vertexMultimodalInput(inst)
		if err != nil {
			return fmt.Errorf("instances[%d]: %w", i, err)
		}
		emb.Inputs = append(emb.Inputs, input)
	}
	params := root.Get("parameters")
	dims := params.Get("outputDimensionality")
	if !dims.Exists() {
		dims = params.Get("dimension")
	}
	if dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	if truncate := params.Get("autoTruncate"); truncate.IsBool() {
		emb.Truncate = canonical.EmbeddingTruncateEnd
		if !truncate.Bool() {
			emb.Truncate = canonical.EmbeddingTruncateNone
		}
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "instances")
	recordUnknownFields(req, body, "google_gemini", "embedding", OperationEmbeddingCreate, keySet("instances", "parameters"))
	return nil
}

func vertexMultimodalInput(inst gjson.Result) (canonical.EmbeddingInput, error) {
	kinds := 0
	var part canonical.ContentBlock
	if text := inst.Get("text"); text.Type == gjson.String {
		kinds++
		part = textPart(text.Str)
	}
	if img := inst.Get("image"); img.IsObject() {
		kinds++
		part = canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{
			Data: img.Get("bytesBase64Encoded").Str, URL: img.Get("gcsUri").Str, MediaType: img.Get("mimeType").Str,
		}}
	}
	if video := inst.Get("video"); video.IsObject() {
		kinds++
		mime := video.Get("mimeType").Str
		if mime == "" {
			mime = "video/mp4"
		}
		part = canonical.ContentBlock{Type: canonical.ContentTypeDocument, Document: &canonical.DocumentContent{
			Data: video.Get("bytesBase64Encoded").Str, URL: video.Get("gcsUri").Str, MediaType: mime,
		}}
	}
	switch kinds {
	case 0:
		return canonical.EmbeddingInput{}, fmt.Errorf("instance has no text, image or video")
	case 1:
		return canonical.EmbeddingInput{Parts: []canonical.ContentBlock{part}}, nil
	}
	return canonical.EmbeddingInput{}, unprocessable("a multimodalembedding instance with several modalities yields one vector per modality; it can only be forwarded in its own format")
}

func encodeVertexPredict(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
	multimodal := multimodalVertexModel(req.Model)
	instances := make([]map[string]any, 0, len(emb.Inputs))
	for i, input := range emb.Inputs {
		if len(input.TokenIDs) > 0 {
			return nil, unprocessable("Vertex embeddings do not accept token id input")
		}
		if !multimodal {
			text, err := requireText(input.Parts, "Vertex text embedding models")
			if err != nil {
				return nil, err
			}
			inst := map[string]any{"content": text}
			inputType := emb.EffectiveInputType(i)
			if task, ok := geminiTaskTypes[inputType]; ok {
				inst["task_type"] = task
			} else if inputType == canonical.EmbeddingInputCodeDocument {
				inst["task_type"] = geminiTaskTypes[canonical.EmbeddingInputDocument]
				auditTransformedField(req, "$.task_type", "Vertex has no code document task; RETRIEVAL_DOCUMENT is used")
			} else if inputType != "" {
				auditLossyField(req, "$.task_type", "Vertex has no task type for "+string(inputType))
			}
			if emb.Title != "" {
				inst["title"] = emb.Title
			}
			instances = append(instances, inst)
			continue
		}
		if len(input.Parts) != 1 {
			return nil, unprocessable(fmt.Sprintf("multimodalembedding embeds one modality per input; input %d has %d parts", i, len(input.Parts)))
		}
		instances = append(instances, vertexMultimodalInstance(input.Parts[0]))
	}
	params := map[string]any{}
	if emb.Dimensions != nil {
		if multimodal {
			params["dimension"] = *emb.Dimensions
		} else {
			params["outputDimensionality"] = *emb.Dimensions
		}
	}
	switch {
	case emb.Truncate == "":
	case multimodal:
		auditLossyField(req, "$.truncate", "multimodalembedding has no truncation parameter")
	default:
		params["autoTruncate"] = emb.Truncate != canonical.EmbeddingTruncateNone
	}
	if multimodal && emb.InputType != "" {
		auditLossyField(req, "$.task_type", "multimodalembedding has no task type")
	}
	if emb.User != "" {
		auditLossyField(req, "$.user", "Vertex has no end-user field")
	}
	if err := encodeExtras(req, params, "google_gemini", map[string]bool{}); err != nil {
		return nil, err
	}
	out := map[string]any{"instances": instances}
	if len(params) > 0 {
		out["parameters"] = params
	}
	return marshal(out)
}

func vertexMultimodalInstance(part canonical.ContentBlock) map[string]any {
	media := func(data, uri, mime string) map[string]any {
		out := map[string]any{}
		if data != "" {
			if mt, payload, ok := splitDataURI(data); ok {
				data, mime = payload, mt
			}
			out["bytesBase64Encoded"] = data
		} else {
			out["gcsUri"] = uri
		}
		if mime != "" {
			out["mimeType"] = mime
		}
		return out
	}
	switch part.Type {
	case canonical.ContentTypeImage:
		return map[string]any{"image": media(part.Image.Data, part.Image.URL, part.Image.MediaType)}
	case canonical.ContentTypeDocument:
		return map[string]any{"video": media(part.Document.Data, part.Document.URL, part.Document.MediaType)}
	}
	return map[string]any{"text": part.Text}
}

func decodeVertexPredictResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	resp := &canonical.Response{}
	if !full {
		return resp, nil
	}
	result := &canonical.EmbeddingResult{}
	for i, pred := range gjson.GetBytes(body, "predictions").Array() {
		vector := canonical.EmbeddingVector{Index: i}
		var err error
		switch {
		case pred.Get("embeddings.values").Exists():
			vector.Float, err = floatArray(pred.Get("embeddings.values"))
		case pred.Get("textEmbedding").Exists():
			vector.Float, err = floatArray(pred.Get("textEmbedding"))
		case pred.Get("imageEmbedding").Exists():
			vector.Float, err = floatArray(pred.Get("imageEmbedding"))
		case pred.Get("videoEmbeddings").IsArray():
			for _, segment := range pred.Get("videoEmbeddings").Array() {
				values, segErr := floatArray(segment.Get("embedding"))
				if segErr != nil {
					err = segErr
					break
				}
				vector.Multi = append(vector.Multi, values)
			}
		default:
			err = fmt.Errorf("prediction has no embedding")
		}
		if err != nil {
			return nil, fmt.Errorf("predictions[%d]: %w", i, err)
		}
		result.Vectors = append(result.Vectors, vector)
	}
	resp.Embedding = result
	return resp, nil
}

func encodeVertexPredictResponse(resp *canonical.Response) ([]byte, error) {
	predictions := make([]map[string]any, 0, len(resp.Embedding.Vectors))
	for _, v := range resp.Embedding.Vectors {
		predictions = append(predictions, map[string]any{"embeddings": map[string]any{"values": floatValues(v)}})
	}
	out := map[string]any{"predictions": predictions}
	if resp.Usage.InputCharacters > 0 {
		out["metadata"] = map[string]any{"billableCharacterCount": resp.Usage.InputCharacters}
	}
	if resp.Usage.InputTokens > 0 && len(predictions) > 0 {

		predictions[0]["embeddings"].(map[string]any)["statistics"] = map[string]any{"token_count": resp.Usage.InputTokens, "truncated": false}
	}
	return marshal(out)
}

func vertexVideoEmbeddingUsage(body []byte, u *canonical.Usage) error {
	for _, pred := range gjson.GetBytes(body, "predictions").Array() {
		segments := pred.Get("videoEmbeddings").Array()
		if len(segments) == 0 {
			continue
		}
		interval := 0.0
		for _, segment := range segments {
			if length := segment.Get("endOffsetSec").Float() - segment.Get("startOffsetSec").Float(); length > interval {
				interval = length
			}
		}
		n := int64(len(segments))
		switch {
		case interval >= 15:
			u.VideoEmbeddingsEssential += n
		case interval >= 8:
			u.VideoEmbeddingsStandard += n
		default:
			u.VideoEmbeddingsPlus += n
		}
	}
	return nil
}
