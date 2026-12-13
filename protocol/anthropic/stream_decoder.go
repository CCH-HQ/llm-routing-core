package anthropic

import (
	"fmt"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

// NewStreamDecoder constructs and initializes a stream decoder.
func (a *Adapter) NewStreamDecoder() protocol.StreamEventDecoder {
	return &anthropicStreamDecoder{adapter: a, hosted: map[int]bool{}}
}

var _ protocol.StreamDecoderFactory = (*Adapter)(nil)

type anthropicStreamDecoder struct {
	adapter *Adapter

	hosted map[int]bool
}

var anthropicClientContentBlocks = map[string]bool{
	"text":              true,
	"thinking":          true,
	"redacted_thinking": true,
	"tool_use":          true,
}

func (d *anthropicStreamDecoder) DecodeStreamEvent(eventType string, data []byte) ([]*canonical.StreamEvent, error) {
	events, err := d.adapter.DecodeStreamEvent(eventType, data)
	if err != nil {
		return nil, err
	}
	switch eventType {
	case "content_block_start":
		var wrapper struct {
			Index        int `json:"index"`
			ContentBlock struct {
				Type string `json:"type"`
			} `json:"content_block"`
		}
		if err := sonic.Unmarshal(data, &wrapper); err != nil {
			return nil, fmt.Errorf("anthropic decode content_block_start stream event: %w", err)
		}
		if anthropicClientContentBlocks[wrapper.ContentBlock.Type] {
			delete(d.hosted, wrapper.Index)
		} else {
			d.hosted[wrapper.Index] = true
		}
	case "content_block_delta":
		var wrapper struct {
			Index int `json:"index"`
		}
		if err := sonic.Unmarshal(data, &wrapper); err != nil {
			return nil, fmt.Errorf("anthropic decode content_block_delta stream event: %w", err)
		}
		if d.hosted[wrapper.Index] {

			for _, evt := range events {
				evt.Delta = nil
				evt.ToolCallDelta = nil
			}
		}
	}
	return events, nil
}
