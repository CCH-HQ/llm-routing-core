// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clienttemplate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// SyntheticHistoryItems constructs a realistic, deterministic upstream response
// payload for Template t containing replyText (using seed-derived authentic IDs)
// and projects it through HistoryItems so the returned history entries match
// t.OutputShape verbatim across all supported conversation endpoints.
func SyntheticHistoryItems(t *Template, turnNum int, replyText string, seed int64) ([]json.RawMessage, error) {
	if t == nil {
		return nil, fmt.Errorf("clienttemplate: template is nil")
	}
	body, err := syntheticResponseBody(t.EndpointID, turnNum, replyText, seed)
	if err != nil {
		return nil, err
	}
	resp := Response{
		StatusCode:  http.StatusOK,
		ContentType: "application/json",
		Body:        body,
	}
	return HistoryItems(t, resp)
}

func syntheticHex(seed int64, turnNum int, salt string, hexLen int) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("cchp-synthetic-history:%d:%d:%s", seed, turnNum, salt)))
	encoded := hex.EncodeToString(sum[:])
	if hexLen > len(encoded) {
		return encoded
	}
	return encoded[:hexLen]
}

func syntheticResponseBody(endpointID string, turnNum int, replyText string, seed int64) ([]byte, error) {
	base, _, _ := strings.Cut(strings.TrimSpace(endpointID), "~")
	switch base {
	case EndpointAnthropicMessages:
		return json.Marshal(map[string]any{
			"id":   "msg_" + syntheticHex(seed, turnNum, "anthropic-msg", 24),
			"type": "message",
			"role": "assistant",
			"content": []map[string]any{
				{"type": "text", "text": replyText},
			},
		})
	case EndpointOpenAIResponses:
		return json.Marshal(map[string]any{
			"id":     "resp_" + syntheticHex(seed, turnNum, "responses-resp", 24),
			"object": "response",
			"status": "completed",
			"output": []map[string]any{
				{
					"id":     "msg_" + syntheticHex(seed, turnNum, "responses-msg", 24),
					"type":   "message",
					"role":   "assistant",
					"status": "completed",
					"content": []map[string]any{
						{
							"type":        "output_text",
							"text":        replyText,
							"annotations": []any{},
							"logprobs":    []any{},
						},
					},
				},
			},
		})
	case EndpointOpenAIChat:
		return json.Marshal(map[string]any{
			"id":     "chatcmpl-" + syntheticHex(seed, turnNum, "chat-cmpl", 24),
			"object": "chat.completion",
			"choices": []map[string]any{
				{
					"index": 0,
					"message": map[string]any{
						"role":    "assistant",
						"content": replyText,
					},
					"finish_reason": "stop",
				},
			},
		})
	case EndpointGeminiGenerate:
		return json.Marshal(map[string]any{
			"responseId": "gem_" + syntheticHex(seed, turnNum, "gemini-resp", 24),
			"candidates": []map[string]any{
				{
					"index": 0,
					"content": map[string]any{
						"role": "model",
						"parts": []map[string]any{
							{"text": replyText},
						},
					},
				},
			},
		})
	case EndpointGoogleInteractions:
		return json.Marshal(map[string]any{
			"id":     "inter_" + syntheticHex(seed, turnNum, "interactions-resp", 24),
			"status": "completed",
			"steps": []map[string]any{
				{
					"type": "model_output",
					"content": []map[string]any{
						{"type": "text", "text": replyText},
					},
				},
			},
		})
	default:
		return nil, fmt.Errorf("clienttemplate: unsupported endpoint %q", endpointID)
	}
}
