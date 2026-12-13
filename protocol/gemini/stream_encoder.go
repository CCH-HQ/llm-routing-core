package gemini

import (
	"maps"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

// NewStreamEncoder constructs and initializes a stream encoder.
func (a *Adapter) NewStreamEncoder() protocol.StreamEncoder {
	return &geminiStreamEncoder{adapter: a}
}

var _ protocol.StreamEncoderFactory = (*Adapter)(nil)

type geminiStreamEncoder struct {
	adapter *Adapter

	call geminiStreamCall

	written map[string]struct{}

	grounding groundingBuilder
	text      string
}

type geminiStreamCall struct {
	open bool
	id   string
	name string
	args []byte
}

// PrepareStreamEvents handles prepare stream events.
func (e *geminiStreamEncoder) PrepareStreamEvents(evt *canonical.StreamEvent) (*protocol.PreparedStreamEvents, error) {
	working := *e
	events, err := working.encode(evt)
	if err != nil {
		return nil, err
	}
	return protocol.NewPreparedStreamEvents(events, func() { *e = working }), nil
}

func (e *geminiStreamEncoder) encode(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	if evt == nil {
		return nil, nil
	}
	if evt.RawDataPassthroughAllowed(e.adapter.Name()) && evt.RawEventType == "" {
		return e.adapter.EncodeStreamEvents(evt)
	}
	if e.observeGrounding(evt) {
		return nil, nil
	}
	tc := streamEventToolCall(evt)
	switch evt.Type {
	case canonical.StreamEventStart:
		if tc == nil {
			return nil, nil
		}
		return e.toolCall(tc)
	case canonical.StreamEventDelta, canonical.StreamEventDone:
	default:
		return e.adapter.EncodeStreamEvents(evt)
	}
	if tc == nil && !e.call.open {
		events, err := e.adapter.EncodeStreamEvents(evt)
		if err != nil || evt.Type != canonical.StreamEventDone {
			return events, err
		}
		return e.withGrounding(events)
	}

	var out []protocol.EncodedStreamEvent
	text := ""
	stop := canonical.StopReason("")
	if evt.Delta != nil {
		text = evt.Delta.Text
		stop = evt.Delta.StopReason
	}

	if text != "" || len(evt.ReasoningDelta) > 0 {
		flushed, err := e.flush()
		if err != nil {
			return nil, err
		}
		out = append(out, flushed...)
		content, err := e.adapter.EncodeStreamEvents(&canonical.StreamEvent{
			Type:           canonical.StreamEventDelta,
			Delta:          &canonical.StreamDelta{Text: text},
			ReasoningDelta: evt.ReasoningDelta,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, content...)
	}
	if tc != nil {
		calls, err := e.toolCall(tc)
		if err != nil {
			return nil, err
		}
		out = append(out, calls...)
	}
	if stop != "" || evt.Type == canonical.StreamEventDone || evt.Usage != nil {
		flushed, err := e.flush()
		if err != nil {
			return nil, err
		}
		out = append(out, flushed...)
		terminal, err := e.adapter.EncodeStreamEvents(&canonical.StreamEvent{
			Type:         evt.Type,
			Delta:        &canonical.StreamDelta{StopReason: stop},
			FinishReason: evt.FinishReason,
			Usage:        evt.Usage,
		})
		if err != nil {
			return nil, err
		}
		if evt.Type == canonical.StreamEventDone {
			if terminal, err = e.withGrounding(terminal); err != nil {
				return nil, err
			}
		}
		out = append(out, terminal...)
	}
	return out, nil
}

func (e *geminiStreamEncoder) toolCall(tc *canonical.ToolCallDelta) ([]protocol.EncodedStreamEvent, error) {
	var out []protocol.EncodedStreamEvent
	if e.call.open && tc.ID != "" && e.call.id != "" && tc.ID != e.call.id {
		flushed, err := e.flush()
		if err != nil {
			return nil, err
		}
		out = append(out, flushed...)
	}
	if !e.call.open {
		if _, done := e.written[tc.ID]; tc.Complete && tc.ID != "" && done {
			return out, nil
		}
		e.call = geminiStreamCall{open: true}
	}
	if e.call.id == "" {
		e.call.id = tc.ID
	}
	if e.call.name == "" {
		e.call.name = tc.Name
	}
	if !tc.Complete {
		e.call.args = append(e.call.args, tc.Arguments...)
		return out, nil
	}
	if tc.Arguments != "" {
		e.call.args = []byte(tc.Arguments)
	}
	flushed, err := e.flush()
	if err != nil {
		return nil, err
	}
	return append(out, flushed...), nil
}

func (e *geminiStreamEncoder) flush() ([]protocol.EncodedStreamEvent, error) {
	if !e.call.open {
		return nil, nil
	}
	candidate := geminiCandidate{}
	candidate.Content.Role = "model"
	candidate.Content.Parts = []geminiPart{{FunctionCall: &geminiFunctionCall{
		Name: e.call.name,
		Args: decodeJSONMap(string(e.call.args)),
	}}}
	data, err := sonic.Marshal(geminiResponse{Candidates: []geminiCandidate{candidate}})
	if err != nil {
		return nil, err
	}
	if e.call.id != "" {
		written := maps.Clone(e.written)
		if written == nil {
			written = map[string]struct{}{}
		}
		written[e.call.id] = struct{}{}
		e.written = written
	}
	e.call = geminiStreamCall{}
	return []protocol.EncodedStreamEvent{{Data: data}}, nil
}

func streamEventToolCall(evt *canonical.StreamEvent) *canonical.ToolCallDelta {
	if evt.Delta != nil && evt.Delta.ToolCall != nil {
		return evt.Delta.ToolCall
	}
	if len(evt.ToolCallDelta) > 0 {
		return &evt.ToolCallDelta[0]
	}
	return nil
}
