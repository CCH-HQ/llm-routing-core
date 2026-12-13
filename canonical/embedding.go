package canonical

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"math"
)

type EmbeddingRequest struct {
	Inputs []EmbeddingInput

	InputType EmbeddingInputType

	Title string

	Dimensions *int

	ValueTypes []EmbeddingValueType

	WireEncoding EmbeddingWireEncoding

	Truncate EmbeddingTruncate

	MaxTokens *int

	User string

	Extras Extras

	ChunkGroups []int
}

func (r *EmbeddingRequest) ContextualChunks() bool {
	if r == nil {
		return false
	}
	for _, n := range r.ChunkGroups {
		if n > 1 {
			return true
		}
	}
	return false
}

type EmbeddingInput struct {
	Parts []ContentBlock

	TokenIDs []int64

	InputType EmbeddingInputType
}

// EffectiveInputType handles effective input type.
func (r *EmbeddingRequest) EffectiveInputType(i int) EmbeddingInputType {
	if r.Inputs[i].InputType != "" {
		return r.Inputs[i].InputType
	}
	return r.InputType
}

type EmbeddingInputType string

const (
	EmbeddingInputQuery             EmbeddingInputType = "query"
	EmbeddingInputDocument          EmbeddingInputType = "document"
	EmbeddingInputSimilarity        EmbeddingInputType = "similarity"
	EmbeddingInputClassification    EmbeddingInputType = "classification"
	EmbeddingInputClustering        EmbeddingInputType = "clustering"
	EmbeddingInputCodeQuery         EmbeddingInputType = "code_query"
	EmbeddingInputCodeDocument      EmbeddingInputType = "code_document"
	EmbeddingInputQuestionAnswering EmbeddingInputType = "question_answering"
	EmbeddingInputFactVerification  EmbeddingInputType = "fact_verification"
	EmbeddingInputImage             EmbeddingInputType = "image"
)

type EmbeddingValueType string

const (
	EmbeddingValueFloat   EmbeddingValueType = "float"
	EmbeddingValueInt8    EmbeddingValueType = "int8"
	EmbeddingValueUint8   EmbeddingValueType = "uint8"
	EmbeddingValueBinary  EmbeddingValueType = "binary"
	EmbeddingValueUbinary EmbeddingValueType = "ubinary"
)

type EmbeddingWireEncoding string

const (
	EmbeddingWireFloat  EmbeddingWireEncoding = "float"
	EmbeddingWireBase64 EmbeddingWireEncoding = "base64"
)

type EmbeddingTruncate string

const (
	EmbeddingTruncateNone  EmbeddingTruncate = "none"
	EmbeddingTruncateStart EmbeddingTruncate = "start"
	EmbeddingTruncateEnd   EmbeddingTruncate = "end"
)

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
func (r *EmbeddingRequest) RequestedValueTypes() []EmbeddingValueType {
	if r == nil || len(r.ValueTypes) == 0 {
		return []EmbeddingValueType{EmbeddingValueFloat}
	}
	return r.ValueTypes
}

// Text handles text.
func (in EmbeddingInput) Text() string {
	text := ""
	for _, part := range in.Parts {
		if part.Type != ContentTypeText {
			continue
		}
		if text != "" {
			text += "\n"
		}
		text += part.Text
	}
	return text
}

func (in EmbeddingInput) TextOnly() bool {
	if len(in.TokenIDs) > 0 {
		return false
	}
	for _, part := range in.Parts {
		if part.Type != ContentTypeText {
			return false
		}
	}
	return true
}

// ImageCount handles image count.
func (in EmbeddingInput) ImageCount() int {
	n := 0
	for _, part := range in.Parts {
		if part.Type == ContentTypeImage {
			n++
		}
	}
	return n
}

// TextEmbeddingInputs handles text embedding inputs.
func TextEmbeddingInputs(texts ...string) []EmbeddingInput {
	out := make([]EmbeddingInput, len(texts))
	for i, text := range texts {
		out[i] = EmbeddingInput{Parts: []ContentBlock{{Type: ContentTypeText, Text: text}}}
	}
	return out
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
