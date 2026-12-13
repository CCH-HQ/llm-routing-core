package protocol

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

func TestDetectorAcceptsAnyModelStringPBT(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		model := rapid.OneOf(
			rapid.StringMatching(`[a-zA-Z0-9._\-]{1,64}`),
			rapid.SampledFrom([]string{
				"claude-3-5-sonnet-20240620",
				"gpt-4o-2024-08-06",
				"测试-model-中文",
				"😀🚀",
				strings.Repeat("x", 200),
				"o1-mini",
			}),
		).Draw(t, "model")
		body := map[string]any{
			"model":      model,
			"max_tokens": 1024,
			"messages": []map[string]any{
				{"role": "user", "content": "hi"},
			},
		}
		raw, err := json.Marshal(body)
		if err != nil {
			t.Skip("marshal failed for sample")
			return
		}
		reg := NewRegistry()
		result, err := reg.DetectRequest(DetectionInput{
			Method:      "POST",
			Path:        "/v1/messages",
			ContentType: "application/json",
			Headers:     http.Header{"Content-Type": {"application/json"}},
			Body:        raw,
		})
		if err != nil {
			t.Fatalf("detector rejected legal model %q: %v", model, err)
		}
		if result.EndpointType != "conversation" {
			t.Fatalf("expected conversation, got %q (model=%q)", result.EndpointType, model)
		}
	})
}

func TestDetectorAcceptsAnyMessageContentPBT(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		content := rapid.OneOf(
			rapid.StringN(0, 4096, 4096),
			rapid.SampledFrom([]string{
				"hello world", "测试", "😀🚀💖", strings.Repeat("a", 8192),
				"line1\nline2\nline3", "tab\there",
			}),
		).Draw(t, "content")
		body := map[string]any{
			"model":      "claude-3-5-sonnet-20240620",
			"max_tokens": 1024,
			"messages": []map[string]any{
				{"role": "user", "content": content},
			},
		}
		raw, _ := json.Marshal(body)
		reg := NewRegistry()
		_, err := reg.DetectRequest(DetectionInput{
			Method:      "POST",
			Path:        "/v1/messages",
			ContentType: "application/json",
			Headers:     http.Header{"Content-Type": {"application/json"}},
			Body:        raw,
		})
		if err != nil {
			t.Fatalf("detector rejected legal content (%d bytes): %v", len(content), err)
		}
	})
}

func TestDetectorIgnoresUnknownTopLevelFieldsPBT(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		extraKey := rapid.StringMatching(`[a-z_]{1,16}`).
			Filter(func(s string) bool {
				switch s {
				case "model", "messages", "max_tokens", "system", "tools", "stream",
					"temperature", "top_p", "top_k", "metadata", "stop_sequences",
					"tool_choice", "anthropic_version":
					return false
				}
				return true
			}).
			Draw(t, "extraKey")
		extraVal := rapid.Custom(func(t *rapid.T) any {
			switch rapid.IntRange(0, 2).Draw(t, "kind") {
			case 0:
				return rapid.Bool().Draw(t, "v")
			case 1:
				return rapid.Int64().Draw(t, "v")
			default:
				return rapid.String().Draw(t, "v")
			}
		}).Draw(t, "extraVal")
		body := map[string]any{
			"model":      "claude-3-5-sonnet-20240620",
			"max_tokens": 1024,
			"messages": []map[string]any{
				{"role": "user", "content": "hi"},
			},
			extraKey: extraVal,
		}
		raw, _ := json.Marshal(body)
		reg := NewRegistry()
		_, err := reg.DetectRequest(DetectionInput{
			Method:      "POST",
			Path:        "/v1/messages",
			ContentType: "application/json",
			Headers:     http.Header{"Content-Type": {"application/json"}},
			Body:        raw,
		})
		if err != nil {
			t.Fatalf("detector rejected body with unknown field %q: %v", extraKey, err)
		}
	})
}
