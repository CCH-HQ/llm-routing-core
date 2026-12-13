// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

import "strings"

func init() {
	Register(oaiSharedRules()...)
	Register(oaiChatRules()...)
	Register(oaiChatMessageRules()...)
	Register(oaiChatToolRules()...)
	Register(oaiResponsesRules()...)
	Register(oaiResponsesInputRules()...)
	Register(oaiResponsesToolRules()...)
}

const oaiSchemas = "/components/schemas/"

const oaiChatProps = oaiSchemas + "CreateChatCompletionRequest/allOf/1/properties/"

const oaiResponsesProps = oaiSchemas + "CreateResponse/allOf/2/properties/"

const (
	oaiExUser     = `{"role":"user","content":"Describe a porcelain teapot."}`
	oaiExCall     = `{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"name":"lookup_weather","arguments":"{\"city\":\"Kyoto\"}"}}]}`
	oaiExToolMsg  = `{"role":"tool","tool_call_id":"call_lamp_1","content":"clear sky, 18 degrees"}`
	oaiExTool     = `{"type":"function","function":{"name":"lookup_weather","description":"Look up the weather for a city.","parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}}`
	oaiExFnCall   = `{"type":"function_call","call_id":"call_lamp_1","name":"lookup_weather","arguments":"{\"city\":\"Kyoto\"}"}`
	oaiExFnOutput = `{"type":"function_call_output","call_id":"call_lamp_1","output":"clear sky, 18 degrees"}`
	oaiExRespTool = `{"type":"function","name":"lookup_weather","description":"Look up the weather for a city.","strict":false,"parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}`
)

var oaiReasoningEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

var oaiVerbosities = []string{"low", "medium", "high"}

func oaiOn(endpoint string, bodies ...string) []Example {
	out := make([]Example, 0, len(bodies))
	for _, b := range bodies {
		out = append(out, Example{Endpoint: endpoint, Body: b})
	}
	return out
}

func oaiSharedRules() []Rule {
	chat := func(extra string) string { return oaiChatBody("gpt-4o", extra) }
	resp := func(extra string) string { return oaiResponsesBody("gpt-4o", extra) }
	both := func(chatBodies []string, respBodies ...string) []Example {
		return append(oaiBodies(chatBodies...), oaiOn(OpenAIResponses, respBodies...)...)
	}
	return []Rule{
		oaiRule(
			"openai.shared.temperature",
			oaiPtr(oaiSchemas+"ModelResponseProperties/properties/temperature/anyOf/0"),
			"temperature: type number, minimum 0, maximum 2",
			oaiBothEndpoints,
			oaiNumberBetween("temperature", 0, 2),
			both([]string{chat(`"temperature":0.7`), chat("")}, resp(`"temperature":2`)),
			both([]string{chat(`"temperature":2.5`), chat(`"temperature":"warm"`)}, resp(`"temperature":-0.1`)),
		),
		oaiRule(
			"openai.shared.top_p",
			oaiPtr(oaiSchemas+"ModelResponseProperties/properties/top_p/anyOf/0"),
			"top_p: type number, minimum 0, maximum 1",
			oaiBothEndpoints,
			oaiNumberBetween("top_p", 0, 1),
			both([]string{chat(`"top_p":0.9`), chat(`"top_p":0`)}, resp(`"top_p":1`)),
			both([]string{chat(`"top_p":1.2`)}, resp(`"top_p":-0.5`)),
		),
		oaiRule(
			"openai.shared.top_logprobs_range",
			oaiPtr(oaiSchemas+"ModelResponseProperties/properties/top_logprobs/anyOf/0"),
			"top_logprobs: type integer, minimum 0, maximum 20 — An integer between 0 and 20 specifying the maximum number of most likely tokens to return at each token position, each with an associated log probability.",
			oaiBothEndpoints,
			oaiIntegerBetween("top_logprobs", 0, 20),
			both([]string{chat(`"logprobs":true,"top_logprobs":5`)}, resp(`"top_logprobs":20`)),
			both([]string{chat(`"logprobs":true,"top_logprobs":21`), chat(`"logprobs":true,"top_logprobs":2.5`)}, resp(`"top_logprobs":-1`)),
		),
		oaiRule(
			"openai.shared.metadata_limits",
			oaiPtr(oaiSchemas+"Metadata/anyOf/0"),
			"Set of 16 key-value pairs that can be attached to an object. [...] Keys are strings with a maximum length of 64 characters. Values are strings with a maximum length of 512 characters.",
			oaiBothEndpoints,
			oaiMetadataLimits,
			both([]string{chat(`"metadata":{"shelf":"teapots","room":"study"}`)}, resp(`"metadata":{"shelf":"lamps"}`)),
			both(
				[]string{
					chat(`"metadata":{"` + strings.Repeat("k", 65) + `":"teapots"}`),
					chat(`"metadata":{"shelf":"` + strings.Repeat("v", 513) + `"}`),
					chat(`"metadata":{"shelf":3}`),
					chat(`"metadata":{"k01":"v","k02":"v","k03":"v","k04":"v","k05":"v","k06":"v","k07":"v","k08":"v","k09":"v","k10":"v","k11":"v","k12":"v","k13":"v","k14":"v","k15":"v","k16":"v","k17":"v"}`),
				},
				resp(`"metadata":["shelf"]`),
			),
		),
		oaiRule(
			"openai.shared.safety_identifier_length",
			oaiPtr(oaiSchemas+"ModelResponseProperties/properties/safety_identifier/anyOf/0"),
			"safety_identifier: type string, maxLength 128 — The IDs should be a string that uniquely identifies each user, with a maximum length of 128 characters.",
			oaiBothEndpoints,
			oaiMaxRunes("safety_identifier", 128),
			both([]string{chat(`"safety_identifier":"reader-0042"`)}, resp(`"safety_identifier":"`+strings.Repeat("s", 128)+`"`)),
			both([]string{chat(`"safety_identifier":"` + strings.Repeat("s", 129) + `"`)}, resp(`"safety_identifier":42`)),
		),
		oaiRule(
			"openai.shared.prompt_cache_retention",
			oaiPtr(oaiSchemas+"ModelResponseProperties/properties/prompt_cache_retention/anyOf/0"),
			"prompt_cache_retention: type string, enum [\"in_memory\", \"24h\"]",
			oaiBothEndpoints,
			oaiEnum("prompt_cache_retention", "in_memory", "24h"),
			both([]string{chat(`"prompt_cache_retention":"24h"`)}, resp(`"prompt_cache_retention":"in_memory"`)),
			both([]string{chat(`"prompt_cache_retention":"1h"`)}, resp(`"prompt_cache_retention":"forever"`)),
		),
		oaiRule(
			"openai.shared.prompt_cache_options",
			oaiPtr(oaiSchemas+"PromptCacheOptionsParam"),
			"ttl: PromptCacheTTLEnum, type string, enum [\"30m\"] — Defaults to `30m`, which is currently the only supported value.\nmode: PromptCacheModeEnum, type string, enum [\"implicit\", \"explicit\"]",
			oaiBothEndpoints,
			oaiAll(oaiEnum("prompt_cache_options.ttl", "30m"), oaiEnum("prompt_cache_options.mode", "implicit", "explicit")),
			both([]string{chat(`"prompt_cache_options":{"ttl":"30m","mode":"explicit"}`)}, resp(`"prompt_cache_options":{"mode":"implicit"}`)),
			both([]string{chat(`"prompt_cache_options":{"ttl":"1h"}`)}, resp(`"prompt_cache_options":{"mode":"manual"}`)),
		),
		oaiRule(
			"openai.shared.moderation",
			oaiPtr(oaiSchemas+"ModerationParam"),
			"ModerationParam: required [\"model\"]\nModerationConfigParam (policy.input, policy.output): required [\"mode\"]\nModerationMode: type string, enum [\"score\", \"block\"]",
			oaiBothEndpoints,
			oaiModeration,
			both([]string{chat(`"moderation":{"model":"omni-moderation-latest","policy":{"input":{"mode":"block"}}}`)}, resp(`"moderation":{"model":"omni-moderation-latest"}`)),
			both(
				[]string{chat(`"moderation":{"policy":{"input":{"mode":"block"}}}`), chat(`"moderation":{"model":"omni-moderation-latest","policy":{"output":{"mode":"warn"}}}`)},
				resp(`"moderation":{"model":"omni-moderation-latest","policy":{"input":{}}}`),
			),
		),
	}
}

func oaiChatRules() []Rule {
	chat := func(extra string) string { return oaiChatBody("gpt-4o", extra) }
	return []Rule{
		oaiRule(
			"openai.chat.required_fields",
			oaiPtr(oaiSchemas+"CreateChatCompletionRequest/allOf/1/required"),
			"CreateChatCompletionRequest: required [\"model\", \"messages\"]",
			oaiChatEndpoints,
			oaiTopLevelRequired("model", "messages"),
			oaiBodies(chat("")),
			oaiBodies(`{"messages":[`+oaiExUser+`]}`, `{"model":"gpt-4o"}`),
		),
		oaiRule(
			"openai.chat.messages_min_items",
			oaiPtr(oaiChatProps+"messages/minItems"),
			"messages: type array, minItems 1",
			oaiChatEndpoints,
			oaiArrayLen("messages", 1, oaiNoLimit),
			oaiBodies(chat("")),
			oaiBodies(`{"model":"gpt-4o","messages":[]}`, `{"model":"gpt-4o","messages":"Describe a porcelain teapot."}`),
		),
		oaiRule(
			"openai.chat.frequency_penalty",
			oaiPtr(oaiChatProps+"frequency_penalty"),
			"frequency_penalty: type [number, null], minimum -2, maximum 2",
			oaiChatEndpoints,
			oaiNumberBetween("frequency_penalty", -2, 2),
			oaiBodies(chat(`"frequency_penalty":0.5`), chat(`"frequency_penalty":-2`)),
			oaiBodies(chat(`"frequency_penalty":2.1`), chat(`"frequency_penalty":-3`)),
		),
		oaiRule(
			"openai.chat.presence_penalty",
			oaiPtr(oaiChatProps+"presence_penalty"),
			"presence_penalty: type [number, null], minimum -2, maximum 2",
			oaiChatEndpoints,
			oaiNumberBetween("presence_penalty", -2, 2),
			oaiBodies(chat(`"presence_penalty":2`), chat(`"presence_penalty":null`)),
			oaiBodies(chat(`"presence_penalty":2.5`), chat(`"presence_penalty":"high"`)),
		),
		oaiRule(
			"openai.chat.n_range",
			oaiPtr(oaiChatProps+"n"),
			"n: type [integer, null], minimum 1, maximum 128",
			oaiChatEndpoints,
			oaiIntegerBetween("n", 1, 128),
			oaiBodies(chat(`"n":1`), chat(`"n":128`)),
			oaiBodies(chat(`"n":0`), chat(`"n":129`), chat(`"n":1.5`)),
		),
		oaiRule(
			"openai.chat.logit_bias",
			oaiPtr(oaiChatProps+"logit_bias"),
			"logit_bias: type [object, null], additionalProperties {type: integer} — Accepts a JSON object that maps tokens (specified by their token ID in the tokenizer) to an associated bias value from -100 to 100.",
			oaiChatEndpoints,
			oaiLogitBias(true),
			oaiBodies(chat(`"logit_bias":{"50256":-100,"1820":15}`), chat(`"logit_bias":null`)),
			oaiBodies(chat(`"logit_bias":{"50256":-101}`), chat(`"logit_bias":{"teapot":5}`), chat(`"logit_bias":{"50256":0.5}`), chat(`"logit_bias":[50256]`)),
		),
		oaiRule(
			"openai.chat.top_logprobs_needs_logprobs",
			oaiPtr(oaiChatProps+"top_logprobs/description"),
			"`logprobs` must be set to `true` if this parameter is used.",
			oaiChatEndpoints,
			oaiTopLogprobsNeedLogprobs,
			oaiBodies(chat(`"logprobs":true,"top_logprobs":5`), chat(`"logprobs":false`)),
			oaiBodies(chat(`"top_logprobs":5`), chat(`"logprobs":false,"top_logprobs":5`)),
		),
		oaiRule(
			"openai.chat.token_limits_integer",
			oaiPtr(oaiChatProps+"max_completion_tokens"),
			"max_completion_tokens: type [integer, null]\nmax_tokens: type [integer, null]",
			oaiChatEndpoints,
			oaiIntegers("max_tokens", "max_completion_tokens"),
			oaiBodies(chat(`"max_completion_tokens":256`), chat(`"max_tokens":256`)),
			oaiBodies(chat(`"max_completion_tokens":25.5`), chat(`"max_tokens":"many"`)),
		),
		oaiRule(
			"openai.chat.max_tokens_o_series",
			oaiPtr(oaiChatProps+"max_tokens/description"),
			"This value is now deprecated in favor of `max_completion_tokens`, and is not compatible with [o-series models](https://developers.openai.com/api/docs/guides/reasoning).",
			oaiChatEndpoints,
			oaiChatMaxTokensOSeries,
			oaiBodies(oaiChatBody("o3", `"max_completion_tokens":256`), chat(`"max_tokens":256`)),
			oaiBodies(oaiChatBody("o3", `"max_tokens":256`), oaiChatBody("o4-mini", `"max_tokens":256`)),
		),
		oaiRule(
			"openai.chat.stop_sequences",
			oaiPtr(oaiSchemas+"StopConfiguration"),
			"Up to 4 sequences where the API will stop generating further tokens.\nStopConfiguration: oneOf [{type: string}, {type: array, minItems 1, maxItems 4, items {type: string}}, {type: null}]",
			oaiChatEndpoints,
			oaiStopSequences(true, 1),
			oaiBodies(chat(`"stop":"END"`), chat(`"stop":["END","STOP","HALT","DONE"]`), chat(`"stop":null`)),
			oaiBodies(chat(`"stop":["END","STOP","HALT","DONE","FIN"]`), chat(`"stop":[]`), chat(`"stop":[1]`), chat(`"stop":4`)),
		),
		oaiRule(
			"openai.chat.stop_unsupported_models",
			oaiPtr(oaiSchemas+"StopConfiguration/description"),
			"Not supported with latest reasoning models `o3` and `o4-mini`.",
			oaiChatEndpoints,
			oaiChatStopUnsupported,
			oaiBodies(chat(`"stop":["END"]`), oaiChatBody("o3", "")),
			oaiBodies(oaiChatBody("o3", `"stop":["END"]`), oaiChatBody("o4-mini", `"stop":"END"`), oaiChatBody("o3-2025-04-16", `"stop":["END"]`)),
		),
		oaiRule(
			"openai.chat.seed_integer",
			oaiPtr(oaiChatProps+"seed"),
			"seed: type [integer, null], format int64, minimum -9223372036854775808, maximum 9223372036854775807",
			oaiChatEndpoints,
			oaiIntegers("seed"),
			oaiBodies(chat(`"seed":42`), chat(`"seed":4294967296`)),
			oaiBodies(chat(`"seed":4.2`), chat(`"seed":"forty-two"`)),
		),
		oaiRule(
			"openai.chat.reasoning_effort",
			oaiPtr(oaiSchemas+"ReasoningEffort/anyOf/0"),
			"reasoning_effort: type string, enum [\"none\", \"minimal\", \"low\", \"medium\", \"high\", \"xhigh\", \"max\"]",
			oaiChatEndpoints,
			oaiEnum("reasoning_effort", oaiReasoningEfforts...),
			oaiBodies(oaiChatBody("o3", `"reasoning_effort":"low"`), oaiChatBody("o3", `"reasoning_effort":null`)),
			oaiBodies(oaiChatBody("o3", `"reasoning_effort":"extreme"`), oaiChatBody("o3", `"reasoning_effort":3`)),
		),
		oaiRule(
			"openai.chat.verbosity",
			oaiPtr(oaiSchemas+"Verbosity/anyOf/0"),
			"verbosity: type string, enum [\"low\", \"medium\", \"high\"]",
			oaiChatEndpoints,
			oaiEnum("verbosity", oaiVerbosities...),
			oaiBodies(chat(`"verbosity":"low"`)),
			oaiBodies(chat(`"verbosity":"terse"`)),
		),
		oaiRule(
			"openai.chat.service_tier",
			oaiPtr(oaiSchemas+"ServiceTier/anyOf/0"),
			"service_tier: type string, enum [\"auto\", \"default\", \"flex\", \"scale\", \"priority\", \"fast\"]",
			oaiChatEndpoints,
			oaiEnum("service_tier", "auto", "default", "flex", "scale", "priority", "fast"),
			oaiBodies(chat(`"service_tier":"flex"`)),
			oaiBodies(chat(`"service_tier":"ultrafast"`), chat(`"service_tier":"standard_only"`)),
		),
		oaiRule(
			"openai.chat.modalities",
			oaiPtr(oaiSchemas+"ResponseModalities/anyOf/0"),
			"modalities: type array, items {type: string, enum [\"text\", \"audio\"]}",
			oaiChatEndpoints,
			oaiStringsIn("modalities", "text", "audio"),
			oaiBodies(chat(`"modalities":["text"]`), chat(`"modalities":["text","audio"],"audio":{"voice":"alloy","format":"wav"}`)),
			oaiBodies(chat(`"modalities":["text","image"]`), chat(`"modalities":"text"`)),
		),
		oaiRule(
			"openai.chat.audio_output",
			oaiPtr(oaiChatProps+"audio"),
			"Parameters for audio output. Required when audio output is requested with `modalities: [\"audio\"]`.\naudio: required [\"voice\", \"format\"]; format: type string, enum [\"wav\", \"aac\", \"mp3\", \"flac\", \"opus\", \"pcm16\"]",
			oaiChatEndpoints,
			oaiChatAudioOutput,
			oaiBodies(oaiChatBody("gpt-audio-1.5", `"modalities":["text","audio"],"audio":{"voice":"alloy","format":"wav"}`), chat(`"modalities":["text"]`)),
			oaiBodies(
				oaiChatBody("gpt-audio-1.5", `"modalities":["text","audio"]`),
				oaiChatBody("gpt-audio-1.5", `"modalities":["text","audio"],"audio":{"voice":"alloy"}`),
				oaiChatBody("gpt-audio-1.5", `"modalities":["text","audio"],"audio":{"voice":"alloy","format":"ogg"}`),
			),
		),
		oaiRule(
			"openai.chat.stream_options_need_stream",
			oaiPtr(oaiSchemas+"ChatCompletionStreamOptions/anyOf/0/description"),
			"Options for streaming response. Only set this when you set `stream: true`.",
			oaiChatEndpoints,
			oaiStreamOptionsNeedStream,
			oaiBodies(chat(`"stream":true,"stream_options":{"include_usage":true}`), chat(`"stream":false`), chat(`"stream_options":null`)),
			oaiBodies(chat(`"stream_options":{"include_usage":true}`), chat(`"stream":false,"stream_options":{"include_usage":true}`)),
		),
		oaiRule(
			"openai.chat.parallel_tool_calls_need_tools",
			oaiPtr(oaiSchemas+"ParallelToolCalls"),
			"Invalid value for 'parallel_tool_calls': 'parallel_tool_calls' is only allowed when 'tools' are specified.",
			oaiChatEndpoints,
			oaiParallelToolCallsNeedTools,
			oaiBodies(chat(`"tools":[`+oaiExTool+`],"parallel_tool_calls":true`), chat(`"tools":[`+oaiExTool+`],"parallel_tool_calls":false`), chat(""), chat(`"parallel_tool_calls":null`)),
			oaiBodies(chat(`"parallel_tool_calls":true`), chat(`"parallel_tool_calls":false`), chat(`"tools":[],"parallel_tool_calls":false`), chat(`"tools":null,"parallel_tool_calls":true`)),
		),
		oaiRule(
			"openai.chat.boolean_fields",
			oaiPtr(oaiChatProps+"logprobs"),
			"logprobs: type [boolean, null]\nstream: type [boolean, null]\nstore: type [boolean, null]\nparallel_tool_calls (ParallelToolCalls): type boolean",
			oaiChatEndpoints,
			oaiBooleans("logprobs", "stream", "store", "parallel_tool_calls"),
			oaiBodies(chat(`"logprobs":true,"stream":false,"store":true`), chat(`"tools":[`+oaiExTool+`],"parallel_tool_calls":false`)),
			oaiBodies(chat(`"stream":"true"`), chat(`"store":1`), chat(`"tools":[`+oaiExTool+`],"parallel_tool_calls":"no"`)),
		),
		oaiRule(
			"openai.chat.response_format",
			oaiPtr(oaiChatProps+"response_format"),
			"response_format: oneOf [ResponseFormatText (type enum [\"text\"]), ResponseFormatJsonSchema (required [\"type\", \"json_schema\"], json_schema required [\"name\"]), ResponseFormatJsonObject (type enum [\"json_object\"])]",
			oaiChatEndpoints,
			oaiChatResponseFormat(true),
			oaiBodies(
				chat(`"response_format":{"type":"text"}`),
				chat(`"response_format":{"type":"json_object"}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading_card","schema":{"type":"object"}}}`),
			),
			oaiBodies(
				chat(`"response_format":{"type":"json_schema"}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"schema":{"type":"object"}}}`),
				chat(`"response_format":{"type":"xml"}`),
			),
		),
		oaiRule(
			"openai.chat.response_format_name",
			oaiPtr(oaiSchemas+"ResponseFormatJsonSchema/properties/json_schema/properties/name/description"),
			"The name of the response format. Must be a-z, A-Z, 0-9, or contain underscores and dashes, with a maximum length of 64.",
			oaiChatEndpoints,
			oaiChatResponseFormatName,
			oaiBodies(chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading_card-2"}}`), chat(`"response_format":{"type":"json_object"}`)),
			oaiBodies(
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading card"}}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading.card"}}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"`+strings.Repeat("a", 65)+`"}}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":""}}`),
			),
		),
		oaiRule(
			"openai.chat.response_format_strict_schema",
			oaiStructuredOutputsGuide,
			"Note that the root level object of a schema must be an object, and not use `anyOf`.\nTo use Structured Outputs, all fields or function parameters must be specified as `required`.\nStructured Outputs only supports generating specified keys / values, so we require developers to set `additionalProperties: false` to opt into Structured Outputs.",
			oaiChatEndpoints,
			oaiChatStrictResponseSchema,
			oaiBodies(
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading_card","strict":true,"schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading_card","strict":false,"schema":{"type":"object","properties":{"summary":{"type":"string"}}}}}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading_card","schema":{"type":"object","properties":{"summary":{"type":"string"}}}}}`),
			),
			oaiBodies(
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading_card","strict":true,"schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}}}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading_card","strict":true,"schema":{"type":"object","properties":{"summary":{"type":"string"},"pages":{"type":"integer"}},"required":["summary"],"additionalProperties":false}}}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading_card","strict":true,"schema":{"type":"array","items":{"type":"string"}}}}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"name":"reading_card","strict":true,"schema":{"type":"object","properties":{"shelf":{"type":"object","properties":{"row":{"type":"integer"}},"required":["row"]}},"required":["shelf"],"additionalProperties":false}}}`),
			),
		),
		oaiRule(
			"openai.chat.web_search_options",
			oaiPtr(oaiChatProps+"web_search_options"),
			"user_location: required [\"type\", \"approximate\"]; type: enum [\"approximate\"]\nsearch_context_size (WebSearchContextSize): type string, enum [\"low\", \"medium\", \"high\"]",
			oaiChatEndpoints,
			oaiChatWebSearchOptions,
			oaiBodies(
				oaiChatBody("gpt-4o-search-preview", `"web_search_options":{"search_context_size":"low","user_location":{"type":"approximate","approximate":{"country":"JP","city":"Kyoto"}}}`),
				oaiChatBody("gpt-4o-search-preview", `"web_search_options":{}`),
			),
			oaiBodies(
				oaiChatBody("gpt-4o-search-preview", `"web_search_options":{"search_context_size":"huge"}`),
				oaiChatBody("gpt-4o-search-preview", `"web_search_options":{"user_location":{"type":"approximate","country":"JP"}}`),
				oaiChatBody("gpt-4o-search-preview", `"web_search_options":{"user_location":{"type":"exact","approximate":{"country":"JP"}}}`),
			),
		),
		oaiRule(
			"openai.chat.prediction",
			oaiPtr(oaiSchemas+"PredictionContent"),
			"PredictionContent: required [\"type\", \"content\"]; type: enum [\"content\"]; content: oneOf [{type: string}, {type: array, minItems 1, items ChatCompletionRequestMessageContentPartText}]",
			oaiChatEndpoints,
			oaiChatPrediction,
			oaiBodies(
				chat(`"prediction":{"type":"content","content":"The lamp stands on the desk."}`),
				chat(`"prediction":{"type":"content","content":[{"type":"text","text":"The lamp stands on the desk."}]}`),
				chat(`"prediction":null`),
			),
			oaiBodies(
				chat(`"prediction":{"type":"content"}`),
				chat(`"prediction":{"type":"file","content":"The lamp stands on the desk."}`),
				chat(`"prediction":{"type":"content","content":[]}`),
			),
		),
	}
}

func oaiChatMessageRules() []Rule {
	msgs := func(messages string) string { return oaiChatMessages("gpt-4o", messages) }
	return []Rule{
		oaiRule(
			"openai.chat.message_roles",
			oaiPtr(oaiSchemas+"ChatCompletionRequestMessage"),
			"ChatCompletionRequestMessage: oneOf [developer, system, user, assistant, tool, function] message, discriminator propertyName role",
			oaiChatEndpoints,
			oaiChatRoles("developer", "system", "user", "assistant", "tool", "function"),
			oaiBodies(msgs(`{"role":"developer","content":"Answer briefly."},`+oaiExUser), msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg)),
			oaiBodies(msgs(`{"role":"model","content":"A teapot holds tea."}`), msgs(`{"content":"Describe a porcelain teapot."}`), msgs(`"Describe a porcelain teapot."`)),
		),
		oaiRule(
			"openai.chat.message_content_required",
			oaiPtr(oaiSchemas+"ChatCompletionRequestUserMessage/required"),
			"ChatCompletionRequestDeveloperMessage: required [\"content\", \"role\"]\nChatCompletionRequestSystemMessage: required [\"content\", \"role\"]\nChatCompletionRequestUserMessage: required [\"content\", \"role\"]\nChatCompletionRequestToolMessage: required [\"role\", \"content\", \"tool_call_id\"]\ncontent: oneOf [{type: string}, {type: array}]",
			oaiChatEndpoints,
			oaiChatContentRequired("developer", "system", "user", "tool"),
			oaiBodies(msgs(`{"role":"system","content":"Answer briefly."},`+oaiExUser), msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg)),
			oaiBodies(
				msgs(`{"role":"user"}`),
				msgs(`{"role":"user","content":null}`),
				msgs(`{"role":"system","content":{"text":"Answer briefly."}},`+oaiExUser),
				msgs(oaiExUser+`,`+oaiExCall+`,{"role":"tool","tool_call_id":"call_lamp_1","content":null}`),
			),
		),
		oaiRule(
			"openai.chat.tool_message_fields",
			oaiPtr(oaiSchemas+"ChatCompletionRequestToolMessage/required"),
			"ChatCompletionRequestToolMessage: required [\"role\", \"content\", \"tool_call_id\"]",
			oaiChatEndpoints,
			oaiChatMessageFields("tool", "content", "tool_call_id"),
			oaiBodies(msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg)),
			oaiBodies(msgs(oaiExUser+`,`+oaiExCall+`,{"role":"tool","content":"clear sky, 18 degrees"}`)),
		),
		oaiRule(
			"openai.chat.function_message_fields",
			oaiPtr(oaiSchemas+"ChatCompletionRequestFunctionMessage/required"),
			"ChatCompletionRequestFunctionMessage: required [\"role\", \"content\", \"name\"]",
			oaiChatEndpoints,
			oaiChatMessageFields("function", "content", "name"),
			oaiBodies(msgs(oaiExUser+`,{"role":"assistant","content":null,"function_call":{"name":"lookup_weather","arguments":"{}"}},{"role":"function","name":"lookup_weather","content":"clear sky"}`)),
			oaiBodies(msgs(oaiExUser+`,{"role":"assistant","content":null,"function_call":{"name":"lookup_weather","arguments":"{}"}},{"role":"function","content":"clear sky"}`)),
		),
		oaiRule(
			"openai.chat.assistant_content",
			oaiPtr(oaiSchemas+"ChatCompletionRequestAssistantMessage/properties/content/anyOf/0/description"),
			"The contents of the assistant message. Required unless `tool_calls` or `function_call` is specified.",
			oaiChatEndpoints,
			oaiChatAssistantContent,
			oaiBodies(
				msgs(oaiExUser+`,{"role":"assistant","content":"A teapot holds tea."},`+oaiExUser),
				msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg),
				msgs(oaiExUser+`,{"role":"assistant","function_call":{"name":"lookup_weather","arguments":"{}"}},{"role":"function","name":"lookup_weather","content":"clear sky"}`),
			),
			oaiBodies(
				msgs(oaiExUser+`,{"role":"assistant"},`+oaiExUser),
				msgs(oaiExUser+`,{"role":"assistant","content":null},`+oaiExUser),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[]},`+oaiExUser),
				msgs(oaiExUser+`,{"role":"assistant","content":{"text":"A teapot holds tea."}},`+oaiExUser),
			),
		),
		oaiRule(
			"openai.chat.content_parts_min_items",
			oaiPtr(oaiSchemas+"ChatCompletionRequestUserMessage/properties/content/oneOf/1/minItems"),
			"content (array of content parts, every role): minItems 1",
			oaiChatEndpoints,
			oaiChatContentMinItems,
			oaiBodies(msgs(`{"role":"user","content":[{"type":"text","text":"Describe a porcelain teapot."}]}`), msgs(oaiExUser)),
			oaiBodies(msgs(`{"role":"user","content":[]}`), msgs(oaiExUser+`,{"role":"assistant","content":[]},`+oaiExUser)),
		),
		oaiRule(
			"openai.chat.content_part_types",
			oaiPtr(oaiSchemas+"ChatCompletionRequestUserMessageContentPart"),
			"ChatCompletionRequestUserMessageContentPart: oneOf [text, image_url, input_audio, file]\nChatCompletionRequestAssistantMessageContentPart: oneOf [text, refusal]\nFor developer messages, only type `text` is supported.\nFor system messages, only type `text` is supported.\nFor tool messages, only type `text` is supported.",
			oaiChatEndpoints,
			oaiChatPartsByRole(oaiTable(
				"developer: text",
				"system: text",
				"user: text image_url input_audio file",
				"assistant: text refusal",
				"tool: text",
			)),
			oaiBodies(
				msgs(`{"role":"user","content":[{"type":"text","text":"What is on this shelf?"},{"type":"image_url","image_url":{"url":"https://example.com/shelf.png"}}]}`),
				msgs(oaiExUser+`,`+oaiExCall+`,{"role":"tool","tool_call_id":"call_lamp_1","content":[{"type":"text","text":"clear sky"}]}`),
			),
			oaiBodies(
				msgs(`{"role":"system","content":[{"type":"image_url","image_url":{"url":"https://example.com/shelf.png"}}]},`+oaiExUser),
				msgs(oaiExUser+`,`+oaiExCall+`,{"role":"tool","tool_call_id":"call_lamp_1","content":[{"type":"image_url","image_url":{"url":"https://example.com/sky.png"}}]}`),
				msgs(`{"role":"user","content":[{"type":"input_text","text":"Describe a porcelain teapot."}]}`),
				msgs(oaiExUser+`,{"role":"assistant","content":[{"type":"image_url","image_url":{"url":"https://example.com/shelf.png"}}]},`+oaiExUser),
			),
		),
		oaiRule(
			"openai.chat.content_part_fields",
			oaiPtr(oaiSchemas+"ChatCompletionRequestMessageContentPartImage"),
			"ChatCompletionRequestMessageContentPartText: required [\"type\", \"text\"]\nChatCompletionRequestMessageContentPartImage: required [\"type\", \"image_url\"]; image_url required [\"url\"]\nChatCompletionRequestMessageContentPartAudio: required [\"type\", \"input_audio\"]; input_audio required [\"data\", \"format\"]\nChatCompletionRequestMessageContentPartFile: required [\"type\", \"file\"]\nChatCompletionRequestMessageContentPartRefusal: required [\"type\", \"refusal\"]",
			oaiChatEndpoints,
			oaiChatPartFields(oaiTable(
				"text: text",
				"image_url: image_url image_url.url",
				"input_audio: input_audio input_audio.data input_audio.format",
				"file: file",
				"refusal: refusal",
			)),
			oaiBodies(
				msgs(`{"role":"user","content":[{"type":"text","text":"What is on this shelf?"},{"type":"image_url","image_url":{"url":"https://example.com/shelf.png"}},{"type":"input_audio","input_audio":{"data":"UklGRg==","format":"wav"}},{"type":"file","file":{"file_id":"file-book1"}}]}`),
			),
			oaiBodies(
				msgs(`{"role":"user","content":[{"type":"text"}]}`),
				msgs(`{"role":"user","content":[{"type":"image_url","image_url":{"detail":"low"}}]}`),
				msgs(`{"role":"user","content":[{"type":"image_url"}]}`),
				msgs(`{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"UklGRg=="}}]}`),
				msgs(`{"role":"user","content":[{"type":"file"}]}`),
			),
		),
		oaiRule(
			"openai.chat.content_part_enums",
			oaiPtr(oaiSchemas+"ChatCompletionRequestMessageContentPartImage/properties/image_url/properties/detail"),
			"image_url.detail: type string, enum [\"auto\", \"low\", \"high\", \"original\"]\ninput_audio.format: type string, enum [\"wav\", \"mp3\"] — The format of the encoded audio data. Currently supports \"wav\" and \"mp3\".",
			oaiChatEndpoints,
			oaiChatPartEnums,
			oaiBodies(
				msgs(`{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/shelf.png","detail":"high"}}]}`),
				msgs(`{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"SUQz","format":"mp3"}}]}`),
			),
			oaiBodies(
				msgs(`{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/shelf.png","detail":"ultra"}}]}`),
				msgs(`{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"T2dnUw==","format":"ogg"}}]}`),
			),
		),
		oaiRule(
			"openai.chat.assistant_refusal_part_alone",
			oaiPtr(oaiSchemas+"ChatCompletionRequestAssistantMessage/properties/content/anyOf/0/oneOf/1/description"),
			"An array of content parts with a defined type. Can be one or more of type `text`, or exactly one of type `refusal`.",
			oaiChatEndpoints,
			oaiChatAssistantRefusalAlone,
			oaiBodies(
				msgs(oaiExUser+`,{"role":"assistant","content":[{"type":"refusal","refusal":"I cannot describe that."}]},`+oaiExUser),
				msgs(oaiExUser+`,{"role":"assistant","content":[{"type":"text","text":"A teapot"},{"type":"text","text":" holds tea."}]},`+oaiExUser),
			),
			oaiBodies(
				msgs(oaiExUser+`,{"role":"assistant","content":[{"type":"text","text":"A teapot holds tea."},{"type":"refusal","refusal":"I cannot say more."}]},`+oaiExUser),
				msgs(oaiExUser+`,{"role":"assistant","content":[{"type":"refusal","refusal":"No."},{"type":"refusal","refusal":"Still no."}]},`+oaiExUser),
			),
		),
		oaiRule(
			"openai.chat.assistant_audio_and_function_call_fields",
			oaiPtr(oaiSchemas+"ChatCompletionRequestAssistantMessage/properties/audio/anyOf/0/required"),
			"ChatCompletionRequestAssistantMessage.audio: required [\"id\"]\nChatCompletionRequestAssistantMessage.function_call: required [\"arguments\", \"name\"]",
			oaiChatEndpoints,
			oaiChatAssistantLegacyFields,
			oaiBodies(
				msgs(oaiExUser+`,{"role":"assistant","content":null,"audio":{"id":"audio_lamp_1"}},`+oaiExUser),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"function_call":{"name":"lookup_weather","arguments":"{}"}},{"role":"function","name":"lookup_weather","content":"clear sky"}`),
			),
			oaiBodies(
				msgs(oaiExUser+`,{"role":"assistant","content":null,"audio":{}},`+oaiExUser),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"function_call":{"name":"lookup_weather"}},{"role":"function","name":"lookup_weather","content":"clear sky"}`),
			),
		),
		oaiRule(
			"openai.chat.tool_call_fields",
			oaiPtr(oaiSchemas+"ChatCompletionMessageToolCalls/items"),
			"ChatCompletionMessageToolCall: required [\"id\", \"type\", \"function\"]; type enum [\"function\"]; function required [\"name\", \"arguments\"]\nChatCompletionMessageCustomToolCall: required [\"id\", \"type\", \"custom\"]; type enum [\"custom\"]; custom required [\"name\", \"input\"]",
			oaiChatEndpoints,
			oaiChatToolCallFields,
			oaiBodies(
				msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_book_1","type":"custom","custom":{"name":"shelve_book","input":"Elements, shelf 3"}}]},{"role":"tool","tool_call_id":"call_book_1","content":"shelved"}`),
			),
			oaiBodies(
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"lookup_weather","arguments":"{}"}}]}`),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","function":{"name":"lookup_weather","arguments":"{}"}}]}`),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"name":"lookup_weather"}}]}`),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"arguments":"{}"}}]}`),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_book_1","type":"custom","custom":{"name":"shelve_book"}}]}`),
			),
		),
		oaiRule(
			"openai.chat.tool_call_arguments_string",
			oaiPtr(oaiSchemas+"ChatCompletionMessageToolCall/properties/function/properties/arguments"),
			"arguments: type string — The arguments to call the function with, as generated by the model in JSON format.",
			oaiChatEndpoints,
			oaiChatArgumentsString,
			oaiBodies(msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg)),
			oaiBodies(
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"name":"lookup_weather","arguments":{"city":"Kyoto"}}}]},`+oaiExToolMsg),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"name":"lookup_weather","arguments":null}}]},`+oaiExToolMsg),
			),
		),
		oaiRule(
			"openai.chat.tool_message_answers_call",
			oaiCookbookFunctionCalling,
			"Note that messages with role 'tool' must be a response to a preceding message with 'tool_calls'",
			oaiChatEndpoints,
			oaiChatToolMessagesAnswerCalls,
			oaiBodies(msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg), msgs(oaiExUser)),
			oaiBodies(
				msgs(oaiExUser+`,`+oaiExToolMsg),
				msgs(oaiExUser+`,`+oaiExToolMsg+`,`+oaiExCall),
				msgs(oaiExUser+`,`+oaiExCall+`,{"role":"tool","tool_call_id":"call_book_9","content":"shelved"}`),
			),
		),
		oaiRule(
			"openai.chat.tool_calls_answered",
			oaiFunctionCallingGuide,
			"When the model calls a function, you must execute it and return the result. Since model responses can include zero, one, or multiple calls, it is best practice to assume there are several.",
			oaiChatEndpoints,
			oaiChatToolCallsAnswered,
			oaiBodies(
				msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"name":"lookup_weather","arguments":"{}"}},{"id":"call_lamp_2","type":"function","function":{"name":"lookup_weather","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_lamp_2","content":"rain"},{"role":"tool","tool_call_id":"call_lamp_1","content":"clear sky"}`),
			),
			oaiBodies(
				msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExUser),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"name":"lookup_weather","arguments":"{}"}},{"id":"call_lamp_2","type":"function","function":{"name":"lookup_weather","arguments":"{}"}}]},{"role":"tool","tool_call_id":"call_lamp_1","content":"clear sky"}`),
			),
		),
	}
}

func oaiChatToolRules() []Rule {
	chat := func(extra string) string { return oaiChatBody("gpt-4o", extra) }
	return []Rule{
		oaiRule(
			"openai.chat.tool_fields",
			oaiPtr(oaiChatProps+"tools/items"),
			"tools items: oneOf [ChatCompletionTool (required [\"type\", \"function\"], type enum [\"function\"], FunctionObject required [\"name\"]), CustomToolChatCompletions (required [\"type\", \"custom\"], type enum [\"custom\"], custom required [\"name\"])]",
			oaiChatEndpoints,
			oaiChatToolFields,
			oaiBodies(chat(`"tools":[`+oaiExTool+`]`), chat(`"tools":[{"type":"custom","custom":{"name":"shelve_book"}}]`)),
			oaiBodies(
				chat(`"tools":[{"type":"function"}]`),
				chat(`"tools":[{"type":"function","function":{"description":"Look up the weather."}}]`),
				chat(`"tools":[{"function":{"name":"lookup_weather"}}]`),
				chat(`"tools":[{"type":"web_search"}]`),
				chat(`"tools":[{"type":"custom","custom":{}}]`),
			),
		),
		oaiRule(
			"openai.chat.function_name",
			oaiPtr(oaiSchemas+"FunctionObject/properties/name/description"),
			"The name of the function to be called. Must be a-z, A-Z, 0-9, or contain underscores and dashes, with a maximum length of 64.",
			oaiChatEndpoints,
			oaiChatFunctionNames,
			oaiBodies(chat(`"tools":[`+oaiExTool+`]`), chat(`"tools":[{"type":"function","function":{"name":"`+strings.Repeat("a", 64)+`"}}]`), chat(`"functions":[{"name":"lookup-weather_2"}]`)),
			oaiBodies(
				chat(`"tools":[{"type":"function","function":{"name":"lookup weather"}}]`),
				chat(`"tools":[{"type":"function","function":{"name":"weather.lookup"}}]`),
				chat(`"tools":[{"type":"function","function":{"name":"`+strings.Repeat("a", 65)+`"}}]`),
				chat(`"tools":[{"type":"function","function":{"name":""}}]`),
				chat(`"functions":[{"name":"mcp:lookup_weather"}]`),
			),
		),
		oaiRule(
			"openai.chat.custom_tool_format",
			oaiPtr(oaiSchemas+"CustomToolChatCompletions/properties/custom/properties/format"),
			"custom.format: oneOf [{required [\"type\"], type enum [\"text\"]}, {required [\"type\", \"grammar\"], type enum [\"grammar\"], grammar required [\"definition\", \"syntax\"], syntax enum [\"lark\", \"regex\"]}]",
			oaiChatEndpoints,
			oaiChatCustomToolFormat,
			oaiBodies(
				chat(`"tools":[{"type":"custom","custom":{"name":"shelve_book","format":{"type":"text"}}}]`),
				chat(`"tools":[{"type":"custom","custom":{"name":"shelve_book","format":{"type":"grammar","grammar":{"syntax":"regex","definition":"[a-z]+"}}}}]`),
				chat(`"tools":[{"type":"custom","custom":{"name":"shelve_book"}}]`),
			),
			oaiBodies(
				chat(`"tools":[{"type":"custom","custom":{"name":"shelve_book","format":{"type":"grammar"}}}]`),
				chat(`"tools":[{"type":"custom","custom":{"name":"shelve_book","format":{"type":"grammar","grammar":{"syntax":"ebnf","definition":"[a-z]+"}}}}]`),
				chat(`"tools":[{"type":"custom","custom":{"name":"shelve_book","format":{"type":"json"}}}]`),
			),
		),
		oaiRule(
			"openai.chat.strict_tool_parameters",
			oaiFunctionCallingGuide,
			"Under the hood, strict mode works by leveraging our [structured outputs](https://developers.openai.com/api/docs/guides/structured-outputs) feature and therefore introduces a couple requirements:\n1. `additionalProperties` must be set to `false` for each object in the `parameters`.\n1. All fields in `properties` must be marked as `required`.",
			oaiChatEndpoints,
			oaiChatStrictToolParameters,
			oaiBodies(
				chat(`"tools":[{"type":"function","function":{"name":"lookup_weather","strict":true,"parameters":{"type":"object","properties":{"city":{"type":"string"},"units":{"type":["string","null"]}},"required":["city","units"],"additionalProperties":false}}}]`),
				chat(`"tools":[`+oaiExTool+`]`),
			),
			oaiBodies(
				chat(`"tools":[{"type":"function","function":{"name":"lookup_weather","strict":true,"parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}}]`),
				chat(`"tools":[{"type":"function","function":{"name":"lookup_weather","strict":true,"parameters":{"type":"object","properties":{"city":{"type":"string"},"units":{"type":"string"}},"required":["city"],"additionalProperties":false}}}]`),
			),
		),
		oaiRule(
			"openai.chat.legacy_functions",
			oaiPtr(oaiChatProps+"functions"),
			"functions: type array, minItems 1, maxItems 128; ChatCompletionFunctions: required [\"name\"]",
			oaiChatEndpoints,
			oaiChatLegacyFunctions,
			oaiBodies(chat(`"functions":[{"name":"lookup_weather","parameters":{"type":"object","properties":{}}}]`)),
			oaiBodies(
				chat(`"functions":[]`),
				chat(`"functions":[{"description":"Look up the weather."}]`),
				oaiRepeat(`{"model":"gpt-4o","messages":[`+oaiExUser+`],"functions":[`, `{"name":"lookup_weather"}`, `]}`, 129),
			),
		),
		oaiRule(
			"openai.chat.legacy_function_call",
			oaiPtr(oaiChatProps+"function_call"),
			"function_call: oneOf [{type: string, enum [\"none\", \"auto\"]}, ChatCompletionFunctionCallOption (required [\"name\"])]",
			oaiChatEndpoints,
			oaiChatLegacyFunctionCall,
			oaiBodies(chat(`"functions":[{"name":"lookup_weather"}],"function_call":"auto"`), chat(`"functions":[{"name":"lookup_weather"}],"function_call":{"name":"lookup_weather"}`)),
			oaiBodies(chat(`"functions":[{"name":"lookup_weather"}],"function_call":"required"`), chat(`"functions":[{"name":"lookup_weather"}],"function_call":{}`)),
		),
		oaiRule(
			"openai.chat.tool_choice",
			oaiPtr(oaiSchemas+"ChatCompletionToolChoiceOption"),
			"ChatCompletionToolChoiceOption: oneOf [{type: string, enum [\"none\", \"auto\", \"required\"]}, ChatCompletionAllowedToolsChoice (required [\"type\", \"allowed_tools\"]; allowed_tools required [\"mode\", \"tools\"], mode enum [\"auto\", \"required\"]), ChatCompletionNamedToolChoice (required [\"type\", \"function\"]; function required [\"name\"]), ChatCompletionNamedToolChoiceCustom (required [\"type\", \"custom\"]; custom required [\"name\"])]",
			oaiChatEndpoints,
			oaiChatToolChoice,
			oaiBodies(
				chat(`"tools":[`+oaiExTool+`],"tool_choice":"required"`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"type":"function","function":{"name":"lookup_weather"}}`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"type":"allowed_tools","allowed_tools":{"mode":"auto","tools":[{"type":"function","function":{"name":"lookup_weather"}}]}}`),
				chat(`"tools":[{"type":"custom","custom":{"name":"shelve_book"}}],"tool_choice":{"type":"custom","custom":{"name":"shelve_book"}}`),
			),
			oaiBodies(
				chat(`"tools":[`+oaiExTool+`],"tool_choice":"any"`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"type":"function"}`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"type":"function","name":"lookup_weather"}`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"type":"tool","name":"lookup_weather"}`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"type":"allowed_tools","allowed_tools":{"mode":"none","tools":[]}}`),
			),
		),
	}
}

var oaiResponsesItemRequired = oaiTable(
	"message: role content",
	"file_search_call: id status queries",
	"computer_call: id call_id pending_safety_checks status",
	"computer_call_output: call_id output",
	"web_search_call: id status",
	"function_call: call_id name arguments",
	"function_call_output: output",
	"tool_search_call: arguments",
	"tool_search_output: tools",
	"additional_tools: role tools",
	"reasoning: id summary",
	"compaction: encrypted_content",
	"image_generation_call: id status result",
	"code_interpreter_call: id status container_id code outputs",
	"local_shell_call: id call_id action status",
	"local_shell_call_output: id call_id output",
	"shell_call: call_id action",
	"shell_call_output: call_id output",
	"apply_patch_call: call_id status operation",
	"apply_patch_call_output: call_id status",
	"mcp_list_tools: id server_label tools",
	"mcp_approval_request: id server_label name arguments",
	"mcp_approval_response: approval_request_id approve",
	"mcp_call: id server_label name arguments",
	"custom_tool_call_output: call_id output",
	"custom_tool_call: call_id name input",
	"item_reference: id",
	"program: id call_id code fingerprint",
	"program_output: id call_id result status",
)

var oaiResponsesItemTypeNames = []string{
	"message", "file_search_call", "computer_call", "computer_call_output", "web_search_call", "function_call",
	"function_call_output", "tool_search_call", "tool_search_output", "additional_tools", "configuration_update",
	"reasoning", "compaction", "image_generation_call", "code_interpreter_call", "local_shell_call",
	"local_shell_call_output", "shell_call", "shell_call_output", "apply_patch_call", "apply_patch_call_output",
	"mcp_list_tools", "mcp_approval_request", "mcp_approval_response", "mcp_call", "custom_tool_call_output",
	"custom_tool_call", "compaction_trigger", "item_reference", "program", "program_output",
}

var oaiResponsesToolTypeNames = []string{
	"function", "file_search", "computer", "computer_use_preview", "web_search", "web_search_2025_08_26", "mcp",
	"code_interpreter", "programmatic_tool_calling", "image_generation", "local_shell", "shell", "custom", "namespace",
	"tool_search", "web_search_preview", "web_search_preview_2025_03_11", "apply_patch",
}

func oaiResponsesRules() []Rule {
	resp := func(extra string) string { return oaiResponsesBody("gpt-4o", extra) }
	return []Rule{
		oaiRule(
			"openai.responses.max_output_tokens_minimum",
			oaiPtr(oaiResponsesProps+"max_output_tokens/anyOf/0"),
			"max_output_tokens: type integer, minimum 16",
			oaiResponsesEndpoints,
			oaiIntegerAtLeast("max_output_tokens", 16),
			oaiBodies(resp(`"max_output_tokens":16`), resp(`"max_output_tokens":null`), resp("")),
			oaiBodies(resp(`"max_output_tokens":15`), resp(`"max_output_tokens":1`), resp(`"max_output_tokens":64.5`)),
		),
		oaiRule(
			"openai.responses.max_tool_calls_integer",
			oaiPtr(oaiSchemas+"ResponseProperties/properties/max_tool_calls/anyOf/0"),
			"max_tool_calls: type integer",
			oaiResponsesEndpoints,
			oaiIntegers("max_tool_calls"),
			oaiBodies(resp(`"max_tool_calls":3`)),
			oaiBodies(resp(`"max_tool_calls":"three"`), resp(`"max_tool_calls":1.5`)),
		),
		oaiRule(
			"openai.responses.truncation",
			oaiPtr(oaiResponsesProps+"truncation/anyOf/0"),
			"truncation: type string, enum [\"auto\", \"disabled\"]",
			oaiResponsesEndpoints,
			oaiEnum("truncation", "auto", "disabled"),
			oaiBodies(resp(`"truncation":"auto"`), resp(`"truncation":null`)),
			oaiBodies(resp(`"truncation":"enabled"`), resp(`"truncation":true`)),
		),
		oaiRule(
			"openai.responses.include",
			oaiPtr(oaiSchemas+"IncludeEnum"),
			"include: type array, items IncludeEnum: type string, enum [\"file_search_call.results\", \"web_search_call.results\", \"web_search_call.action.sources\", \"message.input_image.image_url\", \"computer_call_output.output.image_url\", \"code_interpreter_call.outputs\", \"reasoning.encrypted_content\", \"message.output_text.logprobs\"]",
			oaiResponsesEndpoints,
			oaiStringsIn("include", "file_search_call.results", "web_search_call.results", "web_search_call.action.sources", "message.input_image.image_url", "computer_call_output.output.image_url", "code_interpreter_call.outputs", "reasoning.encrypted_content", "message.output_text.logprobs"),
			oaiBodies(resp(`"include":["reasoning.encrypted_content","message.output_text.logprobs"]`), resp(`"include":[]`)),
			oaiBodies(resp(`"include":["reasoning.summary"]`), resp(`"include":"reasoning.encrypted_content"`)),
		),
		oaiRule(
			"openai.responses.service_tier",
			oaiPtr(oaiSchemas+"ServiceTierResponses/anyOf/0"),
			"service_tier: type string, enum [\"auto\", \"default\", \"flex\", \"scale\", \"priority\", \"fast\", \"ultrafast\"]",
			oaiResponsesEndpoints,
			oaiEnum("service_tier", "auto", "default", "flex", "scale", "priority", "fast", "ultrafast"),
			oaiBodies(resp(`"service_tier":"ultrafast"`)),
			oaiBodies(resp(`"service_tier":"standard_only"`)),
		),
		oaiRule(
			"openai.responses.reasoning",
			oaiPtr(oaiSchemas+"Reasoning"),
			"effort (ReasoningEffort): type string, enum [\"none\", \"minimal\", \"low\", \"medium\", \"high\", \"xhigh\", \"max\"]\nsummary: type string, enum [\"auto\", \"concise\", \"detailed\"]\ngenerate_summary: type string, enum [\"auto\", \"concise\", \"detailed\"]\ncontext: type string, enum [\"auto\", \"current_turn\", \"all_turns\"]",
			oaiResponsesEndpoints,
			oaiAll(
				oaiEnum("reasoning.effort", oaiReasoningEfforts...),
				oaiEnum("reasoning.summary", "auto", "concise", "detailed"),
				oaiEnum("reasoning.generate_summary", "auto", "concise", "detailed"),
				oaiEnum("reasoning.context", "auto", "current_turn", "all_turns"),
			),
			oaiBodies(oaiResponsesBody("o3", `"reasoning":{"effort":"low","summary":"auto"}`), oaiResponsesBody("o3", `"reasoning":{"effort":null,"context":"all_turns"}`), oaiResponsesBody("o3", `"reasoning":null`)),
			oaiBodies(
				oaiResponsesBody("o3", `"reasoning":{"effort":"extreme"}`),
				oaiResponsesBody("o3", `"reasoning":{"summary":"full"}`),
				oaiResponsesBody("o3", `"reasoning":{"generate_summary":"brief"}`),
				oaiResponsesBody("o3", `"reasoning":{"context":"last_turn"}`),
			),
		),
		oaiRule(
			"openai.responses.text_verbosity",
			oaiPtr(oaiSchemas+"Verbosity/anyOf/0"),
			"text.verbosity: type string, enum [\"low\", \"medium\", \"high\"]",
			oaiResponsesEndpoints,
			oaiEnum("text.verbosity", oaiVerbosities...),
			oaiBodies(resp(`"text":{"verbosity":"high"}`)),
			oaiBodies(resp(`"text":{"verbosity":"verbose"}`)),
		),
		oaiRule(
			"openai.responses.previous_response_id_or_conversation",
			oaiPtr(oaiSchemas+"ResponseProperties/properties/previous_response_id/anyOf/0/description"),
			"The unique ID of the previous response to the model. Use this to create multi-turn conversations. [...] Cannot be used in conjunction with `conversation`.",
			oaiResponsesEndpoints,
			oaiResponsesStateExclusive,
			oaiBodies(resp(`"previous_response_id":"resp_lamp_1"`), resp(`"conversation":"conv_lamp_1"`), resp(`"previous_response_id":null,"conversation":{"id":"conv_lamp_1"}`)),
			oaiBodies(resp(`"previous_response_id":"resp_lamp_1","conversation":"conv_lamp_1"`), resp(`"previous_response_id":"resp_lamp_1","conversation":{"id":"conv_lamp_1"}`)),
		),
		oaiRule(
			"openai.responses.conversation",
			oaiPtr(oaiSchemas+"ConversationParam"),
			"ConversationParam: oneOf [{type: string, title Conversation ID}, ConversationParam-2 (type object, required [\"id\"])]",
			oaiResponsesEndpoints,
			oaiResponsesConversation,
			oaiBodies(resp(`"conversation":"conv_lamp_1"`), resp(`"conversation":{"id":"conv_lamp_1"}`)),
			oaiBodies(resp(`"conversation":{}`), resp(`"conversation":["conv_lamp_1"]`)),
		),
		oaiRule(
			"openai.responses.context_management",
			oaiPtr(oaiResponsesProps+"context_management/anyOf/0"),
			"context_management: type array, minItems 1; ContextManagementParam: required [\"type\"]; compact_threshold: type integer, minimum 1000",
			oaiResponsesEndpoints,
			oaiResponsesContextManagement,
			oaiBodies(resp(`"context_management":[{"type":"compaction","compact_threshold":1000}]`), resp(`"context_management":[{"type":"compaction"}]`)),
			oaiBodies(resp(`"context_management":[]`), resp(`"context_management":[{"compact_threshold":2000}]`), resp(`"context_management":[{"type":"compaction","compact_threshold":999}]`)),
		),
		oaiRule(
			"openai.responses.prompt",
			oaiPtr(oaiSchemas+"Prompt/anyOf/0/required"),
			"Prompt: required [\"id\"]",
			oaiResponsesEndpoints,
			oaiResponsesPrompt,
			oaiBodies(resp(`"prompt":{"id":"pmpt_teapot_1","version":"2"}`), resp(`"prompt":null`)),
			oaiBodies(resp(`"prompt":{"version":"2"}`)),
		),
		oaiRule(
			"openai.responses.stream_options_need_stream",
			oaiPtr(oaiSchemas+"ResponseStreamOptions/anyOf/0/description"),
			"Options for streaming responses. Only set this when you set `stream: true`.",
			oaiResponsesEndpoints,
			oaiStreamOptionsNeedStream,
			oaiBodies(resp(`"stream":true,"stream_options":{"include_obfuscation":false}`), resp(`"stream":false`)),
			oaiBodies(resp(`"stream_options":{"include_obfuscation":false}`), resp(`"stream":false,"stream_options":{"include_obfuscation":false}`)),
		),
		oaiRule(
			"openai.responses.boolean_fields",
			oaiPtr(oaiResponsesProps+"store/anyOf/0"),
			"store: type boolean\nparallel_tool_calls: type boolean\nstream: type boolean\nbackground: type boolean",
			oaiResponsesEndpoints,
			oaiBooleans("store", "parallel_tool_calls", "stream", "background"),
			oaiBodies(resp(`"store":false,"stream":true,"background":false`), resp(`"store":null`)),
			oaiBodies(resp(`"store":"false"`), resp(`"parallel_tool_calls":0`), resp(`"background":"yes"`)),
		),
		oaiRule(
			"openai.responses.text_format",
			oaiPtr(oaiSchemas+"TextResponseFormatConfiguration"),
			"TextResponseFormatConfiguration: oneOf [ResponseFormatText (type enum [\"text\"]), TextResponseFormatJsonSchema (required [\"type\", \"schema\", \"name\"], type enum [\"json_schema\"]), ResponseFormatJsonObject (type enum [\"json_object\"])]",
			oaiResponsesEndpoints,
			oaiResponsesTextFormat("schema", "name"),
			oaiBodies(
				resp(`"text":{"format":{"type":"text"}}`),
				resp(`"text":{"format":{"type":"json_object"}}`),
				resp(`"text":{"format":{"type":"json_schema","name":"reading_card","schema":{"type":"object"}}}`),
			),
			oaiBodies(
				resp(`"text":{"format":{"type":"json_schema","schema":{"type":"object"}}}`),
				resp(`"text":{"format":{"type":"json_schema","name":"reading_card"}}`),
				resp(`"text":{"format":{"type":"json_schema","json_schema":{"name":"reading_card","schema":{"type":"object"}}}}`),
				resp(`"text":{"format":{"type":"markdown"}}`),
			),
		),
		oaiRule(
			"openai.responses.text_format_name",
			oaiPtr(oaiSchemas+"TextResponseFormatJsonSchema/properties/name/description"),
			"The name of the response format. Must be a-z, A-Z, 0-9, or contain underscores and dashes, with a maximum length of 64.",
			oaiResponsesEndpoints,
			oaiResponsesTextFormatName,
			oaiBodies(resp(`"text":{"format":{"type":"json_schema","name":"reading_card-2","schema":{"type":"object"}}}`), resp(`"text":{"format":{"type":"text"}}`)),
			oaiBodies(
				resp(`"text":{"format":{"type":"json_schema","name":"reading card","schema":{"type":"object"}}}`),
				resp(`"text":{"format":{"type":"json_schema","name":"`+strings.Repeat("a", 65)+`","schema":{"type":"object"}}}`),
				resp(`"text":{"format":{"type":"json_schema","name":"","schema":{"type":"object"}}}`),
			),
		),
		oaiRule(
			"openai.responses.text_format_strict_schema",
			oaiStructuredOutputsGuide,
			"Note that the root level object of a schema must be an object, and not use `anyOf`.\nTo use Structured Outputs, all fields or function parameters must be specified as `required`.\nStructured Outputs only supports generating specified keys / values, so we require developers to set `additionalProperties: false` to opt into Structured Outputs.",
			oaiResponsesEndpoints,
			oaiResponsesStrictTextSchema,
			oaiBodies(
				resp(`"text":{"format":{"type":"json_schema","name":"reading_card","strict":true,"schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"],"additionalProperties":false}}}`),
				resp(`"text":{"format":{"type":"json_schema","name":"reading_card","strict":false,"schema":{"type":"object","properties":{"summary":{"type":"string"}}}}}`),
			),
			oaiBodies(
				resp(`"text":{"format":{"type":"json_schema","name":"reading_card","strict":true,"schema":{"type":"object","properties":{"summary":{"type":"string"}},"required":["summary"]}}}`),
				resp(`"text":{"format":{"type":"json_schema","name":"reading_card","strict":true,"schema":{"type":"object","properties":{"summary":{"type":"string"}},"additionalProperties":false}}}`),
				resp(`"text":{"format":{"type":"json_schema","name":"reading_card","strict":true,"schema":{"anyOf":[{"type":"object","properties":{},"additionalProperties":false}]}}}`),
			),
		),
	}
}

func oaiResponsesInputRules() []Rule {
	in := func(items string) string { return oaiResponsesInput("gpt-4o", items) }
	return []Rule{
		oaiRule(
			"openai.responses.input_item_types",
			oaiPtr(oaiSchemas+"InputItem"),
			"InputParam: oneOf [{type: string}, {type: array, items InputItem}]\nInputItem: oneOf [EasyInputMessage, Item, CompactionTriggerItemParam, ItemReferenceParam, ProgramItemParam, ProgramOutputItemParam]; Item: oneOf of 28 item schemas, discriminator propertyName type",
			oaiResponsesEndpoints,
			oaiResponsesItemTypes(oaiResponsesItemTypeNames),
			oaiBodies(
				oaiResponsesBody("gpt-4o", ""),
				in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput),
				in(`{"type":"item_reference","id":"rs_lamp_1"},{"id":"msg_lamp_1"},`+oaiExUser),
			),
			oaiBodies(
				in(`{"type":"tool_result","call_id":"call_lamp_1","output":"clear sky"}`),
				in(`{"type":"text","text":"Describe a porcelain teapot."}`),
				in(`"Describe a porcelain teapot."`),
				`{"model":"gpt-4o","input":{"role":"user","content":"Describe a porcelain teapot."}}`,
			),
		),
		oaiRule(
			"openai.responses.input_item_fields",
			oaiPtr(oaiSchemas+"Item"),
			"EasyInputMessage: required [\"role\", \"content\"]\nFunctionToolCall: required [\"type\", \"call_id\", \"name\", \"arguments\"]\nFunctionCallOutputItemParam: required [\"type\", \"output\"]\nReasoningItem: required [\"id\", \"summary\", \"type\"]\nCustomToolCall: required [\"type\", \"call_id\", \"name\", \"input\"]\nCustomToolCallOutput: required [\"type\", \"call_id\", \"output\"]\nItemReferenceParam: required [\"id\"]\n(the remaining item schemas: their `required` lists)",
			oaiResponsesEndpoints,
			oaiResponsesItemFields(oaiResponsesItemRequired),
			oaiBodies(
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":[]},`+oaiExFnCall+`,`+oaiExFnOutput),
				in(oaiExUser+`,{"type":"custom_tool_call","call_id":"call_book_1","name":"shelve_book","input":"Elements, shelf 3"},{"type":"custom_tool_call_output","call_id":"call_book_1","output":"shelved"}`),
			),
			oaiBodies(
				in(`{"role":"user"}`),
				in(oaiExUser+`,{"type":"function_call","name":"lookup_weather","arguments":"{}"}`),
				in(oaiExUser+`,{"type":"function_call","call_id":"call_lamp_1","arguments":"{}"}`),
				in(oaiExUser+`,{"type":"function_call","call_id":"call_lamp_1","name":"lookup_weather"}`),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1"}`),
				in(oaiExUser+`,{"type":"reasoning","summary":[]}`),
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","encrypted_content":"ZW5jLWxhbXA="}`),
				in(oaiExUser+`,{"type":"item_reference"}`),
			),
		),
		oaiRule(
			"openai.responses.message_roles",
			oaiPtr(oaiSchemas+"EasyInputMessage/properties/role"),
			"role: type string, enum [\"user\", \"assistant\", \"system\", \"developer\"] — The role of the message input. One of `user`, `assistant`, `system`, or `developer`.",
			oaiResponsesEndpoints,
			oaiResponsesMessageRoles("user", "assistant", "system", "developer"),
			oaiBodies(in(`{"role":"developer","content":"Answer briefly."},`+oaiExUser+`,{"role":"assistant","content":"A teapot holds tea."},`+oaiExUser)),
			oaiBodies(in(`{"role":"tool","content":"clear sky"}`), in(`{"type":"message","role":"model","content":"A teapot holds tea."}`)),
		),
		oaiRule(
			"openai.responses.message_content_parts",
			oaiPtr(oaiSchemas+"InputContent"),
			"EasyInputMessage.content: oneOf [{type: string}, InputMessageContentList]; InputContent: oneOf [InputTextContent (required [\"type\", \"text\"]), InputImageContent, InputFileContent]\nOutputMessageContent (content of an assistant output message): oneOf [OutputTextContent (required [\"type\", \"text\", \"annotations\", \"logprobs\"]), RefusalContent (required [\"type\", \"refusal\"])]",
			oaiResponsesEndpoints,
			oaiResponsesMessageContent(
				[]string{"input_text", "input_image", "input_file"},
				[]string{"input_text", "input_image", "input_file", "output_text", "refusal"},
				oaiTable("input_text: text", "output_text: text annotations", "refusal: refusal"),
			),
			oaiBodies(
				in(`{"role":"user","content":[{"type":"input_text","text":"What is on this shelf?"},{"type":"input_image","image_url":"https://example.com/shelf.png","detail":"auto"},{"type":"input_file","file_id":"file-book1"}]}`),
				in(oaiExUser+`,{"type":"message","id":"msg_lamp_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"A teapot holds tea.","annotations":[]}]}`),
			),
			oaiBodies(
				in(`{"role":"user","content":[{"type":"text","text":"Describe a porcelain teapot."}]}`),
				in(`{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/shelf.png"}}]}`),
				in(`{"role":"user","content":[{"type":"output_text","text":"Describe a porcelain teapot.","annotations":[]}]}`),
				in(`{"role":"user","content":[{"type":"input_text"}]}`),
				in(oaiExUser+`,{"type":"message","id":"msg_lamp_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"A teapot holds tea."}]}`),
				in(`{"role":"user","content":{"type":"input_text","text":"Describe a porcelain teapot."}}`),
			),
		),
		oaiRule(
			"openai.responses.output_message_fields",
			oaiPtr(oaiSchemas+"OutputMessage/required"),
			"OutputMessage: required [\"id\", \"type\", \"role\", \"content\", \"status\"]; role: enum [\"assistant\"]",
			oaiResponsesEndpoints,
			oaiResponsesOutputMessageFields,
			oaiBodies(
				in(oaiExUser+`,{"type":"message","id":"msg_lamp_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"A teapot holds tea.","annotations":[]}]}`),
				in(oaiExUser+`,{"role":"assistant","content":"A teapot holds tea."}`),
			),
			oaiBodies(
				in(oaiExUser+`,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"A teapot holds tea.","annotations":[]}]}`),
				in(oaiExUser+`,{"type":"message","id":"msg_lamp_1","role":"assistant","content":[{"type":"refusal","refusal":"I cannot describe that."}]}`),
				in(`{"type":"message","id":"msg_lamp_1","role":"user","status":"completed","content":[{"type":"output_text","text":"A teapot holds tea.","annotations":[]}]}`),
			),
		),
		oaiRule(
			"openai.responses.input_item_enums",
			oaiPtr(oaiSchemas+"OutputMessage/properties/status"),
			"status (message, function_call, function_call_output, reasoning items): type string, enum [\"in_progress\", \"completed\", \"incomplete\"]\nphase (MessagePhase): type string, enum [\"commentary\", \"final_answer\"]\ninput_image detail (ImageDetail): enum [\"low\", \"high\", \"auto\", \"original\"]",
			oaiResponsesEndpoints,
			oaiResponsesItemEnums,
			oaiBodies(
				in(oaiExUser+`,{"type":"function_call","call_id":"call_lamp_1","name":"lookup_weather","arguments":"{}","status":"completed"},`+oaiExFnOutput),
				in(oaiExUser+`,{"role":"assistant","content":"Let me check.","phase":"commentary"}`),
				in(`{"role":"user","content":[{"type":"input_image","image_url":"https://example.com/shelf.png","detail":"original"}]}`),
			),
			oaiBodies(
				in(oaiExUser+`,{"type":"function_call","call_id":"call_lamp_1","name":"lookup_weather","arguments":"{}","status":"done"},`+oaiExFnOutput),
				in(oaiExUser+`,{"role":"assistant","content":"Let me check.","phase":"thinking"}`),
				in(`{"role":"user","content":[{"type":"input_image","image_url":"https://example.com/shelf.png","detail":"ultra"}]}`),
			),
		),
		oaiRule(
			"openai.responses.function_call_arguments_string",
			oaiPtr(oaiSchemas+"FunctionToolCall/properties/arguments"),
			"arguments: type string — A JSON string of the arguments to pass to the function.",
			oaiResponsesEndpoints,
			oaiResponsesArgumentsString,
			oaiBodies(in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput)),
			oaiBodies(in(oaiExUser+`,{"type":"function_call","call_id":"call_lamp_1","name":"lookup_weather","arguments":{"city":"Kyoto"}},`+oaiExFnOutput)),
		),
		oaiRule(
			"openai.responses.call_id_length",
			oaiPtr(oaiSchemas+"FunctionCallOutputItemParam/properties/call_id/anyOf/0"),
			"call_id (function_call_output): type string, maxLength 64, minLength 1\ncall_id (computer_call_output, tool_search_call, tool_search_output, shell_call, shell_call_output, apply_patch_call, apply_patch_call_output, program, program_output): maxLength 64, minLength 1",
			oaiResponsesEndpoints,
			oaiResponsesCallIDLength("function_call_output", "computer_call_output", "tool_search_call", "tool_search_output", "shell_call", "shell_call_output", "apply_patch_call", "apply_patch_call_output", "program", "program_output"),
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput),
				in(oaiExUser+`,{"type":"function_call","call_id":"`+strings.Repeat("c", 64)+`","name":"lookup_weather","arguments":"{}"},{"type":"function_call_output","call_id":"`+strings.Repeat("c", 64)+`","output":"clear sky"}`),
			),
			oaiBodies(
				in(oaiExUser+`,{"type":"function_call","call_id":"`+strings.Repeat("c", 65)+`","name":"lookup_weather","arguments":"{}"},{"type":"function_call_output","call_id":"`+strings.Repeat("c", 65)+`","output":"clear sky"}`),
				in(oaiExUser+`,{"type":"function_call","call_id":"","name":"lookup_weather","arguments":"{}"},{"type":"function_call_output","call_id":"","output":"clear sky"}`),
			),
		),
		oaiRule(
			"openai.responses.outputs_match_calls",
			oaiFunctionCallingGuide,
			"The tool call output can either be structured JSON or plain text, and it should contain a reference to a specific model tool call (referenced by `call_id` in the examples to come).",
			oaiResponsesEndpoints,
			oaiResponsesOutputsMatchCalls,
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput),
				`{"model":"gpt-4o","previous_response_id":"resp_lamp_1","input":[`+oaiExFnOutput+`]}`,
				in(`{"type":"item_reference","id":"fc_lamp_1"},`+oaiExFnOutput),
			),
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnOutput),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_book_9","output":"shelved"}`),
				in(oaiExUser+`,`+oaiExFnOutput+`,`+oaiExFnCall),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"custom_tool_call_output","call_id":"call_lamp_1","output":"clear sky"}`),
			),
		),
		oaiRule(
			"openai.responses.function_calls_answered",
			oaiFunctionCallingGuide,
			"When the model calls a function, you must execute it and return the result. Since model responses can include zero, one, or multiple calls, it is best practice to assume there are several.",
			oaiResponsesEndpoints,
			oaiResponsesCallsAnswered,
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput),
				`{"model":"gpt-4o","conversation":"conv_lamp_1","input":[`+oaiExFnCall+`]}`,
			),
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExUser),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call","call_id":"call_lamp_2","name":"lookup_weather","arguments":"{}"},`+oaiExFnOutput),
			),
		),
		oaiRule(
			"openai.responses.function_call_output",
			oaiPtr(oaiSchemas+"FunctionCallOutputItemParam/properties/output"),
			"output: oneOf [{type: string, maxLength 10485760}, {type: array, items oneOf [InputTextContentParam, InputImageContentParamAutoParam, InputFileContentParam]}] — Text, image, or file output of the function tool call.",
			oaiResponsesEndpoints,
			oaiResponsesFunctionOutput(10485760, "input_text", "input_image", "input_file"),
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","output":[{"type":"input_text","text":"clear sky"},{"type":"input_image","image_url":"https://example.com/sky.png"}]}`),
			),
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","output":{"sky":"clear"}}`),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","output":[{"type":"output_text","text":"clear sky"}]}`),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","output":[{"type":"text","text":"clear sky"}]}`),
			),
		),
		oaiRule(
			"openai.responses.function_call_output_names",
			oaiPtr(oaiSchemas+"FunctionCallOutputItemParam/properties/name/anyOf/0"),
			"name: type string, maxLength 128, minLength 1\nnamespace: type string, maxLength 64, minLength 1, pattern ^[a-zA-Z0-9_-]+$",
			oaiResponsesEndpoints,
			oaiResponsesFunctionOutputNames,
			oaiBodies(in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","name":"lookup_weather","namespace":"weather_desk","output":"clear sky"}`)),
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","name":"","output":"clear sky"}`),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","name":"`+strings.Repeat("n", 129)+`","output":"clear sky"}`),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","namespace":"weather desk","output":"clear sky"}`),
			),
		),
		oaiRule(
			"openai.responses.reasoning_item_parts",
			oaiPtr(oaiSchemas+"ReasoningItem"),
			"summary: type array, items SummaryTextContent (required [\"type\", \"text\"], type enum [\"summary_text\"])\ncontent: type array, items ReasoningTextContent (required [\"type\", \"text\"], type enum [\"reasoning_text\"])",
			oaiResponsesEndpoints,
			oaiResponsesReasoningParts,
			oaiBodies(
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":[{"type":"summary_text","text":"Compare the two lamps."}],"encrypted_content":"ZW5jLWxhbXA="}`),
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":[],"content":[{"type":"reasoning_text","text":"The brass lamp is brighter."}]}`),
			),
			oaiBodies(
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":[{"type":"text","text":"Compare the two lamps."}]}`),
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":"Compare the two lamps."}`),
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":[],"content":[{"type":"summary_text","text":"The brass lamp is brighter."}]}`),
			),
		),
		oaiRule(
			"openai.responses.compaction_trigger_last",
			oaiPtr(oaiSchemas+"CompactionTriggerItemParam/description"),
			"Compacts the current context. Must be the final input item.",
			oaiResponsesEndpoints,
			oaiResponsesCompactionTriggerLast,
			oaiBodies(in(oaiExUser+`,{"type":"compaction_trigger"}`), in(oaiExUser)),
			oaiBodies(in(`{"type":"compaction_trigger"},`+oaiExUser)),
		),
	}
}

func oaiResponsesToolRules() []Rule {
	resp := func(extra string) string { return oaiResponsesBody("gpt-4o", extra) }
	return []Rule{
		oaiRule(
			"openai.responses.tool_types",
			oaiPtr(oaiSchemas+"Tool"),
			"Tool: oneOf [FunctionTool, FileSearchTool, ComputerTool, ComputerUsePreviewTool, WebSearchTool, MCPTool, CodeInterpreterTool, ProgrammaticToolCallingParam, ImageGenTool, LocalShellToolParam, FunctionShellToolParam, CustomToolParam, NamespaceToolParam, ToolSearchToolParam, WebSearchPreviewTool, ApplyPatchToolParam], discriminator propertyName type",
			oaiResponsesEndpoints,
			oaiResponsesToolTypes(oaiResponsesToolTypeNames),
			oaiBodies(resp(`"tools":[`+oaiExRespTool+`,{"type":"web_search"},{"type":"custom","name":"shelve_book"}]`)),
			oaiBodies(
				resp(`"tools":[{"type":"web_search_20250305","name":"web_search"}]`),
				resp(`"tools":[{"name":"lookup_weather","parameters":{"type":"object"}}]`),
				resp(`"tools":[{"type":"google_search"}]`),
				resp(`"tools":["web_search"]`),
			),
		),

		oaiRule(
			"openai.responses.tool_fields",
			oaiPtr(oaiSchemas+"FunctionTool/required"),
			"FunctionTool: required [\"type\", \"name\", \"strict\", \"parameters\"]\nFileSearchTool: required [\"type\", \"vector_store_ids\"]\nComputerUsePreviewTool: required [\"type\", \"environment\", \"display_width\", \"display_height\"]\nMCPTool: required [\"type\", \"server_label\"]\nCodeInterpreterTool: required [\"type\", \"container\"]\nCustomToolParam: required [\"type\", \"name\"]\nNamespaceToolParam: required [\"type\", \"name\", \"description\", \"tools\"]",
			oaiResponsesEndpoints,
			oaiResponsesToolFields(oaiTable(
				"function: name parameters",
				"file_search: vector_store_ids",
				"computer_use_preview: environment display_width display_height",
				"mcp: server_label",
				"code_interpreter: container",
				"custom: name",
				"namespace: name description tools",
			)),
			oaiBodies(
				resp(`"tools":[`+oaiExRespTool+`,{"type":"file_search","vector_store_ids":["vs_books"]},{"type":"code_interpreter","container":{"type":"auto"}}]`),
				resp(`"tools":[{"type":"function","name":"list_lamps","strict":null,"parameters":null}]`),
			),
			oaiBodies(
				resp(`"tools":[{"type":"function","parameters":{"type":"object","properties":{}}}]`),
				resp(`"tools":[{"type":"function","name":"list_lamps"}]`),
				resp(`"tools":[{"type":"function","function":{"name":"lookup_weather","parameters":{"type":"object"}}}]`),
				resp(`"tools":[{"type":"file_search"}]`),
				resp(`"tools":[{"type":"code_interpreter"}]`),
				resp(`"tools":[{"type":"mcp","server_url":"https://mcp.example.com"}]`),
				resp(`"tools":[{"type":"custom"}]`),
			),
		),
		oaiRule(
			"openai.responses.mcp_server",
			oaiPtr(oaiSchemas+"MCPTool/properties/server_url/description"),
			"The URL for the MCP server. One of `server_url`, `connector_id`, or `tunnel_id` must be provided.\ntunnel_id: type string, pattern ^tunnel_[a-z0-9]{32}$",
			oaiResponsesEndpoints,
			oaiResponsesMCPServer,
			oaiBodies(
				resp(`"tools":[{"type":"mcp","server_label":"library","server_url":"https://mcp.example.com"}]`),
				resp(`"tools":[{"type":"mcp","server_label":"library","tunnel_id":"tunnel_`+strings.Repeat("a", 32)+`"}]`),
			),
			oaiBodies(
				resp(`"tools":[{"type":"mcp","server_label":"library"}]`),
				resp(`"tools":[{"type":"mcp","server_label":"library","tunnel_id":"tunnel_short"}]`),
			),
		),
		oaiRule(
			"openai.responses.namespace_tools",
			oaiPtr(oaiSchemas+"NamespaceToolParam"),
			"name: type string, minLength 1\ntools: type array, minItems 1, items oneOf [FunctionToolParam, CustomToolParam]\nFunctionToolParam.name: type string, maxLength 128, minLength 1, pattern ^[a-zA-Z0-9_-]+$",
			oaiResponsesEndpoints,
			oaiResponsesNamespaceTools,
			oaiBodies(resp(`"tools":[{"type":"namespace","name":"library","description":"Library desk tools.","tools":[{"type":"function","name":"catalog_books"}]}]`)),
			oaiBodies(
				resp(`"tools":[{"type":"namespace","name":"","description":"Library desk tools.","tools":[{"type":"function","name":"catalog_books"}]}]`),
				resp(`"tools":[{"type":"namespace","name":"library","description":"Library desk tools.","tools":[]}]`),
				resp(`"tools":[{"type":"namespace","name":"library","description":"Library desk tools.","tools":[{"type":"function","name":"catalog.books"}]}]`),
				resp(`"tools":[{"type":"namespace","name":"library","description":"Library desk tools.","tools":[{"type":"function","name":"`+strings.Repeat("n", 129)+`"}]}]`),
			),
		),
		oaiRule(
			"openai.responses.custom_tool_format",
			oaiPtr(oaiSchemas+"CustomToolParam/properties/format"),
			"format: oneOf [CustomTextFormatParam (required [\"type\"], type enum [\"text\"]), CustomGrammarFormatParam (required [\"type\", \"syntax\", \"definition\"], type enum [\"grammar\"], syntax enum [\"lark\", \"regex\"])]",
			oaiResponsesEndpoints,
			oaiResponsesCustomToolFormat,
			oaiBodies(
				resp(`"tools":[{"type":"custom","name":"shelve_book","format":{"type":"grammar","syntax":"lark","definition":"start: WORD"}}]`),
				resp(`"tools":[{"type":"custom","name":"shelve_book","format":{"type":"text"}}]`),
			),
			oaiBodies(
				resp(`"tools":[{"type":"custom","name":"shelve_book","format":{"type":"grammar","syntax":"lark"}}]`),
				resp(`"tools":[{"type":"custom","name":"shelve_book","format":{"type":"grammar","syntax":"ebnf","definition":"start: WORD"}}]`),
				resp(`"tools":[{"type":"custom","name":"shelve_book","format":{"type":"grammar","grammar":{"syntax":"lark","definition":"start: WORD"}}}]`),
			),
		),
		oaiRule(
			"openai.responses.strict_tool_parameters",
			oaiFunctionCallingGuide,
			"Under the hood, strict mode works by leveraging our [structured outputs](https://developers.openai.com/api/docs/guides/structured-outputs) feature and therefore introduces a couple requirements:\n1. `additionalProperties` must be set to `false` for each object in the `parameters`.\n1. All fields in `properties` must be marked as `required`.",
			oaiResponsesEndpoints,
			oaiResponsesStrictToolParameters,
			oaiBodies(
				resp(`"tools":[{"type":"function","name":"lookup_weather","strict":true,"parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false}}]`),
				resp(`"tools":[`+oaiExRespTool+`]`),
			),
			oaiBodies(
				resp(`"tools":[{"type":"function","name":"lookup_weather","strict":true,"parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}]`),
				resp(`"tools":[{"type":"function","name":"lookup_weather","strict":true,"parameters":{"type":"object","properties":{"city":{"type":"string"},"units":{"type":"string"}},"required":["city"],"additionalProperties":false}}]`),
			),
		),
		oaiRule(
			"openai.responses.tool_choice",
			oaiPtr(oaiSchemas+"ToolChoiceParam"),
			"ToolChoiceParam: oneOf [ToolChoiceOptions (enum [\"none\", \"auto\", \"required\"]), ToolChoiceAllowed (required [\"type\", \"mode\", \"tools\"], mode enum [\"auto\", \"required\"]), ToolChoiceTypes (type enum [\"file_search\", \"web_search_preview\", \"computer\", \"computer_use_preview\", \"computer_use\", \"web_search_preview_2025_03_11\", \"image_generation\", \"code_interpreter\"]), ToolChoiceFunction (required [\"type\", \"name\"]), ToolChoiceMCP (required [\"type\", \"server_label\"]), ToolChoiceCustom (required [\"type\", \"name\"]), SpecificProgrammaticToolCallingParam, SpecificApplyPatchParam, SpecificFunctionShellParam]",
			oaiResponsesEndpoints,
			oaiResponsesToolChoice,
			oaiBodies(
				resp(`"tools":[`+oaiExRespTool+`],"tool_choice":"required"`),
				resp(`"tools":[`+oaiExRespTool+`],"tool_choice":{"type":"function","name":"lookup_weather"}`),
				resp(`"tools":[`+oaiExRespTool+`],"tool_choice":{"type":"allowed_tools","mode":"required","tools":[{"type":"function","name":"lookup_weather"}]}`),
				resp(`"tools":[{"type":"mcp","server_label":"library","server_url":"https://mcp.example.com"}],"tool_choice":{"type":"mcp","server_label":"library"}`),
				resp(`"tools":[{"type":"image_generation"}],"tool_choice":{"type":"image_generation"}`),
			),
			oaiBodies(
				resp(`"tools":[`+oaiExRespTool+`],"tool_choice":"any"`),
				resp(`"tools":[`+oaiExRespTool+`],"tool_choice":{"type":"function"}`),
				resp(`"tools":[`+oaiExRespTool+`],"tool_choice":{"type":"function","function":{"name":"lookup_weather"}}`),
				resp(`"tools":[`+oaiExRespTool+`],"tool_choice":{"type":"tool","name":"lookup_weather"}`),
				resp(`"tools":[{"type":"web_search"}],"tool_choice":{"type":"web_search"}`),
				resp(`"tools":[`+oaiExRespTool+`],"tool_choice":{"type":"allowed_tools","mode":"none","tools":[]}`),
			),
		),
	}
}
