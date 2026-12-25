package openairesponses

import (
	"errors"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

var _ protocol.StreamFrameReaderFactory = (*Adapter)(nil)

var (
	responsesStreamProbe = jsonfacts.ExactNames(
		"type", "response", "item", "item_id", "response_id", "id", "model",
		"finish_reason", "stop_reason", "error", "message",
		"delta", "text", "refusal", "transcript", "arguments_delta", "arguments", "input", "code", "partial_image_b64",
		"annotation", "output_index", "call_id",
	)
	responsesStreamResponseProbe = jsonfacts.ExactNames("id", "response_id", "model")

	responsesAddedToolProbe        = jsonfacts.ExactNames("id", "call_id", "name", "function", "type", "namespace")
	responsesAddedToolFunctionSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "name", Kind: jsonfacts.KindString})
	responsesStreamTerminalSpec    = jsonfacts.NewSpec(jsonfacts.F{Name: "status", Kind: jsonfacts.KindString}, jsonfacts.F{Name: "incomplete_details", Kind: jsonfacts.KindObject}, jsonfacts.F{Name: "output", Kind: jsonfacts.KindArray})
	responsesStreamTypeSpec        = jsonfacts.NewSpec(jsonfacts.F{Name: "type", Kind: jsonfacts.KindString})
	responsesStreamOutputSpec      = jsonfacts.NewSpec(jsonfacts.F{Name: "output", Kind: jsonfacts.KindArray})
	responsesStreamIncompleteSpec  = jsonfacts.NewSpec(jsonfacts.F{Name: "incomplete_details", Kind: jsonfacts.KindObject})
	responsesFinalItemSpec         = jsonfacts.NewSpec(
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "call_id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "name", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "arguments", Kind: jsonfacts.KindStringOrContainer},
		jsonfacts.F{Name: "input", Kind: jsonfacts.KindStringOrContainer},
		jsonfacts.F{Name: "content", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "summary", Kind: jsonfacts.KindArray},
	)
	responsesFinalItemContentSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "text", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "refusal", Kind: jsonfacts.KindString},
	)
	responsesSummaryPartSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "text", Kind: jsonfacts.KindString},
	)
	responsesBillingViewSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "usage", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "output", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "tools", Kind: jsonfacts.KindArray},
	)

	responsesBillingItemSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "size", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "quality", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "result", Kind: jsonfacts.KindString},
	)
	responsesStreamFailedSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "error", Kind: jsonfacts.KindObject})
	responsesStreamErrorSpec  = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "code", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "message", Kind: jsonfacts.KindString},
	)
)

// NewStreamFrameReader constructs and initializes a stream frame reader.
func (a *Adapter) NewStreamFrameReader() protocol.StreamFrameReader {
	dec, _ := a.NewStreamDecoder().(*responsesStreamDecoder)
	return &responsesStreamFrameReader{dec: dec}
}

type responsesStreamFrameReader struct {
	dec *responsesStreamDecoder
}

type responsesFrameState struct {
	sawClientToolCall bool
	contentItems      map[string]bool
	anyContent        bool

	contentOutputs map[int]string
	contentCalls   map[string]bool

	tools      map[string]canonical.ToolCallDelta
	knownTools map[string]canonical.ToolCallDelta
}

// DecodeStreamFrame decodes stream frame from wire format.
func (r *responsesStreamFrameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return r.dec.DecodeStreamEvent(eventType, data)
}

// ReadStreamFrame handles read stream frame.
func (r *responsesStreamFrameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	if !jsonfacts.Readable(data) {
		return nil, false
	}
	root := gjson.Parse(jsonfacts.BodyView(data))
	if !root.IsObject() && root.Type != gjson.Null {
		return nil, false
	}
	probe := jsonfacts.Collect(root, responsesStreamProbe)
	rawType := eventType
	if rawType == "" {
		rawType = jsonfacts.String(probe.Get("type"))
	}
	evt, err := readResponsesStreamEnvelope(rawType, data, &probe)
	if err != nil {
		return nil, false
	}

	next := r.state()
	if err := next.advance(rawType, &probe); err != nil {
		return nil, false
	}
	r.dec.sawClientToolCall = next.sawClientToolCall
	r.dec.contentItems = next.contentItems
	r.dec.anyContent = next.anyContent
	r.dec.contentOutputs = next.contentOutputs
	r.dec.contentCalls = next.contentCalls
	for itemID, tool := range next.tools {
		r.dec.tools[itemID] = tool
	}
	if rawType == "response.completed" && next.sawClientToolCall && evt.Delta != nil && evt.Delta.StopReason == canonical.StopReasonEnd {

		evt.Delta.StopReason = canonical.StopReasonToolUse
		evt.FinishReason = string(canonical.StopReasonToolUse)
	}
	return evt, true
}

func (r *responsesStreamFrameReader) state() *responsesFrameState {
	next := &responsesFrameState{
		sawClientToolCall: r.dec.sawClientToolCall,
		anyContent:        r.dec.anyContent,
		contentItems:      make(map[string]bool, len(r.dec.contentItems)),
		contentOutputs:    make(map[int]string, len(r.dec.contentOutputs)),
		contentCalls:      make(map[string]bool, len(r.dec.contentCalls)),
		knownTools:        r.dec.tools,
	}
	for id, seen := range r.dec.contentItems {
		next.contentItems[id] = seen
	}
	for index, kind := range r.dec.contentOutputs {
		next.contentOutputs[index] = kind
	}
	for id, seen := range r.dec.contentCalls {
		next.contentCalls[id] = seen
	}
	return next
}

func (s *responsesFrameState) tool(itemID string) (canonical.ToolCallDelta, bool) {
	if tool, ok := s.tools[itemID]; ok {
		return tool, true
	}
	tool, ok := s.knownTools[itemID]
	return tool, ok
}

func (s *responsesFrameState) itemHasContent(item responsesFinalItem, outputIndex int) bool {
	if item.ID != "" && s.contentItems[item.ID] {
		return true
	}
	kind := responsesItemContentKind(item.Type)
	if kind == "" {
		return false
	}
	if outputIndex >= 0 && s.contentOutputs[outputIndex] == kind {
		return true
	}
	return kind == responsesContentTool && item.CallID != "" && s.contentCalls[item.CallID]
}

func (s *responsesFrameState) rememberAddedTool(item gjson.Result) error {
	f := jsonfacts.Collect(item, responsesAddedToolProbe)
	itemID := jsonfacts.String(f.Get("id"))
	if itemID == "" {
		return nil
	}
	name := jsonfacts.String(f.Get("name"))
	if name == "" {

		if fn := f.Get("function"); fn.IsObject() {
			ff, err := jsonfacts.Validate(fn, responsesAddedToolFunctionSpec)
			if errors.Is(err, jsonfacts.ErrDuplicateField) {
				return err
			}
			if err == nil {
				name = jsonfacts.String(ff.Get("name"))
			}
		}
	}
	if strings.TrimSpace(name) == "" {
		return nil
	}
	if s.tools == nil {
		s.tools = map[string]canonical.ToolCallDelta{}
	}
	s.tools[strings.Clone(itemID)] = canonical.ToolCallDelta{
		ID:        strings.Clone(firstString(jsonfacts.String(f.Get("call_id")), itemID)),
		Name:      strings.Clone(name),
		Namespace: strings.Clone(jsonfacts.String(f.Get("namespace"))),
		Freeform:  jsonfacts.String(f.Get("type")) == "custom_tool_call",
	}
	return nil
}

func (s *responsesFrameState) advance(rawType string, probe *jsonfacts.Fields) error {

	var events []responsesFrameContent
	switch rawType {
	case "response.output_item.added":

		if item := probe.Get("item"); item.IsObject() {
			typ := jsonfacts.Collect(item, jsonfacts.ExactNames("type"))
			if responsesClientToolCallItem(jsonfacts.String(typ.Get("type"))) {
				s.sawClientToolCall = true
			}
			if err := s.rememberAddedTool(item); err != nil {
				return err
			}
		}
	case "response.output_item.done":
		item := probe.Get("item")
		if len(item.Raw) == 0 {
			break
		}
		final, err := readResponsesFinalItem(item)
		if err != nil {
			return err
		}
		outputIndex := -1
		if index := probe.Get("output_index"); index.Exists() {
			outputIndex = rawIntValue([]byte(index.Raw))
		}
		if final.ID != "" && !s.itemHasContent(final, outputIndex) {
			events = append(events, s.synthesize(final))
		}
	case "response.completed":
		response := probe.Get("response")
		if len(response.Raw) == 0 {
			break
		}
		of, err := jsonfacts.Validate(response, responsesStreamOutputSpec)
		if err != nil {
			return err
		}
		anyBefore := s.anyContent
		index := 0
		_, err = jsonfacts.EachElement(of.Get("output"), func(item gjson.Result) error {
			outputIndex := index
			index++
			if err := jsonfacts.ObjectElement(item); err != nil {
				return err
			}
			final, err := readResponsesFinalItem(item)
			if err != nil {
				return err
			}
			if s.itemHasContent(final, outputIndex) {
				return nil
			}
			if final.ID == "" && anyBefore {
				return nil
			}
			events = append(events, s.synthesize(final))
			return nil
		})
		if err != nil {
			return err
		}
	}
	ownContent, err := responsesStreamFrameContentOf(rawType, probe)
	if err != nil {
		return err
	}
	events = append(events, ownContent)
	itemID := jsonfacts.String(probe.Get("item_id"))

	if tool, ok := s.tool(itemID); ok && tool.ID != "" {
		for i := range events {
			if events[i].isTool {
				events[i].toolID = tool.ID
			}
		}
	}

	if index := probe.Get("output_index"); index.Exists() {
		for _, evt := range events {
			if evt.kind != "" {
				s.contentOutputs[rawIntValue([]byte(index.Raw))] = evt.kind
				break
			}
		}
	}
	frameContent := false
	for _, evt := range events {
		if evt.toolArgs && evt.toolID != "" {
			s.contentCalls[strings.Clone(evt.toolID)] = true
		}
		frameContent = frameContent || evt.content
	}
	if itemID != "" && frameContent {
		s.contentItems[strings.Clone(itemID)] = true
	}
	if frameContent {
		s.anyContent = true
	}
	return nil
}

func (s *responsesFrameState) synthesize(item responsesFinalItem) responsesFrameContent {
	produced := false
	var out responsesFrameContent
	switch item.Type {
	case "message", "":
		var text strings.Builder
		for _, part := range item.Content {
			text.WriteString(part.Text)
			text.WriteString(part.Refusal)
		}
		if text.Len() > 0 {
			produced = true
			out = responsesFrameContent{content: true, kind: responsesContentMessage}
		}
	case "reasoning":
		parts := make([]responseOutputContent, 0, len(item.Content))
		for _, part := range item.Content {
			parts = append(parts, responseOutputContent{Type: part.Type, Text: part.Text})
		}
		if block, ok := buildResponsesReasoningBlock(item.ID, item.Summary, parts, ""); ok && block.Text != "" {
			produced = true
			out = responsesFrameContent{content: true, kind: responsesContentReasoning}
		}
	case "function_call", "custom_tool_call":
		if item.Name != "" {
			produced = true
			args := firstContent(string(item.Arguments), string(item.Input)) != ""
			out = responsesFrameContent{content: args, kind: kindIf(args, responsesContentTool), isTool: true, toolID: firstString(item.CallID, item.ID), toolArgs: args}
			s.sawClientToolCall = true
		}
	}
	if produced && item.ID != "" {
		s.contentItems[item.ID] = true
	}
	return out
}

func readResponsesFinalItem(item gjson.Result) (responsesFinalItem, error) {
	var out responsesFinalItem
	f, err := jsonfacts.Validate(item, responsesFinalItemSpec)
	if err != nil {
		return out, err
	}
	out.ID = strings.Clone(jsonfacts.String(f.Get("id")))
	out.Type = jsonfacts.String(f.Get("type"))
	out.CallID = jsonfacts.String(f.Get("call_id"))
	out.Name = jsonfacts.String(f.Get("name"))
	arguments, err := decodeToolArguments([]byte(f.Get("arguments").Raw))
	if err != nil {
		return out, err
	}
	input, err := decodeToolArguments([]byte(f.Get("input").Raw))
	if err != nil {
		return out, err
	}
	out.Arguments = toolCallArguments(arguments)
	out.Input = toolCallArguments(input)
	_, err = jsonfacts.EachElement(f.Get("content"), func(part gjson.Result) error {
		if err := jsonfacts.ObjectElement(part); err != nil {
			return err
		}
		pf, err := jsonfacts.Validate(part, responsesFinalItemContentSpec)
		if err != nil {
			return err
		}
		out.Content = append(out.Content, responsesFinalItemContent{
			Type:    jsonfacts.String(pf.Get("type")),
			Text:    jsonfacts.String(pf.Get("text")),
			Refusal: jsonfacts.String(pf.Get("refusal")),
		})
		return nil
	})
	if err != nil {
		return out, err
	}
	_, err = jsonfacts.EachElement(f.Get("summary"), func(part gjson.Result) error {
		if err := jsonfacts.ObjectElement(part); err != nil {
			return err
		}
		sf, err := jsonfacts.Validate(part, responsesSummaryPartSpec)
		if err != nil {
			return err
		}
		out.Summary = append(out.Summary, responseReasoningSummaryPart{Type: jsonfacts.String(sf.Get("type")), Text: jsonfacts.String(sf.Get("text"))})
		return nil
	})
	return out, err
}

type responsesFrameContent struct {
	content bool
	kind    string

	isTool bool
	toolID string

	toolArgs bool
}

func responsesStreamFrameContentOf(rawType string, probe *jsonfacts.Fields) (responsesFrameContent, error) {
	str := func(name string) string { return jsonfacts.String(probe.Get(name)) }
	text := func(value string) responsesFrameContent {
		return responsesFrameContent{content: value != "", kind: kindIf(value != "", responsesContentMessage)}
	}
	reasoning := func(value string) responsesFrameContent {
		return responsesFrameContent{content: value != "", kind: kindIf(value != "", responsesContentReasoning)}
	}
	tool := func(arguments string) responsesFrameContent {
		has := arguments != ""
		return responsesFrameContent{content: has, kind: kindIf(has, responsesContentTool), isTool: true, toolID: firstString(str("call_id"), str("item_id")), toolArgs: has}
	}
	switch rawType {
	case "response.output_text.delta", "response.refusal.delta", "response.audio.transcript.delta",
		"response.code_interpreter_call_code.delta":
		return text(str("delta")), nil
	case "response.reasoning.delta", "response.reasoning_text.delta", "response.reasoning_summary_text.delta":
		return reasoning(firstContent(str("delta"), str("text"))), nil
	case "response.function_call_arguments.delta", "response.custom_tool_call_input.delta", "response.mcp_call_arguments.delta":
		return tool(firstContent(str("delta"), str("arguments_delta"))), nil
	case "response.audio.delta":

		return responsesFrameContent{content: responsesDataURL("audio/octet-stream", str("delta")) != ""}, nil
	case "response.image_generation_call.partial_image":
		return responsesFrameContent{content: responsesDataURL("image/png", str("partial_image_b64")) != ""}, nil
	case "response.output_text.done", "response.refusal.done", "response.audio.transcript.done":
		return text(firstContent(str("text"), str("refusal"), str("transcript"))), nil
	case "response.reasoning_text.done", "response.reasoning_summary_text.done":
		return reasoning(str("text")), nil
	case "response.function_call_arguments.done", "response.custom_tool_call_input.done", "response.mcp_call_arguments.done":
		arguments, err := decodeToolArguments([]byte(probe.Get("arguments").Raw))
		if err != nil {
			return responsesFrameContent{}, err
		}
		input, err := decodeToolArguments([]byte(probe.Get("input").Raw))
		if err != nil {
			return responsesFrameContent{}, err
		}
		return tool(firstContent(arguments, input)), nil
	case "response.code_interpreter_call_code.done":
		return text(str("code")), nil
	default:
		return responsesFrameContent{}, nil
	}
}

func kindIf(ok bool, kind string) string {
	if ok {
		return kind
	}
	return ""
}

func readResponsesStreamEnvelope(rawType string, data []byte, probe *jsonfacts.Fields) (*canonical.StreamEvent, error) {
	evt := &canonical.StreamEvent{RawEventType: rawType, RawData: data, Type: canonical.StreamEventDelta}
	response := probe.Get("response")

	responseID, responseModel := "", ""
	if response.IsObject() {
		rf := jsonfacts.Collect(response, responsesStreamResponseProbe)
		responseID = firstString(jsonfacts.String(rf.Get("id")), jsonfacts.String(rf.Get("response_id")))
		responseModel = jsonfacts.String(rf.Get("model"))
	}
	evt.ResponseID = strings.Clone(firstString(jsonfacts.String(probe.Get("response_id")), jsonfacts.String(probe.Get("id")), responseID))
	evt.ProviderResponseID = evt.ResponseID
	evt.Model = strings.Clone(firstString(jsonfacts.String(probe.Get("model")), responseModel))

	switch rawType {
	case "response.created", "response.in_progress", "response.output_item.added":
		evt.Type = canonical.StreamEventStart
	case "response.output_item.done":
		evt.Type = canonical.StreamEventPing
	case "response.completed":
		stop, err := responsesStreamTerminalStop(probe)
		if err != nil {
			return nil, err
		}
		if len(response.Raw) > 0 {

			of, err := jsonfacts.Validate(response, responsesStreamOutputSpec)
			if err != nil {
				return nil, err
			}
			if _, err := jsonfacts.EachElement(of.Get("output"), func(item gjson.Result) error {
				if err := jsonfacts.ObjectElement(item); err != nil {
					return err
				}
				_, err := readResponsesFinalItem(item)
				return err
			}); err != nil {
				return nil, err
			}
		}
		usage, err := readResponsesStreamUsage(response)
		if err != nil {
			return nil, err
		}
		evt.Type = canonical.StreamEventDone
		evt.Delta = &canonical.StreamDelta{StopReason: stop}
		evt.FinishReason = string(stop)
		evt.Usage = usage
	case "response.incomplete":
		stop, err := responsesStreamIncompleteStop(response)
		if err != nil {
			return nil, err
		}
		usage, err := readResponsesStreamUsage(response)
		if err != nil {
			return nil, err
		}
		evt.Type = canonical.StreamEventDone
		evt.Delta = &canonical.StreamDelta{StopReason: stop}
		evt.FinishReason = string(stop)
		evt.Usage = usage
	case "response.failed", "error":
		streamErr, err := responsesStreamError(probe)
		if err != nil {
			return nil, err
		}
		evt.Type = canonical.StreamEventError
		evt.Error = streamErr
	case "response.output_text.delta", "response.refusal.delta", "response.audio.transcript.delta",
		"response.reasoning.delta", "response.reasoning_text.delta", "response.reasoning_summary_text.delta",
		"response.function_call_arguments.delta", "response.custom_tool_call_input.delta", "response.mcp_call_arguments.delta",
		"response.code_interpreter_call_code.delta", "response.audio.delta", "response.image_generation_call.partial_image",
		"response.output_text.done", "response.refusal.done", "response.audio.transcript.done",
		"response.reasoning_text.done", "response.reasoning_summary_text.done",
		"response.function_call_arguments.done", "response.custom_tool_call_input.done", "response.mcp_call_arguments.done",
		"response.code_interpreter_call_code.done":
		evt.Type = canonical.StreamEventDelta
	case "response.output_text.annotation.added":

		evt.Type = canonical.StreamEventPing
		if annotation := probe.Get("annotation"); len(annotation.Raw) > 0 {
			if err := jsonfacts.ObjectElement(annotation); err != nil {
				return nil, err
			}
			if _, err := jsonfacts.Validate(annotation, responsesAnnotationSpec); err != nil {
				return nil, err
			}
		}
	default:
		evt.Type = canonical.StreamEventPing
	}
	if rawType == "response.output_item.done" {
		if item := probe.Get("item"); len(item.Raw) > 0 {

			if _, err := readResponsesFinalItem(item); err != nil {
				return nil, err
			}
		}
	}
	return evt, nil
}

func responsesStreamTerminalStop(probe *jsonfacts.Fields) (canonical.StopReason, error) {
	reason := jsonfacts.String(probe.Get("finish_reason"))
	if reason == "" {
		reason = jsonfacts.String(probe.Get("stop_reason"))
	}
	if reason != "" {
		return mapResponsesStopReason(strings.Clone(reason)), nil
	}
	response := probe.Get("response")
	if len(response.Raw) == 0 {
		return canonical.StopReasonEnd, nil
	}
	tf, err := jsonfacts.Validate(response, responsesStreamTerminalSpec)
	if err != nil {
		return "", err
	}
	incomplete, err := jsonfacts.Validate(tf.Get("incomplete_details"), responsesIncompleteSpec)
	if err != nil {
		return "", err
	}
	var outputTypes []string
	if _, err := jsonfacts.EachElement(tf.Get("output"), func(item gjson.Result) error {
		if err := jsonfacts.ObjectElement(item); err != nil {
			return err
		}
		itf, err := jsonfacts.Validate(item, responsesStreamTypeSpec)
		if err != nil {
			return err
		}
		outputTypes = append(outputTypes, jsonfacts.String(itf.Get("type")))
		return nil
	}); err != nil {
		return "", err
	}
	return responsesStopReason(jsonfacts.String(tf.Get("status")), jsonfacts.String(incomplete.Get("reason")), outputTypes), nil
}

func responsesStreamIncompleteStop(response gjson.Result) (canonical.StopReason, error) {
	if len(response.Raw) == 0 {
		return canonical.StopReasonEnd, nil
	}
	f, err := jsonfacts.Validate(response, responsesStreamIncompleteSpec)
	if errors.Is(err, jsonfacts.ErrDuplicateField) {
		return "", err
	}
	if err != nil {
		return canonical.StopReasonEnd, nil
	}
	details, err := jsonfacts.Validate(f.Get("incomplete_details"), responsesIncompleteSpec)
	if errors.Is(err, jsonfacts.ErrDuplicateField) {
		return "", err
	}
	if err != nil {
		return canonical.StopReasonEnd, nil
	}
	if jsonfacts.String(details.Get("reason")) == "max_output_tokens" {
		return canonical.StopReasonMaxTokens, nil
	}
	return canonical.StopReasonEnd, nil
}

func readResponsesStreamUsage(response gjson.Result) (*canonical.Usage, error) {
	if len(response.Raw) == 0 {
		return nil, nil
	}
	view, err := readResponsesBillingView(response)
	if errors.Is(err, jsonfacts.ErrDuplicateField) {
		return nil, err
	}
	if err != nil {
		return nil, nil
	}
	usage := canonicalUsageFromView(view)
	return &usage, nil
}

func readResponsesBillingView(response gjson.Result) (responsesBillingView, error) {
	var view responsesBillingView
	f, err := jsonfacts.Validate(response, responsesBillingViewSpec)
	if err != nil {
		return view, err
	}
	if view.Usage, err = readResponsesUsage(f.Get("usage")); err != nil {
		return view, err
	}
	_, err = jsonfacts.EachElement(f.Get("output"), func(item gjson.Result) error {
		if err := jsonfacts.ObjectElement(item); err != nil {
			return err
		}
		itf, err := jsonfacts.Validate(item, responsesBillingItemSpec)
		if err != nil {
			return err
		}
		view.Output = append(view.Output, responsesBillingItemOf(&itf))
		return nil
	})
	if err != nil {
		return view, err
	}
	_, err = jsonfacts.EachElement(f.Get("tools"), func(tool gjson.Result) error {
		billingTool, err := readResponsesBillingTool(tool)
		if err != nil {
			return err
		}
		view.Tools = append(view.Tools, billingTool)
		return nil
	})
	return view, err
}

func responsesStreamError(probe *jsonfacts.Fields) (*canonical.StreamError, error) {
	if response := probe.Get("response"); response.Exists() {
		f, err := jsonfacts.Validate(response, responsesStreamFailedSpec)
		if errors.Is(err, jsonfacts.ErrDuplicateField) {
			return nil, err
		}
		if err == nil {
			if errObj := f.Get("error"); errObj.IsObject() {
				ef, err := jsonfacts.Validate(errObj, responsesStreamErrorSpec)
				if errors.Is(err, jsonfacts.ErrDuplicateField) {
					return nil, err
				}
				if err == nil {
					code := jsonfacts.String(ef.Get("code"))
					return &canonical.StreamError{
						Type:    strings.Clone(firstString(jsonfacts.String(ef.Get("type")), code)),
						Code:    strings.Clone(code),
						Message: strings.Clone(jsonfacts.String(ef.Get("message"))),
					}, nil
				}
			}
		}
	}
	if errObj := probe.Get("error"); errObj.Exists() {
		ef, err := jsonfacts.Validate(errObj, responsesStreamErrorSpec)
		if errors.Is(err, jsonfacts.ErrDuplicateField) {
			return nil, err
		}
		if err == nil {
			return &canonical.StreamError{
				Type:    strings.Clone(jsonfacts.String(ef.Get("type"))),
				Code:    strings.Clone(jsonfacts.String(ef.Get("code"))),
				Message: strings.Clone(jsonfacts.String(ef.Get("message"))),
			}, nil
		}
	}

	return &canonical.StreamError{
		Code:    strings.Clone(jsonfacts.String(probe.Get("code"))),
		Message: strings.Clone(firstString(jsonfacts.String(probe.Get("message")), "responses stream failed")),
	}, nil
}
