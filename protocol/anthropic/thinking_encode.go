package anthropic

import (
	"encoding/json"
	"fmt"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

// EncodeThinking encodes thinking into wire format.
func EncodeThinking(reasoning *canonical.ReasoningConfig, model string, modelEfforts []string) (json.RawMessage, string, error) {
	thinking, effort := encodeAnthropicThinking(reasoning, model, modelEfforts)
	if thinking == nil {
		return nil, effort, nil
	}
	raw, err := json.Marshal(thinking)
	if err != nil {
		return nil, "", fmt.Errorf("encode anthropic thinking: %w", err)
	}
	return raw, effort, nil
}
