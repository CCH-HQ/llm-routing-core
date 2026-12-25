// Package canonical defines protocol-neutral request, response, message, tool, media, and stream event representations shared across adapters.
package canonical

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
)

type Operation string

const (
	OperationGenerate    Operation = "generate"
	OperationCountTokens Operation = "count_tokens"
	OperationListModels  Operation = "list_models"
	OperationResource    Operation = "resource"
	OperationFile        Operation = "file"
	OperationRealtime    Operation = "realtime"
)

type ClientFormat string

const (
	FormatAnthropic           ClientFormat = "anthropic"
	FormatOpenAI              ClientFormat = "openai"
	FormatOpenAIResponses     ClientFormat = "openai-responses"
	FormatGemini              ClientFormat = "gemini"
	FormatGoogleInteractions  ClientFormat = "google-interactions"
	FormatBedrockConverse     ClientFormat = "bedrock-converse"
	FormatDashScopeGeneration ClientFormat = "dashscope-generation"
	FormatHunyuanChat         ClientFormat = "hunyuan-chat"
	FormatMistral             ClientFormat = "mistral"
	FormatCohere              ClientFormat = "cohere"
	FormatOllama              ClientFormat = "ollama"
)

type Request struct {
	Operation Operation

	OperationID string

	ClientFormat ClientFormat

	InboundSDKType string

	InboundRequestFormat string

	InboundEndpointType string

	InboundOperation string

	Transport string

	Model string

	ModelReasoningEfforts []string `json:"-"`

	GeminiThoughtSignatures string `json:"-"`

	// InlineResponsesHistory tells the OpenAI Responses encoder to emit assistant
	// history items inline instead of collapsing items carrying ItemID into
	// {"type":"item_reference"} when store is true or omitted. Gateway-managed
	// expanded history and materialized item_reference blocks carry gateway-stamped
	// or foreign item IDs that the target upstream does not hold.
	InlineResponsesHistory bool `json:"-"`

	// ResponsesOnly records the OpenAI Responses-only features of an OpenAI Responses client request (persistent
	// reasoning, the clock and video_read tools, video references and the video / clock / deadline items). The request
	// can only be forwarded as-is to an OpenAI Responses upstream: re-encoding it for another format would drop or remap
	// them, so the transform refuses that encode (conversion_unsupported). Nil when the request has none.
	ResponsesOnly *ResponsesOnlyFeatures `json:"-"`

	Messages []Message

	Stream bool

	MaxTokens int

	Temperature *float64

	// TopP Nucleus sampling
	TopP *float64

	TopK *int64

	Seed *int64

	FrequencyPenalty *float64

	PresencePenalty *float64

	Stop []string

	Tools []Tool

	ToolChoice *ToolChoice

	ParallelToolCalls *bool

	SystemPrompt string

	SystemInstruction SystemInstruction
	SystemBlocks      []ContentBlock

	ResponseFormat *ResponseFormat

	Image *ImageRequest

	Embedding *EmbeddingRequest

	Rerank *RerankRequest

	Video *VideoRequest

	Speech        *SpeechRequest
	Transcription *TranscriptionRequest

	OutputAudio *OutputAudioConfig

	TokenCount *TokenCountRequest

	Evaluation *EvaluationRequest

	ModerationInput *ModerationRequest

	Realtime *RealtimeRequest

	AudioMetering AudioMetering

	Reasoning *ReasoningConfig

	Metadata map[string]string

	ServiceTier string

	HeaderHints HeaderHints

	PrivateParams PrivateParams

	Session CanonicalSession

	Cache CanonicalCache

	Resource CanonicalResource

	Files []FileRef

	ExtractedMappings ExtractedMappings

	ProviderScopedFields map[string]any

	RawProviderOptions map[string]json.RawMessage

	UnknownFields []UnknownField

	UnsafeReplayReasons []string

	FieldAudit []FieldAuditEntry

	Presence PresenceFacts

	ConversionPolicy ConversionPolicy
}

type HeaderHints struct {
	AnthropicVersion string
	AnthropicBeta    []string
	UserAgent        string
	CustomHeaders    map[string]string
}

type PrivateParams struct {
	SessionID     string
	UserID        string
	BillingSource string
	Extra         map[string]string
}

type ToolChoice struct {
	Type      string // "auto", "any", "tool", "none", "required"
	Name      string
	Namespace string `json:",omitempty"`

	AllowedTools []string `json:",omitempty"`
}

type ResponseFormat struct {
	Type        string // "text", "json_object", "json_schema"
	Name        string
	Description string
	Strict      bool
	Schema      map[string]any
}

type ReasoningConfig struct {
	Mode            string
	Display         string
	Enabled         *bool
	BudgetTokens    *int
	Effort          string
	ThinkingLevel   string
	IncludeThoughts *bool
	Summary         string
}

const (
	ImageVerbGenerate  = "generate"
	ImageVerbEdit      = "edit"
	ImageVerbVariation = "variation"
)

const (
	ImageResolution05K = "0.5K"
	ImageResolution1K  = "1K"
	ImageResolution2K  = "2K"
	ImageResolution4K  = "4K"
	ImageResolution8K  = "8K"
)

type ImageRequest struct {
	Verb           string
	Prompt         string
	NegativePrompt string

	N           *int
	Size        string
	AspectRatio string
	Resolution  string
	Quality     string
	Style       string

	ResponseFormat string
	Background     string

	OutputFormat      string
	OutputCompression *int
	Moderation        string
	User              string
	Seed              *int64
	InputFidelity     string

	PartialImages    *int
	PersonGeneration string
	SourceImages     []MediaRef
	Mask             *MediaRef
	MaskMode         string
	EditMode         string
	Watermark        *bool
	PromptExtend     *bool

	Task                 string
	Complexity           string
	FrameCount           *int
	FrameDurationMs      *int
	SVGModel             string
	LayerDecomposition   *bool
	LayerMaxImages       *int
	LayerTextRecognition *bool

	Extras Extras
}

// OutputCount handles output count.
func (r *ImageRequest) OutputCount() int {
	if r == nil || r.N == nil || *r.N <= 0 {
		return 1
	}
	return *r.N
}

type Message struct {
	Role             Role
	Channel          string
	SourceRole       string
	SourceSDKType    string
	SourceFormatName string
	SourceLocation   string
	Placement        string
	Content          []ContentBlock
	Synthetic        bool
	FallbackTrace    []ConversionFallbackStep
}

type Role string

const (
	RoleSystemInstruction Role = "system_instruction"
	RoleSystem            Role = "system"
	RoleDeveloper         Role = "developer"
	RoleUser              Role = "user"
	RoleAssistant         Role = "assistant"
	RoleModel             Role = "model"
	RoleTool              Role = "tool"
	RoleToolResult        Role = "tool_result"
	RoleFunction          Role = "function"
)

type ContentBlock struct {
	Type ContentType

	ItemID string

	Text string

	Citations []Citation

	Image *ImageContent

	Reasoning *ReasoningContent

	Document *DocumentContent

	Video *VideoContent `json:",omitempty"`

	Model3D *Model3DContent `json:",omitempty"`

	ToolCall *ToolCall

	ToolResult *ToolResult

	Compaction *CompactionContent `json:",omitempty"`

	AgentMessage *AgentMessageContent `json:",omitempty"`

	ToolAddition *ToolAdditionContent `json:",omitempty"`

	ConfigurationUpdate *ConfigurationUpdateContent `json:",omitempty"`

	ServerToolCall *ServerToolCall `json:",omitempty"`

	ServerToolResult *ServerToolResult `json:",omitempty"`

	ProviderScopedFields map[string]any `json:",omitempty"`
}

type ContentType string

const (
	ContentTypeText             ContentType = "text"
	ContentTypeImage            ContentType = "image"
	ContentTypeDocument         ContentType = "document"
	ContentTypeVideo            ContentType = "video"
	ContentTypeModel3D          ContentType = "model3d"
	ContentTypeReasoning        ContentType = "reasoning"
	ContentTypeToolCall         ContentType = "tool_call"
	ContentTypeToolResult       ContentType = "tool_result"
	ContentTypeItemReference    ContentType = "item_reference"
	ContentTypeServerToolCall   ContentType = "server_tool_call"
	ContentTypeServerToolResult ContentType = "server_tool_result"
)

// ImageRef 表示转换路径中外置图片的载荷引用（设计文档 §6.5）：
// Data 仅承载 40 字节的每请求随机 base64 字符标记，原始或预处理后的图片字节留在映射页或结果文件中，
// 编码完成后再按标记零拷贝拼回出站请求体。
type ImageRef struct {
	// Marker 是本请求内唯一的 base64 字符外置标记（"CCHPIMG" + 24 hex 随机数 + 8 hex 序号 + 'A'）。
	Marker string
	// PayloadLen 是外置前原始 base64 载荷（不含 data URL 前缀）的字节长度，供会话指纹等保持一致。
	PayloadLen int
	// ContentType 是外置时对真实字节按 http.DetectContentType 得到的类型(只在请求没有声明、也没能识别
	// 媒体类型时设置)。Data 里是标记，不能嗅探；OpenAI Responses 编码 data URL 时用它，与未外置的图片结果相同。
	ContentType string
	// DeclaredMediaType 是解码得到的媒体类型，外置时按识别结果填写 ImageContent.MediaType 之前的值。
	// 请求视图与会话指纹读它，与未外置时相同；出站编码读填写后的 MediaType。
	DeclaredMediaType string
	// Payload 是外置前的 base64 载荷(指向请求体的映射区间，不复制)。图片在 data URL 里(URL 末尾是标记)时，
	// 会话指纹按完整 URL 计算，读前缀与这段载荷，与外置之前逐字节相同。请求结束后不得再读。
	Payload []byte
}

type ImageContent struct {
	URL string

	Data string

	// Ref 非 nil 时表示图片载荷已外置，Data 中承载的是每请求随机外置标记而非真实图片字节，不参与 JSON 持久化。
	Ref *ImageRef `json:"-"`

	FileID string `json:",omitempty"`

	MediaType string

	ReferenceType string `json:",omitempty"`

	Detail string

	Width  int
	Height int

	RevisedPrompt string
	Quality       string
	Size          string
	Background    string
	OutputFormat  string
	Action        string
	ExpiresAt     *time.Time

	ZIndex          *int            `json:",omitempty"`
	LayerRole       string          `json:",omitempty"`
	BoundingBox     json.RawMessage `json:",omitempty"`
	TextRecognition json.RawMessage `json:",omitempty"`
}

type ReasoningContent struct {
	Text         string
	Signature    string
	RedactedData string
	// SignatureNamespace identifies the provider family for Signature and RedactedData.
	SignatureNamespace string `json:",omitempty"`

	Summary []string

	EncryptedContent string
}

const ReasoningBoundProtocolField = "provider.reasoning.bound_protocol"

const ReasoningNativeItemField = "provider.reasoning.native_item"

// VisibleText handles visible text.
func (r *ReasoningContent) VisibleText() string {
	if r == nil {
		return ""
	}
	if r.Text != "" {
		return r.Text
	}
	parts := make([]string, 0, len(r.Summary))
	for _, part := range r.Summary {
		if strings.TrimSpace(part) != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "\n")
}

type VideoContent struct {
	URL string

	Data string

	MediaType      string
	Width          int64
	Height         int64
	DurationMillis int64
	FPS            int64

	HasAudio  *bool
	ExpiresAt *time.Time
}

type Model3DContent struct {
	URL       string
	Data      string
	MediaType string
	Format    string

	FaceCount int64
	ExpiresAt *time.Time
}

type DocumentContent struct {
	URL string

	Data string

	MediaType string

	Name string

	FileID string

	DecodedLength int
}

type Tool struct {
	Type        string
	Name        string
	Description string
	Parameters  map[string]any
	Config      map[string]any

	Tools []Tool `json:",omitempty"`

	ProviderScopedFields map[string]any `json:",omitempty"`
}

type ToolCall struct {
	ID        string
	Name      string
	Arguments string // JSON string

	Namespace string `json:",omitempty"`

	Freeform bool   `json:",omitempty"`
	Input    string `json:",omitempty"`

	Signature string `json:",omitempty"`
}

// NewFreeformToolCall constructs and initializes a freeform tool call.
func NewFreeformToolCall(id, name, namespace, input string) *ToolCall {
	return &ToolCall{ID: id, Name: name, Namespace: namespace, Freeform: true, Input: input, Arguments: FreeformToolArguments(input)}
}

// FreeformToolArguments handles freeform tool arguments.
func FreeformToolArguments(input string) string {
	encoded, err := json.Marshal(map[string]string{FreeformToolInputKey: input})
	if err != nil {
		panic(err)
	}
	return string(encoded)
}

const FreeformToolInputKey = "input"

type ToolResult struct {
	ToolCallID string

	Content string
	IsError bool

	Parts []ContentBlock

	Freeform bool `json:",omitempty"`
}

const UnavailableToolOutputText = composite.UnavailableToolOutputText

const toolResultPartsTextSeparator = "\n"

// NewToolResult constructs and initializes a tool result.
func NewToolResult(toolCallID string, parts []ContentBlock, textSeparator string, isError bool) *ToolResult {
	result := &ToolResult{ToolCallID: toolCallID, IsError: isError}
	for _, part := range parts {
		if part.Type == ContentTypeImage || part.Type == ContentTypeDocument {
			result.Parts = parts
			result.SyncContentFromParts()
			return result
		}
	}
	texts := make([]string, 0, len(parts))
	for _, part := range parts {
		if part.Type == ContentTypeText {
			texts = append(texts, part.Text)
		}
	}
	result.Content = strings.Join(texts, textSeparator)
	return result
}

// SyncContentFromParts handles sync content from parts.
func (r *ToolResult) SyncContentFromParts() {
	if r == nil || len(r.Parts) == 0 {
		return
	}
	texts := make([]string, 0, len(r.Parts))
	for _, part := range r.Parts {
		if part.Type == ContentTypeText {
			texts = append(texts, part.Text)
		}
	}
	r.Content = strings.Join(texts, toolResultPartsTextSeparator)
}

// MediaCounts handles media counts.
func (r *ToolResult) MediaCounts() (images, documents int) {
	if r == nil {
		return 0, 0
	}
	for _, part := range r.Parts {
		switch part.Type {
		case ContentTypeImage:
			images++
		case ContentTypeDocument:
			documents++
		}
	}
	return images, documents
}

type SystemInstruction struct {
	Blocks         []ContentBlock
	NativeCarrier  string
	SourceLocation string
}

type CanonicalSession struct {
	ID string

	ConversationID     string
	PreviousResponseID string

	Store *bool
}

type CanonicalCache struct {
	PromptCacheKey       string
	PromptCacheRetention string
	ResourceID           string
}

type CanonicalResource struct {
	ID          string
	Status      string
	Timestamp   string
	OperationID string
}

type FileRef struct {
	ID       string
	Name     string
	MIMEType string
	Bytes    int64
}

type ConversionFallbackStep struct {
	Field          string
	Source         string
	Target         string
	Action         string
	SemanticChange bool
	Reason         string
}

type ConversionPolicy struct {
	DropUnknownWithWarn    bool
	PreserveProviderScoped bool
}

type FieldClass string

const (
	FieldClassPublic         FieldClass = "public"
	FieldClassProviderScoped FieldClass = "provider_scoped"
	FieldClassObserved       FieldClass = "observed"
	FieldClassSynthetic      FieldClass = "synthetic"
	FieldClassSDKUnknown     FieldClass = "sdk_unknown"
	FieldClassSensitive      FieldClass = "sensitive"
)

type FieldAuditEntry struct {
	Direction             string
	SDKType               string
	RequestFormat         string
	EndpointType          string
	Operation             string
	EndpointID            string
	WireLocation          string
	WirePath              string
	WireName              string
	MappingName           string
	Kind                  string
	ProviderScoped        bool
	FieldClass            FieldClass
	Sensitivity           string
	Redacted              bool
	Reason                string
	Extracted             bool
	PresenceKind          PresenceKind
	SensitiveValuePreview string
}

const FieldAuditKindToolArguments = "tool_arguments"

const FieldAuditKindDecodeTolerated = "decode_tolerated"

const FieldAuditKindReasoningEffortResolved = "reasoning_effort_resolved"

const FieldAuditKindThoughtSignaturePlaceholder = "thought_signature_placeholder"

const FieldAuditKindTransformed = "transformed"

// AuditReasoningEffortResolved handles audit reasoning effort resolved.
func (r *Request) AuditReasoningEffortResolved(wirePath, requested, resolved string) {
	if r == nil || requested == "" || resolved == "" || requested == resolved {
		return
	}
	r.AddFieldAudit(FieldAuditEntry{
		Direction:    "request",
		WireLocation: "json_body",
		WirePath:     wirePath,
		Kind:         FieldAuditKindReasoningEffortResolved,
		Reason:       requested + ">" + resolved,
	})
}

const (
	FieldAuditReasonToolArgumentsVerbatim = "tool_arguments_verbatim"
	FieldAuditReasonToolArgumentsWrapped  = "tool_arguments_wrapped"
)

type UnknownField struct {
	SDKType              string
	InboundRequestFormat string
	EndpointType         string
	Operation            string
	WireLocation         string
	WirePath             string
	WireName             string
	Reason               string
	Value                any
}

// DynamicValueCloner defines the interface for dynamic value cloner.
type DynamicValueCloner interface {
	CloneCanonicalValue() any
}

const (
	ReplayUnsafeDuplicateJSONKey       = "replay_unsafe_duplicate_json_key"
	ReplayUnsafeUnknownFieldTotalLimit = "replay_unsafe_unknown_field_total_limit"
)

type ExtractedMapping struct {
	MappingName string
	WirePath    string
}

type ExtractedMappings struct {
	Entries []ExtractedMapping
}

type PresenceKind string

const (
	PresenceKindNull           PresenceKind = "null"
	PresenceKindFalse          PresenceKind = "false"
	PresenceKindTrue           PresenceKind = "true"
	PresenceKindZero           PresenceKind = "zero"
	PresenceKindNonZero        PresenceKind = "non_zero"
	PresenceKindEmptyString    PresenceKind = "empty_string"
	PresenceKindNonEmptyString PresenceKind = "non_empty_string"
	PresenceKindEmptyArray     PresenceKind = "empty_array"
	PresenceKindNonEmptyArray  PresenceKind = "non_empty_array"
	PresenceKindEmptyObject    PresenceKind = "empty_object"
	PresenceKindNonEmptyObject PresenceKind = "non_empty_object"
	PresenceKindPresent        PresenceKind = "present"
)

type PresenceFact struct {
	MappingName string       `json:"mapping_name"`
	WirePath    string       `json:"wire_path"`
	Kind        PresenceKind `json:"kind"`
}

type PresenceFacts struct {
	Entries []PresenceFact `json:"entries,omitempty"`
}

// Mark handles mark.
func (p *PresenceFacts) Mark(mappingName, wirePath string, kind PresenceKind) {
	if mappingName == "" {
		return
	}
	if kind == "" {
		kind = PresenceKindPresent
	}
	for _, entry := range p.Entries {
		if entry.MappingName == mappingName && entry.WirePath == wirePath && entry.Kind == kind {
			return
		}
	}
	p.Entries = append(p.Entries, PresenceFact{MappingName: mappingName, WirePath: wirePath, Kind: kind})
}

func (p PresenceFacts) Contains(mappingName string) bool {
	for _, entry := range p.Entries {
		if entry.MappingName == mappingName {
			return true
		}
	}
	return false
}

func (p PresenceFacts) ContainsKind(mappingName string, kind PresenceKind) bool {
	for _, entry := range p.Entries {
		if entry.MappingName == mappingName && entry.Kind == kind {
			return true
		}
	}
	return false
}

// Kind handles kind.
func (p PresenceFacts) Kind(mappingName string) PresenceKind {
	for _, entry := range p.Entries {
		if entry.MappingName == mappingName {
			return entry.Kind
		}
	}
	return ""
}

// PresenceKindFromRawJSON handles presence kind from raw JSON.
func PresenceKindFromRawJSON(raw json.RawMessage) PresenceKind {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || !gjson.ValidBytes(trimmed) {
		return PresenceKindPresent
	}
	switch trimmed[0] {
	case 'n':
		return PresenceKindNull
	case 't':
		return PresenceKindTrue
	case 'f':
		return PresenceKindFalse
	case '"':
		if len(trimmed) == len(`""`) {
			return PresenceKindEmptyString
		}
		return PresenceKindNonEmptyString
	case '[':
		if gjson.GetBytes(trimmed, "#").Int() == 0 {
			return PresenceKindEmptyArray
		}
		return PresenceKindNonEmptyArray
	case '{':
		if gjson.GetBytes(trimmed, "@keys|#").Int() == 0 {
			return PresenceKindEmptyObject
		}
		return PresenceKindNonEmptyObject
	default:
		if numberIsZero(string(trimmed)) {
			return PresenceKindZero
		}
		return PresenceKindNonZero
	}
}

// PresenceKindFromValue handles presence kind from value.
func PresenceKindFromValue(value any) PresenceKind {
	switch typed := value.(type) {
	case nil:
		return PresenceKindNull
	case bool:
		if typed {
			return PresenceKindTrue
		}
		return PresenceKindFalse
	case json.Number:
		if numberIsZero(typed.String()) {
			return PresenceKindZero
		}
		return PresenceKindNonZero
	case float64:
		if typed == 0 {
			return PresenceKindZero
		}
		return PresenceKindNonZero
	case float32:
		if typed == 0 {
			return PresenceKindZero
		}
		return PresenceKindNonZero
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		if numericString(typed) == "0" {
			return PresenceKindZero
		}
		return PresenceKindNonZero
	case string:
		if typed == "" {
			return PresenceKindEmptyString
		}
		return PresenceKindNonEmptyString
	case []any:
		if len(typed) == 0 {
			return PresenceKindEmptyArray
		}
		return PresenceKindNonEmptyArray
	case map[string]any:
		if len(typed) == 0 {
			return PresenceKindEmptyObject
		}
		return PresenceKindNonEmptyObject
	default:
		return PresenceKindPresent
	}
}

func numberIsZero(value string) bool {
	value = strings.TrimSpace(value)
	switch value {
	case "", "0", "0.0", "0.00", "-0", "-0.0":
		return true
	default:
		return false
	}
}

func numericString(value any) string {
	data, _ := sonic.Marshal(value)
	return string(data)
}

func (m ExtractedMappings) Contains(mappingName string) bool {
	for _, entry := range m.Entries {
		if entry.MappingName == mappingName {
			return true
		}
	}
	return false
}

// Mark handles mark.
func (m *ExtractedMappings) Mark(mappingName, wirePath string) {
	if mappingName == "" || m.Contains(mappingName) {
		return
	}
	m.Entries = append(m.Entries, ExtractedMapping{MappingName: mappingName, WirePath: wirePath})
}

// MarkExtracted handles mark extracted.
func (r *Request) MarkExtracted(mappingName, wirePath string) {
	if r == nil {
		return
	}
	r.ExtractedMappings.Mark(mappingName, wirePath)
}

// MarkPresent handles mark present.
func (r *Request) MarkPresent(mappingName, wirePath string, kind PresenceKind) {
	if r == nil {
		return
	}
	r.MarkExtracted(mappingName, wirePath)
	r.Presence.Mark(mappingName, wirePath, kind)
}

// MarkPresentRaw handles mark present raw.
func (r *Request) MarkPresentRaw(mappingName, wirePath string, raw json.RawMessage) {
	r.MarkPresent(mappingName, wirePath, PresenceKindFromRawJSON(raw))
}

// MarkPresentValue handles mark present value.
func (r *Request) MarkPresentValue(mappingName, wirePath string, value any) {
	r.MarkPresent(mappingName, wirePath, PresenceKindFromValue(value))
}

// AddUnsafeReplayReason handles add unsafe replay reason.
func (r *Request) AddUnsafeReplayReason(reason string) {
	if r == nil || reason == "" || r.HasUnsafeReplayReason(reason) {
		return
	}
	r.UnsafeReplayReasons = append(r.UnsafeReplayReasons, reason)
}

func (r *Request) HasUnsafeReplayReason(reason string) bool {
	if r == nil || reason == "" {
		return false
	}
	for _, existing := range r.UnsafeReplayReasons {
		if existing == reason {
			return true
		}
	}
	return false
}

// ProjectSystemInstruction handles project system instruction.
func (r *Request) ProjectSystemInstruction() {
	if r == nil {
		return
	}
	blocks := append([]ContentBlock(nil), r.SystemInstruction.Blocks...)
	if len(blocks) == 0 && len(r.SystemBlocks) > 0 {
		blocks = append(blocks, r.SystemBlocks...)
	}
	if len(blocks) == 0 && (r.SystemPrompt != "" || r.SystemInstruction.NativeCarrier != "") {
		blocks = []ContentBlock{{Type: ContentTypeText, Text: r.SystemPrompt}}
	}
	if len(blocks) == 0 {
		return
	}
	if r.SystemInstruction.NativeCarrier == "" {
		r.SystemInstruction.NativeCarrier = "synthetic"
	}
	if r.SystemInstruction.SourceLocation == "" {
		r.SystemInstruction.SourceLocation = "$.system_instruction"
	}
	for _, msg := range r.Messages {
		if msg.Role == RoleSystemInstruction && msg.Synthetic {
			return
		}
	}
	projected := Message{
		Role:             RoleSystemInstruction,
		Channel:          "instruction",
		SourceRole:       string(RoleSystemInstruction),
		SourceSDKType:    r.InboundSDKType,
		SourceFormatName: r.InboundRequestFormat,
		SourceLocation:   r.SystemInstruction.SourceLocation,
		Placement:        "top_level_instruction",
		Content:          blocks,
		Synthetic:        true,
	}
	r.Messages = append([]Message{projected}, r.Messages...)
}

// AddFieldAudit handles add field audit.
func (r *Request) AddFieldAudit(entry FieldAuditEntry) {
	if r == nil {
		return
	}
	r.FieldAudit = append(r.FieldAudit, entry)
}
