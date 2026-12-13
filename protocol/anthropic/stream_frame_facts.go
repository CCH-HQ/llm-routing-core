package anthropic

import (
	"bytes"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

var _ protocol.StreamFrameReaderFactory = (*Adapter)(nil)

var (
	anthropicStreamMessageStartSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "message", Kind: jsonfacts.KindObject})
	anthropicStreamMessageSpec      = jsonfacts.NewSpec(
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "model", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "usage", Kind: jsonfacts.KindObject},
	)
	anthropicStreamBlockStartSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "index", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "content_block", Kind: jsonfacts.KindObject},
	)
	anthropicStreamBlockDeltaSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "index", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "delta", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "usage", Kind: jsonfacts.KindObject},
	)
	anthropicStreamBlockDeltaInnerSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "type", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "text", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "thinking", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "signature", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "partial_json", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "citation", Kind: jsonfacts.KindAny},
	)
	anthropicStreamMessageDeltaSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "delta", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "usage", Kind: jsonfacts.KindObject},
	)
	anthropicStreamStopReasonSpec = jsonfacts.NewSpec(jsonfacts.F{Name: "stop_reason", Kind: jsonfacts.KindString})
	anthropicStreamErrorSpec      = jsonfacts.NewSpec(jsonfacts.F{Name: "error", Kind: jsonfacts.KindObject})
)

// NewStreamFrameReader constructs and initializes a stream frame reader.
func (a *Adapter) NewStreamFrameReader() protocol.StreamFrameReader {
	return anthropicStreamFrameReader{adapter: a}
}

type anthropicStreamFrameReader struct {
	adapter *Adapter
}

// DecodeStreamFrame decodes stream frame from wire format.
func (r anthropicStreamFrameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return r.adapter.DecodeStreamEvent(eventType, data)
}

// ReadStreamFrame handles read stream frame.
func (anthropicStreamFrameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	evt, err := readAnthropicStreamFrame(eventType, data)
	if err != nil || evt == nil {
		return nil, false
	}
	return evt, true
}

func readAnthropicStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, error) {
	if !jsonfacts.Readable(data) {
		return nil, errAnthropicStreamFrameDeclined
	}
	root := gjson.Parse(jsonfacts.BodyView(data))
	evt := &canonical.StreamEvent{RawEventType: eventType, RawData: data, Type: canonical.StreamEventDelta}
	switch eventType {
	case "message_start":
		f, err := jsonfacts.Validate(root, anthropicStreamMessageStartSpec)
		if err != nil {
			return nil, err
		}
		mf, err := jsonfacts.Validate(f.Get("message"), anthropicStreamMessageSpec)
		if err != nil {
			return nil, err
		}
		usage, err := readAnthropicUsage(mf.Get("usage"))
		if err != nil {
			return nil, err
		}
		evt.Type = canonical.StreamEventStart
		evt.ResponseID = strings.Clone(jsonfacts.String(mf.Get("id")))
		evt.ProviderResponseID = evt.ResponseID
		evt.Model = strings.Clone(jsonfacts.String(mf.Get("model")))
		setAnthropicStreamUsage(evt, usage)
	case "content_block_start":
		f, err := jsonfacts.Validate(root, anthropicStreamBlockStartSpec)
		if err != nil {
			return nil, err
		}
		block := f.Get("content_block")
		blockType, err := validateAnthropicBlock(block)
		if err != nil {
			return nil, err
		}
		citations := 0
		if blockType == "text" {
			if citations, err = readAnthropicTextCitations(block); err != nil {
				return nil, err
			}
		}
		evt.Type = canonical.StreamEventStart
		if contentType, ok := anthropicBlockStartContentType(block, citations); ok {

			evt.Type = contentType
		}
	case "content_block_delta":
		f, err := jsonfacts.Validate(root, anthropicStreamBlockDeltaSpec)
		if err != nil {
			return nil, err
		}
		df, err := jsonfacts.Validate(f.Get("delta"), anthropicStreamBlockDeltaInnerSpec)
		if err != nil {
			return nil, err
		}

		if jsonfacts.String(df.Get("type")) == "citations_delta" {
			if err := validateAnthropicCitation(df.Get("citation")); err != nil {
				return nil, err
			}
		}
		usage, err := readAnthropicUsage(f.Get("usage"))
		if err != nil {
			return nil, err
		}
		setAnthropicStreamUsage(evt, usage)
	case "message_delta":
		f, err := jsonfacts.Validate(root, anthropicStreamMessageDeltaSpec)
		if err != nil {
			return nil, err
		}
		df, err := jsonfacts.Validate(f.Get("delta"), anthropicStreamStopReasonSpec)
		if err != nil {
			return nil, err
		}
		usage, err := readAnthropicUsage(f.Get("usage"))
		if err != nil {
			return nil, err
		}
		evt.Delta = &canonical.StreamDelta{StopReason: mapStopReason(jsonfacts.String(df.Get("stop_reason")))}
		setAnthropicStreamUsage(evt, usage)
	case "error":
		f, err := jsonfacts.Validate(root, anthropicStreamErrorSpec)
		if err != nil {
			return nil, err
		}
		ef, err := jsonfacts.Validate(f.Get("error"), anthropicErrorSpec)
		if err != nil {
			return nil, err
		}
		evt.Type = canonical.StreamEventError
		evt.Error = &canonical.StreamError{
			Type:    strings.Clone(jsonfacts.String(ef.Get("type"))),
			Message: strings.Clone(jsonfacts.String(ef.Get("message"))),
		}
	default:

		if !root.IsObject() {
			return nil, errAnthropicStreamFrameDeclined
		}
		switch eventType {
		case "message_stop":
			evt.Type = canonical.StreamEventDone
		case "ping":
			evt.Type = canonical.StreamEventPing
		}
	}
	return evt, nil
}

func setAnthropicStreamUsage(evt *canonical.StreamEvent, usage anthropicUsage) {
	evt.Usage = canonicalUsageFromAnthropicUsage(usage)
	if evt.Usage != nil {
		evt.UsageSemantics = canonical.StreamUsageCumulativeSnapshot
	}
}

func anthropicBlockStartContentType(block gjson.Result, citations int) (canonical.StreamEventType, bool) {
	bf := jsonfacts.Collect(block, anthropicContentBlockSpec)
	switch jsonfacts.String(bf.Get("type")) {
	case "text":
		if jsonfacts.String(bf.Get("text")) != "" {
			return canonical.StreamEventDelta, true
		}
		return canonical.StreamEventPing, citations > 0
	case "redacted_thinking":
		return canonical.StreamEventPing, jsonfacts.String(bf.Get("data")) != ""
	case "thinking":
		return canonical.StreamEventDelta, jsonfacts.String(bf.Get("thinking")) != "" || jsonfacts.String(bf.Get("signature")) != ""
	case "tool_use":
		input := bytes.TrimSpace([]byte(bf.Get("input").Raw))
		return canonical.StreamEventDelta, len(input) != 0 && !bytes.Equal(input, []byte("{}")) && !bytes.Equal(input, []byte("null"))
	default:
		return "", false
	}
}

type anthropicStreamFrameError string

func (e anthropicStreamFrameError) Error() string { return string(e) }

const errAnthropicStreamFrameDeclined = anthropicStreamFrameError("anthropic stream frame not readable without decoding")
