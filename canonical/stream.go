package canonical

import (
	"encoding/json"
	"time"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
)

type StreamEvent struct {
	Type StreamEventType

	Delta *StreamDelta

	Usage *Usage

	CompositeUsage *composite.Usage `json:",omitempty"`

	Index int

	SourceSDKType string

	SourceProtocol string

	SourceEventName string

	ResponseID string

	ProviderResponseID string

	Model string

	ItemID string

	ContentIndex int

	OutputIndex int

	SequenceNumber int64

	Role string

	ContentDelta []ContentBlock

	ReasoningDelta []ContentBlock

	MediaDelta []ContentBlock

	ToolCallDelta []ToolCallDelta

	AudioDelta *AudioOutput `json:",omitempty"`

	Citations []Citation

	UsageDelta Usage

	FinishReason string

	RawEventType string

	RawData json.RawMessage `json:",omitempty"`

	UsageSemantics StreamUsageSemantics `json:",omitempty"`

	RawFrame []byte `json:",omitempty"`

	RawFrameComment bool `json:",omitempty"`

	RawFrameSibling bool

	UpstreamTerminal bool `json:",omitempty"`

	WireReceivedAt time.Time `json:"-"`

	Error *StreamError

	ProviderScopedFields map[string]any

	ExtractedMappings ExtractedMappings

	FieldAudit []FieldAuditEntry

	SubEvents []StreamSubEvent

	ProviderItems []ContentBlock `json:",omitempty"`
}

type StreamEventType string

const (
	StreamEventStart StreamEventType = "start"
	StreamEventDelta StreamEventType = "delta"
	StreamEventDone  StreamEventType = "done"
	StreamEventError StreamEventType = "error"
	StreamEventPing  StreamEventType = "ping"
)

type StreamDelta struct {
	Text string

	ToolCall *ToolCallDelta

	StopReason StopReason
}

type ToolCallDelta struct {
	ID        string
	Name      string
	Arguments string

	Complete bool

	Freeform  bool   `json:",omitempty"`
	Namespace string `json:",omitempty"`

	Signature string `json:",omitempty"`
}

type StreamSubEvent struct {
	Type  string
	Index int
}

const SubEventReasoningItemSnapshot = "reasoning_item_snapshot"

const StreamSourceGateway = "gateway"

const (
	SubEventServerToolStarted   = "server_tool_started"
	SubEventServerToolCompleted = "server_tool_completed"
)

const SubEventGatewayCompaction = "gateway_compaction"

func (e *StreamEvent) HasSubEvent(kind string) bool {
	if e == nil {
		return false
	}
	for _, sub := range e.SubEvents {
		if sub.Type == kind {
			return true
		}
	}
	return false
}

const SubEventBinaryDataURLText = "binary_data_url_text"

type StreamError struct {
	Type    string
	Code    string
	Message string

	BlockReason string
}

// MarkExtracted handles mark extracted.
func (e *StreamEvent) MarkExtracted(mappingName, wirePath string) {
	if e == nil {
		return
	}
	e.ExtractedMappings.Mark(mappingName, wirePath)
}

// AddFieldAudit handles add field audit.
func (e *StreamEvent) AddFieldAudit(entry FieldAuditEntry) {
	if e == nil {
		return
	}
	e.FieldAudit = append(e.FieldAudit, entry)
}

func (e *StreamEvent) RawDataPassthroughAllowed(targetProtocol string) bool {
	return e != nil && e.Type != StreamEventError && len(e.RawData) > 0 && targetProtocol != "" && e.SourceProtocol == targetProtocol
}

type StreamUsageSemantics string

const (
	StreamUsageIncremental        StreamUsageSemantics = ""
	StreamUsageCumulativeSnapshot StreamUsageSemantics = "cumulative_snapshot"
)

func (e *StreamEvent) RawFrameCoveredBySibling(targetProtocol string) bool {
	return e != nil && e.RawFrameSibling && targetProtocol != "" && e.SourceProtocol == targetProtocol
}

// MarkRawFrameSiblings handles mark raw frame siblings.
func MarkRawFrameSiblings(events []*StreamEvent) {
	if len(events) < 2 {
		return
	}
	last := events[len(events)-1]
	for _, evt := range events[:len(events)-1] {
		if evt == nil {
			continue
		}
		if len(last.RawData) == 0 {
			last.RawData = evt.RawData
			last.RawEventType = evt.RawEventType
		}
		evt.RawData = nil
		evt.RawFrameSibling = true
	}
}
