package canonical

type ModerationRequest struct {
	Inputs        []string
	Single        bool
	ImageInputs   int
	Multimodal    []byte
	Conversations []byte
	Contextual    string
	Metadata      []byte
	Queries       map[string]string
}

type EmbeddingResult struct {
	Vectors      []EmbeddingVector
	WireEncoding EmbeddingWireEncoding
	ValueTypes   []EmbeddingValueType
	ChunkGroups  []int
	InputKinds   []string
}

type EmbeddingVector struct {
	Index   int
	Float   []float32
	Int8    []int8
	Uint8   []uint8
	Binary  []int8
	Ubinary []uint8

	Sparse *SparseEmbedding

	Multi [][]float32

	TokenizedInput []string

	InputKind string
}

type SparseEmbedding struct {
	Indices []int
	Values  []float32
	Tokens  []string
}

func (v EmbeddingVector) HasValueType(t EmbeddingValueType) bool {
	switch t {
	case EmbeddingValueFloat:
		return v.Float != nil
	case EmbeddingValueInt8:
		return v.Int8 != nil
	case EmbeddingValueUint8:
		return v.Uint8 != nil
	case EmbeddingValueBinary:
		return v.Binary != nil
	case EmbeddingValueUbinary:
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

type ModerationResult struct {
	Results []ModerationVerdict
}

type ModerationVerdict struct {
	Flagged                   *bool
	Categories                map[string]bool
	CategoryScores            map[string]float64
	CategoryAppliedInputTypes map[string][]string
}

type SpeechResult struct {
	Audio     []byte
	MediaType string
}

type TranscriptionResult struct {
	MediaType string
	PlainText bool
	Text      string
	Task      string
	Language  string
	Duration  *float64
	UsageType string
	Extras    Extras
}
