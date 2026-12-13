// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

var geminiTaskTypes = map[canonical.EmbeddingInputType]string{
	canonical.EmbeddingInputQuery:             "RETRIEVAL_QUERY",
	canonical.EmbeddingInputDocument:          "RETRIEVAL_DOCUMENT",
	canonical.EmbeddingInputSimilarity:        "SEMANTIC_SIMILARITY",
	canonical.EmbeddingInputClassification:    "CLASSIFICATION",
	canonical.EmbeddingInputClustering:        "CLUSTERING",
	canonical.EmbeddingInputCodeQuery:         "CODE_RETRIEVAL_QUERY",
	canonical.EmbeddingInputQuestionAnswering: "QUESTION_ANSWERING",
	canonical.EmbeddingInputFactVerification:  "FACT_VERIFICATION",
}

var geminiTaskPrefixes = map[canonical.EmbeddingInputType]string{
	canonical.EmbeddingInputQuery:             "task: search result | query: ",
	canonical.EmbeddingInputSimilarity:        "task: sentence similarity | query: ",
	canonical.EmbeddingInputClassification:    "task: classification | query: ",
	canonical.EmbeddingInputClustering:        "task: clustering | query: ",
	canonical.EmbeddingInputCodeQuery:         "task: code retrieval | query: ",
	canonical.EmbeddingInputQuestionAnswering: "task: question answering | query: ",
	canonical.EmbeddingInputFactVerification:  "task: fact checking | query: ",
}

func geminiEmbeddingTwo(model string) bool {
	return strings.Contains(model, "gemini-embedding-2")
}

const (
	geminiAPITokenDetails = "promptTokenDetails"
	vertexTokenDetails    = "promptTokensDetails"
)

var (
	googleEmbedding = &codec{
		id:             "google_embedding",
		operation:      OperationEmbeddingCreate,
		maxInputs:      1,
		inputTypes:     true,
		perInputTypes:  true,
		decodeRequest:  decodeGeminiSingle,
		encodeRequest:  encodeGeminiSingle,
		decodeResponse: decodeGeminiSingleResponse,
		encodeResponse: geminiSingleResponseEncoder(geminiAPITokenDetails),
	}

	googleBatchEmbedding = &codec{
		id:             "google_batch_embedding",
		operation:      OperationEmbeddingCreate,
		maxInputs:      100,
		inputTypes:     true,
		perInputTypes:  true,
		decodeRequest:  decodeGeminiBatch,
		encodeRequest:  encodeGeminiBatch,
		decodeResponse: decodeGeminiResponse,
		encodeResponse: geminiBatchResponseEncoder(geminiAPITokenDetails),
	}

	vertexEmbedding = &codec{
		id:             "google_embedding",
		operation:      OperationEmbeddingCreate,
		maxInputs:      1,
		inputTypes:     true,
		perInputTypes:  true,
		decodeRequest:  decodeGeminiSingle,
		encodeRequest:  encodeVertexGeminiSingle,
		decodeResponse: decodeGeminiSingleResponse,
		encodeResponse: geminiSingleResponseEncoder(vertexTokenDetails),
	}
)

var geminiSingleKnown = keySet("model", "content", "taskType", "title", "outputDimensionality", "autoTruncate", "embedContentConfig")

func decodeGeminiSingle(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	body = googlegeneratecontent.CamelEmbedContentRequestKeys(body)
	root := gjson.ParseBytes(body)
	input, err := geminiContentInput(root.Get("content"))
	if err != nil {
		return err
	}
	emb := &canonical.EmbeddingRequest{Inputs: []canonical.EmbeddingInput{input}}
	if err := applyGeminiConfig(emb, root); err != nil {
		return err
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "content")
	recordUnknownFields(req, body, "google_gemini", "embedding", OperationEmbeddingCreate, geminiSingleKnown)
	return nil
}

func decodeGeminiBatch(body []byte, req *canonical.Request) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	body = googlegeneratecontent.CamelBatchEmbedContentsRequestKeys(body)
	requests := gjson.GetBytes(body, "requests").Array()
	if len(requests) == 0 {
		return fmt.Errorf("requests must be a non-empty array")
	}

	first := &canonical.EmbeddingRequest{}
	if err := applyGeminiConfig(first, requests[0]); err != nil {
		return fmt.Errorf("requests[0]: %w", err)
	}
	emb := &canonical.EmbeddingRequest{InputType: first.InputType, Title: first.Title, Dimensions: first.Dimensions, Truncate: first.Truncate}
	for i, item := range requests {
		input, err := geminiContentInput(item.Get("content"))
		if err != nil {
			return fmt.Errorf("requests[%d]: %w", i, err)
		}
		if i > 0 {
			config := &canonical.EmbeddingRequest{}
			if err := applyGeminiConfig(config, item); err != nil {
				return fmt.Errorf("requests[%d]: %w", i, err)
			}
			if config.InputType != first.InputType {
				input.InputType = config.InputType
			}
			if !sameGeminiConfig(first, config) {
				auditLossyField(req, fmt.Sprintf("$.requests[%d].embedContentConfig", i),
					"batch requests carry different titles, dimensions or truncation; the first request's settings apply to every input")
			}
		}
		emb.Inputs = append(emb.Inputs, input)
	}
	req.Embedding = emb
	markPresent(req, body, "embedding.input", "requests")
	recordUnknownFields(req, body, "google_gemini", "embedding", OperationEmbeddingCreate, keySet("requests"))
	return nil
}

func sameGeminiConfig(a, b *canonical.EmbeddingRequest) bool {
	sameDims := (a.Dimensions == nil) == (b.Dimensions == nil) && (a.Dimensions == nil || *a.Dimensions == *b.Dimensions)
	return a.Title == b.Title && a.Truncate == b.Truncate && sameDims
}

func applyGeminiConfig(emb *canonical.EmbeddingRequest, root gjson.Result) error {
	config := root.Get("embedContentConfig")
	get := func(name string) gjson.Result {
		if v := config.Get(name); v.Exists() {
			return v
		}
		return root.Get(name)
	}
	if task := get("taskType"); task.Type == gjson.String && task.Str != "" && task.Str != "TASK_TYPE_UNSPECIFIED" && task.Str != "UNSPECIFIED" {
		emb.InputType = ""
		for t, wire := range geminiTaskTypes {
			if wire == task.Str {
				emb.InputType = t
			}
		}
		if emb.InputType == "" {
			return fmt.Errorf("taskType %q is not supported", task.Str)
		}
	}
	emb.Title = get("title").Str
	if dims := get("outputDimensionality"); dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	if truncate := get("autoTruncate"); truncate.IsBool() {
		emb.Truncate = canonical.EmbeddingTruncateEnd
		if !truncate.Bool() {
			emb.Truncate = canonical.EmbeddingTruncateNone
		}
	}
	for _, key := range []string{"documentOcr", "audioTrackExtraction"} {
		if value := config.Get(key); value.Exists() {
			if emb.Extras == nil {
				emb.Extras = canonical.Extras{}
			}
			emb.Extras[key] = []byte(value.Raw)
		}
	}
	return nil
}

func geminiContentInput(content gjson.Result) (canonical.EmbeddingInput, error) {
	parts := content.Get("parts")
	if !parts.IsArray() || len(parts.Array()) == 0 {
		return canonical.EmbeddingInput{}, fmt.Errorf("content.parts must be a non-empty array")
	}
	var input canonical.EmbeddingInput
	for i, part := range parts.Array() {
		switch {
		case part.Get("text").Type == gjson.String:
			input.Parts = append(input.Parts, textPart(part.Get("text").Str))
		case part.Get("inlineData").IsObject():
			mime, data := part.Get("inlineData.mimeType").Str, structure.StdBase64(part.Get("inlineData.data").Str)
			input.Parts = append(input.Parts, geminiMediaPart(mime, data, ""))
		case part.Get("fileData").IsObject():
			mime, uri := part.Get("fileData.mimeType").Str, part.Get("fileData.fileUri").Str
			input.Parts = append(input.Parts, geminiMediaPart(mime, "", uri))
		case part.Get("functionResponse").IsObject():
			result := part.Get("functionResponse")
			input.Parts = append(input.Parts, canonical.ContentBlock{Type: canonical.ContentTypeToolResult, ToolResult: &canonical.ToolResult{ToolCallID: result.Get("id").Str, Content: result.Raw}})
		default:
			return canonical.EmbeddingInput{}, fmt.Errorf("content.parts[%d] has no text, inlineData, fileData or functionResponse", i)
		}
		media, err := googlegeneratecontent.EmbeddingMedia(part)
		if err != nil {
			return canonical.EmbeddingInput{}, err
		}
		if len(media) != 0 {
			input.Parts[i].ProviderScopedFields = map[string]any{geminiMediaField: string(media)}
		}
	}
	return input, nil
}

const geminiMediaField = "provider.google.embedding_media"

func geminiMediaPart(mime, data, uri string) canonical.ContentBlock {
	if strings.HasPrefix(mime, "image/") {
		return canonical.ContentBlock{Type: canonical.ContentTypeImage, Image: &canonical.ImageContent{Data: data, URL: uri, MediaType: mime}}
	}
	return canonical.ContentBlock{Type: canonical.ContentTypeDocument, Document: &canonical.DocumentContent{Data: data, URL: uri, MediaType: mime}}
}

func encodeGeminiSingle(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
	if len(emb.Inputs) != 1 {
		return nil, fmt.Errorf("embedContent takes exactly one input; the request has %d", len(emb.Inputs))
	}
	out, err := geminiEmbedRequest(req, emb.Inputs[0], emb.EffectiveInputType(0), false)
	if err != nil {
		return nil, err
	}
	return marshal(out)
}

func encodeVertexGeminiSingle(req *canonical.Request) ([]byte, error) {
	emb := req.Embedding
	if len(emb.Inputs) != 1 {
		return nil, fmt.Errorf("embedContent takes exactly one input; the request has %d", len(emb.Inputs))
	}
	out, err := geminiEmbedRequest(req, emb.Inputs[0], emb.EffectiveInputType(0), true)
	if err != nil {
		return nil, err
	}
	return marshal(out)
}

func encodeGeminiBatch(req *canonical.Request) ([]byte, error) {
	requests := make([]map[string]any, 0, len(req.Embedding.Inputs))
	for i, input := range req.Embedding.Inputs {
		item, err := geminiEmbedRequest(req, input, req.Embedding.EffectiveInputType(i), false)
		if err != nil {
			return nil, err
		}
		requests = append(requests, item)
	}
	return marshal(map[string]any{"requests": requests})
}

func geminiEmbedRequest(req *canonical.Request, input canonical.EmbeddingInput, inputType canonical.EmbeddingInputType, vertex bool) (map[string]any, error) {
	emb := req.Embedding
	if len(input.TokenIDs) > 0 {
		return nil, unprocessable("Gemini embeddings do not accept token id input")
	}
	parts := make([]map[string]any, 0, len(input.Parts))
	prefixed := false
	prefix := ""
	embeddingTwo := geminiEmbeddingTwo(req.Model)
	if embeddingTwo && inputType != "" && input.TextOnly() {
		prefix = geminiTaskPrefix(inputType, emb.Title)
	}
	for _, part := range input.Parts {
		switch part.Type {
		case canonical.ContentTypeText:
			text := part.Text
			if prefix != "" && !prefixed {
				text = prefix + text
				prefixed = true
			}
			parts = append(parts, map[string]any{"text": text})
		case canonical.ContentTypeImage:
			parts = append(parts, geminiBlob(part.Image.MediaType, part.Image.Data, part.Image.URL))
		case canonical.ContentTypeDocument:
			parts = append(parts, geminiBlob(part.Document.MediaType, part.Document.Data, part.Document.URL))
		case canonical.ContentTypeToolResult:
			if part.ToolResult == nil || !gjson.Parse(part.ToolResult.Content).IsObject() {
				return nil, unprocessable("Gemini embeddings require a functionResponse object")
			}
			parts = append(parts, map[string]any{"functionResponse": json.RawMessage(part.ToolResult.Content)})
		default:
			return nil, unsupportedContent("Gemini embeddings", part.Type)
		}
		if media, ok := part.ProviderScopedFields[geminiMediaField].(string); ok {
			googlegeneratecontent.ApplyEmbeddingMedia(parts[len(parts)-1], json.RawMessage(media))
		}
	}
	config := map[string]any{}
	if inputType != "" {
		if prefix != "" {
			auditTransformedField(req, "$.task_type", "gemini-embedding-2 does not accept taskType; the task is written as a text prefix")
		} else if embeddingTwo {
			auditLossyField(req, "$.task_type", "gemini-embedding-2 does not accept taskType and takes the task as a text prefix only for text-only input")
		} else if task, ok := geminiTaskTypes[inputType]; ok {
			config["taskType"] = task
		} else if inputType == canonical.EmbeddingInputCodeDocument {
			config["taskType"] = geminiTaskTypes[canonical.EmbeddingInputDocument]
			auditTransformedField(req, "$.task_type", "Gemini has no code document task; RETRIEVAL_DOCUMENT is used")
		} else {
			auditLossyField(req, "$.task_type", "Gemini has no task type for "+string(inputType))
		}
	}
	switch {
	case emb.Title == "" || prefix != "":
	case embeddingTwo:

		auditLossyField(req, "$.title", "gemini-embedding-2 takes the title only in the document prefix of a text-only input")
	default:
		config["title"] = emb.Title
	}
	if emb.Dimensions != nil {
		config["outputDimensionality"] = *emb.Dimensions
	}
	switch emb.Truncate {
	case "":
	case canonical.EmbeddingTruncateNone:
		config["autoTruncate"] = false
	case canonical.EmbeddingTruncateStart:
		config["autoTruncate"] = true
		auditTransformedField(req, "$.truncate", "Gemini truncates the end of long inputs; start truncation becomes end truncation")
	default:
		config["autoTruncate"] = true
	}
	if emb.User != "" {
		auditLossyField(req, "$.user", "Gemini has no end-user field")
	}
	if emb.MaxTokens != nil {
		auditLossyField(req, "$.max_tokens", "Gemini has no per-input token limit field")
	}
	if err := encodeExtras(req, config, "google_gemini", keySet("documentOcr", "audioTrackExtraction")); err != nil {
		return nil, err
	}
	contentObj := map[string]any{"parts": parts}
	if vertex {
		contentObj["role"] = "user"
	}
	out := map[string]any{"content": contentObj}
	if !vertex {
		out["model"] = "models/" + req.Model
	}
	if len(config) > 0 {
		out["embedContentConfig"] = config
	}
	return out, nil
}

func geminiTaskPrefix(inputType canonical.EmbeddingInputType, title string) string {
	if inputType == canonical.EmbeddingInputDocument || inputType == canonical.EmbeddingInputCodeDocument {
		if title == "" {
			title = "none"
		}
		return "title: " + title + " | text: "
	}
	return geminiTaskPrefixes[inputType]
}

func geminiBlob(mime, data, uri string) map[string]any {
	if data != "" {
		if mt, payload, ok := splitDataURI(data); ok {
			mime, data = mt, payload
		}
		return map[string]any{"inlineData": map[string]any{"mimeType": mime, "data": data}}
	}
	if mt, payload, ok := splitDataURI(uri); ok {
		return map[string]any{"inlineData": map[string]any{"mimeType": mt, "data": payload}}
	}
	return map[string]any{"fileData": map[string]any{"mimeType": mime, "fileUri": uri}}
}

func decodeGeminiSingleResponse(body []byte, full bool) (*canonical.Response, error) {
	resp, err := decodeGeminiResponse(body, full)
	if err != nil {
		return nil, err
	}
	if full && len(resp.Embedding.Vectors) != 1 {
		return nil, fmt.Errorf("embedContent returns exactly one embedding; the response has %d", len(resp.Embedding.Vectors))
	}
	return resp, nil
}

func decodeGeminiResponse(body []byte, full bool) (*canonical.Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	resp := &canonical.Response{}
	if !full {
		return resp, nil
	}
	root := gjson.ParseBytes(body)
	result := &canonical.EmbeddingResult{}
	if single := root.Get("embedding"); single.Exists() {
		values, err := floatArray(single.Get("values"))
		if err != nil {
			return nil, fmt.Errorf("embedding.values: %w", err)
		}
		result.Vectors = append(result.Vectors, canonical.EmbeddingVector{Index: 0, Float: values})
	} else {
		embeddings := root.Get("embeddings")
		if !embeddings.IsArray() {
			return nil, fmt.Errorf("response has neither embedding nor embeddings")
		}
		for i, item := range embeddings.Array() {
			values, err := floatArray(item.Get("values"))
			if err != nil {
				return nil, fmt.Errorf("embeddings[%d].values: %w", i, err)
			}
			result.Vectors = append(result.Vectors, canonical.EmbeddingVector{Index: i, Float: values})
		}
	}
	resp.Embedding = result
	return resp, nil
}

func geminiUsageMetadata(resp *canonical.Response, detailsField string) map[string]any {
	u := resp.Usage
	if u.InputTokens == 0 {
		return nil
	}
	meta := map[string]any{"promptTokenCount": u.InputTokens}
	media := u.ImageInputTokens + u.InputAudioTokens + u.VideoInputTokens + u.DocumentInputTokens
	var details []map[string]any
	if text := u.InputTokens - media; text > 0 && media > 0 {
		details = append(details, map[string]any{"modality": "TEXT", "tokenCount": text})
	}
	for _, d := range []struct {
		modality string
		tokens   int64
	}{{"IMAGE", u.ImageInputTokens}, {"AUDIO", u.InputAudioTokens}, {"VIDEO", u.VideoInputTokens}, {"DOCUMENT", u.DocumentInputTokens}} {
		if d.tokens > 0 {
			details = append(details, map[string]any{"modality": d.modality, "tokenCount": d.tokens})
		}
	}
	if len(details) > 0 {
		meta[detailsField] = details
	}
	return meta
}

func geminiSingleResponseEncoder(detailsField string) func(*canonical.Response) ([]byte, error) {
	return func(resp *canonical.Response) ([]byte, error) {
		vectors := resp.Embedding.Vectors
		if len(vectors) != 1 {
			return nil, fmt.Errorf("embedContent returns exactly one embedding; the response has %d", len(vectors))
		}
		out := map[string]any{"embedding": map[string]any{"values": floatValues(vectors[0])}}
		if meta := geminiUsageMetadata(resp, detailsField); meta != nil {
			out["usageMetadata"] = meta
		}
		return marshal(out)
	}
}

func geminiBatchResponseEncoder(detailsField string) func(*canonical.Response) ([]byte, error) {
	return func(resp *canonical.Response) ([]byte, error) {
		embeddings := make([]map[string]any, 0, len(resp.Embedding.Vectors))
		for _, v := range resp.Embedding.Vectors {
			embeddings = append(embeddings, map[string]any{"values": floatValues(v)})
		}
		out := map[string]any{"embeddings": embeddings}
		if meta := geminiUsageMetadata(resp, detailsField); meta != nil {
			out["usageMetadata"] = meta
		}
		return marshal(out)
	}
}

func floatValues(v canonical.EmbeddingVector) []float32 {
	if v.Float == nil {
		return []float32{}
	}
	return v.Float
}
