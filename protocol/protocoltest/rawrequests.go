// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"net/http"
	"strings"

	"pgregory.net/rapid"
)

type GeneratedRequest struct {
	Path    string
	Headers http.Header
	Body    []byte

	Model       string
	ModelInBody bool
}

// ModelName handles model name.
func ModelName(t *rapid.T, label string) string {
	switch rapid.IntRange(0, 4).Draw(t, label+":kind") {
	case 0:
		return rapid.SampledFrom([]string{"claude-sonnet-4-20250514", "claude-opus-4-7", "gpt-4o", "gpt-5", "gemini-2.5-pro", "o3-mini"}).Draw(t, label+":known")
	case 1:
		return rapid.StringMatching(`[a-z][a-z0-9.-]{0,20}`).Draw(t, label+":plain")
	case 2:
		return "us.anthropic." + rapid.StringMatching(`claude-[a-z0-9-]{1,12}`).Draw(t, label+":vendor")
	case 3:
		return "models/" + rapid.StringMatching(`[a-z0-9-]{1,12}`).Draw(t, label+":slash")
	default:
		return rapid.StringMatching(`[a-z]{1,6}`).Draw(t, label+":base") + rapid.SampledFrom([]string{"-中文", "/x", `"q"`, "\\b", "😀"}).Draw(t, label+":tail")
	}
}

func rawText(t *rapid.T, label string) string { return RawString(t, label, AnyText(t, label+":v")) }

func rawEnum(t *rapid.T, label string, values ...string) string {
	return RawString(t, label, rapid.SampledFrom(values).Draw(t, label+":v"))
}

func rawUnknownObject(t *rapid.T, label string) string {
	return RawObject(t, label, WithUnknownFields(t, label+":fields", nil, 3))
}

func optional(t *rapid.T, label string, fields []RawField, key string, value func() string) []RawField {
	if Maybe(t, label+":"+key) {
		return append(fields, RawField{Key: key, Value: value()})
	}
	return fields
}

func nullOr(t *rapid.T, label string, value func() string) string {
	if rapid.IntRange(0, 5).Draw(t, label+":null") == 0 {
		return "null"
	}
	return value()
}

func rawArrayOf(t *rapid.T, label string, min, max int, item func(i int) string) string {
	n := rapid.IntRange(min, max).Draw(t, label+":n")
	items := make([]string, 0, n)
	for i := 0; i < n; i++ {
		items = append(items, item(i))
	}
	return RawArray(t, label, items)
}

func rawStringArray(t *rapid.T, label string, max int) string {
	return rawArrayOf(t, label, 0, max, func(int) string { return rawText(t, label+":item") })
}

func rawSchemaObject(t *rapid.T, label string) string {
	fields := []RawField{}
	fields = optional(t, label, fields, "type", func() string { return rawEnum(t, label+":type", "object", "OBJECT", "Object") })
	fields = optional(t, label, fields, "properties", func() string {
		return RawObject(t, label+":props", []RawField{
			{Key: "q", Value: RawObject(t, label+":q", []RawField{{Key: "type", Value: rawEnum(t, label+":qt", "string", "STRING")}})},
		})
	})
	fields = optional(t, label, fields, "description", func() string { return rawText(t, label+":desc") })
	fields = optional(t, label, fields, "required", func() string { return rawStringArray(t, label+":req", 2) })
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 2))
}

// ---------------------------------------------------------------------------
// Anthropic Messages
// ---------------------------------------------------------------------------

// AnthropicMessagesRequest handles anthropic messages request.
func AnthropicMessagesRequest(t *rapid.T) GeneratedRequest {
	headers := http.Header{}
	if Maybe(t, "hdr:version") {
		headers.Set("anthropic-version", rapid.SampledFrom([]string{"2023-06-01", "2023-01-01"}).Draw(t, "hdr:version:v"))
	}
	if Maybe(t, "hdr:beta") {
		headers.Set("anthropic-beta", rapid.SampledFrom([]string{"prompt-caching-2024-07-31", "a, b", " x ,, y ", "interleaved-thinking-2025-05-14,context-1m-2025-08-07"}).Draw(t, "hdr:beta:v"))
	}
	model := ModelName(t, "model")
	var fields []RawField
	modelInBody := rapid.IntRange(0, 9).Draw(t, "model:present") != 0
	if modelInBody {
		fields = append(fields, RawField{Key: "model", Value: RawString(t, "model:lit", model)})
	} else {
		model = ""
	}
	fields = optional(t, "req", fields, "max_tokens", func() string {
		return nullOr(t, "max_tokens", func() string { return RawInt(t, "max_tokens:v", 0, 200000) })
	})
	fields = optional(t, "req", fields, "stream", func() string {
		return nullOr(t, "stream", func() string { lit, _ := RawBool(t, "stream:v"); return lit })
	})
	fields = append(fields, RawField{Key: "messages", Value: nullOr(t, "messages", func() string {
		return rawArrayOf(t, "messages", 0, 4, func(int) string { return anthropicMessage(t, "msg") })
	})})
	fields = optional(t, "req", fields, "system", func() string { return anthropicSystem(t, "system") })
	fields = optional(t, "req", fields, "metadata", func() string { return anthropicMetadata(t, "metadata") })
	fields = optional(t, "req", fields, "temperature", func() string { return RawNumber(t, "temperature") })
	fields = optional(t, "req", fields, "top_p", func() string { return RawNumber(t, "top_p") })
	fields = optional(t, "req", fields, "top_k", func() string { return RawInt(t, "top_k", 0, 500) })
	fields = optional(t, "req", fields, "stop_sequences", func() string { return nullOr(t, "stop", func() string { return rawStringArray(t, "stop", 3) }) })
	fields = optional(t, "req", fields, "tools", func() string {
		return nullOr(t, "tools", func() string {
			return rawArrayOf(t, "tools", 0, 3, func(int) string { return anthropicTool(t, "tool") })
		})
	})
	fields = optional(t, "req", fields, "tool_choice", func() string { return anthropicToolChoice(t, "tool_choice") })
	fields = optional(t, "req", fields, "thinking", func() string { return anthropicThinking(t, "thinking") })
	fields = optional(t, "req", fields, "output_config", func() string { return anthropicOutputConfig(t, "output_config") })
	fields = optional(t, "req", fields, "cache_control", func() string {
		return nullOr(t, "cache_control", func() string {
			f := []RawField{{Key: "type", Value: RawString(t, "cc:type", "ephemeral")}}
			f = optional(t, "cc", f, "ttl", func() string {
				return nullOr(t, "cc:ttl", func() string { return rawEnum(t, "cc:ttl:v", "5m", "1h", "") })
			})
			return RawObject(t, "cache_control:obj", WithUnknownFields(t, "cc:unknown", f, 1))
		})
	})
	fields = optional(t, "req", fields, "service_tier", func() string { return rawEnum(t, "service_tier", "auto", "standard_only", "") })
	fields = optional(t, "req", fields, "container", func() string { return rawText(t, "container") })
	fields = optional(t, "req", fields, "inference_geo", func() string { return rawText(t, "geo") })
	fields = WithUnknownFields(t, "req:unknown", fields, 3)
	return GeneratedRequest{
		Path:        "/v1/messages",
		Headers:     headers,
		Body:        []byte(RawWS(t, "lead") + RawObject(t, "body", fields) + RawWS(t, "trail")),
		Model:       model,
		ModelInBody: modelInBody,
	}
}

func anthropicMessage(t *rapid.T, label string) string {
	fields := []RawField{{Key: "role", Value: rawEnum(t, label+":role", "user", "assistant")}}
	switch rapid.IntRange(0, 4).Draw(t, label+":content-kind") {
	case 0:
		fields = append(fields, RawField{Key: "content", Value: rawText(t, label+":text")})
	case 1:
		fields = append(fields, RawField{Key: "content", Value: "null"})
	default:
		fields = append(fields, RawField{Key: "content", Value: rawArrayOf(t, label+":blocks", 0, 4, func(int) string { return anthropicBlock(t, label+":block", true) })})
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 2))
}

func anthropicSource(t *rapid.T, label string) string {
	var fields []RawField
	switch rapid.IntRange(0, 2).Draw(t, label+":kind") {
	case 0:
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "base64")},
			RawField{Key: "media_type", Value: rawEnum(t, label+":mt", "image/png", "image/jpeg", "application/pdf", "")},
			RawField{Key: "data", Value: RawString(t, label+":data", rapid.SampledFrom([]string{"", "aGVsbG8=", "data:image/png;base64,QUJD", strings.Repeat("QUJD", 7)}).Draw(t, label+":data:v"))},
		)
	case 1:
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "url")},
			RawField{Key: "url", Value: RawString(t, label+":url", rapid.SampledFrom([]string{"https://example.com/a.png", "https://example.com/doc.pdf?x=1&y=/2"}).Draw(t, label+":url:v"))},
		)
	default:
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "file")},
			RawField{Key: "file_id", Value: rawText(t, label+":file")},
		)
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func anthropicBlock(t *rapid.T, label string, allowToolResult bool) string {
	kinds := []string{"text", "image", "document", "tool_use", "thinking", "redacted_thinking", "server_tool_use", "missing_type"}
	if allowToolResult {
		kinds = append(kinds, "tool_result", "tool_result")
	}
	kind := rapid.SampledFrom(kinds).Draw(t, label+":kind")
	var fields []RawField
	switch kind {
	case "text":
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":t", "text")}, RawField{Key: "text", Value: rawText(t, label+":text")})
		fields = optional(t, label, fields, "cache_control", func() string { return rawUnknownObject(t, label+":cc") })
	case "image", "document":
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":t", kind)})
		fields = optional(t, label, fields, "source", func() string {
			return nullOr(t, label+":src", func() string { return anthropicSource(t, label+":source") })
		})
	case "tool_use":
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":t", "tool_use")},
			RawField{Key: "id", Value: rawText(t, label+":id")},
			RawField{Key: "name", Value: rawText(t, label+":name")},
		)
		fields = optional(t, label, fields, "input", func() string {
			return RawObject(t, label+":input", WithUnknownFields(t, label+":args", []RawField{{Key: "path", Value: rawText(t, label+":path")}}, 3))
		})
	case "tool_result":
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":t", "tool_result")}, RawField{Key: "tool_use_id", Value: rawText(t, label+":tuid")})
		fields = optional(t, label, fields, "content", func() string {
			if Maybe(t, label+":content-string") {
				return rawText(t, label+":content")
			}
			return rawArrayOf(t, label+":inner", 0, 3, func(int) string { return anthropicBlock(t, label+":inner", false) })
		})
		fields = optional(t, label, fields, "is_error", func() string { lit, _ := RawBool(t, label+":err"); return lit })
	case "thinking":
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":t", "thinking")})
		fields = optional(t, label, fields, "thinking", func() string { return rawText(t, label+":thinking") })
		fields = optional(t, label, fields, "text", func() string { return rawText(t, label+":text") })
		fields = optional(t, label, fields, "signature", func() string { return rawText(t, label+":sig") })
	case "redacted_thinking":
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":t", "redacted_thinking")}, RawField{Key: "data", Value: rawText(t, label+":data")})
	case "server_tool_use":
		fields = append(fields,
			RawField{Key: "type", Value: rawEnum(t, label+":t", "server_tool_use", "web_search_tool_result", "container_upload")},
			RawField{Key: "id", Value: rawText(t, label+":id")},
		)
		fields = optional(t, label, fields, "text", func() string { return rawText(t, label+":text") })
	default:
		fields = optional(t, label, fields, "text", func() string { return rawText(t, label+":text") })
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 2))
}

func anthropicSystem(t *rapid.T, label string) string {
	switch rapid.IntRange(0, 3).Draw(t, label+":kind") {
	case 0:
		return "null"
	case 1:
		return rawText(t, label+":text")
	default:
		return rawArrayOf(t, label+":blocks", 0, 3, func(int) string {
			if Maybe(t, label+":block-text") {
				f := []RawField{{Key: "type", Value: RawString(t, label+":t", "text")}, {Key: "text", Value: rawText(t, label+":text")}}
				f = optional(t, label, f, "cache_control", func() string { return rawUnknownObject(t, label+":cc") })
				return RawObject(t, label+":block", WithUnknownFields(t, label+":unknown", f, 1))
			}
			return anthropicBlock(t, label+":other", false)
		})
	}
}

func anthropicMetadata(t *rapid.T, label string) string {
	return nullOr(t, label, func() string {
		var fields []RawField
		fields = optional(t, label, fields, "user_id", func() string {
			switch rapid.IntRange(0, 3).Draw(t, label+":uid-kind") {
			case 0:
				return rawText(t, label+":uid")
			case 1:
				return "null"
			default:
				inner := []RawField{{Key: "device_id", Value: rawText(t, label+":device")}}
				inner = optional(t, label+":inner", inner, "session_id", func() string {
					return rapid.SampledFrom([]string{RawString(t, label+":sid", " sess-"+rapid.StringMatching(`[a-z0-9]{1,8}`).Draw(t, label+":sid:v")+" "), "123", "null", `""`}).Draw(t, label+":sid:pick")
				})
				return RawString(t, label+":uid-json", RawObject(t, label+":uid-obj", inner))
			}
		})
		n := rapid.IntRange(0, 2).Draw(t, label+":extra")
		for i := 0; i < n; i++ {
			fields = append(fields, RawField{Key: "k" + rapid.StringMatching(`[a-z]{1,4}`).Draw(t, label+":key"), Value: nullOr(t, label+":val", func() string { return rawText(t, label+":v") })})
		}
		return RawObject(t, label+":obj", dedupeFields(fields))
	})
}

func anthropicTool(t *rapid.T, label string) string {
	fields := []RawField{{Key: "name", Value: rawText(t, label+":name")}}
	switch rapid.IntRange(0, 2).Draw(t, label+":kind") {
	case 0:
		fields = optional(t, label, fields, "description", func() string { return rawText(t, label+":desc") })
		fields = append(fields, RawField{Key: "input_schema", Value: rawSchemaObject(t, label+":schema")})
	case 1:
		fields = append(fields, RawField{Key: "type", Value: rawEnum(t, label+":type", "web_search_20250305", "bash_20250124", "custom", "")})
		fields = optional(t, label, fields, "max_uses", func() string { return RawInt(t, label+":max", 0, 10) })
		fields = optional(t, label, fields, "allowed_domains", func() string { return rawStringArray(t, label+":allowed", 2) })
	default:
		fields = optional(t, label, fields, "strict", func() string { lit, _ := RawBool(t, label+":strict"); return lit })
		fields = optional(t, label, fields, "defer_loading", func() string { lit, _ := RawBool(t, label+":defer"); return lit })
		fields = optional(t, label, fields, "input_schema", func() string {
			return nullOr(t, label+":schema-null", func() string { return rawSchemaObject(t, label+":schema") })
		})
	}
	fields = optional(t, label, fields, "cache_control", func() string { return rawUnknownObject(t, label+":cc") })
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func anthropicToolChoice(t *rapid.T, label string) string {
	switch rapid.IntRange(0, 3).Draw(t, label+":kind") {
	case 0:
		return "null"
	case 1:
		return rawEnum(t, label+":str", "auto", "any")
	default:
		fields := []RawField{{Key: "type", Value: rawEnum(t, label+":type", "auto", "any", "tool", "none")}}
		fields = optional(t, label, fields, "name", func() string { return rawText(t, label+":name") })
		fields = optional(t, label, fields, "disable_parallel_tool_use", func() string { lit, _ := RawBool(t, label+":dp"); return lit })
		return RawObject(t, label, fields)
	}
}

func anthropicThinking(t *rapid.T, label string) string {
	return nullOr(t, label, func() string {
		var fields []RawField
		fields = optional(t, label, fields, "type", func() string {
			return nullOr(t, label+":type-null", func() string {

				return rawEnum(t, label+":type", "enabled", "disabled", "adaptive", " enabled ", "")
			})
		})
		fields = optional(t, label, fields, "budget_tokens", func() string {
			return nullOr(t, label+":budget-null", func() string { return RawInt(t, label+":budget", 0, 32000) })
		})
		fields = optional(t, label, fields, "display", func() string { return rawEnum(t, label+":display", "summarized", "omitted", " x ", "") })
		return RawObject(t, label+":obj", WithUnknownFields(t, label+":unknown", fields, 1))
	})
}

func anthropicOutputConfig(t *rapid.T, label string) string {
	return nullOr(t, label, func() string {
		var fields []RawField
		fields = optional(t, label, fields, "effort", func() string {

			return rawEnum(t, label+":effort", "low", "medium", "high", "xhigh", "max", "HIGH", " ")
		})

		fields = optional(t, label, fields, "format", func() string {
			switch rapid.IntRange(0, 3).Draw(t, label+":format-kind") {
			case 0:
				return "null"
			case 1:
				return RawObject(t, label+":fmt", []RawField{{Key: "type", Value: rawEnum(t, label+":fmt-type", "json_schema", "")}, {Key: "schema", Value: rawSchemaObject(t, label+":fmt-schema")}})
			case 2:
				return RawObject(t, label+":fmt", []RawField{{Key: "type", Value: RawString(t, label+":fmt-type", "")}})
			default:
				return RawObject(t, label+":fmt", nil)
			}
		})
		return RawObject(t, label+":obj", WithUnknownFields(t, label+":unknown", fields, 1))
	})
}

// ---------------------------------------------------------------------------
// OpenAI Chat Completions
// ---------------------------------------------------------------------------

// OpenAIChatRequest handles open ai chat request.
func OpenAIChatRequest(t *rapid.T) GeneratedRequest {
	model := ModelName(t, "model")
	var fields []RawField
	modelInBody := rapid.IntRange(0, 9).Draw(t, "model:present") != 0
	if modelInBody {
		fields = append(fields, RawField{Key: "model", Value: RawString(t, "model:lit", model)})
	} else {
		model = ""
	}
	fields = optional(t, "req", fields, "stream", func() string {
		return nullOr(t, "stream", func() string { lit, _ := RawBool(t, "stream:v"); return lit })
	})
	fields = append(fields, RawField{Key: "messages", Value: nullOr(t, "messages", func() string {
		return rawArrayOf(t, "messages", 0, 5, func(int) string { return openAIChatMessage(t, "msg") })
	})})
	fields = optional(t, "req", fields, "max_tokens", func() string {
		return nullOr(t, "max_tokens", func() string { return RawInt(t, "max_tokens:v", 0, 100000) })
	})
	fields = optional(t, "req", fields, "max_completion_tokens", func() string {
		return nullOr(t, "mct", func() string { return RawInt(t, "mct:v", 0, 100000) })
	})
	fields = optional(t, "req", fields, "temperature", func() string { return nullOr(t, "temperature", func() string { return RawNumber(t, "temperature:v") }) })
	fields = optional(t, "req", fields, "top_p", func() string { return RawNumber(t, "top_p") })
	fields = optional(t, "req", fields, "stop", func() string {
		return rapid.SampledFrom([]string{rawText(t, "stop:s"), rawStringArray(t, "stop:a", 2), "null", "7"}).Draw(t, "stop")
	})
	fields = optional(t, "req", fields, "reasoning_effort", func() string {
		return nullOr(t, "effort", func() string { return rawEnum(t, "effort:v", "low", "medium", "high", "minimal", " ", "") })
	})
	fields = optional(t, "req", fields, "tools", func() string {
		return nullOr(t, "tools", func() string {
			return rawArrayOf(t, "tools", 0, 3, func(int) string { return openAIChatTool(t, "tool") })
		})
	})

	fields = optional(t, "req", fields, "tool_choice", func() string {
		return rapid.SampledFrom([]string{
			rawEnum(t, "tc:s", "auto", "none", "required"),
			RawObject(t, "tc:o", []RawField{{Key: "type", Value: RawString(t, "tc:type", "function")}, {Key: "function", Value: RawObject(t, "tc:fn", []RawField{{Key: "name", Value: rawText(t, "tc:name")}})}}),
			"null",
		}).Draw(t, "tool_choice")
	})
	fields = optional(t, "req", fields, "web_search_options", func() string {
		return nullOr(t, "wso", func() string {
			f := []RawField{}
			f = optional(t, "wso", f, "search_context_size", func() string { return rawEnum(t, "wso:size", "low", "medium", "high") })
			return RawObject(t, "wso:obj", WithUnknownFields(t, "wso:unknown", f, 1))
		})
	})
	fields = optional(t, "req", fields, "response_format", func() string { return openAIResponseFormat(t, "rf") })
	fields = optional(t, "req", fields, "metadata", func() string { return stringMap(t, "metadata") })
	fields = optional(t, "req", fields, "prompt_cache_key", func() string { return nullOr(t, "pck", func() string { return rawText(t, "pck:v") }) })
	fields = optional(t, "req", fields, "prompt_cache_retention", func() string {
		return nullOr(t, "pcr", func() string { return rawEnum(t, "pcr:v", "in_memory", "24h", "") })
	})
	fields = optional(t, "req", fields, "service_tier", func() string { return rawEnum(t, "tier", "auto", "default", "flex", "priority") })
	fields = optional(t, "req", fields, "user", func() string { return rawText(t, "user") })
	fields = optional(t, "req", fields, "seed", func() string { return RawNumber(t, "seed") })
	fields = optional(t, "req", fields, "stream_options", func() string {
		return RawObject(t, "so", []RawField{{Key: "include_usage", Value: "true"}})
	})
	fields = WithUnknownFields(t, "req:unknown", fields, 3)
	return GeneratedRequest{
		Path:        "/v1/chat/completions",
		Headers:     http.Header{},
		Body:        []byte(RawWS(t, "lead") + RawObject(t, "body", fields) + RawWS(t, "trail")),
		Model:       model,
		ModelInBody: modelInBody,
	}
}

func openAIChatMessage(t *rapid.T, label string) string {
	role := rapid.SampledFrom([]string{"system", "developer", "user", "user", "assistant", "tool"}).Draw(t, label+":role")
	fields := []RawField{{Key: "role", Value: RawString(t, label+":role-lit", role)}}
	switch role {
	case "system":
		fields = append(fields, RawField{Key: "content", Value: rapid.SampledFrom([]string{rawText(t, label+":sys"), "null", openAIChatParts(t, label+":sys-parts")}).Draw(t, label+":sys-pick")})
	case "tool":
		fields = append(fields, RawField{Key: "tool_call_id", Value: rawText(t, label+":tcid")})

		fields = append(fields, RawField{Key: "content", Value: rapid.SampledFrom([]string{rawText(t, label+":tool"), "null",
			rawArrayOf(t, label+":tool-parts", 0, 2, func(int) string {
				return RawObject(t, label+":tp", []RawField{{Key: "type", Value: rawEnum(t, label+":tpt", "text", "input_text", "output_text", "image_url")}, {Key: "text", Value: rawText(t, label+":tptext")}})
			}), openAIChatToolParts(t, label+":tool-media")}).Draw(t, label+":tool-pick")})
	case "assistant":
		fields = optional(t, label, fields, "content", func() string {
			return rapid.SampledFrom([]string{rawText(t, label+":text"), "null", openAIChatParts(t, label+":parts")}).Draw(t, label+":pick")
		})
		fields = optional(t, label, fields, "tool_calls", func() string {
			return rawArrayOf(t, label+":calls", 0, 2, func(int) string {
				return RawObject(t, label+":call", []RawField{
					{Key: "id", Value: rawText(t, label+":call-id")},
					{Key: "type", Value: RawString(t, label+":call-type", "function")},
					{Key: "function", Value: RawObject(t, label+":fn", []RawField{
						{Key: "name", Value: rawText(t, label+":fn-name")},
						{Key: "arguments", Value: RawString(t, label+":fn-args", rapid.SampledFrom([]string{`{"a":1}`, `{ "path" : "x" , "n":[1,2] }`, "not json", ""}).Draw(t, label+":args"))},
					})},
				})
			})
		})
		fields = optional(t, label, fields, "reasoning_content", func() string { return rawText(t, label+":rc") })
	default:
		fields = append(fields, RawField{Key: "content", Value: rapid.SampledFrom([]string{rawText(t, label+":text"), "null", openAIChatParts(t, label+":parts"), openAIChatParts(t, label+":parts2")}).Draw(t, label+":pick")})
	}
	fields = optional(t, label, fields, "name", func() string { return rawText(t, label+":name") })
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func openAIChatParts(t *rapid.T, label string) string {
	return openAIChatPartsOf(t, label, true)
}

func openAIChatToolParts(t *rapid.T, label string) string {
	return openAIChatPartsOf(t, label, false)
}

func openAIChatPartsOf(t *rapid.T, label string, allowMismatch bool) string {
	return rawArrayOf(t, label, 0, 3, func(int) string {
		kind := rapid.IntRange(0, 6).Draw(t, label+":kind")
		if kind == 4 && !allowMismatch {
			kind = 0
		}
		switch kind {
		case 0:
			return RawObject(t, label+":text", []RawField{{Key: "type", Value: rawEnum(t, label+":tt", "text", "input_text", "output_text")}, {Key: "text", Value: rawText(t, label+":t")}})
		case 1:
			f := []RawField{{Key: "type", Value: rawEnum(t, label+":it", "image_url", "input_image")}}
			f = optional(t, label, f, "image_url", func() string {
				return nullOr(t, label+":iu-null", func() string {
					return RawObject(t, label+":iu", []RawField{{Key: "url", Value: rawEnum(t, label+":url", "https://example.com/a.png", "data:image/png;base64,QUJD")}, {Key: "detail", Value: rawEnum(t, label+":detail", "low", "auto")}})
				})
			})
			return RawObject(t, label+":image", f)
		case 2:
			f := []RawField{{Key: "type", Value: rawEnum(t, label+":ft", "file", "input_file")}}
			f = optional(t, label, f, "file", func() string {
				inner := []RawField{}
				inner = optional(t, label+":file", inner, "file_data", func() string {
					return rawEnum(t, label+":fd", "data:application/pdf;base64,QUJD", "data:audio/wav;base64,UklG", "QUJD", "")
				})
				inner = optional(t, label+":file", inner, "file_id", func() string { return rawText(t, label+":fid") })
				inner = optional(t, label+":file", inner, "filename", func() string { return rawText(t, label+":fname") })
				return RawObject(t, label+":fileobj", inner)
			})
			return RawObject(t, label+":file", f)
		case 3:
			audio := rapid.SampledFrom([]string{"typed", "typed", "unknown", "null"}).Draw(t, label+":ia-kind")
			value := "null"
			switch audio {
			case "typed":
				value = RawObject(t, label+":ia", []RawField{{Key: "data", Value: rawEnum(t, label+":iad", "UklGRg==", "SUQz")}, {Key: "format", Value: rawEnum(t, label+":iaf", "wav", "mp3")}})
			case "unknown":
				value = rawUnknownObject(t, label+":ia")
			}
			return RawObject(t, label+":audio", []RawField{{Key: "type", Value: RawString(t, label+":at", "input_audio")}, {Key: "input_audio", Value: value}})
		case 4:

			return RawObject(t, label+":bad", []RawField{{Key: "type", Value: RawString(t, label+":bt", "image_url")}, {Key: "image_url", Value: rawText(t, label+":bad-url")}})
		default:
			return RawObject(t, label+":plain", WithUnknownFields(t, label+":unknown", []RawField{{Key: "type", Value: RawString(t, label+":pt", "text")}, {Key: "text", Value: rawText(t, label+":pt-text")}}, 1))
		}
	})
}

func openAIChatTool(t *rapid.T, label string) string {
	fn := []RawField{{Key: "name", Value: rawText(t, label+":name")}}
	fn = optional(t, label, fn, "description", func() string { return rawText(t, label+":desc") })
	fn = optional(t, label, fn, "parameters", func() string {
		return nullOr(t, label+":p-null", func() string { return rawSchemaObject(t, label+":params") })
	})
	fn = optional(t, label, fn, "strict", func() string { lit, _ := RawBool(t, label+":strict"); return lit })
	return RawObject(t, label, []RawField{
		{Key: "type", Value: rawEnum(t, label+":type", "function", "custom")},
		{Key: "function", Value: RawObject(t, label+":fn", fn)},
	})
}

func openAIResponseFormat(t *rapid.T, label string) string {
	switch rapid.IntRange(0, 5).Draw(t, label+":kind") {
	case 0:
		return "null"
	case 1:
		return RawObject(t, label, []RawField{{Key: "type", Value: rawEnum(t, label+":type", "json_object", "text")}})
	case 2:
		return RawObject(t, label, []RawField{
			{Key: "type", Value: RawString(t, label+":type", "json_schema")},
			{Key: "json_schema", Value: RawObject(t, label+":js", []RawField{{Key: "name", Value: rawText(t, label+":name")}, {Key: "schema", Value: rawSchemaObject(t, label+":schema")}, {Key: "strict", Value: "true"}})},
		})
	case 3:
		return RawObject(t, label, []RawField{{Key: "type", Value: RawString(t, label+":type", "")}})
	case 4:
		return RawObject(t, label, []RawField{{Key: "format", Value: RawObject(t, label+":nested", []RawField{{Key: "type", Value: RawString(t, label+":ntype", "json_object")}})}})
	default:
		return RawObject(t, label, nil)
	}
}

func stringMap(t *rapid.T, label string) string {
	return nullOr(t, label, func() string {
		n := rapid.IntRange(0, 3).Draw(t, label+":n")
		var fields []RawField
		for i := 0; i < n; i++ {
			fields = append(fields, RawField{Key: rapid.SampledFrom([]string{"session_id", "user", "trace", "k" + rapid.StringMatching(`[a-z]{1,3}`).Draw(t, label+":k")}).Draw(t, label+":key"), Value: nullOr(t, label+":v-null", func() string { return rawText(t, label+":v") })})
		}
		return RawObject(t, label+":obj", dedupeFields(fields))
	})
}

func dedupeFields(fields []RawField) []RawField {
	seen := map[string]bool{}
	out := fields[:0:0]
	for _, f := range fields {
		if seen[f.Key] {
			continue
		}
		seen[f.Key] = true
		out = append(out, f)
	}
	return out
}

// ---------------------------------------------------------------------------
// OpenAI Responses
// ---------------------------------------------------------------------------

// OpenAIResponsesRequest handles open ai responses request.
func OpenAIResponsesRequest(t *rapid.T) GeneratedRequest {
	model := ModelName(t, "model")
	var fields []RawField
	modelInBody := rapid.IntRange(0, 9).Draw(t, "model:present") != 0
	if modelInBody {
		fields = append(fields, RawField{Key: "model", Value: RawString(t, "model:lit", model)})
	} else {
		model = ""
	}
	fields = optional(t, "req", fields, "stream", func() string {
		return nullOr(t, "stream", func() string { lit, _ := RawBool(t, "stream:v"); return lit })
	})
	fields = optional(t, "req", fields, "input", func() string {
		switch rapid.IntRange(0, 4).Draw(t, "input:kind") {
		case 0:
			return rawText(t, "input:s")
		case 1:
			return "null"
		default:
			return rawArrayOf(t, "input", 0, 4, func(int) string { return responsesInputItem(t, "item") })
		}
	})

	fields = optional(t, "req", fields, "messages", func() string {
		return rawArrayOf(t, "messages", 0, 3, func(int) string { return responsesInputItem(t, "msg") })
	})
	fields = optional(t, "req", fields, "instructions", func() string { return nullOr(t, "instr", func() string { return rawText(t, "instr:v") }) })
	fields = optional(t, "req", fields, "max_output_tokens", func() string { return nullOr(t, "mot", func() string { return RawInt(t, "mot:v", 0, 100000) }) })

	fields = optional(t, "req", fields, "max_completion_tokens", func() string { return nullOr(t, "mct", func() string { return RawInt(t, "mct:v", 0, 100000) }) })
	fields = optional(t, "req", fields, "client_metadata", func() string { return stringMap(t, "client_metadata") })
	fields = optional(t, "req", fields, "metadata", func() string { return stringMap(t, "metadata") })

	fields = optional(t, "req", fields, "conversation", func() string {
		return rapid.SampledFrom([]string{rawText(t, "conv:s"), "null", RawObject(t, "conv:o", []RawField{{Key: "id", Value: rawText(t, "conv:id")}})}).Draw(t, "conversation")
	})
	fields = optional(t, "req", fields, "previous_response_id", func() string { return nullOr(t, "prev", func() string { return rawText(t, "prev:v") }) })
	fields = optional(t, "req", fields, "prompt_cache_key", func() string { return nullOr(t, "pck", func() string { return rawText(t, "pck:v") }) })
	fields = optional(t, "req", fields, "prompt_cache_retention", func() string {
		return nullOr(t, "pcr", func() string { return rawEnum(t, "pcr:v", "in_memory", "24h", "") })
	})
	fields = optional(t, "req", fields, "service_tier", func() string { return rawEnum(t, "tier", "auto", "flex", "priority") })
	fields = optional(t, "req", fields, "store", func() string {
		return nullOr(t, "store", func() string { lit, _ := RawBool(t, "store:v"); return lit })
	})
	fields = optional(t, "req", fields, "reasoning", func() string {
		return nullOr(t, "reasoning", func() string {
			f := []RawField{}
			f = optional(t, "reasoning", f, "effort", func() string { return rawEnum(t, "r:effort", "low", "medium", "high", "minimal", "none", "") })
			f = optional(t, "reasoning", f, "summary", func() string { return rawEnum(t, "r:summary", "auto", "detailed", "") })
			return RawObject(t, "reasoning:obj", WithUnknownFields(t, "r:unknown", f, 1))
		})
	})
	fields = optional(t, "req", fields, "temperature", func() string { return RawNumber(t, "temperature") })
	fields = optional(t, "req", fields, "top_p", func() string { return RawNumber(t, "top_p") })

	fields = optional(t, "req", fields, "tool_choice", func() string {
		return rapid.SampledFrom([]string{
			rawEnum(t, "tc:s", "auto", "none", "required"),
			RawObject(t, "tc:o", []RawField{{Key: "type", Value: rawEnum(t, "tc:type", "function", "web_search")}, {Key: "name", Value: rawText(t, "tc:name")}}),
			"null",
		}).Draw(t, "tool_choice")
	})
	fields = optional(t, "req", fields, "tools", func() string {
		return nullOr(t, "tools", func() string {
			return rawArrayOf(t, "tools", 0, 3, func(int) string { return responsesTool(t, "tool") })
		})
	})
	fields = optional(t, "req", fields, "text", func() string {
		return nullOr(t, "text", func() string {
			f := []RawField{}
			f = optional(t, "text", f, "format", func() string { return openAIResponseFormat(t, "text:format") })
			f = optional(t, "text", f, "verbosity", func() string { return rawEnum(t, "text:verbosity", "low", "high") })
			return RawObject(t, "text:obj", f)
		})
	})
	fields = optional(t, "req", fields, "include", func() string { return rawStringArray(t, "include", 2) })
	fields = optional(t, "req", fields, "truncation", func() string { return rawEnum(t, "truncation", "auto", "disabled") })
	fields = optional(t, "req", fields, "parallel_tool_calls", func() string { lit, _ := RawBool(t, "ptc"); return lit })
	fields = WithUnknownFields(t, "req:unknown", fields, 3)
	return GeneratedRequest{
		Path:        "/v1/responses",
		Headers:     http.Header{},
		Body:        []byte(RawWS(t, "lead") + RawObject(t, "body", fields) + RawWS(t, "trail")),
		Model:       model,
		ModelInBody: modelInBody,
	}
}

func responsesContentParts(t *rapid.T, label string) string {
	return responsesContentPartsOf(t, label, []string{"input_text", "output_text", "input_image", "input_file", "input_audio", "refusal"})
}

func responsesFunctionCallOutputParts(t *rapid.T, label string) string {
	return responsesContentPartsOf(t, label, []string{"input_text", "output_text", "input_image", "input_file"})
}

func responsesContentPartsOf(t *rapid.T, label string, kinds []string) string {
	return rawArrayOf(t, label, 0, 3, func(int) string {
		kind := rapid.SampledFrom(kinds).Draw(t, label+":kind")
		f := []RawField{{Key: "type", Value: RawString(t, label+":type", kind)}}
		switch kind {
		case "input_text", "output_text", "refusal":
			f = optional(t, label, f, "text", func() string { return rawText(t, label+":text") })
		case "input_image":
			f = optional(t, label, f, "image_url", func() string {
				return rawEnum(t, label+":url", "https://example.com/i.png", "data:image/png;base64,QUJD")
			})
			f = optional(t, label, f, "detail", func() string { return rawEnum(t, label+":detail", "auto", "low") })
		case "input_file":
			f = optional(t, label, f, "file_data", func() string {
				return rawEnum(t, label+":fd", "data:application/pdf;base64,QUJD", "data:audio/mpeg;base64,SUQz", "QUJD")
			})
			f = optional(t, label, f, "file_id", func() string { return rawText(t, label+":fid") })
			f = optional(t, label, f, "filename", func() string { return rawText(t, label+":fname") })
		case "input_audio":
			f = optional(t, label, f, "input_audio", func() string {
				return nullOr(t, label+":ia-null", func() string {
					return RawObject(t, label+":ia", []RawField{{Key: "data", Value: rawEnum(t, label+":iad", "UklGRg==", "SUQz")}, {Key: "format", Value: rawEnum(t, label+":iaf", "wav", "mp3")}})
				})
			})
		}
		return RawObject(t, label+":part", WithUnknownFields(t, label+":unknown", f, 1))
	})
}

func responsesInputItem(t *rapid.T, label string) string {
	var fields []RawField
	switch rapid.SampledFrom([]string{"message", "message", "easy", "function_call", "function_call_output", "reasoning", "item_reference", "web_search_call", "tool_outputs",
		"custom_tool_call", "custom_tool_call_output", "agent_message", "additional_tools", "compaction", "compaction_trigger"}).Draw(t, label+":kind") {
	case "custom_tool_call":
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "custom_tool_call")},
			RawField{Key: "call_id", Value: rawText(t, label+":call")},
			RawField{Key: "name", Value: rawText(t, label+":name")},
			RawField{Key: "input", Value: rawText(t, label+":input")},
		)
		fields = optional(t, label, fields, "namespace", func() string { return rawText(t, label+":ns") })
		fields = optional(t, label, fields, "id", func() string { return RawString(t, label+":id", "ctc_1") })
	case "custom_tool_call_output":
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "custom_tool_call_output")},
			RawField{Key: "call_id", Value: rawText(t, label+":call")},
			RawField{Key: "output", Value: rapid.SampledFrom([]string{rawText(t, label+":out"), "null", responsesFunctionCallOutputParts(t, label+":out-parts")}).Draw(t, label+":output")},
		)
	case "agent_message":
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "agent_message")},
			RawField{Key: "author", Value: rawText(t, label+":author")},
			RawField{Key: "recipient", Value: rawText(t, label+":recipient")},
			RawField{Key: "content", Value: rawArrayOf(t, label+":parts", 0, 3, func(int) string {
				switch rapid.SampledFrom([]string{"input_text", "input_image", "encrypted_content"}).Draw(t, label+":pk") {
				case "input_text":
					return RawObject(t, label+":pt", []RawField{{Key: "type", Value: RawString(t, label+":ptt", "input_text")}, {Key: "text", Value: rawText(t, label+":ptx")}})
				case "input_image":
					return RawObject(t, label+":pi", []RawField{{Key: "type", Value: RawString(t, label+":pit", "input_image")}, {Key: "image_url", Value: rawEnum(t, label+":piu", "https://example.com/a.png", "data:image/png;base64,QUJD")}})
				default:
					return RawObject(t, label+":pe", []RawField{{Key: "type", Value: RawString(t, label+":pet", "encrypted_content")}, {Key: "encrypted_content", Value: rawText(t, label+":pex")}})
				}
			})},
		)
		fields = optional(t, label, fields, "agent", func() string {
			return RawObject(t, label+":agent", []RawField{{Key: "agent_name", Value: rawText(t, label+":agent_name")}})
		})
	case "additional_tools":
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "additional_tools")},
			RawField{Key: "role", Value: RawString(t, label+":role", "developer")},
			RawField{Key: "tools", Value: rawArrayOf(t, label+":tools", 0, 2, func(int) string { return responsesTool(t, label+":tool") })},
		)
	case "compaction":
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "compaction")},
			RawField{Key: "encrypted_content", Value: rawText(t, label+":enc")},
		)
		fields = optional(t, label, fields, "id", func() string { return RawString(t, label+":id", "cmp_1") })
	case "compaction_trigger":
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "compaction_trigger")})
	case "message":
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "message")})
		fallthrough
	case "easy":
		fields = append(fields, RawField{Key: "role", Value: rawEnum(t, label+":role", "user", "assistant", "developer", "system")})
		fields = append(fields, RawField{Key: "content", Value: rapid.SampledFrom([]string{rawText(t, label+":text"), "null", responsesContentParts(t, label+":parts")}).Draw(t, label+":content")})
		fields = optional(t, label, fields, "id", func() string {
			return RawString(t, label+":id", "msg_"+rapid.StringMatching(`[a-z0-9]{1,6}`).Draw(t, label+":id:v"))
		})
	case "function_call":
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "function_call")},
			RawField{Key: "call_id", Value: rawText(t, label+":call")},
			RawField{Key: "name", Value: rawText(t, label+":name")},
			RawField{Key: "arguments", Value: RawString(t, label+":args", rapid.SampledFrom([]string{`{"a":1}`, `{ "x" : [1, "y"] }`, ""}).Draw(t, label+":args:v"))},
		)
		fields = optional(t, label, fields, "id", func() string { return RawString(t, label+":id", "fc_1") })
	case "function_call_output":
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "function_call_output")},
			RawField{Key: "call_id", Value: rawText(t, label+":call")},
			RawField{Key: "output", Value: rapid.SampledFrom([]string{rawText(t, label+":out"), "null", responsesFunctionCallOutputParts(t, label+":out-parts")}).Draw(t, label+":output")},
		)
	case "reasoning":
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "reasoning")},
			RawField{Key: "summary", Value: rawArrayOf(t, label+":summary", 0, 2, func(int) string {
				return RawObject(t, label+":sp", []RawField{{Key: "type", Value: RawString(t, label+":spt", "summary_text")}, {Key: "text", Value: rawText(t, label+":spx")}})
			})},
		)
		fields = optional(t, label, fields, "encrypted_content", func() string { return rawText(t, label+":enc") })
		fields = optional(t, label, fields, "id", func() string { return RawString(t, label+":id", "rs_1") })
	case "item_reference":
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "item_reference")}, RawField{Key: "id", Value: rawText(t, label+":ref")})
	case "web_search_call":

		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "web_search_call")},
			RawField{Key: "id", Value: RawString(t, label+":id", "ws_1")},
			RawField{Key: "status", Value: rawEnum(t, label+":status", "completed", "searching")},
		)
		fields = optional(t, label, fields, "action", func() string {
			return RawObject(t, label+":action", []RawField{{Key: "type", Value: RawString(t, label+":at", "search")}, {Key: "query", Value: rawText(t, label+":q")}})
		})
	default:
		fields = append(fields,
			RawField{Key: "type", Value: RawString(t, label+":type", "tool_outputs")},
			RawField{Key: "outputs", Value: rawArrayOf(t, label+":outs", 0, 2, func(int) string {
				return RawObject(t, label+":o", []RawField{{Key: "call_id", Value: rawText(t, label+":oc")}, {Key: "output", Value: rawText(t, label+":oo")}})
			})},
		)
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func responsesTool(t *rapid.T, label string) string {
	kind := rapid.SampledFrom([]string{"function", "function", "web_search", "web_search_preview", "file_search", "code_interpreter", "custom", "namespace"}).Draw(t, label+":kind")
	fields := []RawField{{Key: "type", Value: RawString(t, label+":type", kind)}}
	switch kind {
	case "custom":
		fields = optional(t, label, fields, "name", func() string { return rawText(t, label+":name") })
		fields = optional(t, label, fields, "description", func() string { return rawText(t, label+":desc") })
		fields = optional(t, label, fields, "format", func() string {
			return RawObject(t, label+":format", []RawField{
				{Key: "type", Value: RawString(t, label+":ft", "grammar")},
				{Key: "syntax", Value: rawEnum(t, label+":fs", "lark", "regex")},
				{Key: "definition", Value: rawText(t, label+":fd")},
			})
		})
	case "namespace":
		fields = append(fields, RawField{Key: "name", Value: rawText(t, label+":name")})
		fields = optional(t, label, fields, "description", func() string { return rawText(t, label+":desc") })
		fields = optional(t, label, fields, "tools", func() string {
			return rawArrayOf(t, label+":children", 0, 2, func(int) string {
				child := []RawField{{Key: "type", Value: rawEnum(t, label+":ct", "function", "custom")}, {Key: "name", Value: rawText(t, label+":cn")}}
				child = optional(t, label+":c", child, "description", func() string { return rawText(t, label+":cd") })
				child = optional(t, label+":c", child, "parameters", func() string {
					return nullOr(t, label+":cp", func() string { return rawSchemaObject(t, label+":cps") })
				})
				return RawObject(t, label+":child", child)
			})
		})
	case "function":
		if Maybe(t, label+":nested") {
			fields = append(fields, RawField{Key: "function", Value: RawObject(t, label+":fn", []RawField{{Key: "name", Value: rawText(t, label+":fname")}, {Key: "parameters", Value: rawSchemaObject(t, label+":fparams")}})})
		} else {
			fields = append(fields, RawField{Key: "name", Value: rawText(t, label+":name")})
			fields = optional(t, label, fields, "description", func() string { return rawText(t, label+":desc") })
			fields = optional(t, label, fields, "parameters", func() string { return rawSchemaObject(t, label+":params") })
			fields = optional(t, label, fields, "strict", func() string { return "true" })
		}
	case "web_search", "web_search_preview":
		fields = optional(t, label, fields, "search_context_size", func() string { return rawEnum(t, label+":size", "low", "high") })
	case "file_search":
		fields = append(fields, RawField{Key: "vector_store_ids", Value: rawStringArray(t, label+":vs", 2)})
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

// ---------------------------------------------------------------------------
// Google Gemini generateContent
// ---------------------------------------------------------------------------

// GeminiGenerateContentRequest handles gemini generate content request.
func GeminiGenerateContentRequest(t *rapid.T) GeneratedRequest {
	model := rapid.SampledFrom([]string{"gemini-2.5-pro", "gemini-2.0-flash", "gemini-2.5-flash-image", "imagen-x", "gemini-exp-1206"}).Draw(t, "model")
	action := rapid.SampledFrom([]string{"generateContent", "streamGenerateContent"}).Draw(t, "action")
	version := "v1beta"
	var fields []RawField
	fields = append(fields, RawField{Key: "contents", Value: nullOr(t, "contents", func() string {
		return rawArrayOf(t, "contents", 0, 4, func(int) string { return geminiContent(t, "content") })
	})})
	fields = optional(t, "req", fields, "systemInstruction", func() string {
		return nullOr(t, "si", func() string {
			f := []RawField{{Key: "parts", Value: rawArrayOf(t, "si:parts", 0, 2, func(int) string {
				return RawObject(t, "si:part", []RawField{{Key: "text", Value: rawText(t, "si:text")}})
			})}}
			f = optional(t, "si", f, "role", func() string { return rawEnum(t, "si:role", "user", "system") })
			return RawObject(t, "si:obj", f)
		})
	})
	fields = optional(t, "req", fields, "tools", func() string {
		return nullOr(t, "tools", func() string { return rawArrayOf(t, "tools", 0, 3, func(int) string { return geminiTool(t, "tool") }) })
	})

	toolConfigKey := rapid.SampledFrom([]string{"toolConfig", "toolConfig", "tool_config"}).Draw(t, "tc:key")
	fields = optional(t, "req", fields, toolConfigKey, func() string {
		return nullOr(t, "tc", func() string {
			f := []RawField{}
			callingKey := rapid.SampledFrom([]string{"functionCallingConfig", "functionCallingConfig", "function_calling_config"}).Draw(t, "fcc:key")
			f = optional(t, "tc", f, callingKey, func() string {
				return nullOr(t, "fcc", func() string {
					inner := []RawField{}
					inner = optional(t, "fcc", inner, "mode", func() string { return rawEnum(t, "fcc:mode", "AUTO", "ANY", "NONE", "auto", "VALIDATED", "", " ") })
					inner = optional(t, "fcc", inner, "allowedFunctionNames", func() string { return rawStringArray(t, "fcc:allowed", 2) })
					return RawObject(t, "fcc:obj", inner)
				})
			})
			return RawObject(t, "tc:obj", f)
		})
	})
	fields = optional(t, "req", fields, "generationConfig", func() string { return geminiGenerationConfig(t, "gc") })
	fields = optional(t, "req", fields, "cachedContent", func() string { return rawEnum(t, "cached", "cachedContents/abc", " cachedContents/x ", "") })
	fields = optional(t, "req", fields, "serviceTier", func() string { return rawEnum(t, "tier", "standard", "flex", "") })
	fields = optional(t, "req", fields, "safetySettings", func() string {
		return rawArrayOf(t, "safety", 0, 2, func(int) string {
			return RawObject(t, "safety:item", []RawField{{Key: "category", Value: RawString(t, "safety:c", "HARM_CATEGORY_HATE_SPEECH")}, {Key: "threshold", Value: RawString(t, "safety:t", "BLOCK_NONE")}})
		})
	})
	fields = WithUnknownFields(t, "req:unknown", fields, 3)
	return GeneratedRequest{
		Path:    "/" + version + "/models/" + model + ":" + action,
		Headers: http.Header{},
		Body:    []byte(RawWS(t, "lead") + RawObject(t, "body", fields) + RawWS(t, "trail")),
		Model:   model,
	}
}

func geminiContent(t *rapid.T, label string) string {
	fields := []RawField{}
	fields = optional(t, label, fields, "role", func() string { return rawEnum(t, label+":role", "user", "model", "function") })
	fields = append(fields, RawField{Key: "parts", Value: nullOr(t, label+":parts-null", func() string {
		return rawArrayOf(t, label+":parts", 0, 4, func(int) string { return geminiPart(t, label+":part") })
	})})
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func geminiFunctionResponsePart(t *rapid.T, label string) string {
	snake := Maybe(t, label+":snake")
	key := func(camel, snakeKey string) string {
		if snake {
			return snakeKey
		}
		return camel
	}
	var fields []RawField
	switch rapid.IntRange(0, 2).Draw(t, label+":kind") {
	case 0:
		fields = append(fields, RawField{Key: "text", Value: rawText(t, label+":text")})
	case 1:
		blob := []RawField{{Key: key("mimeType", "mime_type"), Value: rawEnum(t, label+":mime", "image/png", "application/pdf", "")}}
		blob = optional(t, label, blob, "data", func() string { return rawEnum(t, label+":data", "QUJD", "") })
		fields = append(fields, RawField{Key: key("inlineData", "inline_data"), Value: RawObject(t, label+":blob", blob)})
	default:
		fd := []RawField{{Key: "mimeType", Value: rawEnum(t, label+":fmime", "image/png", "application/pdf")}}
		fd = optional(t, label, fd, "fileUri", func() string {
			return rawEnum(t, label+":uri", "https://example.com/a.pdf?signature=signed%2Fvalue", "https://example.com/a.png")
		})
		fields = append(fields, RawField{Key: key("fileData", "file_data"), Value: RawObject(t, label+":fd", fd)})
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func geminiPart(t *rapid.T, label string) string {
	var fields []RawField
	snake := Maybe(t, label+":snake")
	key := func(camel, snakeKey string) string {
		if snake {
			return snakeKey
		}
		return camel
	}
	switch rapid.IntRange(0, 6).Draw(t, label+":kind") {
	case 0:
		fields = append(fields, RawField{Key: "text", Value: rawText(t, label+":text")})
	case 1:
		fields = append(fields, RawField{Key: "text", Value: rawText(t, label+":thought")}, RawField{Key: "thought", Value: "true"})
		fields = optional(t, label, fields, "thoughtSignature", func() string { return rawText(t, label+":sig") })
	case 2:
		blob := []RawField{{Key: key("mimeType", "mime_type"), Value: rawEnum(t, label+":mime", "image/png", "image/jpeg", "application/pdf", "audio/wav", "")}}
		blob = optional(t, label, blob, "data", func() string { return rawEnum(t, label+":data", "QUJD", "aGVsbG8=", "") })
		fields = append(fields, RawField{Key: key("inlineData", "inline_data"), Value: RawObject(t, label+":blob", blob)})
	case 3:
		fd := []RawField{{Key: key("mimeType", "mime_type"), Value: rawEnum(t, label+":fmime", "image/png", "application/pdf", "video/mp4")}}
		fd = optional(t, label, fd, "fileUri", func() string {
			return rawEnum(t, label+":uri", "https://example.com/a.pdf?signature=signed%2Fvalue", "https://example.com/v.mp4")
		})
		fields = append(fields, RawField{Key: key("fileData", "file_data"), Value: RawObject(t, label+":fd", fd)})
	case 4:
		call := []RawField{{Key: "name", Value: rawText(t, label+":fname")}}
		call = optional(t, label, call, "args", func() string {
			return nullOr(t, label+":args-null", func() string {
				return RawObject(t, label+":args", WithUnknownFields(t, label+":argf", []RawField{{Key: "q", Value: rawText(t, label+":q")}}, 2))
			})
		})
		fields = append(fields, RawField{Key: key("functionCall", "function_call"), Value: RawObject(t, label+":call", call)})
	case 5:
		resp := []RawField{{Key: "name", Value: rawText(t, label+":rname")}}
		resp = optional(t, label, resp, "response", func() string {
			return RawObject(t, label+":resp", WithUnknownFields(t, label+":respf", []RawField{{Key: "result", Value: rawText(t, label+":r")}}, 2))
		})

		resp = optional(t, label, resp, "parts", func() string {
			return nullOr(t, label+":frparts-null", func() string {
				return rawArrayOf(t, label+":frparts", 0, 3, func(int) string { return geminiFunctionResponsePart(t, label+":frpart") })
			})
		})
		fields = append(fields, RawField{Key: key("functionResponse", "function_response"), Value: RawObject(t, label+":fr", resp)})
	default:
		fields = append(fields, RawField{Key: "text", Value: `""`})
		fields = optional(t, label, fields, "executableCode", func() string { return rawUnknownObject(t, label+":code") })
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func geminiTool(t *rapid.T, label string) string {
	key := func(camel, snake string) string {
		if Maybe(t, label+":"+camel+":snake") {
			return snake
		}
		return camel
	}
	switch rapid.IntRange(0, 6).Draw(t, label+":kind") {
	case 0, 1:
		return RawObject(t, label, []RawField{{Key: key("functionDeclarations", "function_declarations"), Value: geminiFunctionDeclarations(t, label)}})
	case 2:
		return RawObject(t, label, []RawField{{Key: key("googleSearch", "google_search"), Value: nullOr(t, label+":gs-null", func() string { return geminiGoogleSearch(t, label+":gs") })}})
	case 3:
		return RawObject(t, label, []RawField{{Key: key("googleSearchRetrieval", "google_search_retrieval"), Value: nullOr(t, label+":gsr-null", func() string { return rawUnknownObject(t, label+":gsr") })}})
	case 4:
		return RawObject(t, label, []RawField{{Key: "codeExecution", Value: rawUnknownObject(t, label+":code")}})
	case 5:
		return RawObject(t, label, []RawField{{Key: key("urlContext", "url_context"), Value: rawUnknownObject(t, label+":url")}})
	default:
		var fields []RawField
		fields = geminiAliasField(t, label, fields, "functionDeclarations", "function_declarations", func() string { return geminiFunctionDeclarations(t, label) })
		fields = geminiAliasField(t, label, fields, "googleSearch", "google_search", func() string {
			return nullOr(t, label+":gs-null", func() string { return geminiGoogleSearch(t, label+":gs") })
		})
		fields = geminiAliasField(t, label, fields, "googleSearchRetrieval", "google_search_retrieval", func() string {
			return nullOr(t, label+":gsr-null", func() string { return rawUnknownObject(t, label+":gsr") })
		})
		fields = geminiAliasField(t, label, fields, "urlContext", "url_context", func() string {
			return nullOr(t, label+":url-null", func() string { return rawUnknownObject(t, label+":url") })
		})
		return RawObject(t, label, fields)
	}
}

func geminiFunctionDeclarations(t *rapid.T, label string) string {
	return rawArrayOf(t, label+":decls", 0, 2, func(int) string {
		f := []RawField{{Key: "name", Value: rawText(t, label+":name")}}
		f = optional(t, label, f, "description", func() string { return rawText(t, label+":desc") })
		f = optional(t, label, f, "parameters", func() string { return rawSchemaObject(t, label+":params") })
		return RawObject(t, label+":decl", f)
	})
}

func geminiGoogleSearch(t *rapid.T, label string) string {
	var f []RawField
	f = geminiAliasField(t, label, f, "excludeDomains", "exclude_domains", func() string { return rawStringArray(t, label+":ex", 2) })
	f = geminiAliasField(t, label, f, "blockingConfidence", "blocking_confidence", func() string {
		return rawEnum(t, label+":bc", "BLOCK_LOW_AND_ABOVE", "BLOCK_ONLY_HIGH", " ", "")
	})
	f = geminiAliasField(t, label, f, "searchTypes", "search_types", func() string { return rawUnknownObject(t, label+":st") })
	f = geminiAliasField(t, label, f, "timeRangeFilter", "time_range_filter", func() string { return rawUnknownObject(t, label+":trf") })
	return RawObject(t, label, f)
}

func geminiAliasField(t *rapid.T, label string, fields []RawField, camel, snake string, value func() string) []RawField {
	switch rapid.IntRange(0, 3).Draw(t, label+":"+camel+":form") {
	case 1:
		return append(fields, RawField{Key: camel, Value: value()})
	case 2:
		return append(fields, RawField{Key: snake, Value: value()})
	case 3:
		return append(fields, RawField{Key: camel, Value: value()}, RawField{Key: snake, Value: value()})
	default:
		return fields
	}
}

func geminiGenerationConfig(t *rapid.T, label string) string {
	return nullOr(t, label, func() string {
		f := []RawField{}
		f = optional(t, label, f, "temperature", func() string { return RawNumber(t, label+":temp") })
		f = optional(t, label, f, "topP", func() string { return RawNumber(t, label+":topp") })
		f = optional(t, label, f, "maxOutputTokens", func() string {
			return nullOr(t, label+":max-null", func() string { return RawInt(t, label+":max", 0, 65536) })
		})
		f = optional(t, label, f, "stopSequences", func() string { return rawStringArray(t, label+":stop", 2) })
		f = optional(t, label, f, "responseMimeType", func() string { return rawEnum(t, label+":mime", "application/json", "text/plain", "text/x.enum", "") })
		f = optional(t, label, f, "responseSchema", func() string {
			return nullOr(t, label+":schema-null", func() string { return rawSchemaObject(t, label+":schema") })
		})
		f = optional(t, label, f, "responseJsonSchema", func() string { return rawSchemaObject(t, label+":jschema") })
		f = optional(t, label, f, "responseModalities", func() string {
			return rawArrayOf(t, label+":mods", 0, 2, func(int) string { return rawEnum(t, label+":mod", "TEXT", "IMAGE", "image", " Image ", "AUDIO") })
		})
		f = optional(t, label, f, "thinkingConfig", func() string {
			return nullOr(t, label+":tc-null", func() string {
				tc := []RawField{}
				tc = optional(t, label+":tc", tc, "thinkingBudget", func() string {
					return nullOr(t, label+":tb-null", func() string { return RawInt(t, label+":tb", -1, 24576) })
				})
				tc = optional(t, label+":tc", tc, "thinkingLevel", func() string { return rawEnum(t, label+":tl", "LOW", "HIGH", "MINIMAL", "medium", "") })
				tc = optional(t, label+":tc", tc, "includeThoughts", func() string { lit, _ := RawBool(t, label+":it"); return lit })
				return RawObject(t, label+":tc", tc)
			})
		})
		f = optional(t, label, f, "candidateCount", func() string { return RawInt(t, label+":cc", 1, 4) })
		f = optional(t, label, f, "seed", func() string { return RawInt(t, label+":seed", 0, 1000) })
		return RawObject(t, label+":obj", WithUnknownFields(t, label+":unknown", f, 1))
	})
}
