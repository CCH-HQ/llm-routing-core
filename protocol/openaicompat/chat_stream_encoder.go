package openaicompat

import (
	"strconv"
	"strings"
	"time"

	"github.com/bytedance/sonic"
	"github.com/google/uuid"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type chatStreamEncoder struct {
	adapter *Adapter

	includeUsage bool

	started      bool
	id           string
	created      int64
	model        string
	roleSent     bool
	tools        []chatStreamTool
	currentTool  int
	pendingStop  canonical.StopReason
	pendingUsage *canonical.Usage
	finished     bool

	contentRunes int

	imagesOperation string
	images          []canonical.ImageContent
	imagesUsage     canonical.Usage

	imagesRelayed bool
}

type chatStreamTool struct {
	id       string
	argsSent bool
}

type chatStreamChunkOut struct {
	ID      string                `json:"id"`
	Object  string                `json:"object"`
	Created int64                 `json:"created"`
	Model   string                `json:"model"`
	Choices []chatStreamChoiceOut `json:"choices"`
	Usage   *oaiUsage             `json:"usage,omitempty"`
}

type chatStreamChoiceOut struct {
	Index        int                `json:"index"`
	Delta        chatStreamDeltaOut `json:"delta"`
	FinishReason *string            `json:"finish_reason"`
}

type chatStreamDeltaOut struct {
	Role             string                  `json:"role,omitempty"`
	Content          *string                 `json:"content,omitempty"`
	ReasoningContent string                  `json:"reasoning_content,omitempty"`
	ToolCalls        []chatStreamToolCallOut `json:"tool_calls,omitempty"`
	Annotations      []oaiAnnotation         `json:"annotations,omitempty"`

	Images []oaiMessageImage `json:"images,omitempty"`
}

type chatStreamToolCallOut struct {
	Index    int                    `json:"index"`
	ID       string                 `json:"id,omitempty"`
	Type     string                 `json:"type,omitempty"`
	Function chatStreamToolFunction `json:"function"`
}

type chatStreamToolFunction struct {
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments"`
}

// NewStreamEncoder constructs and initializes a stream encoder.
func (a *Adapter) NewStreamEncoder() protocol.StreamEncoder {
	return &chatStreamEncoder{adapter: a, currentTool: -1}
}

var _ protocol.StreamEncoderFactory = (*Adapter)(nil)

// SetClientRequest handles set client request.
func (e *chatStreamEncoder) SetClientRequest(req *canonical.Request) {
	if req == nil {
		return
	}
	if req.InboundEndpointType == "image" && isImageOperationID(req.OperationID) {
		e.imagesOperation = req.OperationID
	}
	options, _ := req.ProviderScopedFields["provider.openai.stream_options"].(map[string]any)
	includeUsage, _ := options["include_usage"].(bool)
	e.includeUsage = includeUsage
}

// PrepareStreamEvents handles prepare stream events.
func (e *chatStreamEncoder) PrepareStreamEvents(evt *canonical.StreamEvent) (*protocol.PreparedStreamEvents, error) {
	working := *e
	working.tools = append([]chatStreamTool(nil), e.tools...)
	working.images = append([]canonical.ImageContent(nil), e.images...)
	encode := working.encode
	if e.imagesOperation != "" {
		encode = working.encodeImages
	}
	events, err := encode(evt)
	if err != nil {
		return nil, err
	}
	return protocol.NewPreparedStreamEvents(events, func() { *e = working }), nil
}

func (e *chatStreamEncoder) encode(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	if evt == nil {
		return nil, nil
	}

	if evt.SourceProtocol == e.adapter.Name() || evt.Type == canonical.StreamEventError ||
		(evt.SourceProtocol == "" && !e.started) {
		return e.adapter.EncodeStreamEvents(evt)
	}
	if e.finished {
		return nil, nil
	}
	e.observe(evt)

	switch evt.Type {
	case canonical.StreamEventStart:
		if evt.Delta != nil && evt.Delta.ToolCall != nil {
			return e.encodeToolCall(evt.Delta.ToolCall, true)
		}
		return nil, nil
	case canonical.StreamEventDelta:
		out, err := e.encodeContent(evt)
		if err != nil {
			return nil, err
		}
		if evt.Delta != nil && evt.Delta.StopReason != "" {
			e.pendingStop = evt.Delta.StopReason
			if evt.Usage != nil {
				e.pendingUsage = evt.Usage
			}
		}
		return out, nil
	case canonical.StreamEventDone:
		return e.encodeDone(evt)
	default:
		return nil, nil
	}
}

func (e *chatStreamEncoder) observe(evt *canonical.StreamEvent) {
	if e.model == "" && evt.Model != "" {
		e.model = evt.Model
	}
	if e.started {
		return
	}
	e.started = true
	e.created = time.Now().Unix()
	responseID := strings.TrimSpace(firstNonEmptyString(evt.ResponseID, evt.ProviderResponseID))
	switch {
	case responseID == "":
		e.id = "chatcmpl-" + uuid.New().String()
	case strings.HasPrefix(responseID, "chatcmpl-"):
		e.id = responseID
	default:
		e.id = "chatcmpl-" + responseID
	}
}

func (e *chatStreamEncoder) encodeContent(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	var out []protocol.EncodedStreamEvent
	if reasoning := streamReasoningContent(evt.ReasoningDelta); reasoning != "" {
		chunk, err := e.chunk(chatStreamDeltaOut{ReasoningContent: reasoning}, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, chunk)
	}
	if text := chatStreamDeltaText(evt); text != "" {
		chunk, err := e.chunk(chatStreamDeltaOut{Content: &text}, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, chunk)
		e.contentRunes += runeLen(text)
	}
	if annotations := e.streamAnnotations(evt.Citations); len(annotations) > 0 {
		chunk, err := e.chunk(chatStreamDeltaOut{Annotations: annotations}, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, chunk)
	}

	for _, image := range streamImages(evt) {
		text := appendChatImageText("", image)
		chunk, err := e.chunk(chatStreamDeltaOut{Content: &text, Images: []oaiMessageImage{chatMessageImage(image)}}, nil)
		if err != nil {
			return nil, err
		}
		out = append(out, chunk)
		e.contentRunes += runeLen(text)
	}
	var tc *canonical.ToolCallDelta
	if evt.Delta != nil && evt.Delta.ToolCall != nil {
		tc = evt.Delta.ToolCall
	} else if len(evt.ToolCallDelta) > 0 {
		tc = &evt.ToolCallDelta[0]
	}
	if tc != nil {
		chunks, err := e.encodeToolCall(tc, false)
		if err != nil {
			return nil, err
		}
		out = append(out, chunks...)
	}
	return out, nil
}

func (e *chatStreamEncoder) encodeToolCall(tc *canonical.ToolCallDelta, start bool) ([]protocol.EncodedStreamEvent, error) {
	index := -1
	if tc.ID != "" {
		for i := range e.tools {
			if e.tools[i].id == tc.ID {
				index = i
				break
			}
		}
	} else if !start && e.currentTool >= 0 {
		index = e.currentTool
	}
	if index < 0 {
		index = len(e.tools)
		id := tc.ID
		if id == "" {
			id = "call_" + strings.TrimPrefix(e.id, "chatcmpl-") + "_" + strconv.Itoa(index)
		}
		e.tools = append(e.tools, chatStreamTool{id: id, argsSent: tc.Arguments != ""})
		e.currentTool = index
		chunk, err := e.chunk(chatStreamDeltaOut{ToolCalls: []chatStreamToolCallOut{{
			Index:    index,
			ID:       id,
			Type:     "function",
			Function: chatStreamToolFunction{Name: tc.Name, Arguments: tc.Arguments},
		}}}, nil)
		if err != nil {
			return nil, err
		}
		return []protocol.EncodedStreamEvent{chunk}, nil
	}
	e.currentTool = index
	tool := &e.tools[index]
	if tc.Arguments == "" || (tc.Complete && tool.argsSent) {
		return nil, nil
	}
	tool.argsSent = true
	chunk, err := e.chunk(chatStreamDeltaOut{ToolCalls: []chatStreamToolCallOut{{
		Index:    index,
		Function: chatStreamToolFunction{Arguments: tc.Arguments},
	}}}, nil)
	if err != nil {
		return nil, err
	}
	return []protocol.EncodedStreamEvent{chunk}, nil
}

func (e *chatStreamEncoder) encodeDone(evt *canonical.StreamEvent) ([]protocol.EncodedStreamEvent, error) {
	out, err := e.encodeContent(evt)
	if err != nil {
		return nil, err
	}
	stop := e.pendingStop
	if evt.Delta != nil && evt.Delta.StopReason != "" {
		stop = evt.Delta.StopReason
	} else if stop == "" && strings.TrimSpace(evt.FinishReason) != "" {
		stop = canonical.StopReason(evt.FinishReason)
	}
	if stop == "" {
		stop = canonical.StopReasonEnd
	}

	if stop == canonical.StopReasonEnd && len(e.tools) > 0 {
		stop = canonical.StopReasonToolUse
	}
	finish := reverseMapFinishReason(stop)
	finishChunk, err := e.chunk(chatStreamDeltaOut{}, &finish)
	if err != nil {
		return nil, err
	}
	out = append(out, finishChunk)

	usage := evt.Usage
	if usage == nil {
		usage = e.pendingUsage
	}
	if e.includeUsage && usage != nil {
		data, err := sonic.Marshal(chatStreamChunkOut{
			ID:      e.id,
			Object:  "chat.completion.chunk",
			Created: e.created,
			Model:   e.model,
			Choices: []chatStreamChoiceOut{},
			Usage:   encodeUsage(usage),
		})
		if err != nil {
			return nil, err
		}
		out = append(out, protocol.EncodedStreamEvent{Data: data})
	}
	out = append(out, protocol.EncodedStreamEvent{Data: []byte("[DONE]")})
	e.finished = true
	return out, nil
}

func (e *chatStreamEncoder) chunk(delta chatStreamDeltaOut, finishReason *string) (protocol.EncodedStreamEvent, error) {
	if !e.roleSent {
		delta.Role = "assistant"
		e.roleSent = true
	}
	data, err := sonic.Marshal(chatStreamChunkOut{
		ID:      e.id,
		Object:  "chat.completion.chunk",
		Created: e.created,
		Model:   e.model,
		Choices: []chatStreamChoiceOut{{Index: 0, Delta: delta, FinishReason: finishReason}},
	})
	if err != nil {
		return protocol.EncodedStreamEvent{}, err
	}
	return protocol.EncodedStreamEvent{Data: data}, nil
}

func (e *chatStreamEncoder) streamAnnotations(citations []canonical.Citation) []oaiAnnotation {
	var out []oaiAnnotation
	for _, citation := range citations {
		if citation.SourceProtocol == e.adapter.Name() && len(citation.Raw) > 0 {
			out = append(out, oaiAnnotation{Type: citation.Type, raw: citation.Raw})
			continue
		}
		if citation.URL == "" {
			continue
		}
		end := e.contentRunes
		start := end
		if citation.HasRange {
			start = max(0, end-(citation.EndIndex-citation.StartIndex))
		}
		out = append(out, oaiAnnotation{
			Type:        "url_citation",
			URLCitation: &oaiURLCitation{URL: citation.URL, Title: citation.Title, StartIndex: start, EndIndex: end},
		})
	}
	return out
}

func chatStreamDeltaText(evt *canonical.StreamEvent) string {
	if evt.Delta != nil && evt.Delta.Text != "" {
		return evt.Delta.Text
	}
	var b strings.Builder
	for _, cb := range evt.ContentDelta {
		if cb.Type == canonical.ContentTypeText {
			b.WriteString(cb.Text)
		}
	}
	return b.String()
}
