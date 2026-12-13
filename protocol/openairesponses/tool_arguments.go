package openairesponses

import (
	"bytes"
	"encoding/json"
	"fmt"
)

type toolCallArguments string

// UnmarshalJSON handles unmarshal JSON.
func (a *toolCallArguments) UnmarshalJSON(raw []byte) error {
	text, err := decodeToolArguments(raw)
	if err != nil {
		return err
	}
	*a = toolCallArguments(text)
	return nil
}

func decodeToolArguments(raw []byte) (string, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil
	}
	switch trimmed[0] {
	case '"':
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return "", fmt.Errorf("decode tool arguments string: %w", err)
		}
		return text, nil
	case '{', '[':
		var compact bytes.Buffer
		if err := json.Compact(&compact, trimmed); err != nil {
			return "", fmt.Errorf("decode tool arguments object: %w", err)
		}
		return compact.String(), nil
	default:
		return "", fmt.Errorf("tool arguments must be a JSON string, object or array, got %q", firstJSONToken(trimmed))
	}
}

func firstJSONToken(raw []byte) string {
	if len(raw) > 16 {
		return string(raw[:16])
	}
	return string(raw)
}
