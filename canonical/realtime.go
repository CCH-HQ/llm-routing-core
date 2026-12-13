package canonical

import "encoding/json"

type RealtimeRequest struct {
	Format string

	Config RealtimeSessionConfig

	FirstFrame []byte

	FirstFrameBinary bool
}

type RealtimeSessionKind string

const (
	RealtimeSessionConversation  RealtimeSessionKind = "conversation"
	RealtimeSessionTranscription RealtimeSessionKind = "transcription"
	RealtimeSessionTranslation   RealtimeSessionKind = "translation"
	RealtimeSessionTTS           RealtimeSessionKind = "tts"
)

type RealtimeAudioEncoding string

const (
	RealtimeAudioPCM16    RealtimeAudioEncoding = "pcm16"
	RealtimeAudioG711ULaw RealtimeAudioEncoding = "g711_ulaw"
	RealtimeAudioG711ALaw RealtimeAudioEncoding = "g711_alaw"
	RealtimeAudioOpus     RealtimeAudioEncoding = "opus"
	RealtimeAudioMP3      RealtimeAudioEncoding = "mp3"
	RealtimeAudioWAV      RealtimeAudioEncoding = "wav"
)

type RealtimeAudioFormat struct {
	Encoding   RealtimeAudioEncoding
	SampleRate int
	Channels   int
}

func (f RealtimeAudioFormat) IsZero() bool {
	return f.Encoding == "" && f.SampleRate == 0 && f.Channels == 0
}

// BytesPerSecond handles bytes per second.
func (f RealtimeAudioFormat) BytesPerSecond() int64 {
	channels := int64(f.Channels)
	if channels <= 0 {
		channels = 1
	}
	switch f.Encoding {
	case RealtimeAudioPCM16:
		return int64(f.SampleRate) * 2 * channels
	case RealtimeAudioG711ULaw, RealtimeAudioG711ALaw:
		return int64(f.SampleRate) * channels
	}
	return 0
}

// MillisOf handles millis of.
func (f RealtimeAudioFormat) MillisOf(n int) int64 {
	perSecond := f.BytesPerSecond()
	if perSecond <= 0 || n <= 0 {
		return 0
	}
	return int64(n) * 1000 / perSecond
}

type RealtimeTurnDetectionMode string

const (
	RealtimeTurnServerVAD   RealtimeTurnDetectionMode = "server_vad"
	RealtimeTurnSemanticVAD RealtimeTurnDetectionMode = "semantic_vad"
	RealtimeTurnNone        RealtimeTurnDetectionMode = "none"
)

type RealtimeTurnDetection struct {
	Mode RealtimeTurnDetectionMode

	Threshold float64

	SilenceMillis int64

	PrefixPaddingMillis int64

	CreateResponse    *bool
	InterruptResponse *bool
}

type RealtimeTranscription struct {
	Model    string
	Language string
	Prompt   string
}

type RealtimeResumption struct {
	Handle string
}

type RealtimeSessionConfig struct {
	Model              string
	Instructions       string
	Voice              string
	OutputModalities   []string
	InputAudioFormat   RealtimeAudioFormat
	OutputAudioFormat  RealtimeAudioFormat
	TurnDetection      *RealtimeTurnDetection
	InputTranscription *RealtimeTranscription

	OutputTranscription bool
	Tools               []Tool
	ToolChoice          *ToolChoice

	MaxOutputTokens int64
	Temperature     *float64
	SessionKind     RealtimeSessionKind

	Resumption *RealtimeResumption

	Extras Extras
}

type RealtimeClientEventType string

const (
	RealtimeClientSessionUpdate          RealtimeClientEventType = "session_update"
	RealtimeClientInputAudioAppend       RealtimeClientEventType = "input_audio_append"
	RealtimeClientInputAudioCommit       RealtimeClientEventType = "input_audio_commit"
	RealtimeClientInputAudioClear        RealtimeClientEventType = "input_audio_clear"
	RealtimeClientInputImageAppend       RealtimeClientEventType = "input_image_append"
	RealtimeClientConversationItemCreate RealtimeClientEventType = "conversation_item_create"
	RealtimeClientConversationItemDelete RealtimeClientEventType = "conversation_item_delete"
	RealtimeClientConversationItemTrunc  RealtimeClientEventType = "conversation_item_truncate"
	RealtimeClientResponseCreate         RealtimeClientEventType = "response_create"
	RealtimeClientResponseCancel         RealtimeClientEventType = "response_cancel"
	RealtimeClientToolResult             RealtimeClientEventType = "tool_result"
	RealtimeClientActivityStart          RealtimeClientEventType = "activity_start"
	RealtimeClientActivityEnd            RealtimeClientEventType = "activity_end"
	RealtimeClientSessionClose           RealtimeClientEventType = "session_close"
	RealtimeClientUnknown                RealtimeClientEventType = "unknown"
)

type RealtimeItemRole string

const (
	RealtimeRoleUser      RealtimeItemRole = "user"
	RealtimeRoleAssistant RealtimeItemRole = "assistant"
	RealtimeRoleSystem    RealtimeItemRole = "system"
)

type RealtimeItem struct {
	ID   string
	Role RealtimeItemRole

	Text string

	Audio       []byte
	AudioFormat RealtimeAudioFormat

	Image     []byte
	ImageMIME string

	ToolCall *ToolCall

	ToolCallID string
	ToolName   string
	ToolOutput string
}

type RealtimeClientEvent struct {
	Type RealtimeClientEventType

	EventID string

	Config *RealtimeSessionConfig

	Audio       []byte
	AudioFormat RealtimeAudioFormat

	Image     []byte
	ImageMIME string

	Item   *RealtimeItem
	ItemID string

	AudioEndMillis int64

	Response *RealtimeResponseParams

	ToolResults []RealtimeToolResult

	TurnComplete bool

	Raw json.RawMessage
}

type RealtimeResponseParams struct {
	OutputModalities []string
	Instructions     string

	Conversation string
}

type RealtimeToolResult struct {
	CallID string
	Name   string
	Output string
}

type RealtimeServerEventType string

const (
	RealtimeServerSessionReady          RealtimeServerEventType = "session_ready"
	RealtimeServerSessionUpdated        RealtimeServerEventType = "session_updated"
	RealtimeServerAudioDelta            RealtimeServerEventType = "audio_delta"
	RealtimeServerAudioDone             RealtimeServerEventType = "audio_done"
	RealtimeServerTextDelta             RealtimeServerEventType = "text_delta"
	RealtimeServerTextDone              RealtimeServerEventType = "text_done"
	RealtimeServerOutputTranscriptDelta RealtimeServerEventType = "output_transcript_delta"
	RealtimeServerOutputTranscriptDone  RealtimeServerEventType = "output_transcript_done"
	RealtimeServerInputTranscriptDelta  RealtimeServerEventType = "input_transcript_delta"
	RealtimeServerInputTranscriptDone   RealtimeServerEventType = "input_transcript_done"
	RealtimeServerToolCall              RealtimeServerEventType = "tool_call"
	RealtimeServerToolCallCancel        RealtimeServerEventType = "tool_call_cancel"
	RealtimeServerSpeechStarted         RealtimeServerEventType = "speech_started"
	RealtimeServerSpeechStopped         RealtimeServerEventType = "speech_stopped"
	RealtimeServerInterrupted           RealtimeServerEventType = "interrupted"
	RealtimeServerResponseCreated       RealtimeServerEventType = "response_created"
	RealtimeServerResponseDone          RealtimeServerEventType = "response_done"
	RealtimeServerUsageSnapshot         RealtimeServerEventType = "usage_snapshot"
	RealtimeServerGoAway                RealtimeServerEventType = "go_away"
	RealtimeServerResumptionHandle      RealtimeServerEventType = "resumption_handle"
	RealtimeServerRateLimits            RealtimeServerEventType = "rate_limits"
	RealtimeServerError                 RealtimeServerEventType = "error"
	RealtimeServerSessionClosed         RealtimeServerEventType = "session_closed"
	RealtimeServerInputCommitted        RealtimeServerEventType = "input_committed"
	RealtimeServerInputTranscriptFailed RealtimeServerEventType = "input_transcript_failed"
	RealtimeServerUnknown               RealtimeServerEventType = "unknown"
)

type RealtimeResponseStatus string

const (
	RealtimeResponseCompleted  RealtimeResponseStatus = "completed"
	RealtimeResponseCancelled  RealtimeResponseStatus = "cancelled"
	RealtimeResponseFailed     RealtimeResponseStatus = "failed"
	RealtimeResponseIncomplete RealtimeResponseStatus = "incomplete"
)

type RealtimeServerEvent struct {
	Type RealtimeServerEventType

	EventID    string
	ResponseID string
	ItemID     string

	Delta string
	Text  string

	Audio       []byte
	AudioFormat RealtimeAudioFormat

	StartMillis int64
	EndMillis   int64

	ToolCalls        []ToolCall
	CancelledCallIDs []string

	Status       RealtimeResponseStatus
	StatusReason string

	Usage    Usage
	HasUsage bool

	TimeLeftMillis int64

	Handle    string
	Resumable bool

	Config *RealtimeSessionConfig

	ErrorCode    string
	ErrorMessage string
	Fatal        bool

	Raw json.RawMessage
}
