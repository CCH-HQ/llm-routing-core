// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package docrules

func init() {
	Register(xaiSharedRules()...)
	Register(xaiChatRules()...)
	Register(xaiResponsesRules()...)
	Register(xaiResponsesToolRules()...)
}

const xaiSchemas = "/components/schemas/"

const xaiMaxInt32 = 1<<31 - 1

const xaiExRespTool = `{"type":"function","name":"lookup_weather","description":"Look up the weather for a city.","parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}`

var xaiServiceTiers = []string{"auto", "default", "priority", "fast"}

var xaiResponsesItemTypeNames = []string{
	"message", "function_call", "web_search_call", "x_search_call", "code_interpreter_call", "mcp_call", "reasoning",
	"file_search_call", "custom_tool_call", "shell_call", "image_generation_call", "tool_search_call",
	"tool_search_output", "function_call_output", "shell_call_output", "compaction",
}

var xaiResponsesToolTypeNames = []string{
	"function", "web_search", "x_search", "image_generation", "file_search", "code_interpreter", "mcp", "shell", "tool_search",
}

func xaiSharedRules() []Rule {
	chat := func(extra string) string { return oaiChatBody("grok-3", extra) }
	resp := func(extra string) string { return oaiResponsesBody("grok-4", extra) }
	both := func(chatBodies []string, respBodies ...string) []Example {
		return append(oaiBodies(chatBodies...), oaiOn(XAIResponses, respBodies...)...)
	}
	return []Rule{
		oaiRule(
			"xai.shared.temperature",
			xaiPtr(xaiSchemas+"ChatRequest/properties/temperature"),
			"temperature (ChatRequest and ModelRequest): type [number, null], minimum 0, maximum 2",
			xaiBothEndpoints,
			oaiNumberBetween("temperature", 0, 2),
			both([]string{chat(`"temperature":0.7`)}, resp(`"temperature":2`)),
			both([]string{chat(`"temperature":2.5`)}, resp(`"temperature":-0.1`)),
		),
		oaiRule(
			"xai.shared.top_p",
			xaiPtr(xaiSchemas+"ChatRequest/properties/top_p"),
			"top_p (ChatRequest and ModelRequest): type [number, null], maximum 1, exclusiveMinimum 0",
			xaiBothEndpoints,
			oaiNumberAbove("top_p", 0, 1),
			both([]string{chat(`"top_p":0.9`)}, resp(`"top_p":1`)),
			both([]string{chat(`"top_p":0`), chat(`"top_p":1.2`)}, resp(`"top_p":0`)),
		),
		oaiRule(
			"xai.shared.top_logprobs_range",
			xaiPtr(xaiSchemas+"ChatRequest/properties/top_logprobs"),
			"top_logprobs (ChatRequest and ModelRequest): type [integer, null], format int32, maximum 8, minimum 0 — An integer between 0 and 8 specifying the number of most likely tokens to return at each token position, each with an associated log probability.",
			xaiBothEndpoints,
			oaiIntegerBetween("top_logprobs", 0, 8),
			both([]string{chat(`"logprobs":true,"top_logprobs":8`)}, resp(`"logprobs":true,"top_logprobs":0`)),
			both([]string{chat(`"logprobs":true,"top_logprobs":9`), chat(`"logprobs":true,"top_logprobs":20`)}, resp(`"logprobs":true,"top_logprobs":-1`)),
		),
		oaiRule(
			"xai.shared.top_logprobs_needs_logprobs",
			xaiPtr(xaiSchemas+"ChatRequest/properties/top_logprobs/description"),
			"(top_logprobs of ChatRequest and ModelRequest:) logprobs must be set to true if this parameter is used.",
			xaiBothEndpoints,
			oaiTopLogprobsNeedLogprobs,
			both([]string{chat(`"logprobs":true,"top_logprobs":3`), chat("")}, resp(`"logprobs":true,"top_logprobs":3`)),
			both([]string{chat(`"top_logprobs":3`)}, resp(`"logprobs":false,"top_logprobs":3`)),
		),
		oaiRule(
			"xai.shared.search_parameters_removed",
			xaiPtr(xaiSchemas+"ChatRequest/properties/search_parameters"),
			"Deprecated: live search has been removed, and requests that set this field fail. Use the Agent Tools API instead: <https://docs.x.ai/developers/tools/overview>.\n(ModelRequest.search_parameters:) Deprecated: live search has been removed, and requests that set this field fail with `410 Gone`. Use the `web_search` and `x_search` tools instead: <https://docs.x.ai/developers/tools/overview>.",
			xaiBothEndpoints,
			oaiAbsentFields("search_parameters"),
			both([]string{chat(""), chat(`"search_parameters":null`)}, resp("")),
			both([]string{chat(`"search_parameters":{"mode":"auto"}`)}, resp(`"search_parameters":{"mode":"on"}`)),
		),
		oaiRule(
			"xai.shared.service_tier",
			xaiPtr(xaiSchemas+"ServiceTier"),
			"ServiceTier: type string, enum [\"default\", \"priority\", \"fast\"]\n(service_tier description:) Valid: `\"auto\"`, `\"priority\"`, `\"fast\"`.",
			xaiBothEndpoints,
			oaiEnum("service_tier", xaiServiceTiers...),
			both([]string{chat(`"service_tier":"priority"`), chat(`"service_tier":"auto"`)}, resp(`"service_tier":"default"`)),
			both([]string{chat(`"service_tier":"flex"`)}, resp(`"service_tier":"scale"`)),
		),
		oaiRule(
			"xai.shared.guidelines",
			xaiPtr(xaiSchemas+"Guideline"),
			"`type` must be `policy`. Each `category` may appear at most once. `nsfw`, `violence`, and `profanity` accept `decline`; `cyber` accepts `allow`.",
			xaiBothEndpoints,
			xaiGuidelines,
			both(
				[]string{chat(`"guidelines":[{"type":"policy","category":"nsfw","behavior":"decline"},{"type":"policy","category":"cyber","behavior":"allow"}]`), chat(`"stop":["END"]`)},
				resp(`"guidelines":[{"type":"policy","category":"violence","behavior":"decline"},{"type":"policy","category":"profanity","behavior":"decline"}]`),
			),
			both(
				[]string{
					chat(`"guidelines":[{"type":"rule","category":"profanity","behavior":"decline"}]`),
					chat(`"guidelines":[{"type":"policy","category":"cyber","behavior":"decline"}]`),
					chat(`"guidelines":[{"type":"policy","category":"nsfw","behavior":"allow"}]`),
					chat(`"guidelines":[{"type":"policy","category":"self_harm","behavior":"offer_support"}]`),
					chat(`"guidelines":[{"type":"policy","category":"profanity","behavior":"offer_support"}]`),
					chat(`"guidelines":[{"type":"policy","category":"profanity","behavior":"decline"},{"type":"policy","category":"profanity","behavior":"decline"}]`),
					chat(`"guidelines":[{"type":"policy","category":"profanity","behavior":"decline"}],"stop":["END"]`),
					chat(`"guidelines":[{"type":"policy","category":"spelling","behavior":"decline"}]`),
				},
				resp(`"guidelines":[{"type":"policy","category":"violence"}]`),
			),
		),
		oaiRule(
			"xai.shared.reasoning_models_sampling",
			xaiReasoningGuide,
			"`grok-4.7`, `grok-4.6`, and `grok-4.5` support the `reasoning_effort` parameter [...]\n`presencePenalty`, `frequencyPenalty`, and `stop` cannot be used with reasoning models. Requests that include them return an error.",
			xaiBothEndpoints,
			xaiReasoningModelSampling,
			both(
				[]string{oaiChatBody("grok-4.7", `"temperature":0.7`), chat(`"presence_penalty":0.5,"stop":["END"]`)},
				oaiResponsesBody("grok-4.6", ""),
			),
			both(
				[]string{oaiChatBody("grok-4.7", `"presence_penalty":0.5`), oaiChatBody("grok-4.6", `"frequency_penalty":0.5`), oaiChatBody("grok-4.5", `"stop":["END"]`)},
				oaiResponsesBody("grok-4.7", `"stop":["END"]`),
			),
		),
		oaiRule(
			"xai.shared.reasoning_models_effort",
			xaiReasoningGuide,
			"If not specified, `reasoning_effort` defaults to `\"high\"`. Reasoning cannot be disabled.\n| `grok-4.7` | `reasoning.effort`: `\"low\"` / `\"medium\"` / `\"high\"` (default) / `\"xhigh\"` | Controls reasoning depth (cannot be disabled) |\n`\"xhigh\"` is available on `grok-4.6` and later. On models that do not support it, such as `grok-4.5`, requests with `\"xhigh\"` are treated as `\"high\"`.",
			xaiBothEndpoints,
			xaiReasoningEffortValues("reasoning_effort", "reasoning.effort"),
			both(
				[]string{oaiChatBody("grok-4.7", `"reasoning_effort":"xhigh"`), oaiChatBody("grok-4.5", `"reasoning_effort":"xhigh"`), chat(`"reasoning_effort":"none"`)},
				oaiResponsesBody("grok-4.6", `"reasoning":{"effort":"low"}`),
			),
			both(
				[]string{oaiChatBody("grok-4.7", `"reasoning_effort":"none"`), oaiChatBody("grok-4.5", `"reasoning_effort":"minimal"`)},
				oaiResponsesBody("grok-4.7", `"reasoning":{"effort":"none"}`), oaiResponsesBody("grok-4.6", `"reasoning_effort":"max"`),
			),
		),
	}
}

func xaiChatRules() []Rule {
	chat := func(extra string) string { return oaiChatBody("grok-3", extra) }
	msgs := func(messages string) string { return oaiChatMessages("grok-3", messages) }
	return []Rule{
		oaiRule(
			"xai.chat.message_roles",
			xaiPtr(xaiSchemas+"Message"),
			"Message: oneOf of six objects with role enum [\"system\"], [\"developer\"], [\"user\"], [\"assistant\"], [\"tool\"], [\"function\"]",
			xaiChatEndpoints,
			oaiChatRoles("system", "developer", "user", "assistant", "tool", "function"),
			oaiBodies(msgs(`{"role":"system","content":"Answer briefly."},`+oaiExUser), msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg)),
			oaiBodies(msgs(`{"role":"model","content":"A teapot holds tea."}`), msgs(`{"content":"Describe a porcelain teapot."}`)),
		),
		oaiRule(
			"xai.chat.message_content_required",
			xaiPtr(xaiSchemas+"Message/oneOf/4"),
			"system, developer, user, tool and function messages: required [\"content\", \"role\"]; assistant message: required [\"role\"]\nContent: oneOf [{type: string}, {type: array, items ContentPart}]",
			xaiChatEndpoints,
			oaiAll(oaiChatContentRequired("system", "developer", "user", "tool", "function"), oaiChatMessageFields("tool", "content"), oaiChatMessageFields("function", "content")),
			oaiBodies(msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg), msgs(oaiExUser+`,{"role":"assistant","content":null},`+oaiExUser)),
			oaiBodies(
				msgs(`{"role":"user"}`),
				msgs(`{"role":"system","content":null},`+oaiExUser),
				msgs(oaiExUser+`,`+oaiExCall+`,{"role":"tool","tool_call_id":"call_lamp_1"}`),
			),
		),
		oaiRule(
			"xai.chat.content_part_types",
			xaiPtr(xaiSchemas+"ContentPart/properties/type/description"),
			"The type of the content part. Can be `text`, `image_url`, `text_file` or `file`. `input_text` and `input_image` are accepted so a tool result can use the same content items as `/v1/responses` `function_call_output`.\nContentPart: required [\"type\"]",
			xaiChatEndpoints,
			oaiChatPartsByRole(oaiTable(
				"system: text image_url text_file file input_text input_image",
				"developer: text image_url text_file file input_text input_image",
				"user: text image_url text_file file input_text input_image",
				"assistant: text image_url text_file file input_text input_image",
				"tool: text image_url text_file file input_text input_image",
				"function: text image_url text_file file input_text input_image",
			)),
			oaiBodies(
				msgs(`{"role":"user","content":[{"type":"text","text":"What is on this shelf?"},{"type":"image_url","image_url":{"url":"https://example.com/shelf.png"}}]}`),
				msgs(oaiExUser+`,`+oaiExCall+`,{"role":"tool","tool_call_id":"call_lamp_1","content":[{"type":"input_text","text":"clear sky"}]}`),
			),
			oaiBodies(
				msgs(`{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"UklGRg==","format":"wav"}}]}`),
				msgs(`{"role":"user","content":[{"text":"Describe a porcelain teapot."}]}`),
				msgs(oaiExUser+`,{"role":"assistant","content":[{"type":"refusal","refusal":"I cannot describe that."}]},`+oaiExUser),
			),
		),
		oaiRule(
			"xai.chat.image_url_source",
			xaiPtr(xaiSchemas+"ImageUrl"),
			"(file_id:) File ID from the xAI Files API. Mutually exclusive with `url`.\n(url:) Public URL or base64-encoded data URL of the image (JPEG, PNG, or WebP). Also accepts `image_url` for compatibility. Required when `file_id` is not set.",
			xaiChatEndpoints,
			xaiChatImageURLSource,
			oaiBodies(
				msgs(`{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/shelf.png","detail":"high"}}]}`),
				msgs(`{"role":"user","content":[{"type":"image_url","image_url":{"file_id":"file_shelf_1"}}]}`),
			),
			oaiBodies(
				msgs(`{"role":"user","content":[{"type":"image_url","image_url":{"detail":"high"}}]}`),
				msgs(`{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://example.com/shelf.png","file_id":"file_shelf_1"}}]}`),
			),
		),
		oaiRule(
			"xai.chat.tool_call_fields",
			xaiPtr(xaiSchemas+"ToolCall"),
			"ToolCall: required [\"id\", \"function\"]; Function: required [\"name\", \"arguments\"]",
			xaiChatEndpoints,
			xaiChatToolCallFields,
			oaiBodies(
				msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","function":{"name":"lookup_weather","arguments":"{}"}}]},`+oaiExToolMsg),
			),
			oaiBodies(
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"type":"function","function":{"name":"lookup_weather","arguments":"{}"}}]}`),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"name":"lookup_weather"}}]},`+oaiExToolMsg),
				msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function"}]},`+oaiExToolMsg),
			),
		),
		oaiRule(
			"xai.chat.tool_call_arguments_string",
			xaiPtr(xaiSchemas+"Function/properties/arguments"),
			"arguments: type string",
			xaiChatEndpoints,
			oaiChatArgumentsString,
			oaiBodies(msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg)),
			oaiBodies(msgs(oaiExUser+`,{"role":"assistant","content":null,"tool_calls":[{"id":"call_lamp_1","type":"function","function":{"name":"lookup_weather","arguments":{"city":"Kyoto"}}}]},`+oaiExToolMsg)),
		),
		oaiRule(
			"xai.chat.tool_message_answers_call",
			xaiPtr(xaiSchemas+"Message/oneOf/4/properties/tool_call_id/description"),
			"The ID of the tool call received from assistant message response.\n(ToolCall.id:) A unique ID of the tool call generated by xAI. After performing tool call's function, user provides this ID with tool call's result in the subsequent request to xAI. xAI can then match the tool call result sent with tool call request.",
			xaiChatEndpoints,
			oaiChatToolMessagesAnswerCalls,
			oaiBodies(msgs(oaiExUser+`,`+oaiExCall+`,`+oaiExToolMsg), msgs(oaiExUser)),
			oaiBodies(
				msgs(oaiExUser+`,`+oaiExToolMsg),
				msgs(oaiExUser+`,`+oaiExCall+`,{"role":"tool","tool_call_id":"call_book_9","content":"shelved"}`),
			),
		),
		oaiRule(
			"xai.chat.tools_limit",
			xaiPtr(xaiSchemas+"ChatRequest/properties/tools"),
			"tools: type [array, null], maxItems 1000 — A list of tools the model may call in JSON-schema. Currently, only functions are supported as a tool. [...] A max of 1000 functions are supported.",
			xaiChatEndpoints,
			oaiArrayLen("tools", 0, 1000),
			oaiBodies(chat(`"tools":[`+oaiExTool+`]`), chat(`"tools":null`)),
			oaiBodies(oaiRepeat(`{"model":"grok-3","messages":[`+oaiExUser+`],"tools":[`, oaiExTool, `]}`, 1001)),
		),
		oaiRule(
			"xai.chat.tool_fields",
			xaiPtr(xaiSchemas+"Tool"),
			"Tool oneOf/0: required [\"function\", \"type\"], type enum [\"function\"]; FunctionDefinition: required [\"name\", \"parameters\"]\nTool oneOf/1 (type live_search): Deprecated: live search has been removed, and requests that include this tool fail.",
			xaiChatEndpoints,
			xaiChatToolFields,
			oaiBodies(chat(`"tools":[`+oaiExTool+`]`)),
			oaiBodies(
				chat(`"tools":[{"type":"live_search","sources":[{"type":"web"}]}]`),
				chat(`"tools":[{"type":"function","function":{"name":"list_lamps"}}]`),
				chat(`"tools":[{"type":"function","function":{"parameters":{"type":"object","properties":{}}}}]`),
				chat(`"tools":[{"type":"custom","custom":{"name":"shelve_book"}}]`),
				chat(`"tools":[{"type":"function"}]`),
			),
		),
		oaiRule(
			"xai.chat.function_parameters_root",
			xaiFunctionCallingGuide,
			"The root of a `parameters` schema must be an object (`\"type\": \"object\"`); nest any other types inside `properties`. A root `anyOf` or `oneOf` also works when every branch is itself an object, letting you define a tool that accepts one of several object variants:",
			xaiChatEndpoints,
			xaiParametersRoot("function.parameters"),
			oaiBodies(
				chat(`"tools":[`+oaiExTool+`]`),
				chat(`"tools":[{"type":"function","function":{"name":"reach_reader","parameters":{"anyOf":[{"type":"object","properties":{"address":{"type":"string"}}},{"type":"object","properties":{"phone":{"type":"string"}}}]}}}]`),
			),
			oaiBodies(
				chat(`"tools":[{"type":"function","function":{"name":"list_lamps","parameters":{}}}]`),
				chat(`"tools":[{"type":"function","function":{"name":"list_lamps","parameters":{"type":"array","items":{"type":"string"}}}}]`),
				chat(`"tools":[{"type":"function","function":{"name":"list_lamps","parameters":{"properties":{"room":{"type":"string"}}}}}]`),
				chat(`"tools":[{"type":"function","function":{"name":"reach_reader","parameters":{"anyOf":[{"type":"object"},{"type":"string"}]}}}]`),
			),
		),
		oaiRule(
			"xai.chat.function_names_unique",
			xaiFunctionCallingGuide,
			"| `name` | Yes | Unique identifier (max 350 tools per request) |",
			xaiChatEndpoints,
			xaiFunctionNamesUnique("function.name"),
			oaiBodies(chat(`"tools":[`+oaiExTool+`,{"type":"function","function":{"name":"catalog_books","parameters":{"type":"object","properties":{}}}}]`)),
			oaiBodies(chat(`"tools":[`+oaiExTool+`,`+oaiExTool+`]`)),
		),
		oaiRule(
			"xai.chat.tool_choice",
			xaiPtr(xaiSchemas+"ToolChoice"),
			"ToolChoice: oneOf [{type: string — `\"none\"` makes model ignore tools, `\"auto\"` let the model automatically decide whether to call a tool, `\"required\"` forces model to pick a tool to call.}, {type: object, required [\"type\"]; type: Type is always `\"function\"`.; function: FunctionChoice required [\"name\"]}]",
			xaiChatEndpoints,
			xaiChatToolChoice,
			oaiBodies(
				chat(`"tools":[`+oaiExTool+`],"tool_choice":"required"`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"type":"function","function":{"name":"lookup_weather"}}`),
			),
			oaiBodies(
				chat(`"tools":[`+oaiExTool+`],"tool_choice":"any"`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"type":"allowed_tools","allowed_tools":{"mode":"auto","tools":[]}}`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"type":"function","function":{}}`),
				chat(`"tools":[`+oaiExTool+`],"tool_choice":{"function":{"name":"lookup_weather"}}`),
			),
		),
		oaiRule(
			"xai.chat.response_format",
			xaiPtr(xaiSchemas+"ResponseFormat"),
			"ResponseFormat: oneOf [{required [\"type\"], type enum [\"text\"]}, {required [\"type\"], type enum [\"json_object\"]}, {required [\"json_schema\", \"type\"], type enum [\"json_schema\"]}]",
			xaiChatEndpoints,
			oaiChatResponseFormat(false),
			oaiBodies(
				chat(`"response_format":{"type":"json_object"}`),
				chat(`"response_format":{"type":"json_schema","json_schema":{"schema":{"type":"object"}}}`),
			),
			oaiBodies(chat(`"response_format":{"type":"json_schema"}`), chat(`"response_format":{"type":"xml"}`)),
		),
		oaiRule(
			"xai.chat.penalties",
			xaiPtr(xaiSchemas+"ChatRequest/properties/frequency_penalty"),
			"frequency_penalty: type [number, null], maximum 2, minimum -2\npresence_penalty: type [number, null], maximum 2, minimum -2",
			xaiChatEndpoints,
			oaiAll(oaiNumberBetween("frequency_penalty", -2, 2), oaiNumberBetween("presence_penalty", -2, 2)),
			oaiBodies(chat(`"frequency_penalty":0.5,"presence_penalty":-2`)),
			oaiBodies(chat(`"frequency_penalty":2.5`), chat(`"presence_penalty":-2.5`)),
		),
		oaiRule(
			"xai.chat.n_minimum",
			xaiPtr(xaiSchemas+"ChatRequest/properties/n"),
			"n: type [integer, null], format int32, minimum 1",
			xaiChatEndpoints,
			oaiIntegerBetween("n", 1, xaiMaxInt32),
			oaiBodies(chat(`"n":1`), chat(`"n":200`)),
			oaiBodies(chat(`"n":0`), chat(`"n":1.5`)),
		),
		oaiRule(
			"xai.chat.int32_fields",
			xaiPtr(xaiSchemas+"ChatRequest/properties/seed"),
			"seed: type [integer, null], format int32\nmax_tokens: type [integer, null], format int32\nmax_completion_tokens: type [integer, null], format int32",
			xaiChatEndpoints,
			oaiInt32s("seed", "max_tokens", "max_completion_tokens"),
			oaiBodies(chat(`"seed":42,"max_completion_tokens":256`), chat(`"seed":-2147483648`)),
			oaiBodies(chat(`"seed":4294967296`), chat(`"seed":4.2`), chat(`"max_completion_tokens":2147483648`), chat(`"max_tokens":"many"`)),
		),
		oaiRule(
			"xai.chat.stop_sequences",
			xaiPtr(xaiSchemas+"ChatRequest/properties/stop"),
			"stop: type [array, null], items {type: string} — (Not supported by reasoning models) Up to 4 sequences where the API will stop generating further tokens.",
			xaiChatEndpoints,
			oaiStopSequences(false, 0),
			oaiBodies(chat(`"stop":["END","STOP","HALT","DONE"]`), chat(`"stop":null`)),
			oaiBodies(chat(`"stop":"END"`), chat(`"stop":["END","STOP","HALT","DONE","FIN"]`), chat(`"stop":[1]`)),
		),
		oaiRule(
			"xai.chat.logit_bias",
			xaiPtr(xaiSchemas+"ChatRequest/properties/logit_bias"),
			"logit_bias: type [object, null], additionalProperties {type: number, format: float}, propertyNames {type: integer, format: int32}",
			xaiChatEndpoints,
			oaiLogitBias(false),
			oaiBodies(chat(`"logit_bias":{"50256":-100,"1820":0.5}`)),
			oaiBodies(chat(`"logit_bias":{"teapot":5}`), chat(`"logit_bias":{"50256":"never"}`)),
		),
		oaiRule(
			"xai.chat.stream_options",
			xaiPtr(xaiSchemas+"StreamOptions"),
			"StreamOptions: required [\"include_usage\"]; include_usage: type boolean\n(stream_options description:) Options for streaming response. Only set this when you set `stream: true`.",
			xaiChatEndpoints,
			oaiAll(xaiStreamOptionsUsage, oaiStreamOptionsNeedStream),
			oaiBodies(chat(`"stream":true,"stream_options":{"include_usage":true}`), chat(`"stream":true`)),
			oaiBodies(
				chat(`"stream":true,"stream_options":{}`),
				chat(`"stream":true,"stream_options":{"include_obfuscation":false}`),
				chat(`"stream_options":{"include_usage":true}`),
			),
		),
		oaiRule(
			"xai.chat.web_search_options_removed",
			xaiPtr(xaiSchemas+"ChatRequest/properties/web_search_options"),
			"Deprecated: live search has been removed, and requests that set this field fail. Use the Agent Tools API instead: <https://docs.x.ai/developers/tools/overview>.",
			xaiChatEndpoints,
			oaiAbsentFields("web_search_options"),
			oaiBodies(chat(""), chat(`"web_search_options":null`)),
			oaiBodies(chat(`"web_search_options":{"search_context_size":"low"}`), chat(`"web_search_options":{}`)),
		),
		oaiRule(
			"xai.chat.boolean_fields",
			xaiPtr(xaiSchemas+"ChatRequest/properties/parallel_tool_calls"),
			"parallel_tool_calls: type [boolean, null]\nstream: type [boolean, null]\nlogprobs: type [boolean, null]\ndeferred: type [boolean, null]",
			xaiChatEndpoints,
			oaiBooleans("parallel_tool_calls", "stream", "logprobs", "deferred"),
			oaiBodies(chat(`"tools":[`+oaiExTool+`],"parallel_tool_calls":false,"stream":true`)),
			oaiBodies(chat(`"stream":"true"`), chat(`"tools":[`+oaiExTool+`],"parallel_tool_calls":0`)),
		),
		oaiRule(
			"xai.chat.parallel_tool_calls_need_tools",
			xaiPtr(xaiSchemas+"ChatRequest/properties/parallel_tool_calls"),
			"parallel_tool_calls is only allowed when non-empty tools are specified on Chat Completions.",
			xaiChatEndpoints,
			oaiParallelToolCallsNeedTools,
			oaiBodies(chat(`"tools":[`+oaiExTool+`],"parallel_tool_calls":false`), chat(`"tools":[`+oaiExTool+`],"parallel_tool_calls":true`), chat(""), chat(`"parallel_tool_calls":null`)),
			oaiBodies(chat(`"parallel_tool_calls":true`), chat(`"parallel_tool_calls":false`), chat(`"tools":[],"parallel_tool_calls":false`)),
		),
	}
}

func xaiResponsesRules() []Rule {
	resp := func(extra string) string { return oaiResponsesBody("grok-4", extra) }
	in := func(items string) string { return oaiResponsesInput("grok-4", items) }
	return []Rule{
		oaiRule(
			"xai.responses.required_fields",
			xaiPtr(xaiSchemas+"ModelRequest/required"),
			"ModelRequest: required [\"input\"]",
			xaiResponsesEndpoints,
			oaiTopLevelRequired("input"),
			oaiBodies(resp("")),
			oaiBodies(`{"model":"grok-4"}`, `{"model":"grok-4","instructions":"Answer briefly."}`),
		),
		oaiRule(
			"xai.responses.input_item_types",
			xaiPtr(xaiSchemas+"ModelInputPart"),
			"ModelInput: oneOf [{type: string}, {type: array, items ModelInputPart}]\nModelInputPart: oneOf [message {required [\"content\", \"role\"]}, ModelOutput, FunctionToolCallOutput, ShellCallOutput, CompactionOutputItem]\nModelOutput: oneOf [OutputMessage, FunctionToolCall, Reasoning, WebSearchCall, FileSearchCall, CodeInterpreterCall, McpCall, CustomToolCall, ShellCall, ImageGenerationCall, ToolSearchCall, ToolSearchOutput]\n(FunctionToolCall.type:) The type of the function tool call, which can be `\"function_call\"` for client-side tool calls, and `\"web_search_call\"` or `\"x_search_call\"` or `\"code_interpreter_call\"` or `\"mcp_call\"` for server-side tool calls.",
			xaiResponsesEndpoints,
			oaiResponsesItemTypes(xaiResponsesItemTypeNames),
			oaiBodies(resp(""), in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput)),
			oaiBodies(
				in(`{"type":"item_reference","id":"rs_lamp_1"},`+oaiExUser),
				in(`{"id":"msg_lamp_1"},`+oaiExUser),
				in(oaiExUser+`,{"type":"custom_tool_call_output","call_id":"call_book_1","output":"shelved"}`),
				in(oaiExUser+`,{"type":"compaction_trigger"}`),
				`{"model":"grok-4","input":{"role":"user","content":"Describe a porcelain teapot."}}`,
			),
		),
		oaiRule(
			"xai.responses.input_item_fields",
			xaiPtr(xaiSchemas+"FunctionToolCallOutput/required"),
			"message: required [\"content\", \"role\"]\nFunctionToolCall: required [\"arguments\", \"call_id\", \"name\", \"type\"]\nFunctionToolCallOutput: required [\"call_id\", \"output\", \"type\"]\nReasoning: required [\"summary\", \"type\"]\nCustomToolCall: required [\"call_id\", \"name\", \"type\", \"id\"]\nShellCall: required [\"action\", \"call_id\", \"type\"]\nShellCallOutput: required [\"call_id\", \"output\", \"type\"]\nFileSearchCall: required [\"type\", \"queries\", \"results\"]\nCompactionOutputItem: required [\"type\", \"encrypted_content\"]\nToolSearchCall: required [\"id\", \"type\"]\nToolSearchOutput: required [\"id\", \"type\"]",
			xaiResponsesEndpoints,
			oaiResponsesItemFields(oaiTable(
				"message: role content",
				"function_call: call_id name arguments",
				"function_call_output: call_id output",
				"reasoning: summary",
				"custom_tool_call: call_id name id",
				"shell_call: action call_id",
				"shell_call_output: call_id output",
				"file_search_call: queries results",
				"compaction: encrypted_content",
				"tool_search_call: id",
				"tool_search_output: id",
			)),
			oaiBodies(in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":[]},`+oaiExFnCall+`,`+oaiExFnOutput)),
			oaiBodies(
				in(`{"role":"user"}`),
				in(oaiExUser+`,{"type":"function_call","call_id":"call_lamp_1","name":"lookup_weather"}`),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","output":"clear sky"}`),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1"}`),
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","encrypted_content":"ZW5jLWxhbXA="}`),
			),
		),
		oaiRule(
			"xai.responses.message_roles",
			xaiPtr(xaiSchemas+"ModelInputPart/oneOf/0/properties/role/description"),
			"The role of the message. Possible values are `user`, `assistant`, `system` and `developer`.\n(OutputMessage.role:) The role of the output message, which can be `assistant` or `tool`.",
			xaiResponsesEndpoints,
			oaiResponsesMessageRoles("user", "assistant", "system", "developer", "tool"),
			oaiBodies(in(`{"role":"system","content":"Answer briefly."},`+oaiExUser+`,{"role":"assistant","content":"A teapot holds tea."},`+oaiExUser)),
			oaiBodies(in(`{"role":"model","content":"A teapot holds tea."}`), in(`{"type":"message","role":"function","content":"clear sky"}`)),
		),
		oaiRule(
			"xai.responses.message_content_parts",
			xaiPtr(xaiSchemas+"ModelInputContentItem"),
			"ModelInputContent: oneOf [{type: string}, {type: array, items ModelInputContentItem}]\nModelInputContentItem: oneOf [{required [\"text\", \"type\"], type enum [\"input_text\"]}, {required [\"text\", \"type\"], type enum [\"output_text\"]}, {required [\"image_url\", \"type\"], type enum [\"input_image\"]}, {required [\"type\"], type enum [\"input_file\"]}]\nOutputMessageContent: oneOf [{required [\"text\", \"type\"], type enum [\"output_text\"]}, {required [\"refusal\", \"type\"], type enum [\"refusal\"]}]",
			xaiResponsesEndpoints,
			oaiResponsesMessageContent(
				[]string{"input_text", "output_text", "input_image", "input_file"},
				[]string{"input_text", "output_text", "input_image", "input_file", "refusal"},
				oaiTable("input_text: text", "output_text: text", "input_image: image_url", "refusal: refusal"),
			),
			oaiBodies(
				in(`{"role":"user","content":[{"type":"input_text","text":"What is on this shelf?"},{"type":"input_image","image_url":"https://example.com/shelf.png"},{"type":"input_file","file_id":"file_book_1"}]}`),
				in(oaiExUser+`,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"A teapot holds tea."}]}`),
			),
			oaiBodies(
				in(`{"role":"user","content":[{"type":"input_image","file_id":"file_shelf_1"}]}`),
				in(`{"role":"user","content":[{"type":"text","text":"Describe a porcelain teapot."}]}`),
				in(`{"role":"user","content":[{"type":"input_text"}]}`),
				in(`{"role":"user","content":[{"type":"refusal","refusal":"No."}]}`),
				in(`{"role":"user","content":[{"type":"input_audio","input_audio":{"data":"UklGRg==","format":"wav"}}]}`),
			),
		),
		oaiRule(
			"xai.responses.input_file_source",
			xaiPtr(xaiSchemas+"ModelInputContentItem/oneOf/3"),
			"Exactly one of `file_id`, `file_data`, or `file_url` should be set.\n(filename:) Filename for inline uploads. Required when `file_data` is set.",
			xaiResponsesEndpoints,
			xaiResponsesInputFileSource,
			oaiBodies(
				in(`{"role":"user","content":[{"type":"input_file","file_id":"file_book_1"}]}`),
				in(`{"role":"user","content":[{"type":"input_file","file_data":"JVBERi0x","filename":"euclid.pdf"}]}`),
				in(`{"role":"user","content":[{"type":"input_file","file_url":"https://example.com/euclid.pdf"}]}`),
			),
			oaiBodies(
				in(`{"role":"user","content":[{"type":"input_file"}]}`),
				in(`{"role":"user","content":[{"type":"input_file","file_data":"JVBERi0x"}]}`),
				in(`{"role":"user","content":[{"type":"input_file","file_id":"file_book_1","file_url":"https://example.com/euclid.pdf"}]}`),
			),
		),
		oaiRule(
			"xai.responses.function_call_arguments_string",
			xaiPtr(xaiSchemas+"FunctionToolCall/properties/arguments"),
			"arguments: type string — The arguments to pass to the function, as a JSON string.",
			xaiResponsesEndpoints,
			oaiResponsesArgumentsString,
			oaiBodies(in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput)),
			oaiBodies(in(oaiExUser+`,{"type":"function_call","call_id":"call_lamp_1","name":"lookup_weather","arguments":{"city":"Kyoto"}},`+oaiExFnOutput)),
		),
		oaiRule(
			"xai.responses.function_call_output",
			xaiPtr(xaiSchemas+"FunctionToolCallOutput/properties/output"),
			"The output of the function tool call. Can be a plain string or a list of content items (`input_text`, `input_image`, `input_file`).",
			xaiResponsesEndpoints,
			oaiResponsesFunctionOutput(0, "input_text", "input_image", "input_file"),
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","output":[{"type":"input_text","text":"clear sky"}]}`),
			),
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","output":{"sky":"clear"}}`),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_lamp_1","output":[{"type":"output_text","text":"clear sky"}]}`),
			),
		),
		oaiRule(
			"xai.responses.outputs_match_calls",
			xaiPtr(xaiSchemas+"FunctionToolCallOutput/properties/call_id/description"),
			"The unique ID of the function tool call generated by the model.",
			xaiResponsesEndpoints,
			oaiResponsesOutputsMatchCalls,
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnCall+`,`+oaiExFnOutput),
				`{"model":"grok-4","previous_response_id":"resp_lamp_1","input":[`+oaiExFnOutput+`]}`,
			),
			oaiBodies(
				in(oaiExUser+`,`+oaiExFnOutput),
				in(oaiExUser+`,`+oaiExFnCall+`,{"type":"function_call_output","call_id":"call_book_9","output":"shelved"}`),
			),
		),
		oaiRule(
			"xai.responses.reasoning_item_parts",
			xaiPtr(xaiSchemas+"Reasoning"),
			"summary: type array, items SummaryText (required [\"text\", \"type\"]; type: The type of the object, which is always `summary_text`.)\ncontent: type array, items ReasoningText (required [\"text\", \"type\"]; type: The type of the object, which is always `reasoning_text`.)",
			xaiResponsesEndpoints,
			oaiResponsesReasoningParts,
			oaiBodies(in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":[{"type":"summary_text","text":"Compare the two lamps."}],"encrypted_content":"ZW5jLWxhbXA="}`)),
			oaiBodies(
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":[{"type":"text","text":"Compare the two lamps."}]}`),
				in(oaiExUser+`,{"type":"reasoning","id":"rs_lamp_1","summary":"Compare the two lamps."}`),
			),
		),
		oaiRule(
			"xai.responses.instructions_with_previous_response_id",
			xaiPtr(xaiSchemas+"ModelRequest/properties/instructions/description"),
			"An alternate way to specify the system prompt. Note that this cannot be used alongside `previous_response_id`, where the system prompt of the previous message will be used.",
			xaiResponsesEndpoints,
			xaiResponsesInstructionsState,
			oaiBodies(resp(`"instructions":"Answer briefly."`), resp(`"previous_response_id":"resp_lamp_1"`)),
			oaiBodies(resp(`"instructions":"Answer briefly.","previous_response_id":"resp_lamp_1"`)),
		),
		oaiRule(
			"xai.responses.sampling_ranges",
			xaiPtr(xaiSchemas+"ModelRequest/properties/top_k"),
			"top_k: type [integer, null], format int32, minimum 1\nmin_p: type [number, null], maximum 1, minimum 0",
			xaiResponsesEndpoints,
			oaiAll(oaiIntegerBetween("top_k", 1, xaiMaxInt32), oaiNumberBetween("min_p", 0, 1)),
			oaiBodies(resp(`"top_k":40,"min_p":0.05`)),
			oaiBodies(resp(`"top_k":0`), resp(`"top_k":1.5`), resp(`"min_p":1.5`)),
		),
		oaiRule(
			"xai.responses.int32_fields",
			xaiPtr(xaiSchemas+"ModelRequest/properties/max_output_tokens"),
			"max_output_tokens: type [integer, null], format int32\nmax_turns: type [integer, null], format int32",
			xaiResponsesEndpoints,
			oaiInt32s("max_output_tokens", "max_turns"),
			oaiBodies(resp(`"max_output_tokens":256,"max_turns":4`), resp(`"max_output_tokens":1`)),
			oaiBodies(resp(`"max_output_tokens":2147483648`), resp(`"max_output_tokens":25.5`), resp(`"max_turns":"four"`)),
		),
		oaiRule(
			"xai.responses.text_format",
			xaiPtr(xaiSchemas+"ModelResponseFormat"),
			"ModelResponseFormat: oneOf [{required [\"type\"], type enum [\"text\"]}, {required [\"type\"], type enum [\"json_object\"]}, {required [\"schema\", \"type\"], type enum [\"json_schema\"]}]",
			xaiResponsesEndpoints,
			oaiResponsesTextFormat("schema"),
			oaiBodies(resp(`"text":{"format":{"type":"json_object"}}`), resp(`"text":{"format":{"type":"json_schema","schema":{"type":"object"}}}`)),
			oaiBodies(resp(`"text":{"format":{"type":"json_schema","name":"reading_card"}}`), resp(`"text":{"format":{"type":"markdown"}}`)),
		),
		oaiRule(
			"xai.responses.boolean_fields",
			xaiPtr(xaiSchemas+"ModelRequest/properties/store"),
			"store: type [boolean, null]\nparallel_tool_calls: type [boolean, null]\nstream: type [boolean, null]\nlogprobs: type [boolean, null]\nbackground: type [boolean, null]",
			xaiResponsesEndpoints,
			oaiBooleans("store", "parallel_tool_calls", "stream", "logprobs", "background"),
			oaiBodies(resp(`"store":false,"stream":true`)),
			oaiBodies(resp(`"store":"false"`), resp(`"parallel_tool_calls":1`)),
		),
	}
}

func xaiResponsesToolRules() []Rule {
	resp := func(extra string) string { return oaiResponsesBody("grok-4", extra) }
	return []Rule{
		oaiRule(
			"xai.responses.tools_limit",
			xaiPtr(xaiSchemas+"ModelRequest/properties/tools"),
			"tools: type [array, null], maxItems 1000 — A max of 1000 tools are supported.",
			xaiResponsesEndpoints,
			oaiArrayLen("tools", 0, 1000),
			oaiBodies(resp(`"tools":[`+xaiExRespTool+`]`)),
			oaiBodies(oaiRepeat(`{"model":"grok-4","input":"Describe a porcelain teapot.","tools":[`, `{"type":"web_search"}`, `]}`, 1001)),
		),
		oaiRule(
			"xai.responses.tool_types",
			xaiPtr(xaiSchemas+"ModelTool"),
			"ModelTool: oneOf of nine tool objects with type enum [\"function\"], [\"web_search\"], [\"x_search\"], [\"image_generation\"], [\"file_search\"], [\"code_interpreter\"], [\"mcp\"], [\"shell\"], [\"tool_search\"]",
			xaiResponsesEndpoints,
			oaiResponsesToolTypes(xaiResponsesToolTypeNames),
			oaiBodies(resp(`"tools":[`+xaiExRespTool+`,{"type":"web_search"},{"type":"x_search"}]`)),
			oaiBodies(
				resp(`"tools":[{"type":"custom","name":"shelve_book"}]`),
				resp(`"tools":[{"type":"web_search_preview"}]`),
				resp(`"tools":[{"type":"namespace","name":"library","description":"Library desk tools.","tools":[]}]`),
				resp(`"tools":[{"name":"lookup_weather","parameters":{"type":"object"}}]`),
			),
		),
		oaiRule(
			"xai.responses.tool_fields",
			xaiPtr(xaiSchemas+"FunctionDefinition/required"),
			"function tool (FunctionDefinition): required [\"name\", \"parameters\"]\nfile_search tool: required [\"vector_store_ids\", \"type\"]\nmcp tool: required [\"server_label\", \"server_url\", \"type\"]\nshell tool: required [\"environment\", \"type\"]",
			xaiResponsesEndpoints,
			oaiResponsesToolFields(oaiTable(
				"function: name parameters",
				"file_search: vector_store_ids",
				"mcp: server_label server_url",
				"shell: environment",
			)),
			oaiBodies(resp(`"tools":[`+xaiExRespTool+`,{"type":"mcp","server_label":"library","server_url":"https://mcp.example.com"},{"type":"shell","environment":{"type":"local"}}]`)),
			oaiBodies(
				resp(`"tools":[{"type":"function","name":"list_lamps"}]`),
				resp(`"tools":[{"type":"function","parameters":{"type":"object","properties":{}}}]`),
				resp(`"tools":[{"type":"file_search"}]`),
				resp(`"tools":[{"type":"mcp","server_label":"library","connector_id":"connector_gmail"}]`),
				resp(`"tools":[{"type":"shell"}]`),
			),
		),
		oaiRule(
			"xai.responses.function_parameters_root",
			xaiFunctionCallingGuide,
			"The root of a `parameters` schema must be an object (`\"type\": \"object\"`); nest any other types inside `properties`. A root `anyOf` or `oneOf` also works when every branch is itself an object, letting you define a tool that accepts one of several object variants:",
			xaiResponsesEndpoints,
			xaiParametersRoot("parameters"),
			oaiBodies(
				resp(`"tools":[`+xaiExRespTool+`]`),
				resp(`"tools":[{"type":"function","name":"reach_reader","parameters":{"oneOf":[{"type":"object","properties":{"address":{"type":"string"}}},{"type":"object","properties":{"phone":{"type":"string"}}}]}}]`),
			),
			oaiBodies(
				resp(`"tools":[{"type":"function","name":"list_lamps","parameters":{}}]`),
				resp(`"tools":[{"type":"function","name":"list_lamps","parameters":{"type":"string"}}]`),
			),
		),
		oaiRule(
			"xai.responses.function_names_unique",
			xaiFunctionCallingGuide,
			"| `name` | Yes | Unique identifier (max 350 tools per request) |",
			xaiResponsesEndpoints,
			xaiFunctionNamesUnique("name"),
			oaiBodies(resp(`"tools":[`+xaiExRespTool+`,{"type":"function","name":"catalog_books","parameters":{"type":"object","properties":{}}}]`)),
			oaiBodies(resp(`"tools":[`+xaiExRespTool+`,`+xaiExRespTool+`]`)),
		),
		oaiRule(
			"xai.responses.compat_only_tool_fields",
			xaiPtr(xaiSchemas+"ModelTool/oneOf/1/allOf/1/properties/external_web_access/description"),
			"(web_search.external_web_access, web_search.search_context_size, web_search.user_location, file_search.filters, file_search.ranking_options, code_interpreter.container:) For OpenAI API compatibility ONLY. Request will be rejected if this field is set.",
			xaiResponsesEndpoints,
			xaiResponsesCompatOnlyToolFields,
			oaiBodies(
				resp(`"tools":[{"type":"web_search","allowed_domains":["example.com"]},{"type":"code_interpreter"},{"type":"file_search","vector_store_ids":["collection_books"]}]`),
			),
			oaiBodies(
				resp(`"tools":[{"type":"web_search","search_context_size":"low"}]`),
				resp(`"tools":[{"type":"web_search","user_location":{"type":"approximate","country":"JP"}}]`),
				resp(`"tools":[{"type":"web_search","external_web_access":true}]`),
				resp(`"tools":[{"type":"code_interpreter","container":{"type":"auto"}}]`),
				resp(`"tools":[{"type":"file_search","vector_store_ids":["collection_books"],"ranking_options":{"ranker":"auto"}}]`),
				resp(`"tools":[{"type":"file_search","vector_store_ids":["collection_books"],"filters":{"type":"eq","key":"shelf","value":"3"}}]`),
			),
		),
		oaiRule(
			"xai.responses.search_tool_limits",
			xaiPtr(xaiSchemas+"ModelTool/oneOf/1/allOf/1/properties/allowed_domains"),
			"web_search.allowed_domains: maxItems 5 — Note: This parameter cannot be set with `excluded_domains`.\nweb_search.excluded_domains: maxItems 5\nWebSearchFilters.allowed_domains / excluded_domains: maxItems 5 — This parameter cannot be set together with `allowed_domains`.\nx_search.allowed_x_handles: maxItems 20 — Note: This parameter cannot be set with `excluded_x_handles`.\nx_search.excluded_x_handles: maxItems 20\nfile_search.vector_store_ids: maxItems 10; file_search.max_num_results: minimum 1\n(tool_search.execution:) Where the search runs. Only `\"server\"` (or unset) is supported.",
			xaiResponsesEndpoints,
			xaiResponsesSearchToolLimits,
			oaiBodies(
				resp(`"tools":[{"type":"web_search","allowed_domains":["example.com","example.org"]},{"type":"x_search","excluded_x_handles":["teapot_news"]},{"type":"file_search","vector_store_ids":["collection_books"],"max_num_results":5},{"type":"tool_search","execution":"server"}]`),
			),
			oaiBodies(
				resp(`"tools":[{"type":"web_search","allowed_domains":["a.example","b.example","c.example","d.example","e.example","f.example"]}]`),
				resp(`"tools":[{"type":"web_search","allowed_domains":["a.example"],"excluded_domains":["b.example"]}]`),
				resp(`"tools":[{"type":"web_search","filters":{"allowed_domains":["a.example"],"excluded_domains":["b.example"]}}]`),
				resp(`"tools":[{"type":"x_search","allowed_x_handles":["teapot_news"],"excluded_x_handles":["lamp_daily"]}]`),
				resp(`"tools":[{"type":"file_search","vector_store_ids":["c1","c2","c3","c4","c5","c6","c7","c8","c9","c10","c11"]}]`),
				resp(`"tools":[{"type":"file_search","vector_store_ids":["collection_books"],"max_num_results":0}]`),
				resp(`"tools":[{"type":"tool_search","execution":"client"}]`),
			),
		),
		oaiRule(
			"xai.responses.tool_choice",
			xaiPtr(xaiSchemas+"ModelToolChoice"),
			"ModelToolChoice: oneOf [{type: string — `\"none\"` makes model ignore tools, `\"auto\"` let the model automatically decide whether to call a tool, `\"required\"` forces model to pick a tool to call.}, {type: object, required [\"type\", \"name\"]; type: Type is always `\"function\"`.}]",
			xaiResponsesEndpoints,
			xaiResponsesToolChoice,
			oaiBodies(
				resp(`"tools":[`+xaiExRespTool+`],"tool_choice":"auto"`),
				resp(`"tools":[`+xaiExRespTool+`],"tool_choice":{"type":"function","name":"lookup_weather"}`),
			),
			oaiBodies(
				resp(`"tools":[`+xaiExRespTool+`],"tool_choice":"any"`),
				resp(`"tools":[`+xaiExRespTool+`],"tool_choice":{"type":"function"}`),
				resp(`"tools":[`+xaiExRespTool+`],"tool_choice":{"type":"function","function":{"name":"lookup_weather"}}`),
				resp(`"tools":[{"type":"web_search"}],"tool_choice":{"type":"web_search"}`),
				resp(`"tools":[`+xaiExRespTool+`],"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[]}`),
			),
		),
	}
}
