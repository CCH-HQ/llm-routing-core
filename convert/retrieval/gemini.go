// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"encoding/json"
	"fmt"
	"strings"

	googlegeneratecontent "github.com/CCH-HQ/llm-routing-core/convert/google_generate_content"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/tidwall/gjson"
)

var geminiTaskTypes = map[InputType]string{
	InputQuery:             "RETRIEVAL_QUERY",
	InputDocument:          "RETRIEVAL_DOCUMENT",
	InputSimilarity:        "SEMANTIC_SIMILARITY",
	InputClassification:    "CLASSIFICATION",
	InputClustering:        "CLUSTERING",
	InputCodeQuery:         "CODE_RETRIEVAL_QUERY",
	InputQuestionAnswering: "QUESTION_ANSWERING",
	InputFactVerification:  "FACT_VERIFICATION",
}

var geminiTaskPrefixes = map[InputType]string{
	InputQuery:             "task: search result | query: ",
	InputSimilarity:        "task: sentence similarity | query: ",
	InputClassification:    "task: classification | query: ",
	InputClustering:        "task: clustering | query: ",
	InputCodeQuery:         "task: code retrieval | query: ",
	InputQuestionAnswering: "task: question answering | query: ",
	InputFactVerification:  "task: fact checking | query: ",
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
		id:              "google_embedding",
		operation:       OperationEmbeddingCreate,
		maxInputs:       1,
		inputTypes:      true,
		perInputTypes:   true,
		decodeEmbedding: decodeGeminiSingle,
		encodeEmbedding: encodeGeminiSingle,
		decodeResponse:  decodeGeminiSingleResponse,
		encodeResponse:  geminiSingleResponseEncoder(geminiAPITokenDetails),
	}

	googleBatchEmbedding = &codec{
		id:              "google_batch_embedding",
		operation:       OperationEmbeddingCreate,
		maxInputs:       100,
		inputTypes:      true,
		perInputTypes:   true,
		decodeEmbedding: decodeGeminiBatch,
		encodeEmbedding: encodeGeminiBatch,
		decodeResponse:  decodeGeminiResponse,
		encodeResponse:  geminiBatchResponseEncoder(geminiAPITokenDetails),
	}

	vertexEmbedding = &codec{
		id:              "google_embedding",
		operation:       OperationEmbeddingCreate,
		maxInputs:       1,
		inputTypes:      true,
		perInputTypes:   true,
		decodeEmbedding: decodeGeminiSingle,
		encodeEmbedding: encodeVertexGeminiSingle,
		decodeResponse:  decodeGeminiSingleResponse,
		encodeResponse:  geminiSingleResponseEncoder(vertexTokenDetails),
	}
)

var geminiSingleKnown = keySet("model", "content", "taskType", "title", "outputDimensionality", "autoTruncate", "embedContentConfig")

func decodeGeminiSingle(body []byte, emb *EmbeddingRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	input, err := geminiContentInput(root.Get("content"))
	if err != nil {
		return err
	}
	emb.Inputs = []EmbeddingInput{input}
	if err := applyGeminiConfig(emb, root); err != nil {
		return err
	}
	audit.markPresent(body, "embedding.input", "content")
	audit.recordUnknownFields(body, geminiSingleKnown)
	return nil
}

func decodeGeminiBatch(body []byte, emb *EmbeddingRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	requests := gjson.GetBytes(body, "requests").Array()
	if len(requests) == 0 {
		return fmt.Errorf("requests must be a non-empty array")
	}

	first := &EmbeddingRequest{}
	if err := applyGeminiConfig(first, requests[0]); err != nil {
		return fmt.Errorf("requests[0]: %w", err)
	}
	emb.InputType, emb.Title, emb.Dimensions, emb.Truncate = first.InputType, first.Title, first.Dimensions, first.Truncate
	for i, item := range requests {
		input, err := geminiContentInput(item.Get("content"))
		if err != nil {
			return fmt.Errorf("requests[%d]: %w", i, err)
		}
		if i > 0 {
			config := &EmbeddingRequest{}
			if err := applyGeminiConfig(config, item); err != nil {
				return fmt.Errorf("requests[%d]: %w", i, err)
			}
			if config.InputType != first.InputType {
				input.InputType = config.InputType
			}
			if !sameGeminiConfig(first, config) {
				audit.DecodeLossy = append(audit.DecodeLossy, AuditEntry{Kind: AuditLossy, WirePath: fmt.Sprintf("$.requests[%d].embedContentConfig", i),
					Reason: "batch requests carry different titles, dimensions or truncation; the first request's settings apply to every input"})
			}
		}
		emb.Inputs = append(emb.Inputs, input)
	}
	audit.markPresent(body, "embedding.input", "requests")
	audit.recordUnknownFields(body, keySet("requests"))
	return nil
}

func sameGeminiConfig(a, b *EmbeddingRequest) bool {
	sameDims := (a.Dimensions == nil) == (b.Dimensions == nil) && (a.Dimensions == nil || *a.Dimensions == *b.Dimensions)
	return a.Title == b.Title && a.Truncate == b.Truncate && sameDims
}

func applyGeminiConfig(emb *EmbeddingRequest, root gjson.Result) error {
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
		emb.Truncate = TruncateEnd
		if !truncate.Bool() {
			emb.Truncate = TruncateNone
		}
	}
	for _, key := range []string{"documentOcr", "audioTrackExtraction"} {
		if value := config.Get(key); value.Exists() {
			if emb.Extras == nil {
				emb.Extras = Extras{}
			}
			emb.Extras[key] = []byte(value.Raw)
		}
	}
	return nil
}

func geminiContentInput(content gjson.Result) (EmbeddingInput, error) {
	return geminiContentParts(content.Get("parts"))
}

func geminiContentParts(parts gjson.Result) (EmbeddingInput, error) {
	if !parts.IsArray() || len(parts.Array()) == 0 {
		return EmbeddingInput{}, fmt.Errorf("content.parts must be a non-empty array")
	}
	var input EmbeddingInput
	for i, part := range parts.Array() {
		switch {
		case part.Get("text").Type == gjson.String:
			input.Parts = append(input.Parts, TextPart(part.Get("text").Str))
		case part.Get("inlineData").IsObject():
			mime, data := part.Get("inlineData.mimeType").Str, structure.StdBase64(part.Get("inlineData.data").Str)
			input.Parts = append(input.Parts, geminiMediaPart(mime, data, ""))
		case part.Get("fileData").IsObject():
			mime, uri := part.Get("fileData.mimeType").Str, part.Get("fileData.fileUri").Str
			input.Parts = append(input.Parts, geminiMediaPart(mime, "", uri))
		case part.Get("functionResponse").IsObject():
			input.Parts = append(input.Parts, Part{Type: PartFunctionResponse, FunctionResponse: json.RawMessage(part.Get("functionResponse").Raw)})
		default:
			return EmbeddingInput{}, fmt.Errorf("content.parts[%d] has no text, inlineData, fileData or functionResponse", i)
		}
		media, err := googlegeneratecontent.EmbeddingMedia(part)
		if err != nil {
			return EmbeddingInput{}, err
		}
		input.Parts[i].GoogleMedia = media
	}
	return input, nil
}

func geminiMediaPart(mime, data, uri string) Part {
	if strings.HasPrefix(mime, "image/") {
		return Part{Type: PartImage, Data: data, URL: uri, MediaType: mime}
	}
	return Part{Type: PartDocument, Data: data, URL: uri, MediaType: mime}
}

func encodeGeminiSingle(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
	if len(emb.Inputs) != 1 {
		return nil, fmt.Errorf("embedContent takes one input; got %d", len(emb.Inputs))
	}
	out, err := geminiEmbedRequest(emb, emb.Inputs[0], emb.EffectiveInputType(0), false, audit)
	if err != nil {
		return nil, err
	}
	return marshal(out)
}

func encodeVertexGeminiSingle(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
	if len(emb.Inputs) != 1 {
		return nil, fmt.Errorf("embedContent takes one input; got %d", len(emb.Inputs))
	}
	out, err := geminiEmbedRequest(emb, emb.Inputs[0], emb.EffectiveInputType(0), true, audit)
	if err != nil {
		return nil, err
	}
	return marshal(out)
}

func encodeGeminiBatch(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
	requests := make([]map[string]any, 0, len(emb.Inputs))
	for i, input := range emb.Inputs {
		item, err := geminiEmbedRequest(emb, input, emb.EffectiveInputType(i), false, audit)
		if err != nil {
			return nil, err
		}
		requests = append(requests, item)
	}
	return marshal(map[string]any{"requests": requests})
}

func geminiEmbedRequest(emb *EmbeddingRequest, input EmbeddingInput, inputType InputType, vertex bool, audit Auditor) (map[string]any, error) {
	if len(input.TokenIDs) > 0 {
		return nil, unprocessable("Gemini embeddings do not accept token id input")
	}
	parts := make([]map[string]any, 0, len(input.Parts))
	prefixed := false
	prefix := ""
	embeddingTwo := geminiEmbeddingTwo(emb.Model)
	if embeddingTwo && inputType != "" && input.TextOnly() {
		prefix = geminiTaskPrefix(inputType, emb.Title)
	}
	for _, part := range input.Parts {
		switch part.Type {
		case PartText:
			text := part.Text
			if prefix != "" && !prefixed {
				text = prefix + text
				prefixed = true
			}
			parts = append(parts, map[string]any{"text": text})
		case PartImage, PartDocument:
			parts = append(parts, geminiBlob(part.MediaType, part.Data, part.URL))
		case PartFunctionResponse:
			parts = append(parts, map[string]any{"functionResponse": part.FunctionResponse})
		default:
			return nil, unsupportedContent("Gemini embeddings", part.Type)
		}
		if len(part.GoogleMedia) > 0 {
			googlegeneratecontent.ApplyEmbeddingMedia(parts[len(parts)-1], part.GoogleMedia)
		}
	}
	config := map[string]any{}
	if inputType != "" {
		if prefix != "" {
			audit.AuditTransformed("$.task_type", "gemini-embedding-2 does not accept taskType; the task is written as a text prefix")
		} else if embeddingTwo {
			audit.AuditLossy("$.task_type", "gemini-embedding-2 does not accept taskType and takes the task as a text prefix only for text-only input")
		} else if task, ok := geminiTaskTypes[inputType]; ok {
			config["taskType"] = task
		} else if inputType == InputCodeDocument {
			config["taskType"] = geminiTaskTypes[InputDocument]
			audit.AuditTransformed("$.task_type", "Gemini has no code document task; RETRIEVAL_DOCUMENT is used")
		} else {
			audit.AuditLossy("$.task_type", "Gemini has no task type for "+string(inputType))
		}
	}
	switch {
	case emb.Title == "" || prefix != "":
	case embeddingTwo:

		audit.AuditLossy("$.title", "gemini-embedding-2 takes the title only in the document prefix of a text-only input")
	default:
		config["title"] = emb.Title
	}
	if emb.Dimensions != nil {
		config["outputDimensionality"] = *emb.Dimensions
	}
	switch emb.Truncate {
	case "":
	case TruncateNone:
		config["autoTruncate"] = false
	case TruncateStart:
		config["autoTruncate"] = true
		audit.AuditTransformed("$.truncate", "Gemini truncates the end of long inputs; start truncation becomes end truncation")
	default:
		config["autoTruncate"] = true
	}
	if emb.User != "" {
		audit.AuditLossy("$.user", "Gemini has no end-user field")
	}
	if emb.MaxTokens != nil {
		audit.AuditLossy("$.max_tokens", "Gemini has no per-input token limit field")
	}
	if err := encodeExtras(emb.Extras, config, "google_gemini", keySet("documentOcr", "audioTrackExtraction"), audit); err != nil {
		return nil, err
	}
	contentObj := map[string]any{"parts": parts}
	if vertex {
		contentObj["role"] = "user"
	}
	out := map[string]any{"content": contentObj}
	if !vertex {
		out["model"] = "models/" + emb.Model
	}
	if len(config) > 0 {
		out["embedContentConfig"] = config
	}
	return out, nil
}

func geminiTaskPrefix(inputType InputType, title string) string {
	if inputType == InputDocument || inputType == InputCodeDocument {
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

func decodeGeminiSingleResponse(body []byte, full bool) (*Response, error) {
	resp, err := decodeGeminiResponse(body, full)
	if err != nil {
		return nil, err
	}
	if full && len(resp.Embedding.Vectors) != 1 {
		return nil, fmt.Errorf("embedContent returns exactly one embedding; the response has %d", len(resp.Embedding.Vectors))
	}
	return resp, nil
}

func decodeGeminiResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	resp := &Response{}
	if !full {
		return resp, nil
	}
	root := gjson.ParseBytes(body)
	result := &EmbeddingResult{}
	if single := root.Get("embedding"); single.Exists() {
		values, err := floatArray(single.Get("values"))
		if err != nil {
			return nil, fmt.Errorf("embedding.values: %w", err)
		}
		result.Vectors = append(result.Vectors, EmbeddingVector{Index: 0, Float: values})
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
			result.Vectors = append(result.Vectors, EmbeddingVector{Index: i, Float: values})
		}
	}
	resp.Embedding = result
	return resp, nil
}

func geminiUsageMetadata(resp *Response, detailsField string) map[string]any {
	u := resp.Usage
	if u.InputTokens == 0 {
		return nil
	}
	meta := map[string]any{"promptTokenCount": u.InputTokens}
	media := u.ImageInputTokens + u.AudioInputTokens + u.VideoInputTokens + u.DocumentInputTokens
	var details []map[string]any
	if text := u.InputTokens - media; text > 0 && media > 0 {
		details = append(details, map[string]any{"modality": "TEXT", "tokenCount": text})
	}
	for _, d := range []struct {
		modality string
		tokens   int64
	}{{"IMAGE", u.ImageInputTokens}, {"AUDIO", u.AudioInputTokens}, {"VIDEO", u.VideoInputTokens}, {"DOCUMENT", u.DocumentInputTokens}} {
		if d.tokens > 0 {
			details = append(details, map[string]any{"modality": d.modality, "tokenCount": d.tokens})
		}
	}
	if len(details) > 0 {
		meta[detailsField] = details
	}
	return meta
}

func geminiSingleResponseEncoder(detailsField string) func(*Response) ([]byte, error) {
	return func(resp *Response) ([]byte, error) {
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

func geminiBatchResponseEncoder(detailsField string) func(*Response) ([]byte, error) {
	return func(resp *Response) ([]byte, error) {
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
