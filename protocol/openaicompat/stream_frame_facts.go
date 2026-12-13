package openaicompat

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
	oaiStreamChunkSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "id", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "object", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "created", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "model", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "choices", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "usage", Kind: jsonfacts.KindObject},
	)
	oaiStreamChoiceSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "index", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "delta", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "finish_reason", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "usage", Kind: jsonfacts.KindObject},
	)
	oaiStreamDeltaSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "role", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "content", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "reasoning_content", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "tool_calls", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "annotations", Kind: jsonfacts.KindArray},
	)
)

var errOAIStreamFrameDeclined = errors.New("openai stream chunk not readable without decoding")

// NewStreamFrameReader constructs and initializes a stream frame reader.
func (a *Adapter) NewStreamFrameReader() protocol.StreamFrameReader {
	return oaiStreamFrameReader{adapter: a}
}

type oaiStreamFrameReader struct {
	adapter *Adapter
}

// DecodeStreamFrame decodes stream frame from wire format.
func (r oaiStreamFrameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return r.adapter.DecodeStreamEvent(eventType, data)
}

// ReadStreamFrame handles read stream frame.
func (oaiStreamFrameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	evt, err := readOAIStreamFrame(eventType, data)
	if err != nil {
		return nil, false
	}
	return evt, true
}

func readOAIStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, error) {
	if string(data) == "[DONE]" {
		return &canonical.StreamEvent{Type: canonical.StreamEventDone}, nil
	}
	if evt, ok, err := decodeAudioDoneStreamEvent(eventType, data); ok {
		return evt, err
	}
	if !jsonfacts.Readable(data) {
		return nil, errOAIStreamFrameDeclined
	}
	root := gjson.Parse(jsonfacts.BodyView(data))
	f, err := jsonfacts.Validate(root, oaiStreamChunkSpec)
	if err != nil {
		return nil, err
	}
	topUsage, err := readOAIUsage(f.Get("usage"))
	if err != nil {
		return nil, err
	}
	type firstChoice struct {
		finish      *string
		usage       *oaiUsage
		webSearches int64
	}
	var first *firstChoice
	_, err = jsonfacts.EachElement(f.Get("choices"), func(choice gjson.Result) error {
		if err := jsonfacts.ObjectElement(choice); err != nil {
			return err
		}
		cf, err := jsonfacts.Validate(choice, oaiStreamChoiceSpec)
		if err != nil {
			return err
		}
		df, err := jsonfacts.Validate(cf.Get("delta"), oaiStreamDeltaSpec)
		if err != nil {
			return err
		}
		if _, err := jsonfacts.EachElement(df.Get("tool_calls"), validateOAIStreamToolCall); err != nil {
			return err
		}
		var annotations []oaiAnnotation
		if _, err := jsonfacts.EachElement(df.Get("annotations"), func(item gjson.Result) error {
			annotationType, err := readOAIAnnotation(item)
			if err != nil {
				return err
			}
			annotations = append(annotations, oaiAnnotation{Type: annotationType})
			return nil
		}); err != nil {
			return err
		}
		choiceUsage, err := readOAIUsage(cf.Get("usage"))
		if err != nil {
			return err
		}
		if first == nil {
			first = &firstChoice{usage: choiceUsage, webSearches: webSearchCallsFromAnnotations(annotations)}
			if finish := cf.Get("finish_reason"); finish.Type == gjson.String {
				reason := strings.Clone(finish.String())
				first.finish = &reason
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	id := strings.Clone(jsonfacts.String(f.Get("id")))
	evt := &canonical.StreamEvent{
		RawEventType:       eventType,
		RawData:            data,
		Type:               canonical.StreamEventDelta,
		ResponseID:         id,
		ProviderResponseID: id,
		Model:              strings.Clone(jsonfacts.String(f.Get("model"))),
	}
	if first == nil && topUsage == nil {
		evt.Type = canonical.StreamEventPing
		return evt, nil
	}
	if first == nil {
		setChatChunkUsage(evt, topUsage, nil, 0)
		return evt, nil
	}
	if first.finish != nil && *first.finish != "" {
		evt.Delta = &canonical.StreamDelta{StopReason: mapFinishReason(*first.finish)}
	}
	setChatChunkUsage(evt, topUsage, first.usage, first.webSearches)
	return evt, nil
}

func validateOAIStreamToolCall(item gjson.Result) error {
	if err := jsonfacts.ObjectElement(item); err != nil {
		return err
	}
	tf, err := jsonfacts.Validate(item, oaiResponseToolCallSpec)
	if err != nil {
		return err
	}
	_, err = jsonfacts.Validate(tf.Get("function"), oaiResponseFunctionSpec)
	return err
}
