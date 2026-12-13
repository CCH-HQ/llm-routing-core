// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"pgregory.net/rapid"
)

func rawTokenCount(t *rapid.T, label string) string {
	return nullOr(t, label, func() string { return RawInt(t, label+":v", 0, 2_000_000) })
}

// ---------------------------------------------------------------------------
// Anthropic Messages
// ---------------------------------------------------------------------------

// AnthropicMessagesResponse handles anthropic messages response.
func AnthropicMessagesResponse(t *rapid.T) []byte {
	var fields []RawField

	if rapid.IntRange(0, 9).Draw(t, "id:absent") != 0 {
		fields = append(fields, RawField{Key: "id", Value: RawString(t, "id", "msg_"+rapid.StringMatching(`[A-Za-z0-9]{1,16}`).Draw(t, "id:v"))})
	}
	fields = optional(t, "resp", fields, "type", func() string { return rawEnum(t, "type", "message", "Message") })
	fields = optional(t, "resp", fields, "role", func() string { return rawEnum(t, "role", "assistant") })
	fields = optional(t, "resp", fields, "model", func() string {
		return nullOr(t, "model", func() string { return RawString(t, "model:lit", ModelName(t, "model:v")) })
	})
	fields = optional(t, "resp", fields, "content", func() string {
		return nullOr(t, "content", func() string {
			return rawArrayOf(t, "content", 0, 4, func(int) string { return anthropicResponseBlock(t, "block") })
		})
	})
	fields = optional(t, "resp", fields, "stop_reason", func() string {
		return nullOr(t, "stop_reason", func() string {
			return rawEnum(t, "stop_reason:v", "end_turn", "max_tokens", "tool_use", "stop_sequence", "pause_turn", "refusal", "")
		})
	})
	fields = optional(t, "resp", fields, "stop_sequence", func() string {
		return nullOr(t, "stop_sequence", func() string { return rawText(t, "stop_sequence:v") })
	})
	fields = optional(t, "resp", fields, "usage", func() string { return nullOr(t, "usage", func() string { return anthropicResponseUsage(t, "usage") }) })
	if rapid.IntRange(0, 9).Draw(t, "count_tokens") == 0 {
		fields = append(fields, RawField{Key: "input_tokens", Value: RawInt(t, "input_tokens", 0, 100000)})
	}
	return []byte(RawObject(t, "resp", WithUnknownFields(t, "resp:unknown", fields, 2)))
}

func anthropicResponseBlock(t *rapid.T, label string) string {
	var fields []RawField
	switch rapid.IntRange(0, 7).Draw(t, label+":kind") {
	case 0:
		return "null"
	case 1:
		fields = []RawField{{Key: "type", Value: RawString(t, label+":type", "text")}, {Key: "text", Value: rawText(t, label+":text")}}
		fields = optional(t, label, fields, "citations", func() string { return nullOr(t, label+":cit", func() string { return RawArray(t, label+":cit", nil) }) })
	case 2:
		fields = []RawField{{Key: "type", Value: RawString(t, label+":type", "thinking")}, {Key: "thinking", Value: rawText(t, label+":thinking")}}
		fields = optional(t, label, fields, "signature", func() string { return rawText(t, label+":sig") })
	case 3:
		fields = []RawField{{Key: "type", Value: RawString(t, label+":type", "redacted_thinking")}, {Key: "data", Value: rawText(t, label+":data")}}
	case 4, 5:
		blockType := rapid.SampledFrom([]string{"tool_use", "server_tool_use"}).Draw(t, label+":tool-type")
		fields = []RawField{
			{Key: "type", Value: RawString(t, label+":type", blockType)},
			{Key: "id", Value: RawString(t, label+":id", "toolu_"+rapid.StringMatching(`[a-z0-9]{1,8}`).Draw(t, label+":id:v"))},
			{Key: "name", Value: rawText(t, label+":name")},
		}
		fields = optional(t, label, fields, "input", func() string { return RawValue(t, label+":input", 2) })
	case 6:
		fields = []RawField{
			{Key: "type", Value: RawString(t, label+":type", "web_search_tool_result")},
			{Key: "tool_use_id", Value: rawText(t, label+":tuid")},
			{Key: "content", Value: RawValue(t, label+":content", 2)},
		}
	default:
		fields = []RawField{{Key: "type", Value: rawText(t, label+":type")}}
		fields = optional(t, label, fields, "text", func() string { return nullOr(t, label+":text", func() string { return rawText(t, label+":text:v") }) })
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func anthropicResponseUsage(t *rapid.T, label string) string {
	var fields []RawField
	for _, key := range []string{"input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
		fields = optional(t, label, fields, key, func() string { return rawTokenCount(t, label+":"+key) })
	}
	fields = optional(t, label, fields, "total_tokens", func() string { return rawTokenCount(t, label+":total") })
	fields = optional(t, label, fields, "cache_creation", func() string {
		return nullOr(t, label+":cc", func() string {
			var cc []RawField
			cc = optional(t, label+":cc", cc, "ephemeral_5m_input_tokens", func() string { return rawTokenCount(t, label+":cc5m") })
			cc = optional(t, label+":cc", cc, "ephemeral_1h_input_tokens", func() string { return rawTokenCount(t, label+":cc1h") })
			return RawObject(t, label+":cc", WithUnknownFields(t, label+":cc:unknown", cc, 1))
		})
	})
	fields = optional(t, label, fields, "server_tool_use", func() string {
		return nullOr(t, label+":stu", func() string {
			var stu []RawField
			stu = optional(t, label+":stu", stu, "web_search_requests", func() string { return rawTokenCount(t, label+":ws") })
			stu = optional(t, label+":stu", stu, "web_fetch_requests", func() string { return rawTokenCount(t, label+":wf") })
			return RawObject(t, label+":stu", WithUnknownFields(t, label+":stu:unknown", stu, 1))
		})
	})
	fields = optional(t, label, fields, "service_tier", func() string {
		return nullOr(t, label+":tier", func() string { return rawEnum(t, label+":tier:v", "standard", "priority") })
	})
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

// ---------------------------------------------------------------------------
// OpenAI Chat Completions
// ---------------------------------------------------------------------------

// OpenAIChatResponse handles open ai chat response.
func OpenAIChatResponse(t *rapid.T) []byte {
	var fields []RawField
	fields = optional(t, "resp", fields, "id", func() string {
		return RawString(t, "id", "chatcmpl-"+rapid.StringMatching(`[A-Za-z0-9]{1,16}`).Draw(t, "id:v"))
	})
	fields = optional(t, "resp", fields, "object", func() string { return rawEnum(t, "object", "chat.completion") })
	fields = optional(t, "resp", fields, "created", func() string { return RawInt(t, "created", 0, 2_000_000_000) })
	fields = optional(t, "resp", fields, "model", func() string {
		return nullOr(t, "model", func() string { return RawString(t, "model:lit", ModelName(t, "model:v")) })
	})
	fields = optional(t, "resp", fields, "system_fingerprint", func() string { return nullOr(t, "fp", func() string { return rawText(t, "fp:v") }) })
	fields = optional(t, "resp", fields, "choices", func() string {
		return nullOr(t, "choices", func() string {
			return rawArrayOf(t, "choices", 0, 3, func(i int) string { return openAIChatChoice(t, "choice", i) })
		})
	})
	fields = optional(t, "resp", fields, "usage", func() string { return nullOr(t, "usage", func() string { return openAIChatUsage(t, "usage") }) })
	if rapid.IntRange(0, 9).Draw(t, "error-null") == 0 {
		fields = append(fields, RawField{Key: "error", Value: "null"})
	}
	return []byte(RawObject(t, "resp", WithUnknownFields(t, "resp:unknown", fields, 2)))
}

func openAIChatChoice(t *rapid.T, label string, index int) string {
	if rapid.IntRange(0, 9).Draw(t, label+":null") == 0 {
		return "null"
	}
	var fields []RawField
	fields = optional(t, label, fields, "index", func() string { return RawInt(t, label+":index", index, index) })
	fields = optional(t, label, fields, "message", func() string {
		return nullOr(t, label+":message", func() string { return openAIChatResponseMessage(t, label+":message") })
	})
	fields = optional(t, label, fields, "finish_reason", func() string {
		return nullOr(t, label+":finish", func() string {
			return rawEnum(t, label+":finish:v", "stop", "length", "tool_calls", "content_filter", "function_call", "")
		})
	})
	fields = optional(t, label, fields, "logprobs", func() string { return "null" })
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func openAIChatResponseMessage(t *rapid.T, label string) string {
	var fields []RawField
	fields = optional(t, label, fields, "role", func() string { return rawEnum(t, label+":role", "assistant") })
	fields = optional(t, label, fields, "content", func() string {
		switch rapid.IntRange(0, 3).Draw(t, label+":content:kind") {
		case 0:
			return "null"
		case 1:
			return RawValue(t, label+":content:any", 2)
		default:
			return rawText(t, label+":content")
		}
	})
	fields = optional(t, label, fields, "reasoning_content", func() string { return nullOr(t, label+":rc", func() string { return rawText(t, label+":rc:v") }) })
	fields = optional(t, label, fields, "refusal", func() string {
		return nullOr(t, label+":refusal", func() string { return rawText(t, label+":refusal:v") })
	})
	fields = optional(t, label, fields, "tool_calls", func() string {
		return nullOr(t, label+":tc", func() string {
			return rawArrayOf(t, label+":tc", 0, 3, func(int) string {
				if rapid.IntRange(0, 9).Draw(t, label+":tc:null") == 0 {
					return "null"
				}
				var call []RawField
				call = optional(t, label+":tc", call, "id", func() string {
					return RawString(t, label+":tc:id", "call_"+rapid.StringMatching(`[a-z0-9]{1,8}`).Draw(t, label+":tc:id:v"))
				})
				call = optional(t, label+":tc", call, "type", func() string { return rawEnum(t, label+":tc:type", "function") })
				call = optional(t, label+":tc", call, "function", func() string {
					return nullOr(t, label+":tc:fn", func() string {
						var fn []RawField
						fn = optional(t, label+":tc:fn", fn, "name", func() string { return rawText(t, label+":tc:fn:name") })
						fn = optional(t, label+":tc:fn", fn, "arguments", func() string { return rawText(t, label+":tc:fn:args") })
						return RawObject(t, label+":tc:fn", WithUnknownFields(t, label+":tc:fn:unknown", fn, 1))
					})
				})
				return RawObject(t, label+":tc:call", WithUnknownFields(t, label+":tc:unknown", call, 1))
			})
		})
	})
	fields = optional(t, label, fields, "annotations", func() string {
		return nullOr(t, label+":ann", func() string {
			return rawArrayOf(t, label+":ann", 0, 2, func(int) string {
				if rapid.IntRange(0, 9).Draw(t, label+":ann:null") == 0 {
					return "null"
				}
				var ann []RawField
				ann = optional(t, label+":ann", ann, "type", func() string { return rawEnum(t, label+":ann:type", "url_citation", "file_citation") })
				ann = optional(t, label+":ann", ann, "url_citation", func() string { return rawUnknownObject(t, label+":ann:uc") })
				return RawObject(t, label+":ann:item", ann)
			})
		})
	})
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func openAIChatUsage(t *rapid.T, label string) string {
	var fields []RawField
	for _, key := range []string{"prompt_tokens", "completion_tokens", "total_tokens"} {
		fields = optional(t, label, fields, key, func() string { return rawTokenCount(t, label+":"+key) })
	}
	fields = optional(t, label, fields, "prompt_tokens_details", func() string {
		return nullOr(t, label+":ptd", func() string {
			var details []RawField
			for _, key := range []string{"cached_tokens", "audio_tokens", "image_tokens"} {
				details = optional(t, label+":ptd", details, key, func() string { return rawTokenCount(t, label+":ptd:"+key) })
			}
			return RawObject(t, label+":ptd", WithUnknownFields(t, label+":ptd:unknown", details, 1))
		})
	})
	fields = optional(t, label, fields, "completion_tokens_details", func() string {
		return nullOr(t, label+":ctd", func() string {
			var details []RawField
			for _, key := range []string{"reasoning_tokens", "audio_tokens", "accepted_prediction_tokens"} {
				details = optional(t, label+":ctd", details, key, func() string { return rawTokenCount(t, label+":ctd:"+key) })
			}
			return RawObject(t, label+":ctd", WithUnknownFields(t, label+":ctd:unknown", details, 1))
		})
	})
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

// ---------------------------------------------------------------------------
// OpenAI Responses
// ---------------------------------------------------------------------------

// OpenAIResponsesResponse handles open ai responses response.
func OpenAIResponsesResponse(t *rapid.T) []byte {
	var fields []RawField
	fields = optional(t, "resp", fields, "id", func() string {
		return RawString(t, "id", "resp_"+rapid.StringMatching(`[A-Za-z0-9]{1,16}`).Draw(t, "id:v"))
	})
	fields = optional(t, "resp", fields, "object", func() string { return rawEnum(t, "object", "response") })
	fields = optional(t, "resp", fields, "created_at", func() string { return RawInt(t, "created_at", 0, 2_000_000_000) })
	fields = optional(t, "resp", fields, "status", func() string {
		return nullOr(t, "status", func() string { return rawEnum(t, "status:v", "completed", "incomplete", "in_progress", "failed") })
	})
	fields = optional(t, "resp", fields, "model", func() string {
		return nullOr(t, "model", func() string { return RawString(t, "model:lit", ModelName(t, "model:v")) })
	})
	fields = optional(t, "resp", fields, "previous_response_id", func() string {
		return nullOr(t, "prev", func() string {
			return RawString(t, "prev:lit", rapid.SampledFrom([]string{"resp_prev", " resp_pad ", "", "  "}).Draw(t, "prev:v"))
		})
	})
	fields = optional(t, "resp", fields, "output", func() string {
		return nullOr(t, "output", func() string {
			return rawArrayOf(t, "output", 0, 5, func(int) string { return responsesOutputItem(t, "item") })
		})
	})
	fields = optional(t, "resp", fields, "usage", func() string { return nullOr(t, "usage", func() string { return responsesUsage(t, "usage") }) })
	fields = optional(t, "resp", fields, "incomplete_details", func() string {
		return nullOr(t, "incomplete", func() string {
			var details []RawField
			details = optional(t, "incomplete", details, "reason", func() string { return rawEnum(t, "incomplete:reason", "max_output_tokens", "content_filter") })
			return RawObject(t, "incomplete", details)
		})
	})
	fields = optional(t, "resp", fields, "tools", func() string {
		return nullOr(t, "tools", func() string {
			return rawArrayOf(t, "tools", 0, 3, func(int) string { return responsesEchoTool(t, "tool") })
		})
	})
	fields = optional(t, "resp", fields, "error", func() string { return "null" })
	return []byte(RawObject(t, "resp", WithUnknownFields(t, "resp:unknown", fields, 2)))
}

func responsesOutputItem(t *rapid.T, label string) string {
	if rapid.IntRange(0, 11).Draw(t, label+":null") == 0 {
		return "null"
	}
	itemID := func() string {
		return RawString(t, label+":id", rapid.StringMatching(`[a-z]{2,4}_[a-z0-9]{1,8}`).Draw(t, label+":id:v"))
	}
	var fields []RawField
	fields = optional(t, label, fields, "id", itemID)
	switch rapid.IntRange(0, 8).Draw(t, label+":kind") {
	case 0, 1:
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "message")})
		fields = optional(t, label, fields, "role", func() string { return rawEnum(t, label+":role", "assistant") })
		fields = optional(t, label, fields, "status", func() string { return rawEnum(t, label+":status", "completed") })
		fields = optional(t, label, fields, "content", func() string {
			return nullOr(t, label+":content", func() string {
				return rawArrayOf(t, label+":content", 0, 3, func(int) string {
					if rapid.IntRange(0, 9).Draw(t, label+":part:null") == 0 {
						return "null"
					}
					var part []RawField
					part = optional(t, label+":part", part, "type", func() string { return rawEnum(t, label+":part:type", "output_text", "refusal") })
					part = optional(t, label+":part", part, "text", func() string {
						return nullOr(t, label+":part:text", func() string { return rawText(t, label+":part:text:v") })
					})
					part = optional(t, label+":part", part, "annotations", func() string { return RawArray(t, label+":part:ann", nil) })
					return RawObject(t, label+":part", part)
				})
			})
		})
	case 2:
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "reasoning")})
		fields = optional(t, label, fields, "summary", func() string {
			return nullOr(t, label+":summary", func() string {
				return rawArrayOf(t, label+":summary", 0, 2, func(int) string {
					var part []RawField
					part = optional(t, label+":summary", part, "type", func() string { return rawEnum(t, label+":summary:type", "summary_text") })
					part = optional(t, label+":summary", part, "text", func() string { return rawText(t, label+":summary:text") })
					return RawObject(t, label+":summary:part", part)
				})
			})
		})
		fields = optional(t, label, fields, "content", func() string {
			return nullOr(t, label+":rcontent", func() string {
				return rawArrayOf(t, label+":rcontent", 0, 2, func(int) string {
					var part []RawField
					part = optional(t, label+":rcontent", part, "type", func() string { return rawEnum(t, label+":rcontent:type", "reasoning_text", "text", "other") })
					part = optional(t, label+":rcontent", part, "text", func() string { return rawText(t, label+":rcontent:text") })
					return RawObject(t, label+":rcontent:part", part)
				})
			})
		})
		fields = optional(t, label, fields, "encrypted_content", func() string { return nullOr(t, label+":enc", func() string { return rawText(t, label+":enc:v") }) })
	case 3:
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "function_call")})
		fields = optional(t, label, fields, "call_id", func() string { return rawText(t, label+":call_id") })
		fields = optional(t, label, fields, "name", func() string { return rawText(t, label+":name") })
		fields = optional(t, label, fields, "arguments", func() string { return rawText(t, label+":args") })
		fields = optional(t, label, fields, "status", func() string { return rawEnum(t, label+":status", "completed") })
	case 4:
		fields = append(fields, RawField{Key: "type", Value: rawEnum(t, label+":type", "web_search_call", "file_search_call")})
		fields = optional(t, label, fields, "status", func() string { return rawEnum(t, label+":status", "completed") })
		fields = optional(t, label, fields, "action", func() string { return rawUnknownObject(t, label+":action") })
	case 5:
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "image_generation_call")})
		fields = optional(t, label, fields, "result", func() string {
			return nullOr(t, label+":result", func() string { return rawEnum(t, label+":result:v", "aGVsbG8=", "", "  ") })
		})
		fields = optional(t, label, fields, "size", func() string { return rawEnum(t, label+":size", "1024x1024", "1536x1024", "", "auto") })
	case 6:
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "code_interpreter_call")})
		fields = optional(t, label, fields, "container_id", func() string { return rawEnum(t, label+":container", "cntr_a", "cntr_b", "") })
		fields = optional(t, label, fields, "code", func() string { return rawText(t, label+":code") })
	case 7:
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "tool_calls")})
		fields = optional(t, label, fields, "tool_calls", func() string {
			return nullOr(t, label+":tc", func() string {
				return rawArrayOf(t, label+":tc", 0, 2, func(int) string {
					var call []RawField
					call = optional(t, label+":tc", call, "id", func() string { return rawText(t, label+":tc:id") })
					call = optional(t, label+":tc", call, "type", func() string { return rawEnum(t, label+":tc:type", "function") })
					call = optional(t, label+":tc", call, "function", func() string {
						var fn []RawField
						fn = optional(t, label+":tc:fn", fn, "name", func() string { return rawText(t, label+":tc:fn:name") })
						fn = optional(t, label+":tc:fn", fn, "arguments", func() string { return rawText(t, label+":tc:fn:args") })
						return RawObject(t, label+":tc:fn", fn)
					})
					return RawObject(t, label+":tc:call", call)
				})
			})
		})
	default:
		fields = append(fields, RawField{Key: "type", Value: rawText(t, label+":type")})
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func responsesUsage(t *rapid.T, label string) string {
	var fields []RawField
	for _, key := range []string{"input_tokens", "output_tokens", "total_tokens"} {
		fields = optional(t, label, fields, key, func() string { return rawTokenCount(t, label+":"+key) })
	}
	fields = optional(t, label, fields, "input_tokens_details", func() string {
		return nullOr(t, label+":itd", func() string {
			var details []RawField
			for _, key := range []string{"cached_tokens", "image_tokens", "audio_tokens"} {
				details = optional(t, label+":itd", details, key, func() string { return rawTokenCount(t, label+":itd:"+key) })
			}
			return RawObject(t, label+":itd", details)
		})
	})
	fields = optional(t, label, fields, "output_tokens_details", func() string {
		return nullOr(t, label+":otd", func() string {
			var details []RawField
			for _, key := range []string{"reasoning_tokens", "audio_tokens"} {
				details = optional(t, label+":otd", details, key, func() string { return rawTokenCount(t, label+":otd:"+key) })
			}
			return RawObject(t, label+":otd", details)
		})
	})
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func responsesEchoTool(t *rapid.T, label string) string {
	var fields []RawField
	switch rapid.IntRange(0, 3).Draw(t, label+":kind") {
	case 0:
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "code_interpreter")})
		fields = optional(t, label, fields, "container", func() string {
			if Maybe(t, label+":container:id") {
				return RawString(t, label+":container", "cntr_x")
			}
			var auto []RawField
			auto = optional(t, label+":auto", auto, "type", func() string { return rawEnum(t, label+":auto:type", "auto") })
			auto = optional(t, label+":auto", auto, "memory_limit", func() string { return rawEnum(t, label+":auto:mem", "1g", "4g", "16G", " 64g ", "") })
			return RawObject(t, label+":auto", auto)
		})
	case 1:
		fields = append(fields, RawField{Key: "type", Value: RawString(t, label+":type", "image_generation")})
		fields = optional(t, label, fields, "size", func() string { return rawEnum(t, label+":size", "1024x1024", "1024x1536", "auto") })
	default:
		fields = append(fields, RawField{Key: "type", Value: rawEnum(t, label+":type", "function", "web_search")})
		fields = optional(t, label, fields, "name", func() string { return rawText(t, label+":name") })
		fields = optional(t, label, fields, "parameters", func() string { return rawSchemaObject(t, label+":params") })
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

// ---------------------------------------------------------------------------
// Gemini generateContent
// ---------------------------------------------------------------------------

// GeminiGenerateContentResponse handles gemini generate content response.
func GeminiGenerateContentResponse(t *rapid.T) []byte {
	var fields []RawField

	if rapid.IntRange(0, 9).Draw(t, "candidates:absent") != 0 {
		fields = append(fields, RawField{Key: "candidates", Value: rawArrayOf(t, "candidates", 1, 3, func(int) string { return geminiCandidate(t, "candidate") })})
	} else {
		fields = optional(t, "resp", fields, "candidates", func() string { return rapid.SampledFrom([]string{"null", "[]"}).Draw(t, "candidates:empty") })
	}
	fields = optional(t, "resp", fields, "usageMetadata", func() string { return nullOr(t, "usage", func() string { return geminiUsageMetadata(t, "usage") }) })
	fields = optional(t, "resp", fields, "modelVersion", func() string {
		return nullOr(t, "model", func() string { return RawString(t, "model:lit", ModelName(t, "model:v")) })
	})
	fields = optional(t, "resp", fields, "responseId", func() string { return rawText(t, "responseId") })
	fields = optional(t, "resp", fields, "promptFeedback", func() string {
		return nullOr(t, "feedback", func() string {
			var feedback []RawField
			feedback = optional(t, "feedback", feedback, "blockReason", func() string { return rawEnum(t, "feedback:reason", "SAFETY", "OTHER", "") })
			return RawObject(t, "feedback", WithUnknownFields(t, "feedback:unknown", feedback, 1))
		})
	})
	return []byte(RawObject(t, "resp", WithUnknownFields(t, "resp:unknown", fields, 2)))
}

func geminiCandidate(t *rapid.T, label string) string {
	if rapid.IntRange(0, 11).Draw(t, label+":null") == 0 {
		return "null"
	}
	var fields []RawField
	fields = optional(t, label, fields, "content", func() string {
		return nullOr(t, label+":content", func() string {
			var content []RawField
			content = optional(t, label+":content", content, "role", func() string { return rawEnum(t, label+":role", "model") })
			content = optional(t, label+":content", content, "parts", func() string {
				return nullOr(t, label+":parts", func() string {
					return rawArrayOf(t, label+":parts", 0, 4, func(int) string { return geminiResponsePart(t, label+":part") })
				})
			})
			return RawObject(t, label+":content", WithUnknownFields(t, label+":content:unknown", content, 1))
		})
	})
	fields = optional(t, label, fields, "finishReason", func() string {
		return nullOr(t, label+":finish", func() string {
			return rawEnum(t, label+":finish:v", "STOP", "MAX_TOKENS", "STOP_SEQUENCE", "SAFETY", "")
		})
	})
	fields = optional(t, label, fields, "index", func() string { return RawInt(t, label+":index", 0, 3) })
	fields = optional(t, label, fields, "groundingMetadata", func() string {
		return nullOr(t, label+":grounding", func() string { return geminiGrounding(t, label+":grounding") })
	})
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func geminiResponsePart(t *rapid.T, label string) string {
	switch rapid.IntRange(0, 9).Draw(t, label+":kind") {
	case 0:
		return "null"
	case 1:
		fields := []RawField{{Key: "text", Value: rawText(t, label+":text")}, {Key: "thought", Value: "true"}}
		fields = optional(t, label, fields, "thoughtSignature", func() string { return rawText(t, label+":sig") })
		return RawObject(t, label, fields)
	case 2, 3:
		key := rapid.SampledFrom([]string{"inlineData", "inline_data"}).Draw(t, label+":inline-key")
		var blob []RawField
		blob = optional(t, label+":blob", blob, rapid.SampledFrom([]string{"mimeType", "mime_type"}).Draw(t, label+":mime-key"), func() string {
			return rawEnum(t, label+":mime", "image/png", "IMAGE/JPEG", "audio/wav", "application/pdf", "")
		})
		blob = optional(t, label+":blob", blob, "data", func() string { return rawEnum(t, label+":data", "aGVsbG8=", "") })
		fields := []RawField{{Key: key, Value: nullOr(t, label+":blob", func() string { return RawObject(t, label+":blob", blob) })}}
		fields = optional(t, label, fields, "thought", func() string { lit, _ := RawBool(t, label+":thought"); return lit })
		fields = optional(t, label, fields, "text", func() string { return rawEnum(t, label+":text", "", "caption") })
		return RawObject(t, label, fields)
	case 4:
		key := rapid.SampledFrom([]string{"fileData", "file_data"}).Draw(t, label+":file-key")
		var file []RawField
		file = optional(t, label+":file", file, "mimeType", func() string { return rawEnum(t, label+":file:mime", "image/png", "application/pdf") })
		file = optional(t, label+":file", file, "fileUri", func() string { return rawText(t, label+":file:uri") })
		return RawObject(t, label, []RawField{{Key: key, Value: RawObject(t, label+":file", file)}})
	case 5, 6:
		key := rapid.SampledFrom([]string{"functionCall", "function_call"}).Draw(t, label+":call-key")
		var call []RawField
		call = optional(t, label+":call", call, "name", func() string { return rawText(t, label+":call:name") })
		call = optional(t, label+":call", call, "args", func() string {
			return nullOr(t, label+":call:args", func() string { return rawUnknownObject(t, label+":call:args:v") })
		})
		fields := []RawField{{Key: key, Value: nullOr(t, label+":call", func() string { return RawObject(t, label+":call", call) })}}
		fields = optional(t, label, fields, "text", func() string { return rawEnum(t, label+":text", "", "pre") })
		return RawObject(t, label, fields)
	case 7:
		key := rapid.SampledFrom([]string{"functionResponse", "function_response"}).Draw(t, label+":fr-key")
		var fr []RawField
		fr = optional(t, label+":fr", fr, "name", func() string { return rawText(t, label+":fr:name") })
		fr = optional(t, label+":fr", fr, "response", func() string { return rawUnknownObject(t, label+":fr:resp") })
		return RawObject(t, label, []RawField{{Key: key, Value: RawObject(t, label+":fr", fr)}})
	default:
		fields := []RawField{{Key: "text", Value: rawText(t, label+":text")}}
		return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
	}
}

func geminiGrounding(t *rapid.T, label string) string {
	var fields []RawField
	fields = optional(t, label, fields, "webSearchQueries", func() string {
		return nullOr(t, label+":queries", func() string { return rawStringArray(t, label+":queries", 3) })
	})
	fields = optional(t, label, fields, "searchEntryPoint", func() string { return RawValue(t, label+":entry", 1) })
	fields = optional(t, label, fields, "groundingChunks", func() string {
		return nullOr(t, label+":chunks", func() string {
			return rawArrayOf(t, label+":chunks", 0, 3, func(int) string {
				var chunk []RawField
				chunk = optional(t, label+":chunk", chunk, "web", func() string { return RawValue(t, label+":chunk:web", 1) })
				chunk = optional(t, label+":chunk", chunk, "maps", func() string { return RawValue(t, label+":chunk:maps", 1) })
				return RawObject(t, label+":chunk", chunk)
			})
		})
	})
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}

func geminiUsageMetadata(t *rapid.T, label string) string {
	var fields []RawField
	for _, key := range []string{"promptTokenCount", "candidatesTokenCount", "totalTokenCount", "cachedContentTokenCount", "thoughtsTokenCount", "toolUsePromptTokenCount"} {
		fields = optional(t, label, fields, key, func() string { return rawTokenCount(t, label+":"+key) })
	}
	for _, key := range []string{"promptTokensDetails", "cacheTokensDetails", "candidatesTokensDetails"} {
		fields = optional(t, label, fields, key, func() string {
			return nullOr(t, label+":"+key, func() string {
				return rawArrayOf(t, label+":"+key, 0, 3, func(int) string {
					var detail []RawField
					detail = optional(t, label+":detail", detail, "modality", func() string { return rawEnum(t, label+":modality", "TEXT", "IMAGE", "image", "AUDIO", "VIDEO") })
					detail = optional(t, label+":detail", detail, "tokenCount", func() string { return rawTokenCount(t, label+":tokenCount") })
					return RawObject(t, label+":detail", detail)
				})
			})
		})
	}
	return RawObject(t, label, WithUnknownFields(t, label+":unknown", fields, 1))
}
