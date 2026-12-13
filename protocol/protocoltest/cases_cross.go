// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func crossProtocolCases() []ConversionCase {
	return []ConversionCase{
		{
			Name: "cross/anthropic_to_openaicompat/provider_scoped_top_k_dropped", Protocol: "anthropic",
			TargetProtocol: "openaicompat", Direction: DirCrossRequest,
			Field: "top_k(provider.anthropic.top_k)跨协议丢弃", SourceRef: "research §A.3 关键共性(provider.* 不回写)",
			KnownGap: "provider.*.* 字段 EncodeRequest 不回写:top_k 跨协议直接丢弃(即使目标 wire 有等价字段的场景也不桥接)— #402",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"top_k":40,"messages":[{"role":"user","content":"hi"}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireAbsent(t, body, "top_k")
			},
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Contains(t, req.ProviderScopedFields, "provider.anthropic.top_k",
					"canonical 侧仍留痕,丢弃发生在 Encode")
			},
		},
		{
			Name: "cross/openairesponses_to_anthropic/store_include_dropped", Protocol: "openairesponses",
			TargetProtocol: "anthropic", Direction: DirCrossRequest,
			Field: "store/background/include/truncation 跨协议丢弃", SourceRef: "research §A.4(store/include 仅 provider-scoped)+ §C G-4",
			KnownGap: "Responses store/include/background 语义未实现,跨协议编码即丢弃 — G-4,#402",
			WireBody: `{"model":"gpt-4o","store":false,"include":["reasoning.encrypted_content"],"truncation":"auto","input":"hi"}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireAbsent(t, body, "store")
				WireAbsent(t, body, "include")
				WireAbsent(t, body, "truncation")
			},
		},
		{
			Name: "cross/openairesponses_to_anthropic/previous_response_id_no_carrier", Protocol: "openairesponses",
			TargetProtocol: "anthropic", Direction: DirCrossRequest,
			Field: "previous_response_id 无 anthropic 载体", SourceRef: "research §C G-2/G-3(状态归属零实现;canonical Session 字段已就位)",
			KnownGap: "Session.PreviousResponseID 在 anthropic wire 无载体,跨协议链式状态无法表达(状态归属 owner=gateway 未实现)— #402",
			WireBody: `{"model":"gpt-4o","previous_response_id":"resp_prev","input":"hi"}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireAbsent(t, body, "previous_response_id")
			},
			CheckRequest: func(t *testing.T, req *canonical.Request) {
				assert.Equal(t, "resp_prev", req.Session.PreviousResponseID,
					"canonical Session 字段已就位(丢失发生在出站编码)")
			},
		},
		{
			Name: "cross/anthropic_to_openaicompat/tool_flow_bridged", Protocol: "anthropic",
			TargetProtocol: "openaicompat", Direction: DirCrossRequest,
			Field: "tool_use/tool_result → tool_calls/role:tool", SourceRef: "research §A.3 tool 往返列(跨协议桥接)",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"messages":[
				{"role":"user","content":"weather?"},
				{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"city":"sf"}}]},
				{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"sunny"}]}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "toolu_1", WireString(t, body, "messages.1.tool_calls.0.id"))
				assert.Equal(t, "get_weather", WireString(t, body, "messages.1.tool_calls.0.function.name"))
				assert.Equal(t, "tool", WireString(t, body, "messages.2.role"))
				assert.Equal(t, "toolu_1", WireString(t, body, "messages.2.tool_call_id"))
				assert.Equal(t, "sunny", WireString(t, body, "messages.2.content"))
			},
		},
		{
			Name: "cross/gemini_to_anthropic/synthetic_call_id_bridged", Protocol: "gemini",
			TargetProtocol: "anthropic", Direction: DirCrossRequest,
			Field: "functionCall 合成 ID 跨协议进 tool_use.id", SourceRef: "research §A.3(gemini 无原生 ID→call_+sha256(name))",
			WireBody: `{"contents":[
				{"role":"model","parts":[{"functionCall":{"name":"get_weather","args":{"city":"sf"}}}]},
				{"role":"user","parts":[{"functionResponse":{"name":"get_weather","response":{"result":"sunny"}}}]}]}`,
			WireHeaders: geminiHeaders("/v1beta/models/gemini-2.5-pro:generateContent"),
			CheckJSON: func(t *testing.T, body []byte) {
				wantID := GeminiStableToolCallID("get_weather")
				assert.Equal(t, "tool_use", WireString(t, body, "messages.0.content.0.type"))
				assert.Equal(t, wantID, WireString(t, body, "messages.0.content.0.id"))
				assert.Equal(t, wantID, WireString(t, body, "messages.1.content.0.tool_use_id"))
			},
		},
		{
			Name: "cross/anthropic_to_gemini/thinking_signature_lost", Protocol: "anthropic",
			TargetProtocol: "gemini", Direction: DirCrossRequest,
			Field: "thinking.signature → gemini thought(签名丢失)", SourceRef: "research §A.3 thinking 列(gemini 无 thoughtSignature)",
			KnownGap: "anthropic thinking 签名跨协议到 gemini 后丢失(gemini wire 未建模签名)→ 回传 anthropic 时签名不可恢复 — #402",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"messages":[
				{"role":"assistant","content":[{"type":"thinking","thinking":"cot","signature":"sig-1"},{"type":"text","text":"ans"}]}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireEqual(t, body, "contents.0.parts.0.thought", true)
				assert.Equal(t, "cot", WireString(t, body, "contents.0.parts.0.text"))
				WireAbsent(t, body, "contents.0.parts.0.thoughtSignature")
				WireAbsent(t, body, "contents.0.parts.0.signature")
			},
		},
		{
			Name: "cross/anthropic_to_openaicompat/thinking_to_reasoning_content", Protocol: "anthropic",
			TargetProtocol: "openaicompat", Direction: DirCrossRequest,
			Field: "thinking → reasoning_content(openai 无签名概念)", SourceRef: "research §A.3 thinking 列",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"messages":[
				{"role":"assistant","content":[{"type":"thinking","thinking":"cot","signature":"sig-1"},{"type":"text","text":"ans"}]}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "cot", WireString(t, body, "messages.0.reasoning_content"))
				assert.Equal(t, "ans", WireString(t, body, "messages.0.content"))
			},
		},
		{
			Name: "cross/openairesponses_to_anthropic/reasoning_encrypted_content_opaque_drop", Protocol: "openairesponses",
			TargetProtocol: "anthropic", Direction: DirCrossRequest,
			Field: "reasoning.encrypted_content 跨协议丢弃(by-design)", SourceRef: "issue #402 WP-3A(encrypted_content 是 provider-opaque:同协议往返保真,跨协议禁止翻译)",
			WireBody: `{"model":"o3","store":false,"input":[
				{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"visible summary"}],"encrypted_content":"OPAQUE-BLOB"},
				{"type":"message","role":"assistant","content":[{"type":"output_text","text":"prev answer"}]},
				{"type":"message","role":"user","content":[{"type":"input_text","text":"next"}]}]}`,
			CheckJSON: func(t *testing.T, body []byte) {

				assert.NotContains(t, string(body), "OPAQUE-BLOB")

				assert.Equal(t, "thinking", WireString(t, body, "messages.0.content.0.type"))
				assert.Equal(t, "visible summary", WireString(t, body, "messages.0.content.0.thinking"))
			},
		},
		{
			Name: "cross/openaicompat_to_anthropic/developer_hoisted_to_system", Protocol: "openaicompat",
			TargetProtocol: "anthropic", Direction: DirCrossRequest,
			Field: "developer role → anthropic 顶层 system", SourceRef: "research §A.3 角色列(anthropic 无 developer 载体)",
			WireBody: `{"model":"gpt-4o","messages":[{"role":"developer","content":"dev rules"},{"role":"user","content":"hi"}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "dev rules", WireString(t, body, "system"))
				assert.EqualValues(t, 1, WireGet(t, body, "messages.#").Int())
				assert.Equal(t, "user", WireString(t, body, "messages.0.role"))
			},
		},
		{
			Name: "cross/openaicompat_to_openairesponses/system_to_instructions", Protocol: "openaicompat",
			TargetProtocol: "openairesponses", Direction: DirCrossRequest,
			Field: "messages[role=system] → instructions", SourceRef: "research §A.3 system 列(四载体互转);openairesponses/adapter.go EncodeRequest systemParts",

			WireBody: `{"model":"gpt-4o","messages":[{"role":"system","content":"be terse"},{"role":"user","content":"hi"}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "be terse", WireString(t, body, "instructions"))
				assert.Equal(t, "user", WireString(t, body, "input.0.role"))
				assert.Equal(t, "input_text", WireString(t, body, "input.0.content.0.type"))
			},
		},
		{
			Name: "cross/openairesponses_to_openaicompat/function_items_to_tool_calls", Protocol: "openairesponses",
			TargetProtocol: "openaicompat", Direction: DirCrossRequest,
			Field: "function_call(_output) item → tool_calls/role:tool", SourceRef: "research §A.3 tool 往返列",
			WireBody: `{"model":"gpt-4o","input":[
				{"type":"function_call","call_id":"call_1","name":"f","arguments":"{}"},
				{"type":"function_call_output","call_id":"call_1","output":"ok"}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				assert.Equal(t, "assistant", WireString(t, body, "messages.0.role"))
				assert.Equal(t, "call_1", WireString(t, body, "messages.0.tool_calls.0.id"))
				assert.Equal(t, "tool", WireString(t, body, "messages.1.role"))
				assert.Equal(t, "call_1", WireString(t, body, "messages.1.tool_call_id"))
			},
		},
		{
			Name: "cross/anthropic_same_protocol_reencode/provider_scoped_dropped", Protocol: "anthropic",
			TargetProtocol: "anthropic", Direction: DirCrossRequest,
			Field: "同协议 canonical 重组也丢 provider.*(仅 Path A 原始透传保留)", SourceRef: "research §A.3 关键共性",
			KnownGap: "provider.* 仅 Path A 随 raw body 透传;任何走 canonical 重组的路径(含同协议)都会丢 top_k — #402",
			WireBody: `{"model":"claude-sonnet-4","max_tokens":100,"top_k":40,"messages":[{"role":"user","content":"hi"}]}`,
			CheckJSON: func(t *testing.T, body []byte) {
				WireAbsent(t, body, "top_k")
			},
		},
	}
}
