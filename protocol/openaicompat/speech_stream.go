package openaicompat

import (
	"fmt"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

const speechAudioDoneEventType = "speech.audio.done"

func decodeAudioDoneStreamEvent(eventType string, data []byte) (*canonical.StreamEvent, bool, error) {
	if !gjson.ValidBytes(data) {
		return nil, false, nil
	}
	root := gjson.ParseBytes(data)
	if root.Get("type").Str != speechAudioDoneEventType {
		return nil, false, nil
	}
	evt := &canonical.StreamEvent{
		RawEventType: eventType,
		RawData:      data,
		Type:         canonical.StreamEventDelta,
	}
	usage := root.Get("usage")
	if !usage.Exists() {
		return evt, true, nil
	}
	if !usage.IsObject() {
		return nil, true, fmt.Errorf("openai decode stream: %s usage is not an object", speechAudioDoneEventType)
	}
	counts := make(map[string]int64, 3)
	for _, field := range []string{"input_tokens", "output_tokens", "total_tokens"} {
		value := usage.Get(field)
		if !value.Exists() {
			continue
		}
		if value.Type != gjson.Number {
			return nil, true, fmt.Errorf("openai decode stream: %s usage.%s is not a number", speechAudioDoneEventType, field)
		}
		counts[field] = value.Int()
	}
	evt.Usage = &canonical.Usage{
		InputTokens:       counts["input_tokens"],
		OutputTokens:      counts["output_tokens"],
		OutputAudioTokens: counts["output_tokens"],
		TotalTokens:       counts["total_tokens"],
	}
	evt.MarkExtracted("usage", "$.usage")
	return evt, true, nil
}
