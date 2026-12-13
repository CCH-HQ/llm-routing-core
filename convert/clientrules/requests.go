// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"fmt"
	"net/http"

	"github.com/tidwall/gjson"
)

func accepted(x Exchange) error {
	if x.Status >= 200 && x.Status < 300 {
		return nil
	}
	return fmt.Errorf("gateway answered HTTP %d: %s", x.Status, clip(string(x.Body)))
}

func jsonRequest(path string, header map[string]string, body string) *Request {
	h := http.Header{"Content-Type": []string{"application/json"}}
	for k, v := range header {
		h.Set(k, v)
	}
	if !gjson.Valid(body) {
		panic("clientrules: sample request body is not JSON: " + body)
	}
	return &Request{Method: http.MethodPost, Path: path, Header: h, Body: []byte(body)}
}

var (
	requestSurface  = []Surface{SurfaceRequest}
	requestAccepted = []Example{{Status: 200, Body: `{}`}}
	requestRejected = []Example{{Status: 400, Body: `{"error":{"message":"unknown field"}}`}}
)

func init() {
	Register(
		Rule{
			ID: "anthropic.request.claude_code_route_and_headers", Format: AnthropicMessages, Surfaces: requestSurface,
			Summary:  "接受 POST /v1/messages?beta=true,以及 claude-cli 的 User-Agent、x-app、X-Stainless-* 与未知的 anthropic-beta 值",
			Research: []string{"CLI-242", "CLI-263"}, Effect: EffectCrash,
			Sources: []Source{
				claudeCode("5780794", "beta.messages.create 把请求发到 /v1/messages?beta=true,并带 anthropic-beta 头"),
				claudeCode("3913095", "x-app、x-claude-code-agent-id 等是 Claude Code 自己加的请求头"),
				claudeCode("4128976", "User-Agent 是 claude-cli/<版本> (...)"),
				claudeCode("5545848", "SDK 加 X-Stainless-Lang、X-Stainless-Package-Version、X-Stainless-OS、X-Stainless-Arch、X-Stainless-Runtime 等头"),
			},
			Check: accepted, Accepted: requestAccepted, Rejected: requestRejected,
			Sample: jsonRequest("/v1/messages?beta=true", map[string]string{
				"User-Agent":                  "claude-cli/2.1.322 (external, cli)",
				"x-app":                       "cli",
				"anthropic-version":           "2023-06-01",
				"anthropic-beta":              "claude-code-20250219,teapot-preview-2026-01-01",
				"X-Stainless-Lang":            "js",
				"X-Stainless-Package-Version": "0.60.0",
				"X-Stainless-OS":              "Linux",
				"X-Stainless-Arch":            "x64",
				"X-Stainless-Runtime":         "node",
				"x-claude-code-agent-id":      "agent-lamp",
			}, `{"model":"kimi-k3","max_tokens":256,"messages":[{"role":"user","content":[{"type":"text","text":"describe the porcelain teapot"}]}]}`),
		},
		Rule{
			ID: "chat.request.developer_role_and_max_completion_tokens", Format: OpenAIChat, Surfaces: requestSurface,
			Summary:  "接受 developer 角色的消息与 max_completion_tokens",
			Research: []string{"CLI-442"}, Effect: EffectCrash,
			Sources: []Source{
				continueDev("core/llm/llms/OpenAI.ts:52", "对 o 系列与 gpt-5 的模型名把 system 消息改成 developer 角色,与 base URL 无关"),
				continueDev("core/llm/llms/OpenAI.ts:289", "同一批模型用 max_completion_tokens 代替 max_tokens"),
				cline("sdk/packages/llms/src/providers/vendors/openai-compatible.ts:165", "对推理模型把 max_tokens 改写成 max_completion_tokens"),
				kilocode("packages/opencode/src/provider/provider.ts:989", "把请求体里的 max_tokens 删除并改写成 max_completion_tokens"),
			},
			Check: accepted, Accepted: requestAccepted, Rejected: requestRejected,
			Sample: jsonRequest("/v1/chat/completions", nil,
				`{"model":"kimi-k3","max_completion_tokens":256,"messages":[{"role":"developer","content":"Answer about teapots only."},{"role":"user","content":"describe the porcelain teapot"}]}`),
		},
		Rule{
			ID: "chat.request.assistant_reasoning_members", Format: OpenAIChat, Surfaces: requestSurface,
			Summary:  "接受历史里 assistant 消息上的 reasoning_content 与 reasoning 成员",
			Research: []string{"CLI-425", "CLI-442"}, Effect: EffectCrash,
			Sources: []Source{
				qwen("packages/core/src/core/openaiContentGenerator/provider/default.ts:79", "回放时 assistant 消息在 reasoning_content 之外再加一个同值的 reasoning 成员"),
				kilocode("packages/opencode/src/provider/transform.ts:346", "所有历史 assistant 消息都带上 reasoning_content(即便为空串)"),
				pi(piChat+":584", "记住推理是从 reasoning_content、reasoning、reasoning_text 哪个字段读到的,回放时写回同一个字段"),
			},
			Check: accepted, Accepted: requestAccepted, Rejected: requestRejected,
			Sample: jsonRequest("/v1/chat/completions", nil,
				`{"model":"kimi-k3","messages":[{"role":"user","content":"describe the porcelain teapot"},{"role":"assistant","content":"It is white.","reasoning_content":"the lamp is warm","reasoning":"the lamp is warm"},{"role":"user","content":"and the lamp?"}]}`),
		},
		Rule{
			ID: "responses.request.codex_body_fields", Format: OpenAIResponses, Surfaces: requestSurface,
			Summary:  "接受 Codex 请求体里的 store、include、prompt_cache_key、client_metadata、text、parallel_tool_calls、字符串 tool_choice 与 null 的 reasoning",
			Research: []string{"CLI-244"}, Effect: EffectCrash,
			Sources: []Source{
				codex("codex-rs/codex-api/src/common.rs:325", "ResponsesApiRequest 总是写出 model、stream、input、tool_choice、parallel_tool_calls、reasoning(可为 null)、store、include,并按需写出 prompt_cache_key、text、client_metadata"),
			},
			Check: accepted, Accepted: requestAccepted, Rejected: requestRejected,
			Sample: jsonRequest("/v1/responses", map[string]string{"User-Agent": "codex_cli_rs/0.99.0 (Linux 6.12; x86_64) teapot"},
				`{"model":"kimi-k3","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"describe the porcelain teapot"}]}],`+
					`"tool_choice":"auto","parallel_tool_calls":true,"reasoning":null,"store":false,"include":[],"prompt_cache_key":"lamp-session","text":{"verbosity":"medium"},"client_metadata":{"shelf":"books"}}`),
		},
		Rule{
			ID: "anthropic.request.dual_auth_and_bearer", Format: AnthropicMessages, Surfaces: requestSurface,
			Summary:  "接受同时携带 Authorization: Bearer 与 x-api-key(或只带 Authorization: Bearer)的 Anthropic Messages 请求",
			Research: []string{"CLI-239", "CLI-321", "CLI-400"}, Effect: EffectCrash,
			Sources: []Source{
				crush("internal/agent/coordinator.go:1280", "api_key 带 Bearer 前缀或使用 MiniMax 等供应商时用 Authorization: Bearer 代替 X-Api-Key"),
				copilotCLI("changelog.md:35", "同时配置 bearer token 与 API key 时在 Anthropic 请求上同时发送 Authorization 与 x-api-key"),
				claudeCode("5984076", "配置 ANTHROPIC_AUTH_TOKEN 或 apiKeyHelper 时发送 Authorization: Bearer"),
			},
			Check: accepted, Accepted: requestAccepted, Rejected: requestRejected,
			Sample: jsonRequest("/v1/messages", map[string]string{
				"anthropic-version": "2023-06-01",
			}, `{"model":"kimi-k3","max_tokens":256,"messages":[{"role":"user","content":"describe the porcelain teapot"}]}`),
		},
		Rule{
			ID: "responses.request.stateless_idless_items", Format: OpenAIResponses, Surfaces: requestSurface,
			Summary:  "接受 store:false 下不带 item id 的历史 message、function_call 与 function_call_output 输入项",
			Research: []string{"CLI-154", "CLI-231", "CLI-316", "CLI-388", "CLI-434"}, Effect: EffectCrash,
			Sources: []Source{
				kilocode("packages/opencode/src/provider/transform.ts:600", "store 不为 true 时删除消息元数据里的 itemId,所有 Responses 输入项都不带 id"),
				fantasy("providers/openai/responses_language_model.go:509", "回放工具调用时只发带 call_id、name、arguments 的 function_call 与 function_call_output,不带 item id"),
			},
			Check: accepted, Accepted: requestAccepted, Rejected: requestRejected,
			Sample: jsonRequest("/v1/responses", nil,
				`{"model":"kimi-k3","store":false,"input":[`+
					`{"type":"message","role":"user","content":[{"type":"input_text","text":"brew the teapot"}]},`+
					`{"type":"function_call","call_id":"call_lamp","name":"brew_teapot","arguments":"{\"leaves\":\"oolong\"}"},`+
					`{"type":"function_call_output","call_id":"call_lamp","output":"{\"status\":\"warm\"}"},`+
					`{"type":"message","role":"user","content":[{"type":"input_text","text":"is it ready?"}]}],`+
					`"tools":[{"type":"function","name":"brew_teapot","description":"Brew tea","parameters":{"type":"object","properties":{"leaves":{"type":"string"}}}}]}`),
		},
		Rule{
			ID: "gemini.request.parameters_json_schema", Format: GeminiGenerateContent, Surfaces: requestSurface,
			Summary:  "接受 functionDeclarations 里用 parametersJsonSchema(不带 parameters)声明工具参数",
			Research: []string{"CLI-105"}, Effect: EffectCrash,
			Sources: []Source{
				geminiCLI("packages/core/src/agents/browser/mcpToolWrapper.ts:320", "MCP 工具直接把 inputSchema 放进 parametersJsonSchema,不写 parameters"),
				geminiCLI("packages/core/src/tools/definitions/model-family-sets/gemini-3.ts:96", "所有内置工具都用 parametersJsonSchema 声明 JSON Schema"),
			},
			Check: accepted, Accepted: requestAccepted, Rejected: requestRejected,
			Sample: jsonRequest("/v1beta/models/kimi-k3:generateContent", nil,
				`{"contents":[{"role":"user","parts":[{"text":"describe the porcelain teapot"}]}],`+
					`"tools":[{"functionDeclarations":[{"name":"brew_teapot","description":"Brew tea","parametersJsonSchema":{"type":"object","properties":{"leaves":{"type":"string"}}}}]}]}`),
		},
		Rule{
			ID: "interactions.request.opencode_stream_body", Format: GeminiInteractions, Surfaces: requestSurface,
			Summary:  "接受 POST /v1beta/interactions 带 store:false、user_input 步骤、function 工具与 generation_config 的请求",
			Research: []string{"CLI-244"}, Effect: EffectCrash,
			Sources: []Source{
				opencode(opencodeInteractions+":84", "Body 写出 model、input(user_input/model_output/thought/function_call/function_result)、stream、store、system_instruction、tools 与 generation_config"),
			},
			Check: accepted, Accepted: requestAccepted, Rejected: requestRejected,
			Sample: jsonRequest("/v1beta/interactions", nil,
				`{"model":"kimi-k3","stream":false,"store":false,"system_instruction":"Answer briefly.",`+
					`"input":[{"type":"user_input","content":[{"type":"text","text":"describe the porcelain teapot"}]}],`+
					`"tools":[{"type":"function","name":"brew_teapot","description":"Brew tea","parameters":{"type":"object","properties":{"leaves":{"type":"string"}}}}],`+
					`"generation_config":{"max_output_tokens":256}}`),
		},
	)
}
