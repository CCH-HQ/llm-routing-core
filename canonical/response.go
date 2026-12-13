package canonical

import (
	"net/http"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
)

type Response struct {
	Shallow bool `json:"-"`

	Facts ResponseFacts `json:"-"`

	ID string

	Model string

	FinalModel string

	ProviderResponseID string

	Choices []Choice

	Usage Usage

	CompositeUsage *composite.Usage `json:"-"`

	AudioOutput *AudioOutput

	ReasoningContent []ContentBlock

	LogprobsRawPayload []byte

	Session CanonicalSession

	Cache CanonicalCache

	StopReason StopReason

	StopSequence *string

	Resource CanonicalResource

	ResponseFormat string `json:"-"`

	Embedding     *EmbeddingResult
	Rerank        *RerankResult
	Moderation    *ModerationResult
	Speech        *SpeechResult
	Transcription *TranscriptionResult
	Evaluation    *EvaluationResult
	Video         *VideoResult

	UnbilledUsage map[string]int64

	RawHeaders http.Header

	ExtractedMappings ExtractedMappings

	ProviderScopedFields map[string]any

	UnknownFields []UnknownField

	FieldAudit []FieldAuditEntry
}

type Choice struct {
	Index   int
	Message Message
}

type Usage struct {
	InputTokens     int64
	OutputTokens    int64
	TotalTokens     int64
	ReasoningTokens int64

	CacheReadTokens int64

	CacheWriteTokens int64

	CacheWriteTokens5m int64

	CacheWriteTokens1h int64

	CachedInputTokens int64

	CacheStorageTokenMillis int64

	InputAudioTokens int64

	OutputAudioTokens int64

	AudioCacheReadTokens int64

	AudioCacheWriteTokens int64

	SessionDurationMillis int64

	AudioInputMillis int64

	AudioOutputMillis int64

	SpeechInputChars int64

	// === Image ===

	ImageInputCount int64

	ImageInputTokens int64

	ImageCacheReadTokens int64

	ImageOutputCount int64

	ImageOutputTokens int64

	ImageOutputCount512px int64

	ImageOutputCount1024px int64

	ImageOutputCount2048px int64

	ImageOutputCount4096px int64

	ImageOutputCount8192px int64

	ImageOutputMegapixelMillis int64

	ImagePartialCount int64

	ImageOutputCountLow    int64
	ImageOutputCountMedium int64
	ImageOutputCountHigh   int64
	ImageOutputCountHD     int64
	ImageOutputCountXHigh  int64
	ImageOutputCountMax    int64

	ImageOutputCount512pxLow     int64
	ImageOutputCount512pxMedium  int64
	ImageOutputCount512pxHigh    int64
	ImageOutputCount512pxHD      int64
	ImageOutputCount512pxXHigh   int64
	ImageOutputCount512pxMax     int64
	ImageOutputCount1024pxLow    int64
	ImageOutputCount1024pxMedium int64
	ImageOutputCount1024pxHigh   int64
	ImageOutputCount1024pxHD     int64
	ImageOutputCount1024pxXHigh  int64
	ImageOutputCount1024pxMax    int64
	ImageOutputCount2048pxLow    int64
	ImageOutputCount2048pxMedium int64
	ImageOutputCount2048pxHigh   int64
	ImageOutputCount2048pxHD     int64
	ImageOutputCount2048pxXHigh  int64
	ImageOutputCount2048pxMax    int64
	ImageOutputCount4096pxLow    int64
	ImageOutputCount4096pxMedium int64
	ImageOutputCount4096pxHigh   int64
	ImageOutputCount4096pxHD     int64
	ImageOutputCount4096pxXHigh  int64
	ImageOutputCount4096pxMax    int64
	ImageOutputCount8192pxLow    int64
	ImageOutputCount8192pxMedium int64
	ImageOutputCount8192pxHigh   int64
	ImageOutputCount8192pxHD     int64
	ImageOutputCount8192pxXHigh  int64
	ImageOutputCount8192pxMax    int64

	// === Video ===

	VideoInputMillis int64

	VideoInputTokens int64

	DocumentInputTokens int64

	InputCharacters int64

	ImageInputPixels int64

	VideoInputPixels int64

	VideoEmbeddingsEssential int64
	VideoEmbeddingsStandard  int64
	VideoEmbeddingsPlus      int64

	RerankSearchUnits int64

	WebSearchCalls int64

	WebFetchCalls int64

	WebSearchImageCalls int64

	GoogleSearchGroundingCalls int64

	GoogleMapsGroundingCalls int64

	FileSearchCalls int64

	ContainerMiBMillis int64

	ContainerSessionMinutes1GB int64

	ContainerSessionMinutes4GB int64

	ContainerSessionMinutes16GB int64

	ContainerSessionMinutes64GB int64

	AdvisorInputTokens int64

	AdvisorOutputTokens int64

	AdvisorCacheReadTokens int64

	AdvisorCacheWriteTokens int64

	FileStorageMiBMillis int64

	MusicSongs int64
}

type StopReason string

const (
	StopReasonEnd       StopReason = "end_turn"
	StopReasonMaxTokens StopReason = "max_tokens"
	StopReasonToolUse   StopReason = "tool_use"
	StopReasonStop      StopReason = "stop"
)

// MarkExtracted handles mark extracted.
func (r *Response) MarkExtracted(mappingName, wirePath string) {
	if r == nil {
		return
	}
	r.ExtractedMappings.Mark(mappingName, wirePath)
}

// AddFieldAudit handles add field audit.
func (r *Response) AddFieldAudit(entry FieldAuditEntry) {
	if r == nil {
		return
	}
	r.FieldAudit = append(r.FieldAudit, entry)
}

func (r *Response) HasOutputContent() bool {
	if r == nil {
		return false
	}
	if r.Facts.ToolCallCount > 0 {
		return true
	}
	if r.AudioOutput != nil && (len(r.AudioOutput.Data) > 0 || strings.TrimSpace(r.AudioOutput.Transcript) != "") {
		return true
	}
	for _, block := range r.ReasoningContent {
		if block.HasOutputContent() {
			return true
		}
	}
	for _, choice := range r.Choices {
		for _, block := range choice.Message.Content {
			if block.HasOutputContent() {
				return true
			}
		}
	}
	return false
}

func (b ContentBlock) HasOutputContent() bool {
	if strings.TrimSpace(b.Text) != "" {
		return true
	}
	if b.ToolCall != nil || b.ToolResult != nil || b.ServerToolCall != nil || b.ServerToolResult != nil ||
		b.Image != nil || b.Document != nil || b.Video != nil || b.Model3D != nil ||
		b.Compaction != nil || b.AgentMessage != nil {
		return true
	}
	if b.Reasoning != nil {
		r := b.Reasoning
		if strings.TrimSpace(r.VisibleText()) != "" ||
			strings.TrimSpace(r.Signature) != "" ||
			strings.TrimSpace(r.RedactedData) != "" ||
			strings.TrimSpace(r.EncryptedContent) != "" {
			return true
		}
	}
	return false
}
