// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

type oaiDialect struct {
	format string

	known  map[string]bool
	extras []string

	dimensionsKey   string
	allowDimensions func(model string) bool

	encodingFormat bool

	valueTypeKey string

	inputTypeKey    string
	inputTypeValues map[InputType]string

	truncationKey string

	tokenInputs bool

	objectInputs bool

	nonEmptyTexts bool

	arrayInputOnly bool

	usageTokensKey string

	responseID, created bool

	completionTokens bool
}

var (
	openAIDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input", "encoding_format", "dimensions", "user"),
		dimensionsKey:  "dimensions",
		encodingFormat: true,
		tokenInputs:    true,
		usageTokensKey: "prompt_tokens",
	}

	mistralDialect = &oaiDialect{
		format:           "mistral",
		known:            keySet("model", "input", "encoding_format", "output_dimension", "output_dtype", "metadata"),
		extras:           []string{"metadata"},
		dimensionsKey:    "output_dimension",
		encodingFormat:   true,
		valueTypeKey:     "output_dtype",
		usageTokensKey:   "prompt_tokens",
		responseID:       true,
		completionTokens: true,
	}
	voyageDialect = &oaiDialect{
		format:         "voyage",
		known:          keySet("model", "input", "input_type", "truncation", "output_dimension", "output_dtype", "encoding_format"),
		dimensionsKey:  "output_dimension",
		encodingFormat: true,
		valueTypeKey:   "output_dtype",
		inputTypeKey:   "input_type",
		inputTypeValues: map[InputType]string{
			InputQuery:    "query",
			InputDocument: "document",
		},
		truncationKey:  "truncation",
		usageTokensKey: "total_tokens",
	}

	jinaDialect = &oaiDialect{
		format: "jina",
		known: keySet("model", "input", "task", "input_type", "dimensions", "late_chunking", "embedding_type", "normalized", "truncate",
			"return_multivector", "return_tokenized_input"),
		extras:        []string{"late_chunking", "normalized", "return_multivector", "return_tokenized_input"},
		dimensionsKey: "dimensions",
		valueTypeKey:  "embedding_type",
		inputTypeKey:  "task",
		inputTypeValues: map[InputType]string{
			InputQuery:          "retrieval.query",
			InputDocument:       "retrieval.passage",
			InputSimilarity:     "text-matching",
			InputClassification: "classification",
			InputClustering:     "separation",
			InputCodeQuery:      "code.query",
			InputCodeDocument:   "code.passage",
		},
		truncationKey:  "truncate",
		objectInputs:   true,
		usageTokensKey: "prompt_tokens",
	}

	arkDialect = &oaiDialect{
		format:         "ark",
		known:          keySet("model", "input", "encoding_format", "dimensions", "user"),
		dimensionsKey:  "dimensions",
		encodingFormat: true,
		nonEmptyTexts:  true,
		usageTokensKey: "prompt_tokens",
		responseID:     true,
		created:        true,
	}

	dashScopeCompatibleDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input", "encoding_format", "dimensions"),
		dimensionsKey:  "dimensions",
		encodingFormat: false,
		tokenInputs:    true,
		usageTokensKey: "prompt_tokens",
	}
	hunyuanCompatibleDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input"),
		encodingFormat: false,
		usageTokensKey: "prompt_tokens",
	}
	tokenHubEmbeddingDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input", "encoding_format"),
		encodingFormat: false,
		usageTokensKey: "prompt_tokens",
	}
	azureInferenceDialect = &oaiDialect{
		format:         "azure_inference",
		known:          keySet("model", "input", "dimensions", "encoding_format", "input_type"),
		dimensionsKey:  "dimensions",
		encodingFormat: true,
		valueTypeKey:   "encoding_format",
		inputTypeKey:   "input_type",
		inputTypeValues: map[InputType]string{
			InputQuery:    "query",
			InputDocument: "document",
		},
		arrayInputOnly: true,
		usageTokensKey: "prompt_tokens",
		responseID:     true,
	}
	groqDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input", "encoding_format", "user"),
		encodingFormat: true,
		usageTokensKey: "prompt_tokens",
	}
	togetherDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input"),
		usageTokensKey: "prompt_tokens",
	}
	fireworksDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input", "dimensions", "prompt_template", "return_logits", "normalize"),
		extras:         []string{"prompt_template", "return_logits", "normalize"},
		dimensionsKey:  "dimensions",
		nonEmptyTexts:  true,
		usageTokensKey: "prompt_tokens",
	}
	nvidiaNIMDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input", "input_type", "encoding_format", "truncate", "dimensions", "user"),
		extras:         []string{"truncate"},
		dimensionsKey:  "dimensions",
		encodingFormat: true,
		inputTypeKey:   "input_type",
		inputTypeValues: map[InputType]string{
			InputQuery:    "query",
			InputDocument: "passage",
		},
		usageTokensKey: "prompt_tokens",
	}
	openrouterDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input", "dimensions", "encoding_format", "input_type", "provider", "session_id", "trace", "user"),
		extras:         []string{"provider", "session_id", "trace"},
		dimensionsKey:  "dimensions",
		encodingFormat: true,
		inputTypeKey:   "input_type",
		inputTypeValues: map[InputType]string{
			InputQuery:    "search_query",
			InputDocument: "search_document",
		},
		usageTokensKey: "prompt_tokens",
	}
	deepinfraDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input", "dimensions", "encoding_format", "input_type", "service_tier", "user"),
		extras:         []string{"service_tier"},
		dimensionsKey:  "dimensions",
		encodingFormat: true,
		inputTypeKey:   "input_type",
		inputTypeValues: map[InputType]string{
			InputQuery:    "query",
			InputDocument: "passage",
		},
		usageTokensKey: "prompt_tokens",
	}
	compatTextEmbeddingDialect = &oaiDialect{
		format:         "openai_compatible",
		known:          keySet("model", "input", "dimensions", "encoding_format", "user"),
		dimensionsKey:  "dimensions",
		encodingFormat: true,
		usageTokensKey: "prompt_tokens",
	}
)

var (
	groqEmbedding                = oaiCodec("groq_embedding", groqDialect, 2048, nil)
	togetherEmbedding            = oaiCodec("together_embedding", togetherDialect, 0, nil)
	fireworksEmbedding           = oaiCodec("fireworks_embedding", fireworksDialect, 2048, nil)
	nvidiaNIMEmbedding           = oaiCodec("nvidia_nim_embedding", nvidiaNIMDialect, 0, nil)
	openrouterEmbedding          = oaiCodec("openrouter_embedding", openrouterDialect, 0, nil)
	deepinfraEmbedding           = oaiCodec("deepinfra_embedding", deepinfraDialect, 1024, nil)
	compatTextEmbedding          = oaiCodec("openai_embedding", compatTextEmbeddingDialect, 0, nil)
	openAIEmbedding              = oaiCodec("openai_embedding", openAIDialect, 2048, nil)
	azureInferenceEmbedding      = oaiCodec("azure_inference_embedding", azureInferenceDialect, 2048, allValueTypes)
	mistralEmbedding             = oaiCodec("mistral_embedding", mistralDialect, 0, allValueTypes)
	voyageEmbedding              = oaiCodec("voyage_embedding", voyageDialect, 1000, allValueTypes)
	jinaEmbedding                = oaiCodec("jina_embedding", jinaDialect, 2048, []ValueType{ValueFloat, ValueBinary, ValueUbinary})
	arkEmbedding                 = oaiCodec("ark_embedding", arkDialect, 0, nil)
	dashScopeCompatibleEmbedding = oaiCodec("openai_embedding", dashScopeCompatibleDialect, 10, nil)
	hunyuanCompatibleEmbedding   = oaiCodec("openai_embedding", hunyuanCompatibleDialect, 0, nil)
	tokenHubEmbedding            = oaiCodec("openai_embedding", tokenHubEmbeddingDialect, 128, nil)
)

var allValueTypes = []ValueType{ValueFloat, ValueInt8, ValueUint8, ValueBinary, ValueUbinary}

func oaiCodec(id string, d *oaiDialect, maxInputs int, valueTypes []ValueType) *codec {
	return &codec{
		id:              id,
		operation:       OperationEmbeddingCreate,
		maxInputs:       maxInputs,
		valueTypes:      valueTypes,
		multiValueTypes: d.format == "jina",
		multiVectors:    d.format == "jina",
		sparseVectors:   d.format == "jina",
		inputTypes:      d.inputTypeKey != "",
		decodeEmbedding: d.decodeRequest,
		encodeEmbedding: d.encodeRequest,
		decodeResponse:  d.decodeResponse,
		encodeResponse:  d.encodeResponse,
	}
}

func (d *oaiDialect) decodeRequest(body []byte, emb *EmbeddingRequest, audit *DecodeAudit) error {
	if !gjson.ValidBytes(body) {
		return fmt.Errorf("request body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	inputs, err := d.decodeInputs(root.Get("input"))
	if err != nil {
		return err
	}
	emb.Inputs, emb.User = inputs, root.Get("user").Str
	if dims := root.Get(d.dimensionsKey); dims.Exists() && dims.Type == gjson.Number {
		n := int(dims.Int())
		emb.Dimensions = &n
	}
	if d.encodingFormat {
		switch root.Get("encoding_format").Str {
		case "base64":
			emb.WireEncoding = WireBase64
		case "float":
			emb.WireEncoding = WireFloat
		}
	}
	if d.valueTypeKey != "" {
		if err := d.decodeValueTypes(root.Get(d.valueTypeKey), emb); err != nil {
			return err
		}
	}
	switch {
	case d.format == "jina":
		inputType, rawTask, err := decodeJinaInputType(root)
		if err != nil {
			return err
		}
		emb.InputType = inputType
		if rawTask != nil {
			emb.Extras = Extras{"task": rawTask}
		}
	case d.inputTypeKey != "":
		if value := root.Get(d.inputTypeKey); value.Type == gjson.String && (d.format != "azure_inference" || value.Str != "text") {
			emb.InputType = d.inputTypeOf(value.Str)
			if emb.InputType == "" {
				return fmt.Errorf("%s %q is not a supported value", d.inputTypeKey, value.Str)
			}
		}
	}
	if d.truncationKey != "" {
		if value := root.Get(d.truncationKey); value.IsBool() {
			emb.Truncate = TruncateEnd
			if !value.Bool() {
				emb.Truncate = TruncateNone
			}
		}
	}
	for _, key := range d.extras {
		if value := root.Get(key); value.Exists() && value.Type != gjson.Null {
			if emb.Extras == nil {
				emb.Extras = Extras{}
			}
			emb.Extras[key] = []byte(value.Raw)
		}
	}
	audit.markPresent(body, "embedding.input", "input")
	audit.markPresent(body, "embedding.dimensions", d.dimensionsKey)
	audit.markPresent(body, "embedding.encoding_format", "encoding_format")
	audit.markPresent(body, "user", "user")
	audit.recordUnknownFields(body, d.known)
	return nil
}

func (d *oaiDialect) inputTypeOf(wire string) InputType {
	for t, v := range d.inputTypeValues {
		if v == wire {
			return t
		}
	}
	return ""
}

func (d *oaiDialect) decodeValueTypes(value gjson.Result, emb *EmbeddingRequest) error {
	if !value.Exists() || value.Type == gjson.Null {
		return nil
	}
	var names []string
	if value.IsArray() {
		for _, item := range value.Array() {
			names = append(names, item.Str)
		}
	} else {
		names = []string{value.Str}
	}
	for _, name := range names {
		if name == "base64" && (d.format == "jina" || d.valueTypeKey == "encoding_format") {
			emb.WireEncoding = WireBase64
			continue
		}
		if name == "float" && d.valueTypeKey == "encoding_format" {
			emb.WireEncoding = WireFloat
			continue
		}
		t := ValueType(name)
		if !slices.Contains(allValueTypes, t) {
			return fmt.Errorf("%s %q is not a supported value", d.valueTypeKey, name)
		}
		emb.ValueTypes = append(emb.ValueTypes, t)
	}
	return nil
}

func (d *oaiDialect) decodeInputs(input gjson.Result) ([]EmbeddingInput, error) {
	switch {
	case !input.Exists():
		return nil, fmt.Errorf("input is required")
	case input.Type == gjson.String:
		return TextEmbeddingInputs(input.Str), nil
	case input.IsObject() && d == mistralDialect:
		part, err := DecodeMistralPart(input)
		if err != nil {
			return nil, err
		}
		return []EmbeddingInput{{Parts: []Part{part}}}, nil
	case input.IsObject() && d.objectInputs:

		part, err := jinaInputPart(input)
		if err != nil {
			return nil, fmt.Errorf("input: %w", err)
		}
		return []EmbeddingInput{{Parts: []Part{part}}}, nil
	case !input.IsArray():
		return nil, fmt.Errorf("input must be a string or an array")
	}
	items := input.Array()
	if len(items) == 0 {
		return nil, fmt.Errorf("input must not be empty")
	}
	if items[0].Type == gjson.Number {
		if !d.tokenInputs {
			return nil, fmt.Errorf("token id input is not supported by %s", d.format)
		}
		ids, err := tokenIDs(input)
		if err != nil {
			return nil, err
		}
		return []EmbeddingInput{{TokenIDs: ids}}, nil
	}
	out := make([]EmbeddingInput, 0, len(items))
	for i, item := range items {
		switch {
		case item.Type == gjson.String:
			out = append(out, EmbeddingInput{Parts: []Part{TextPart(item.Str)}})
		case item.IsObject() && d == mistralDialect:
			part, err := DecodeMistralPart(item)
			if err != nil {
				return nil, fmt.Errorf("input[%d]: %w", i, err)
			}
			out = append(out, EmbeddingInput{Parts: []Part{part}})
		case item.IsArray() && d.tokenInputs:
			ids, err := tokenIDs(item)
			if err != nil {
				return nil, fmt.Errorf("input[%d]: %w", i, err)
			}
			out = append(out, EmbeddingInput{TokenIDs: ids})
		case item.IsObject() && d.objectInputs:
			in, err := jinaInput(item)
			if err != nil {
				return nil, fmt.Errorf("input[%d]: %w", i, err)
			}
			out = append(out, in)
		default:
			return nil, fmt.Errorf("input[%d] has an unsupported shape", i)
		}
	}
	return out, nil
}

func tokenIDs(arr gjson.Result) ([]int64, error) {
	items := arr.Array()
	out := make([]int64, len(items))
	for i, item := range items {
		if item.Type != gjson.Number {
			return nil, fmt.Errorf("token id %d is not an integer", i)
		}
		out[i] = item.Int()
	}
	return out, nil
}

func jinaInputPart(item gjson.Result) (Part, error) {
	switch {
	case item.Get("text").Type == gjson.String:
		return TextPart(item.Get("text").Str), nil
	case item.Get("image").Type == gjson.String:
		return jinaMediaPart(item.Get("image").Str, "image"), nil
	case item.Get("pdf").Type == gjson.String:
		return jinaMediaPart(item.Get("pdf").Str, "application/pdf"), nil
	case item.Get("audio").Type == gjson.String:
		return jinaMediaPart(item.Get("audio").Str, "audio/*"), nil
	case item.Get("video").Type == gjson.String:
		return jinaMediaPart(item.Get("video").Str, "video/*"), nil
	}
	return Part{}, fmt.Errorf("object input needs one of text, image, pdf, audio, video")
}

func jinaMediaPart(ref, kind string) Part {
	isURL := len(ref) > 8 && (ref[:7] == "http://" || ref[:8] == "https://")
	_, _, isDataURI := splitDataURI(ref)
	if kind == "image" {
		if isURL || isDataURI {
			return imagePart(ref)
		}
		return Part{Type: PartImage, Data: ref, MediaType: "image/png"}
	}
	if isURL || isDataURI {
		return mediaPart(ref, kind)
	}
	return Part{Type: PartDocument, Data: ref, MediaType: kind}
}

func (d *oaiDialect) encodeRequest(emb *EmbeddingRequest, audit Auditor) ([]byte, error) {
	out := map[string]any{"model": emb.Model}
	input, err := d.encodeInputs(emb.Model, emb.Inputs)
	if err != nil {
		return nil, err
	}
	out["input"] = input
	if emb.Dimensions != nil {
		if d.dimensionsKey != "" && (d.allowDimensions == nil || d.allowDimensions(emb.Model)) {
			out[d.dimensionsKey] = *emb.Dimensions
		} else {
			audit.AuditLossy("$.dimensions", d.format+" has no dimensions parameter")
		}
	}
	if emb.User != "" {
		if d.known["user"] {
			out["user"] = emb.User
		} else {
			audit.AuditLossy("$.user", d.format+" has no end-user field")
		}
	}

	types := emb.RequestedValueTypes()

	if d.encodingFormat && emb.WireEncoding != "" && len(types) == 1 && types[0] == ValueFloat &&
		(d.format != "voyage" || emb.WireEncoding == WireBase64) {
		out["encoding_format"] = string(emb.WireEncoding)
	}
	if d.valueTypeKey != "" {
		if d.format == "jina" {
			names := make([]string, len(types))
			for i, t := range types {
				names[i] = string(t)
			}
			if len(names) == 1 {
				out[d.valueTypeKey] = names[0]
			} else {
				out[d.valueTypeKey] = names
			}
		} else if types[0] != ValueFloat {
			out[d.valueTypeKey] = string(types[0])
		}
	}
	if emb.InputType != "" {
		if d.format == "jina" {
			encodeJinaInputType(emb, out, audit)
		} else {
			d.encodeInputType(emb, out, audit)
		}
	}
	switch {
	case emb.Truncate == "":
	case d.truncationKey == "":
		audit.AuditLossy("$.truncate", d.format+" has no truncation field")
	case emb.Truncate == TruncateStart:
		out[d.truncationKey] = true
		audit.AuditTransformed("$.truncate", d.format+" truncates the end of long inputs; start truncation becomes end truncation")
	default:
		out[d.truncationKey] = emb.Truncate != TruncateNone
	}
	if emb.Title != "" {
		audit.AuditLossy("$.title", d.format+" has no document title field")
	}
	if emb.MaxTokens != nil {
		audit.AuditLossy("$.max_tokens", d.format+" has no per-input token limit field")
	}
	if err := encodeExtras(emb.Extras, out, d.format, d.known, audit); err != nil {
		return nil, err
	}
	return marshal(out)
}

func encodeExtras(extras Extras, out map[string]any, format string, known map[string]bool, audit Auditor) error {
	keys := make([]string, 0, len(extras))
	for key := range extras {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		if known[key] {
			out[key] = extras[key]
			continue
		}
		if changesVectorKind(key, extras[key]) {
			return unprocessable(format + " has no " + key + " field; without it the upstream returns vectors of another kind than the request asks for")
		}
		audit.AuditLossy("$."+key, format+" has no "+key+" field")
	}
	return nil
}

func changesVectorKind(key string, raw []byte) bool {
	value := gjson.ParseBytes(raw)
	switch key {
	case "return_multivector", "late_chunking":
		return value.Type == gjson.True
	case "output_type":
		return strings.Contains(value.Str, "sparse")
	case "sparse_embedding", "multi_embedding":
		return value.Get("type").Str == "enabled"
	}
	return false
}

func (d *oaiDialect) encodeInputType(emb *EmbeddingRequest, out map[string]any, audit Auditor) {
	t := emb.InputType
	if d.inputTypeKey == "" {
		audit.AuditLossy("$.input_type", d.format+" has no input type field")
		return
	}
	if value, ok := d.inputTypeValues[t]; ok {
		out[d.inputTypeKey] = value
		return
	}
	audit.AuditLossy("$."+d.inputTypeKey, d.format+" has no input type for "+string(t))
}

func (d *oaiDialect) encodeInputs(model string, inputs []EmbeddingInput) (any, error) {
	if len(inputs) == 1 && len(inputs[0].TokenIDs) > 0 {
		if !d.tokenInputs {
			return nil, unprocessable(d.format + " does not accept token id input")
		}
		return inputs[0].TokenIDs, nil
	}
	out := make([]any, 0, len(inputs))
	for i, in := range inputs {
		if len(in.TokenIDs) > 0 {
			if !d.tokenInputs {
				return nil, unprocessable(d.format + " does not accept token id input")
			}
			out = append(out, in.TokenIDs)
			continue
		}
		if d == mistralDialect && !in.TextOnly() {
			if len(in.Parts) != 1 {
				return nil, unprocessable("Mistral embeds each media input independently")
			}
			item, err := EncodeMistralPart(in.Parts[0])
			if err != nil {
				return nil, err
			}
			out = append(out, item)
			continue
		}
		if d.objectInputs && !in.TextOnly() {
			item, err := jinaEncodedInput(model, i, in, len(inputs) == 1)
			if err != nil {
				return nil, err
			}
			out = append(out, item)
			continue
		}
		text, err := requireText(in.Parts, d.format+" embeddings")
		if err != nil {
			return nil, err
		}
		if text == "" && d.nonEmptyTexts {

			return nil, unprocessable(fmt.Sprintf("%s does not accept an empty string as input; input %d is empty", d.format, i))
		}
		out = append(out, text)
	}
	if len(out) == 1 && !d.arrayInputOnly {
		if d == mistralDialect {
			return out[0], nil
		}
		switch single := out[0].(type) {
		case string:
			return single, nil
		case map[string]string:
			return single, nil
		}
	}
	return out, nil
}

func jinaObjectInput(part Part) (map[string]string, error) {
	switch part.Type {
	case PartText:
		return map[string]string{"text": part.Text}, nil
	case PartImage:
		return map[string]string{"image": imageRef(part)}, nil
	case PartDocument:
		if kind := mediaKind(part); kind != "document" {
			return map[string]string{kind: documentRef(part)}, nil
		}
		return nil, unprocessable("jina accepts text, image, pdf, audio and video input; the request has a " + part.MediaType + " part")
	}
	return nil, unsupportedContent("jina", part.Type)
}

func (d *oaiDialect) decodeResponse(body []byte, full bool) (*Response, error) {
	if !gjson.ValidBytes(body) {
		return nil, fmt.Errorf("response body is not valid JSON")
	}
	root := gjson.ParseBytes(body)
	resp := &Response{ID: root.Get("id").Str, ProviderResponseID: root.Get("id").Str, Model: root.Get("model").Str}
	if d == mistralDialect {
		resp.ServiceTier = root.Get("usage.service_tier").Str
	}
	if created := root.Get("created"); created.Type == gjson.Number {
		resp.Timestamp = created.Raw
	}
	if !full {
		return resp, nil
	}
	data := root.Get("data")
	result := &EmbeddingResult{Vectors: make([]EmbeddingVector, 0, len(data.Array()))}
	for i, item := range data.Array() {
		vector, err := oaiVector(item, i, d.format == "jina")
		if err != nil {
			return nil, fmt.Errorf("data[%d]: %w", i, err)
		}
		result.Vectors = append(result.Vectors, vector)
	}
	resp.Embedding = result
	return resp, nil
}

func oaiVector(item gjson.Result, position int, sparse bool) (EmbeddingVector, error) {

	vector := EmbeddingVector{Index: position}
	if index := item.Get("index"); index.Type == gjson.Number {
		vector.Index = int(index.Int())
	}
	if multi := item.Get("embeddings"); multi.IsArray() {
		for _, row := range multi.Array() {
			values, err := floatArray(row)
			if err != nil {
				return vector, err
			}
			vector.Multi = append(vector.Multi, values)
		}

		for _, token := range item.Get("tokenized_input").Array() {
			vector.TokenizedInput = append(vector.TokenizedInput, token.Str)
		}
		return vector, nil
	}
	embedding := item.Get("embedding")
	if sparse && !embedding.Exists() && item.IsObject() && tokenWeights(item) {
		var err error
		vector.Index = position
		vector.Sparse, err = jinaSparseVector(item)
		return vector, err
	}
	if embedding.IsObject() {
		var err error
		if sparse && tokenWeights(embedding) {
			vector.Sparse, err = jinaSparseVector(embedding)
			return vector, err
		}
		embedding.ForEach(func(key, value gjson.Result) bool {
			err = setTypedVector(&vector, ValueType(key.Str), value)
			return err == nil
		})
		return vector, err
	}
	values, err := decodeVector(embedding)
	if err != nil {
		return vector, err
	}
	vector.Float = values
	return vector, nil
}

func tokenWeights(obj gjson.Result) bool {
	weights := true
	obj.ForEach(func(_, value gjson.Result) bool {
		weights = value.Type == gjson.Number
		return weights
	})
	return weights
}

func setTypedVector(v *EmbeddingVector, t ValueType, value gjson.Result) error {
	var err error
	switch t {
	case ValueInt8:
		v.Int8, err = int8Array(value)
	case ValueUint8:
		v.Uint8, err = uint8Array(value)
	case ValueBinary:
		v.Binary, err = int8Array(value)
	case ValueUbinary:
		v.Ubinary, err = uint8Array(value)
	case ValueFloat, "base64":
		v.Float, err = decodeVector(value)
	default:
		return fmt.Errorf("unknown vector value type %q", t)
	}
	return err
}

func (d *oaiDialect) encodeResponse(resp *Response) ([]byte, error) {
	result := resp.Embedding
	data := make([]map[string]any, 0, len(result.Vectors))
	types := requestedValueTypes(result.ValueTypes)
	for _, v := range result.Vectors {
		if v.Sparse != nil {

			weights, ok := jinaTokenWeights(v)
			if !ok {
				return nil, fmt.Errorf("vector %d is a sparse vector without token weights; %s cannot carry it", v.Index, d.format)
			}
			data = append(data, map[string]any{"object": "embedding", "index": v.Index, "embedding": weights})
			continue
		}
		item := map[string]any{"object": "embedding", "index": v.Index}
		switch {
		case v.Multi != nil:
			item["embeddings"] = float32Rows(v.Multi)
			if d.format == "jina" {

				item["object"] = "embeddings"
				if v.TokenizedInput != nil {
					item["tokenized_input"] = v.TokenizedInput
				}
			}
		case len(types) > 1:
			byType := map[string]any{}
			for _, t := range types {
				if !v.HasValueType(t) {
					return nil, fmt.Errorf("vector %d has no %s values", v.Index, t)
				}
				byType[string(t)] = typedValues(v, t)
			}
			item["embedding"] = byType
		case types[0] != ValueFloat:
			wire := WireFloat
			if d.format == "voyage" {

				wire = result.WireEncoding
			}
			value, err := voyageVectorValue(v, types[0], wire)
			if err != nil {
				return nil, err
			}
			item["embedding"] = value
		default:
			item["embedding"] = floatsOrBase64(v, result.WireEncoding)
		}
		data = append(data, item)
	}
	out := map[string]any{"object": "list", "data": data, "model": resp.Model}
	if d.responseID {
		out["id"] = embeddingResponseID(resp)
	}
	if d.created {
		out["created"] = embeddingCreated(resp)
	}
	usage := map[string]any{d.usageTokensKey: resp.Usage.InputTokens, "total_tokens": resp.Usage.InputTokens}
	if d.completionTokens {
		usage["completion_tokens"] = 0
	}
	if d == mistralDialect {
		if resp.ServiceTier != "" {
			usage["service_tier"] = resp.ServiceTier
		}
		if n := resp.Usage.AudioInputTokens; n != 0 {
			usage["prompt_tokens_details"] = map[string]int64{"audio_tokens": n}
		}
	}
	if d.format == "jina" {

		u := resp.Usage
		images := u.ImageInputTokens + u.DocumentInputTokens
		usage["prompt_tokens"] = u.InputTokens - images - u.AudioInputTokens - u.VideoInputTokens
		for key, tokens := range map[string]int64{"image_tokens": images, "audio_tokens": u.AudioInputTokens, "video_tokens": u.VideoInputTokens} {
			if tokens > 0 {
				usage[key] = tokens
			}
		}
	}
	out["usage"] = usage
	return marshal(out)
}

func embeddingResponseID(resp *Response) string {
	for _, id := range []string{resp.ID, resp.ProviderResponseID} {
		if id != "" {
			return id
		}
	}
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("retrieval: crypto/rand: " + err.Error())
	}
	return "emb-" + hex.EncodeToString(b[:])
}

func embeddingCreated(resp *Response) int64 {
	if ts, err := strconv.ParseInt(resp.Timestamp, 10, 64); err == nil && ts > 0 {
		return ts
	}
	return time.Now().Unix()
}
