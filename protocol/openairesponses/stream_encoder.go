// Package openairesponses provides openairesponses primitives.
package openairesponses

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

// NewStreamEncoder constructs and initializes a stream encoder.
func (a *Adapter) NewStreamEncoder() protocol.StreamEncoder {
	return newStreamEncoder()
}

func newStreamEncoder() *streamEncoder {
	return &streamEncoder{
		responseID: "resp_" + uuid.New().String(),
		createdAt:  float64(time.Now().Unix()),
		model:      "",
	}
}

// SetResponseID handles set response ID.
func (e *streamEncoder) SetResponseID(id string) {
	if e == nil || id == "" || e.createdEmitted {
		return
	}
	e.responseID = id
	e.responseIDOverridden = true
}

// SetManagedIdentity handles set managed identity.
func (e *streamEncoder) SetManagedIdentity() {
	if e == nil || !e.responseIDOverridden {
		return
	}
	e.managedIdentity = true
}

// SetPreviousResponseID handles set previous response ID.
func (e *streamEncoder) SetPreviousResponseID(id string) {
	if e == nil || id == "" || e.createdEmitted {
		return
	}
	e.previousResponseID = id
}

// SetClientRequest handles set client request.
func (e *streamEncoder) SetClientRequest(req *canonical.Request) {
	if e == nil || req == nil {
		return
	}
	e.toolTargets = canonical.NamespaceToolTargets(canonical.DeclaredTools(req))
}

func (e *streamEncoder) functionIdentity(call *canonical.ToolCallDelta) (name, namespace string) {
	name = strings.TrimSpace(call.Name)
	namespace = strings.TrimSpace(call.Namespace)
	if namespace != "" {
		return name, namespace
	}
	if target, ok := e.toolTargets[name]; ok {
		return target.Name, target.Namespace
	}
	return name, ""
}

type streamEncoder struct {
	sequence int64

	// stream identity
	responseID string
	createdAt  float64
	model      string

	responseIDOverridden bool

	previousResponseID string

	managedIdentity bool

	// opened is set once OpenStream wrote the opening events: the session owns the response identity from then on.
	opened bool

	rawItemIDs rawItemIDs

	createdEmitted bool

	terminalEmitted bool

	current *streamItemState

	pendingStopReason canonical.StopReason
	pendingUsage      *canonical.Usage

	nextOutputIndex int

	outputsSnapshot []any

	webSearchItemID      string
	webSearchOutputIndex int

	toolTargets map[string]canonical.ToolIdentity
}

type streamItemKind int

const (
	streamItemNone streamItemKind = iota
	streamItemMessage
	streamItemFunctionCall
	streamItemReasoning
)

type streamItemState struct {
	kind        streamItemKind
	itemID      string
	outputIndex int
	// message item
	textBuffer strings.Builder
	textOpened bool

	annotations []any
	// function_call item
	functionCallID    string
	functionName      string
	functionNamespace string
	argsBuffer        strings.Builder
	argsAdded         bool
	// reasoning item
	reasoningBuffer strings.Builder
	reasoningAdded  bool
}

func (e *streamEncoder) nextSeq() int64 {
	n := e.sequence
	e.sequence++
	return n
}

func emit(name string, payload map[string]any) (protocol.EncodedStreamEvent, error) {
	data, err := sonic.Marshal(payload)
	if err != nil {
		return protocol.EncodedStreamEvent{}, err
	}
	return protocol.EncodedStreamEvent{EventName: name, Data: data}, nil
}

// PrepareStreamEvents handles prepare stream events.
func (e *streamEncoder) PrepareStreamEvents(evt *canonical.StreamEvent) (*protocol.PreparedStreamEvents, error) {
	working := e.clone()
	workingEvent := cloneStreamEventForEncoding(evt)
	events, err := working.encodeStreamEvents(workingEvent)
	if err != nil {
		return nil, err
	}
	return protocol.NewPreparedStreamEvents(events, func() {
		e.replaceFrom(working)
		commitEncodedEventIdentity(evt, workingEvent)
	}), nil
}

func (e *streamEncoder) encodeStreamEvents(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	if evt == nil {
		return nil, nil
	}
	if evt.RawDataPassthroughAllowed("openairesponses") &&
		(strings.HasPrefix(evt.RawEventType, "response.") || evt.RawEventType == "error") {
		if e.SuppressRawStreamFrame(evt.RawEventType, evt.RawData) {
			return nil, nil
		}
		data, err := e.rewriteRawIdentity(evt.RawData)
		if err != nil {
			return nil, err
		}
		if data, err = e.renumberOpenedFrame(data); err != nil {
			return nil, err
		}
		if data, _, err = FillStreamFrameUsage(evt.RawEventType, data); err != nil {
			return nil, err
		}
		e.noteRawEvent(evt.RawEventType, data)
		return []protocol.EncodedStreamEvent{{EventName: evt.RawEventType, Data: data}}, nil
	}

	if evt.Model != "" && e.model == "" {
		e.model = evt.Model
	}

	switch evt.Type {
	case canonical.StreamEventStart:
		return e.handleStart(evt)
	case canonical.StreamEventDelta:
		return e.handleDelta(evt)
	case canonical.StreamEventDone:
		return e.handleDone(evt)
	case canonical.StreamEventError:
		return e.handleError(evt)
	case canonical.StreamEventPing:

		return nil, nil
	default:
		return nil, nil
	}
}

func (e *streamEncoder) clone() *streamEncoder {
	if e == nil {
		return &streamEncoder{}
	}
	cloned := *e
	cloned.pendingUsage = cloneUsage(e.pendingUsage)
	cloned.outputsSnapshot = append([]any(nil), e.outputsSnapshot...)
	cloned.current = cloneStreamItemState(e.current)
	return &cloned
}

func (e *streamEncoder) replaceFrom(next *streamEncoder) {
	if e == nil || next == nil {
		return
	}
	*e = *next
}

func cloneStreamItemState(item *streamItemState) *streamItemState {
	if item == nil {
		return nil
	}
	cloned := &streamItemState{
		kind:              item.kind,
		itemID:            item.itemID,
		outputIndex:       item.outputIndex,
		textOpened:        item.textOpened,
		functionCallID:    item.functionCallID,
		functionName:      item.functionName,
		functionNamespace: item.functionNamespace,
		argsAdded:         item.argsAdded,
		reasoningAdded:    item.reasoningAdded,
		annotations:       append([]any(nil), item.annotations...),
	}
	cloned.textBuffer.WriteString(item.textBuffer.String())
	cloned.argsBuffer.WriteString(item.argsBuffer.String())
	cloned.reasoningBuffer.WriteString(item.reasoningBuffer.String())
	return cloned
}

func cloneStreamEventForEncoding(evt *canonical.StreamEvent) *canonical.StreamEvent {
	if evt == nil {
		return nil
	}
	cloned := *evt
	if evt.Delta != nil {
		deltaCopy := *evt.Delta
		if evt.Delta.ToolCall != nil {
			toolCopy := *evt.Delta.ToolCall
			deltaCopy.ToolCall = &toolCopy
		}
		cloned.Delta = &deltaCopy
	}
	cloned.ToolCallDelta = append([]canonical.ToolCallDelta(nil), evt.ToolCallDelta...)
	return &cloned
}

func commitEncodedEventIdentity(target, encoded *canonical.StreamEvent) {
	if target == nil || encoded == nil {
		return
	}
	target.ItemID = encoded.ItemID
	if target.Delta != nil && target.Delta.ToolCall != nil &&
		encoded.Delta != nil && encoded.Delta.ToolCall != nil {
		target.Delta.ToolCall.ID = encoded.Delta.ToolCall.ID
	}
	for i := range target.ToolCallDelta {
		if i < len(encoded.ToolCallDelta) {
			target.ToolCallDelta[i].ID = encoded.ToolCallDelta[i].ID
		}
	}
}

func (e *streamEncoder) rewriteRawIdentity(raw []byte) ([]byte, error) {
	if e == nil || (!e.responseIDOverridden && !e.opened) || len(raw) == 0 {
		return raw, nil
	}
	if e.rawItemIDs == nil {
		e.rawItemIDs = rawItemIDs{}
	}
	return patchManagedStreamFrame(raw, e.responseID, e.previousResponseID, e.rawItemIDs)
}

// RewriteRawStreamFrame handles rewrite raw stream frame.
func (e *streamEncoder) RewriteRawStreamFrame(eventType string, raw []byte) ([]byte, []string, error) {
	if e == nil {
		return raw, nil, nil
	}
	out := raw
	if e.managedIdentity || e.opened {
		var err error
		if out, err = e.rewriteRawIdentity(raw); err != nil {
			return nil, nil, err
		}
		if out, err = e.renumberOpenedFrame(out); err != nil {
			return nil, nil, err
		}
	}
	return FillStreamFrameUsage(eventType, out)
}

var _ protocol.RawStreamFrameRewriter = (*streamEncoder)(nil)

// ObserveRawStreamFrame handles observe raw stream frame.
func (e *streamEncoder) ObserveRawStreamFrame(eventType string, data []byte) {
	if e == nil {
		return
	}
	if id := gjson.GetBytes(data, "response.id"); !e.managedIdentity && !e.opened && id.Type == gjson.String && id.String() != "" {
		e.responseID = id.String()
		e.responseIDOverridden = false
	}
	if model := gjson.GetBytes(data, "response.model"); model.Type == gjson.String && model.String() != "" && e.model == "" {
		e.model = model.String()
	}
	e.noteRawEvent(eventType, data)
}

var _ protocol.RawStreamFrameObserver = (*streamEncoder)(nil)

func (e *streamEncoder) noteRawEvent(eventType string, raw []byte) {
	if e == nil {
		return
	}

	if sequence := gjson.GetBytes(raw, "sequence_number"); sequence.Exists() && sequence.Type == gjson.Number {
		next := sequence.Int() + 1
		if next > e.sequence {
			e.sequence = next
		}
	}
	if eventType != "" {
		e.createdEmitted = true
	}
	switch eventType {
	case "response.completed", "response.incomplete", "response.failed", "error":
		e.terminalEmitted = true
	}
}

func (e *streamEncoder) handleStart(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	out := make([]protocol.EncodedStreamEvent, 0, 2)

	if !e.createdEmitted {
		created, err := emit("response.created", map[string]any{
			"type":            "response.created",
			"sequence_number": e.nextSeq(),
			"response":        e.responseSkeleton("in_progress", nil),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, created)
		e.createdEmitted = true
	}

	if evt.Delta != nil && evt.Delta.ToolCall != nil {

		closed, err := e.flushCurrentItem("completed")
		if err != nil {
			return nil, err
		}
		out = append(out, closed...)

		fnName, fnNS := e.functionIdentity(evt.Delta.ToolCall)
		item := &streamItemState{
			kind:              streamItemFunctionCall,
			itemID:            "fc_" + uuid.New().String(),
			outputIndex:       e.nextOutputIndex,
			functionCallID:    strings.TrimSpace(evt.Delta.ToolCall.ID),
			functionName:      fnName,
			functionNamespace: fnNS,
		}
		if item.functionCallID == "" {
			item.functionCallID = "call_" + uuid.New().String()
		}
		e.current = item
		e.nextOutputIndex++

		added, err := emit("response.output_item.added", map[string]any{
			"type":            "response.output_item.added",
			"sequence_number": e.nextSeq(),
			"output_index":    item.outputIndex,
			"item":            e.functionCallItem(item, "in_progress"),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, added)
		item.argsAdded = true

		e.stampEventItemID(evt)
		e.stampEventToolCallID(evt)
	}

	return out, nil
}

func (e *streamEncoder) handleDelta(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {

	if hasCompactionItems(evt) {
		return e.handleCompactionItems(evt)
	}

	if isTerminalMetadata(evt) {
		if evt.Delta != nil && evt.Delta.StopReason != "" {
			e.pendingStopReason = evt.Delta.StopReason
		} else if evt.FinishReason != "" {
			e.pendingStopReason = canonical.StopReason(evt.FinishReason)
		}
		if evt.Usage != nil {
			e.pendingUsage = cloneUsage(evt.Usage)
		}
		return nil, nil
	}

	if hasServerToolBlocks(evt) {
		return e.handleServerTool(evt)
	}
	if len(evt.Citations) > 0 && (evt.Delta == nil || evt.Delta.Text == "") && len(evt.ContentDelta) == 0 {
		return e.handleCitations(evt)
	}

	if evt.Delta == nil && len(evt.ContentDelta) == 0 && len(evt.ToolCallDelta) == 0 && len(evt.ReasoningDelta) == 0 {
		return nil, nil
	}

	if len(evt.ReasoningDelta) > 0 {
		out, err := e.handleReasoningDelta(evt)
		e.stampEventItemID(evt)
		return out, err
	}
	if evt.Delta != nil && evt.Delta.ToolCall != nil {
		out, err := e.handleToolCallDelta(evt)
		e.stampEventItemID(evt)
		e.stampEventToolCallID(evt)
		return out, err
	}
	if evt.Delta != nil && evt.Delta.Text != "" {
		out, err := e.handleTextDelta(evt)
		e.stampEventItemID(evt)
		return out, err
	}

	if len(evt.ContentDelta) > 0 {
		text := collectText(evt.ContentDelta)
		if text != "" {
			cloned := *evt
			cloned.Delta = &canonical.StreamDelta{Text: text}
			out, err := e.handleTextDelta(&cloned)

			e.stampEventItemID(evt)
			return out, err
		}
	}
	return nil, nil
}

func (e *streamEncoder) stampEventItemID(evt *canonical.StreamEvent) {
	if evt == nil || e.current == nil {
		return
	}
	evt.ItemID = e.current.itemID
}

func (e *streamEncoder) stampEventToolCallID(evt *canonical.StreamEvent) {
	if evt == nil {
		return
	}
	item := e.current
	if item == nil || item.kind != streamItemFunctionCall || item.functionCallID == "" {
		return
	}
	if evt.Delta != nil && evt.Delta.ToolCall != nil && strings.TrimSpace(evt.Delta.ToolCall.ID) == "" {
		evt.Delta.ToolCall.ID = item.functionCallID
	}
	for i := range evt.ToolCallDelta {
		if strings.TrimSpace(evt.ToolCallDelta[i].ID) == "" {
			evt.ToolCallDelta[i].ID = item.functionCallID
		}
	}
}

func (e *streamEncoder) handleTextDelta(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {

	out, err := e.ensureCreated()
	if err != nil {
		return nil, err
	}

	if e.current != nil && e.current.kind != streamItemMessage {
		closed, ferr := e.flushCurrentItem("completed")
		if ferr != nil {
			return nil, ferr
		}
		out = append(out, closed...)
	}

	item := e.ensureMessageItem()

	if !item.textOpened {
		added, err := emit("response.output_item.added", map[string]any{
			"type":            "response.output_item.added",
			"sequence_number": e.nextSeq(),
			"output_index":    item.outputIndex,
			"item":            e.messageItem(item, "in_progress"),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, added)

		partAdded, err := emit("response.content_part.added", map[string]any{
			"type":            "response.content_part.added",
			"sequence_number": e.nextSeq(),
			"item_id":         item.itemID,
			"output_index":    item.outputIndex,
			"content_index":   0,
			"part": map[string]any{
				"type":        "output_text",
				"text":        "",
				"annotations": []any{},
			},
		})
		if err != nil {
			return nil, err
		}
		out = append(out, partAdded)
		item.textOpened = true
	}

	delta := evt.Delta.Text
	item.textBuffer.WriteString(delta)

	deltaEvent, err := emit("response.output_text.delta", map[string]any{
		"type":            "response.output_text.delta",
		"sequence_number": e.nextSeq(),
		"item_id":         item.itemID,
		"output_index":    item.outputIndex,
		"content_index":   0,
		"delta":           delta,
		"logprobs":        []any{},
	})
	if err != nil {
		return nil, err
	}
	out = append(out, deltaEvent)
	return out, nil
}

func (e *streamEncoder) handleToolCallDelta(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	out, err := e.ensureCreated()
	if err != nil {
		return nil, err
	}

	tc := evt.Delta.ToolCall

	item := e.current

	if item != nil && item.kind == streamItemFunctionCall {
		if newID := strings.TrimSpace(tc.ID); newID != "" && newID != item.functionCallID {
			item = nil
		}
	}
	if item == nil || item.kind != streamItemFunctionCall {

		closed, ferr := e.flushCurrentItem("completed")
		if ferr != nil {
			return nil, ferr
		}
		out = append(out, closed...)

		fnName, fnNS := e.functionIdentity(tc)
		item = &streamItemState{
			kind:              streamItemFunctionCall,
			itemID:            "fc_" + uuid.New().String(),
			outputIndex:       e.nextOutputIndex,
			functionCallID:    strings.TrimSpace(tc.ID),
			functionName:      fnName,
			functionNamespace: fnNS,
		}
		if item.functionCallID == "" {
			item.functionCallID = "call_" + uuid.New().String()
		}
		e.current = item
		e.nextOutputIndex++
	}
	if !item.argsAdded {

		added, ferr := emit("response.output_item.added", map[string]any{
			"type":            "response.output_item.added",
			"sequence_number": e.nextSeq(),
			"output_index":    item.outputIndex,
			"item":            e.functionCallItem(item, "in_progress"),
		})
		if ferr != nil {
			return nil, ferr
		}
		out = append(out, added)
		item.argsAdded = true
	}

	if tc.Complete && item.argsBuffer.Len() > 0 {
		if tc.Arguments != "" && tc.Arguments != item.argsBuffer.String() {
			item.argsBuffer.Reset()
			item.argsBuffer.WriteString(tc.Arguments)
		}
		return out, nil
	}

	if tc.Arguments != "" {
		item.argsBuffer.WriteString(tc.Arguments)
	}

	if tc.Arguments == "" {
		return out, nil
	}
	deltaEvent, err := emit("response.function_call_arguments.delta", map[string]any{
		"type":            "response.function_call_arguments.delta",
		"sequence_number": e.nextSeq(),
		"item_id":         item.itemID,
		"output_index":    item.outputIndex,
		"delta":           tc.Arguments,
	})
	if err != nil {
		return nil, err
	}
	out = append(out, deltaEvent)
	return out, nil
}

func (e *streamEncoder) handleReasoningDelta(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	out, err := e.ensureCreated()
	if err != nil {
		return nil, err
	}
	text := collectText(evt.ReasoningDelta)
	if text == "" {
		return out, nil
	}

	item := e.current
	if item == nil || item.kind != streamItemReasoning {
		closed, ferr := e.flushCurrentItem("completed")
		if ferr != nil {
			return nil, ferr
		}
		out = append(out, closed...)
		item = &streamItemState{
			kind:        streamItemReasoning,
			itemID:      "rs_" + uuid.New().String(),
			outputIndex: e.nextOutputIndex,
		}
		e.current = item
		e.nextOutputIndex++
	}
	if !item.reasoningAdded {
		added, ferr := emit("response.output_item.added", map[string]any{
			"type":            "response.output_item.added",
			"sequence_number": e.nextSeq(),
			"output_index":    item.outputIndex,
			"item":            e.reasoningItem(item, "in_progress"),
		})
		if ferr != nil {
			return nil, ferr
		}
		out = append(out, added)
		item.reasoningAdded = true
	}
	item.reasoningBuffer.WriteString(text)
	deltaEvent, err := emit("response.reasoning_text.delta", map[string]any{
		"type":            "response.reasoning_text.delta",
		"sequence_number": e.nextSeq(),
		"item_id":         item.itemID,
		"output_index":    item.outputIndex,
		"content_index":   0,
		"delta":           text,
	})
	if err != nil {
		return nil, err
	}
	out = append(out, deltaEvent)
	return out, nil
}

func (e *streamEncoder) handleDone(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	if e.terminalEmitted {
		return nil, nil
	}
	var out []protocol.EncodedStreamEvent

	if evt.Delta != nil && (evt.Delta.Text != "" || evt.Delta.ToolCall != nil) {
		items, err := e.handleDelta(evt)
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
	}
	created, err := e.ensureCreated()
	if err != nil {
		return nil, err
	}
	out = append(out, created...)

	if evt.Usage != nil {
		e.pendingUsage = cloneUsage(evt.Usage)
	}
	if e.pendingStopReason == "" {
		if evt.Delta != nil && evt.Delta.StopReason != "" {
			e.pendingStopReason = evt.Delta.StopReason
		} else if evt.FinishReason != "" {
			e.pendingStopReason = canonical.StopReason(evt.FinishReason)
		} else {
			e.pendingStopReason = canonical.StopReasonEnd
		}
	}

	terminalEvent := "response.completed"
	status := "completed"
	itemStatus := "completed"
	if e.pendingStopReason == canonical.StopReasonMaxTokens {
		terminalEvent = "response.incomplete"
		status = "incomplete"
		itemStatus = "incomplete"
	}

	closed, err := e.flushCurrentItem(itemStatus)
	if err != nil {
		return nil, err
	}
	out = append(out, closed...)

	// response.completed / response.incomplete
	skeleton := e.responseSkeleton(status, e.completedOutputs())
	if status == "incomplete" {
		skeleton["incomplete_details"] = map[string]any{"reason": "max_output_tokens"}
	}
	terminal, err := emit(terminalEvent, map[string]any{
		"type":            terminalEvent,
		"sequence_number": e.nextSeq(),
		"response":        skeleton,
	})
	if err != nil {
		return nil, err
	}
	out = append(out, terminal)
	e.terminalEmitted = true
	return out, nil
}

func (e *streamEncoder) handleError(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	if e.terminalEmitted {
		return nil, nil
	}
	out := make([]protocol.EncodedStreamEvent, 0, 4)

	closed, err := e.flushCurrentItem("incomplete")
	if err != nil {
		return nil, err
	}
	out = append(out, closed...)

	resp := e.responseSkeleton("failed", e.completedOutputs())
	streamErr := canonical.StreamError{}
	if evt.Error != nil {
		streamErr = *evt.Error
	}
	resp["error"] = map[string]any{
		"code":    firstString(streamErr.Code, streamErr.Type, "server_error"),
		"message": firstString(streamErr.Message, "responses stream failed"),
	}
	failed, err := emit("response.failed", map[string]any{
		"type":            "response.failed",
		"sequence_number": e.nextSeq(),
		"response":        resp,
	})
	if err != nil {
		return nil, err
	}
	out = append(out, failed)
	e.terminalEmitted = true
	return out, nil
}

func (e *streamEncoder) ensureCreated() ([]protocol.EncodedStreamEvent, error) {
	if e.createdEmitted {
		return nil, nil
	}
	created, err := emit("response.created", map[string]any{
		"type":            "response.created",
		"sequence_number": e.nextSeq(),
		"response":        e.responseSkeleton("in_progress", nil),
	})
	if err != nil {
		return nil, err
	}
	e.createdEmitted = true
	return []protocol.EncodedStreamEvent{created}, nil
}

func (e *streamEncoder) ensureMessageItem() *streamItemState {
	if e.current != nil && e.current.kind == streamItemMessage {
		return e.current
	}
	item := &streamItemState{
		kind:        streamItemMessage,
		itemID:      "msg_" + uuid.New().String(),
		outputIndex: e.nextOutputIndex,
	}
	e.current = item
	e.nextOutputIndex++
	return item
}

func (e *streamEncoder) flushCurrentItem(status string) ([]protocol.EncodedStreamEvent, error) {
	item := e.current
	if item == nil {
		return nil, nil
	}
	e.snapshotCurrentItem(status)
	out := make([]protocol.EncodedStreamEvent, 0, 4)

	switch item.kind {
	case streamItemMessage:
		if !item.textOpened {

			e.current = nil
			return nil, nil
		}
		fullText := item.textBuffer.String()
		textDone, err := emit("response.output_text.done", map[string]any{
			"type":            "response.output_text.done",
			"sequence_number": e.nextSeq(),
			"item_id":         item.itemID,
			"output_index":    item.outputIndex,
			"content_index":   0,
			"text":            fullText,
			"logprobs":        []any{},
		})
		if err != nil {
			return nil, err
		}
		out = append(out, textDone)

		partDone, err := emit("response.content_part.done", map[string]any{
			"type":            "response.content_part.done",
			"sequence_number": e.nextSeq(),
			"item_id":         item.itemID,
			"output_index":    item.outputIndex,
			"content_index":   0,
			"part": map[string]any{
				"type":        "output_text",
				"text":        fullText,
				"annotations": itemAnnotations(item),
			},
		})
		if err != nil {
			return nil, err
		}
		out = append(out, partDone)

		itemDone, err := emit("response.output_item.done", map[string]any{
			"type":            "response.output_item.done",
			"sequence_number": e.nextSeq(),
			"output_index":    item.outputIndex,
			"item":            e.messageItemWithText(item, status, fullText),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, itemDone)

	case streamItemFunctionCall:
		if !item.argsAdded {

			e.current = nil
			return nil, nil
		}
		fullArgs := item.argsBuffer.String()
		argsDone, err := emit("response.function_call_arguments.done", map[string]any{
			"type":            "response.function_call_arguments.done",
			"sequence_number": e.nextSeq(),
			"item_id":         item.itemID,
			"output_index":    item.outputIndex,
			"name":            item.functionName,
			"arguments":       fullArgs,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, argsDone)

		itemDone, err := emit("response.output_item.done", map[string]any{
			"type":            "response.output_item.done",
			"sequence_number": e.nextSeq(),
			"output_index":    item.outputIndex,
			"item":            e.functionCallItemWithArgs(item, status, fullArgs),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, itemDone)

	case streamItemReasoning:
		if !item.reasoningAdded {
			e.current = nil
			return nil, nil
		}
		fullText := item.reasoningBuffer.String()
		reasoningDone, err := emit("response.reasoning_text.done", map[string]any{
			"type":            "response.reasoning_text.done",
			"sequence_number": e.nextSeq(),
			"item_id":         item.itemID,
			"output_index":    item.outputIndex,
			"content_index":   0,
			"text":            fullText,
		})
		if err != nil {
			return nil, err
		}
		out = append(out, reasoningDone)

		itemDone, err := emit("response.output_item.done", map[string]any{
			"type":            "response.output_item.done",
			"sequence_number": e.nextSeq(),
			"output_index":    item.outputIndex,
			"item":            e.reasoningItemFinal(item, status, fullText),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, itemDone)
	}

	e.current = nil
	return out, nil
}

func (e *streamEncoder) completedOutputs() []any {
	return append([]any(nil), e.outputsSnapshot...)
}

func (e *streamEncoder) snapshotCurrentItem(status string) {
	item := e.current
	if item == nil {
		return
	}
	switch item.kind {
	case streamItemMessage:
		if !item.textOpened {
			return
		}
		e.outputsSnapshot = append(e.outputsSnapshot, e.messageItemWithText(item, status, item.textBuffer.String()))
	case streamItemFunctionCall:
		if !item.argsAdded {
			return
		}
		e.outputsSnapshot = append(e.outputsSnapshot, e.functionCallItemWithArgs(item, status, item.argsBuffer.String()))
	case streamItemReasoning:
		if !item.reasoningAdded {
			return
		}
		e.outputsSnapshot = append(e.outputsSnapshot, e.reasoningItemFinal(item, status, item.reasoningBuffer.String()))
	}
}

func (e *streamEncoder) messageItem(item *streamItemState, status string) map[string]any {
	return map[string]any{
		"id":      item.itemID,
		"type":    "message",
		"role":    "assistant",
		"status":  status,
		"content": []any{},
	}
}

func (e *streamEncoder) messageItemWithText(item *streamItemState, status, text string) map[string]any {
	return map[string]any{
		"id":     item.itemID,
		"type":   "message",
		"role":   "assistant",
		"status": status,
		"content": []any{
			map[string]any{
				"type":        "output_text",
				"text":        text,
				"annotations": itemAnnotations(item),
			},
		},
	}
}

func itemAnnotations(item *streamItemState) []any {
	if len(item.annotations) == 0 {
		return []any{}
	}
	return append([]any(nil), item.annotations...)
}

func (e *streamEncoder) functionCallItem(item *streamItemState, status string) map[string]any {
	return e.functionCallItemWithArgs(item, status, "")
}

func (e *streamEncoder) functionCallItemWithArgs(item *streamItemState, status, args string) map[string]any {
	out := map[string]any{
		"id":        item.itemID,
		"type":      "function_call",
		"call_id":   item.functionCallID,
		"name":      item.functionName,
		"arguments": args,
		"status":    status,
	}
	if item.functionNamespace != "" {
		out["namespace"] = item.functionNamespace
	}
	return out
}

func (e *streamEncoder) reasoningItem(item *streamItemState, status string) map[string]any {
	return map[string]any{
		"id":      item.itemID,
		"type":    "reasoning",
		"status":  status,
		"summary": []any{},
		"content": []any{},
	}
}

func (e *streamEncoder) reasoningItemFinal(item *streamItemState, status, text string) map[string]any {
	return map[string]any{
		"id":      item.itemID,
		"type":    "reasoning",
		"status":  status,
		"summary": []any{},
		"content": []any{
			map[string]any{
				"type": "reasoning_text",
				"text": text,
			},
		},
	}
}

func (e *streamEncoder) responseSkeleton(status string, output []any) map[string]any {
	resp := map[string]any{
		"id":                  e.responseID,
		"object":              "response",
		"status":              status,
		"created_at":          e.createdAt,
		"model":               e.model,
		"output":              outputOrEmpty(output),
		"parallel_tool_calls": true,
		"tools":               []any{},
		"tool_choice":         "auto",
		"temperature":         nil,
		"top_p":               nil,
		"max_output_tokens":   nil,
		"metadata":            map[string]any{},
		"instructions":        nil,
	}

	if e.previousResponseID != "" {
		resp["previous_response_id"] = e.previousResponseID
	}
	if status == "completed" || status == "failed" || status == "incomplete" {

		var usage canonical.Usage
		if e.pendingUsage != nil {
			usage = *e.pendingUsage
		}
		resp["usage"] = ResponseUsageObject(usage)
	}
	return resp
}

// ResponseUsageObject handles response usage object.
func ResponseUsageObject(usage canonical.Usage) map[string]any {
	return map[string]any{
		"input_tokens":  usage.InputTokens,
		"output_tokens": usage.OutputTokens,
		"total_tokens":  totalResponseUsage(usage),
		"input_tokens_details": map[string]any{
			"cached_tokens":      usage.CacheReadTokens,
			"cache_write_tokens": usage.CacheWriteTokens,
		},
		"output_tokens_details": map[string]any{
			"reasoning_tokens": usage.ReasoningTokens,
		},
	}
}

func outputOrEmpty(out []any) []any {
	if out == nil {
		return []any{}
	}
	return out
}

func hasCompactionItems(evt *canonical.StreamEvent) bool {
	for _, block := range evt.ProviderItems {
		if block.Type == canonical.ContentTypeCompaction && block.Compaction != nil {
			return true
		}
	}
	return false
}

func (e *streamEncoder) handleCompactionItems(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	out, err := e.ensureCreated()
	if err != nil {
		return nil, err
	}
	closed, err := e.flushCurrentItem("completed")
	if err != nil {
		return nil, err
	}
	out = append(out, closed...)
	for i, block := range evt.ProviderItems {
		if block.Type != canonical.ContentTypeCompaction || block.Compaction == nil {
			continue
		}
		if block.ItemID == "" {
			block.ItemID = "cmp_" + uuid.New().String()
			evt.ProviderItems[i].ItemID = block.ItemID
		}
		item, err := compactionOutputItem(block)
		if err != nil {
			return nil, err
		}
		full, err := sonic.Marshal(item)
		if err != nil {
			return nil, err
		}
		outputIndex := e.nextOutputIndex
		e.nextOutputIndex++
		added, err := emit("response.output_item.added", map[string]any{
			"type":            "response.output_item.added",
			"sequence_number": e.nextSeq(),
			"output_index":    outputIndex,
			"item":            map[string]any{"id": block.ItemID, "type": itemTypeCompaction, "encrypted_content": ""},
		})
		if err != nil {
			return nil, err
		}
		done, err := emit("response.output_item.done", map[string]any{
			"type":            "response.output_item.done",
			"sequence_number": e.nextSeq(),
			"output_index":    outputIndex,
			"item":            json.RawMessage(full),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, added, done)
		e.outputsSnapshot = append(e.outputsSnapshot, json.RawMessage(full))
	}
	return out, nil
}

func isTerminalMetadata(evt *canonical.StreamEvent) bool {
	if evt == nil || evt.Type != canonical.StreamEventDelta {
		return false
	}
	hasContent := evt.Delta != nil && (evt.Delta.Text != "" || evt.Delta.ToolCall != nil)
	if hasContent {
		return false
	}
	if len(evt.ContentDelta) > 0 || len(evt.ToolCallDelta) > 0 || len(evt.ReasoningDelta) > 0 {
		return false
	}
	hasStop := evt.Delta != nil && evt.Delta.StopReason != ""
	hasFinish := strings.TrimSpace(evt.FinishReason) != ""
	hasUsage := evt.Usage != nil
	return hasStop || hasFinish || hasUsage
}

func cloneUsage(u *canonical.Usage) *canonical.Usage {
	if u == nil {
		return nil
	}
	c := *u
	return &c
}
