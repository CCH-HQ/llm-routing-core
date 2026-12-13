// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package retrieval provides retrieval primitives.
package retrieval

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"sort"
)

type PartType string

const (
	PartText             PartType = "text"
	PartImage            PartType = "image"
	PartDocument         PartType = "document"
	PartFunctionResponse PartType = "function_response"
)

type Part struct {
	Type             PartType
	Text             string
	URL              string
	Data             string
	MediaType        string
	Detail           string
	GoogleMedia      json.RawMessage
	FunctionResponse json.RawMessage
}

// TextPart handles text part.
func TextPart(text string) Part { return Part{Type: PartText, Text: text} }

type Extras = map[string]json.RawMessage

type InputType string

const (
	InputQuery             InputType = "query"
	InputDocument          InputType = "document"
	InputSimilarity        InputType = "similarity"
	InputClassification    InputType = "classification"
	InputClustering        InputType = "clustering"
	InputCodeQuery         InputType = "code_query"
	InputCodeDocument      InputType = "code_document"
	InputQuestionAnswering InputType = "question_answering"
	InputFactVerification  InputType = "fact_verification"
	InputImage             InputType = "image"
)

type ValueType string

const (
	ValueFloat   ValueType = "float"
	ValueInt8    ValueType = "int8"
	ValueUint8   ValueType = "uint8"
	ValueBinary  ValueType = "binary"
	ValueUbinary ValueType = "ubinary"
)

type WireEncoding string

const (
	WireFloat  WireEncoding = "float"
	WireBase64 WireEncoding = "base64"
)

type Truncate string

const (
	TruncateNone  Truncate = "none"
	TruncateStart Truncate = "start"
	TruncateEnd   Truncate = "end"
)

type EmbeddingRequest struct {
	Model string

	Inputs []EmbeddingInput

	InputType InputType

	Title string

	Dimensions *int

	ValueTypes []ValueType

	WireEncoding WireEncoding

	Truncate Truncate

	MaxTokens *int

	User string

	Extras Extras

	ChunkGroups []int
}

func (r *EmbeddingRequest) ContextualChunks() bool {
	for _, n := range r.ChunkGroups {
		if n > 1 {
			return true
		}
	}
	return false
}

type EmbeddingInput struct {
	Parts []Part

	TokenIDs []int64

	InputType InputType
}

// EffectiveInputType handles effective input type.
func (r *EmbeddingRequest) EffectiveInputType(i int) InputType {
	if r.Inputs[i].InputType != "" {
		return r.Inputs[i].InputType
	}
	return r.InputType
}

// TextInputs handles text inputs.
func (r *EmbeddingRequest) TextInputs() []string {
	if r == nil {
		return nil
	}
	out := make([]string, len(r.Inputs))
	for i, in := range r.Inputs {
		out[i] = in.Text()
	}
	return out
}

// RequestedValueTypes handles requested value types.
func (r *EmbeddingRequest) RequestedValueTypes() []ValueType {
	return requestedValueTypes(r.ValueTypes)
}

func requestedValueTypes(types []ValueType) []ValueType {
	if len(types) == 0 {
		return []ValueType{ValueFloat}
	}
	return types
}

// Text handles text.
func (in EmbeddingInput) Text() string { return partsText(in.Parts) }

func (in EmbeddingInput) TextOnly() bool {
	if len(in.TokenIDs) > 0 {
		return false
	}
	return partsTextOnly(in.Parts)
}

// ImageCount handles image count.
func (in EmbeddingInput) ImageCount() int {
	n := 0
	for _, part := range in.Parts {
		if part.Type == PartImage {
			n++
		}
	}
	return n
}

// TextEmbeddingInputs handles text embedding inputs.
func TextEmbeddingInputs(texts ...string) []EmbeddingInput {
	out := make([]EmbeddingInput, len(texts))
	for i, text := range texts {
		out[i] = EmbeddingInput{Parts: []Part{TextPart(text)}}
	}
	return out
}

func partsText(parts []Part) string {
	text := ""
	for _, part := range parts {
		if part.Type != PartText {
			continue
		}
		if text != "" {
			text += "\n"
		}
		text += part.Text
	}
	return text
}

func partsTextOnly(parts []Part) bool {
	for _, part := range parts {
		if part.Type != PartText {
			return false
		}
	}
	return true
}

type RerankRequest struct {
	Model string

	Query RerankItem

	Documents []RerankItem

	TopN *int

	ReturnDocuments bool

	MaxTokensPerDoc *int

	Instruction string

	Truncate *bool

	RecordIDs []string

	Extras Extras
}

type RerankItem struct {
	Parts []Part
}

// Text handles text.
func (it RerankItem) Text() string { return partsText(it.Parts) }

func (it RerankItem) TextOnly() bool { return partsTextOnly(it.Parts) }

// TextRerankItem handles text rerank item.
func TextRerankItem(text string) RerankItem { return RerankItem{Parts: []Part{TextPart(text)}} }

// DocumentTexts handles document texts.
func (r *RerankRequest) DocumentTexts() []string {
	if r == nil {
		return nil
	}
	out := make([]string, len(r.Documents))
	for i, doc := range r.Documents {
		out[i] = doc.Text()
	}
	return out
}

type EmbeddingResult struct {
	Vectors      []EmbeddingVector
	WireEncoding WireEncoding
	ValueTypes   []ValueType
	ChunkGroups  []int
	InputKinds   []string
}

type EmbeddingVector struct {
	Index   int
	Float   []float64
	Int8    []int8
	Uint8   []uint8
	Binary  []int8
	Ubinary []uint8

	Sparse *SparseEmbedding

	Multi [][]float64

	TokenizedInput []string

	InputKind string
}

type SparseEmbedding struct {
	Indices []int
	Values  []float64
	Tokens  []string
}

// Float32s handles float32s.
func Float32s(values []float64) []float32 {
	if values == nil {
		return nil
	}
	out := make([]float32, len(values))
	for i, v := range values {
		out[i] = float32(v)
	}
	return out
}

func float32Rows(rows [][]float64) [][]float32 {
	if rows == nil {
		return nil
	}
	out := make([][]float32, len(rows))
	for i, row := range rows {
		out[i] = Float32s(row)
	}
	return out
}

func (v EmbeddingVector) HasValueType(t ValueType) bool {
	switch t {
	case ValueFloat:
		return v.Float != nil
	case ValueInt8:
		return v.Int8 != nil
	case ValueUint8:
		return v.Uint8 != nil
	case ValueBinary:
		return v.Binary != nil
	case ValueUbinary:
		return v.Ubinary != nil
	}
	return false
}

// Dimensions handles dimensions.
func (v EmbeddingVector) Dimensions() int {
	switch {
	case v.Float != nil:
		return len(v.Float)
	case v.Int8 != nil:
		return len(v.Int8)
	case v.Uint8 != nil:
		return len(v.Uint8)
	case v.Binary != nil:
		return len(v.Binary) * 8
	case v.Ubinary != nil:
		return len(v.Ubinary) * 8
	}
	return 0
}

type RerankResult struct {
	Results         []RerankHit
	ReturnDocuments bool

	RecordIDs []string

	ID string
}

type RerankHit struct {
	Index    int
	ID       string
	Score    float64
	Document *RerankItem

	RelevantSpans []RerankSpan
}

type RerankSpan struct {
	Start int
	End   int
	Score float64
}

// SortHits handles sort hits.
func SortHits(hits []RerankHit) {
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Index < hits[j].Index
	})
}

type Usage struct {
	InputTokens              int64
	ImageInputTokens         int64
	ImageInputCount          int64
	ImageInputPixels         int64
	AudioInputTokens         int64
	AudioInputMillis         int64
	VideoInputTokens         int64
	VideoInputMillis         int64
	VideoInputPixels         int64
	DocumentInputTokens      int64
	InputCharacters          int64
	RerankSearchUnits        int64
	VideoEmbeddingsEssential int64
	VideoEmbeddingsStandard  int64
	VideoEmbeddingsPlus      int64
}

type Response struct {
	ID                 string
	ProviderResponseID string

	Model       string
	FinalModel  string
	ServiceTier string

	Timestamp string
	Embedding *EmbeddingResult
	Rerank    *RerankResult
	Usage     Usage
}

// EncodeFloat32Base64 encodes float32base64 into wire format.
func EncodeFloat32Base64(values []float32) string {
	buf := make([]byte, 4*len(values))
	for i, v := range values {
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(v))
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// DecodeFloat32Base64 decodes float32base64 from wire format.
func DecodeFloat32Base64(s string) ([]float32, error) {
	buf, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("embedding base64: %w", err)
	}
	if len(buf)%4 != 0 {
		return nil, fmt.Errorf("embedding base64: %d bytes is not a whole number of float32 values", len(buf))
	}
	out := make([]float32, len(buf)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(buf[4*i:]))
	}
	return out, nil
}
