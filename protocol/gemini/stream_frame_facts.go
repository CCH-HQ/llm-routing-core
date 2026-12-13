package gemini

import (
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

var _ protocol.StreamFrameReaderFactory = (*Adapter)(nil)

// NewStreamFrameReader constructs and initializes a stream frame reader.
func (a *Adapter) NewStreamFrameReader() protocol.StreamFrameReader {
	return &geminiStreamFrameReader{adapter: a, ids: newGeminiToolCallIDs()}
}

type geminiStreamFrameReader struct {
	adapter *Adapter
	ids     *geminiToolCallIDs
}

// DecodeStreamFrame decodes stream frame from wire format.
func (r *geminiStreamFrameReader) DecodeStreamFrame(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	return r.adapter.decodeStreamFrame(eventType, data, r.ids)
}

// ReadStreamFrame handles read stream frame.
func (r *geminiStreamFrameReader) ReadStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, bool) {
	evt, calls, ok := readGeminiStreamFrame(eventType, data)
	if !ok {
		return nil, false
	}

	r.ids.calls += calls
	if evt.Type == canonical.StreamEventDone && evt.Delta != nil && evt.Delta.StopReason == canonical.StopReasonEnd && r.ids.calls > 0 {
		evt.Delta.StopReason = canonical.StopReasonToolUse
		evt.FinishReason = string(canonical.StopReasonToolUse)
	}
	return evt, true
}

func readGeminiStreamFrame(eventType string, data []byte) (*canonical.StreamEvent, int, bool) {
	if !jsonfacts.Readable(data) {
		return nil, 0, false
	}
	root := gjson.Parse(jsonfacts.BodyView(data))
	f, err := jsonfacts.Validate(root, geminiResponseSpec)
	if err != nil {
		return nil, 0, false
	}
	feedback, err := jsonfacts.Validate(f.Get("promptFeedback"), geminiPromptFeedbackSpec)
	if err != nil {
		return nil, 0, false
	}
	meta, err := readGeminiUsageMetadata(f.Get("usageMetadata"))
	if err != nil {
		return nil, 0, false
	}
	var (
		candidates []geminiCandidate
		first      gjson.Result
	)
	_, err = jsonfacts.EachElement(f.Get("candidates"), func(candidate gjson.Result) error {
		if err := jsonfacts.ObjectElement(candidate); err != nil {
			return err
		}
		billing, _, err := readGeminiCandidate(candidate)
		if err != nil {
			return err
		}
		if len(candidates) == 0 {
			first = candidate
		}
		candidates = append(candidates, billing)
		return nil
	})
	if err != nil {
		return nil, 0, false
	}
	evt := &canonical.StreamEvent{
		RawEventType: eventType,
		RawData:      data,
		Type:         canonical.StreamEventPing,
		Model:        strings.Clone(jsonfacts.String(f.Get("modelVersion"))),
	}
	if len(candidates) == 0 {
		if reason := jsonfacts.String(feedback.Get("blockReason")); reason != "" {
			message := jsonfacts.String(feedback.Get("blockReasonMessage"))
			if message == "" {
				message = reason
			}
			evt.Type = canonical.StreamEventError
			evt.Error = &canonical.StreamError{Type: "prompt_blocked", Message: strings.Clone(message), BlockReason: strings.Clone(reason)}
			return evt, 0, true
		}

		if meta != nil {
			usage := canonicalUsageFromGemini(meta, nil)
			evt.Usage = &usage
			evt.UsageSemantics = canonical.StreamUsageCumulativeSnapshot
		}
		return evt, 0, true
	}

	if err := validateGeminiCitations(first); err != nil {
		return nil, 0, false
	}

	cf := jsonfacts.Collect(first, geminiCandidateSpec)
	content := jsonfacts.Collect(cf.Get("content"), geminiContentSpec)
	calls, contentEvents := 0, false
	_, err = jsonfacts.EachElement(content.Get("parts"), func(part gjson.Result) error {
		facts, err := readGeminiResponsePart(part)
		if err != nil {
			return err
		}
		switch {
		case facts.thought, facts.text:
			contentEvents = true
		case facts.functionCall:
			contentEvents = true
			calls++
		case facts.inline != nil && strings.HasPrefix(strings.ToLower(facts.inline.MimeType), "image/"):

			contentEvents = true
		}
		return nil
	})
	if err != nil {
		return nil, 0, false
	}
	if u := canonicalUsageFromGemini(meta, nil); !u.IsZero() {
		evt.Usage = &u
		evt.UsageSemantics = canonical.StreamUsageCumulativeSnapshot
	}
	evt.UsageDelta = canonicalUsageFromGemini(nil, candidates)
	if finish := jsonfacts.String(cf.Get("finishReason")); finish != "" {
		stop := decodeFinishReason(finish)
		evt.Type = canonical.StreamEventDone
		evt.Delta = &canonical.StreamDelta{StopReason: stop}
		evt.FinishReason = string(stop)
	} else if contentEvents {
		evt.Type = canonical.StreamEventDelta
	}
	return evt, calls, true
}
