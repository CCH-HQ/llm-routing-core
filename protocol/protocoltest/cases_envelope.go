// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package protocoltest

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type EnvelopeCase struct {
	Name      string
	Protocol  protocol.Protocol
	Field     string
	SourceRef string
	KnownGap  string
	WireBody  string
	WantErr   bool
	Check     func(t *testing.T, env *protocol.RequestEnvelope)
}

// EnvelopeCases handles envelope cases.
func EnvelopeCases() []EnvelopeCase {
	return []EnvelopeCase{
		{
			Name: "envelope/model_and_stream", Protocol: protocol.ProtocolOpenAICompat,
			Field: "model/stream", SourceRef: "protocol/envelope.go scanEnvelopeProbe",
			WireBody: `{"model":"gpt-4o","stream":true,"messages":[]}`,
			Check: func(t *testing.T, env *protocol.RequestEnvelope) {
				assert.Equal(t, "gpt-4o", env.Model)
				assert.True(t, env.Stream)
			},
		},
		{
			Name: "envelope/stream_string_true_coerced", Protocol: protocol.ProtocolOpenAICompat,
			Field: "stream(字符串 \"true\" 形态)", SourceRef: "protocol/envelope.go Build(gjson.Bool 兼容)",
			WireBody: `{"model":"gpt-4o","stream":"true"}`,
			Check: func(t *testing.T, env *protocol.RequestEnvelope) {
				assert.True(t, env.Stream)
			},
		},
		{
			Name: "envelope/session_openaicompat_user", Protocol: protocol.ProtocolOpenAICompat,
			Field: "session id ← user", SourceRef: "research §A.4 envelope 行;sessionIDFor",
			WireBody: `{"model":"gpt-4o","user":"u-123","metadata":{"user_id":"should-not-win"}}`,
			Check: func(t *testing.T, env *protocol.RequestEnvelope) {
				assert.Equal(t, "u-123", env.SessionID, "openaicompat 只认顶层 user")
			},
		},
		{
			Name: "envelope/session_anthropic_metadata_user_id", Protocol: protocol.ProtocolAnthropic,
			Field: "session id ← metadata.user_id", SourceRef: "research §A.4 envelope 行;sessionIDFor",
			WireBody: `{"model":"claude-sonnet-4","metadata":{"user_id":"anth-user"},"user":"should-not-win"}`,
			Check: func(t *testing.T, env *protocol.RequestEnvelope) {
				assert.Equal(t, "anth-user", env.SessionID)
			},
		},
		{
			Name: "envelope/session_responses_previous_response_id_wins", Protocol: protocol.ProtocolOpenAIResponses,
			Field: "session id ← previous_response_id ∥ prompt_cache_key", SourceRef: "research §A.4(envelope 候选顺序);envelope.go:174-206",
			WireBody: `{"model":"gpt-4o","previous_response_id":"resp_prev","prompt_cache_key":"pck-1"}`,
			Check: func(t *testing.T, env *protocol.RequestEnvelope) {
				assert.Equal(t, "resp_prev", env.SessionID, "previous_response_id 优先")
			},
		},
		{
			Name: "envelope/session_responses_prompt_cache_key_fallback", Protocol: protocol.ProtocolOpenAIResponses,
			Field: "session id ← prompt_cache_key 兜底", SourceRef: "research §A.4;sessionIDFor",
			WireBody: `{"model":"gpt-4o","prompt_cache_key":"pck-2"}`,
			Check: func(t *testing.T, env *protocol.RequestEnvelope) {
				assert.Equal(t, "pck-2", env.SessionID)
			},
		},
		{
			Name: "envelope/session_no_cross_protocol_fallback", Protocol: protocol.ProtocolAnthropic,
			Field: "不做跨协议 session fallback", SourceRef: "research §A.4(previous_response_id 不挂到 anthropic)",
			WireBody: `{"model":"claude-sonnet-4","previous_response_id":"resp_x","user":"u-1"}`,
			Check: func(t *testing.T, env *protocol.RequestEnvelope) {
				assert.Empty(t, env.SessionID, "anthropic 缺 metadata.user_id 时不借用其他协议字段")
			},
		},
		{
			Name: "envelope/session_gemini_metadata_user_id", Protocol: protocol.ProtocolGemini,
			Field: "session id ← metadata.user_id(gemini 兜底)", SourceRef: "protocol/envelope.go(gemini 顶层无规范 session 字段)",
			WireBody: `{"metadata":{"user_id":"g-user"},"contents":[]}`,
			Check: func(t *testing.T, env *protocol.RequestEnvelope) {
				assert.Equal(t, "g-user", env.SessionID)
			},
		},
		{
			Name: "envelope/tool_hints_both_name_carriers", Protocol: protocol.ProtocolOpenAICompat,
			Field: "ToolHints(name 与 function.name 双载体)", SourceRef: "protocol/envelope.go toolHintsFrom",
			WireBody: `{"model":"gpt-4o","tools":[{"name":"direct"},{"type":"function","function":{"name":"nested"}}]}`,
			Check: func(t *testing.T, env *protocol.RequestEnvelope) {
				assert.True(t, env.ToolHints.HasToolCalls)
				assert.ElementsMatch(t, []string{"direct", "nested"}, env.ToolHints.ToolNames)
			},
		},
		{
			Name: "envelope/invalid_json_rejected", Protocol: protocol.ProtocolOpenAICompat,
			Field: "非法 JSON 拒绝", SourceRef: "protocol/envelope.go Build",
			WireBody: `{"model":`, WantErr: true,
		},
	}
}

// RunEnvelope handles run envelope.
func RunEnvelope(t *testing.T) {
	t.Helper()
	for _, c := range EnvelopeCases() {
		t.Run(c.Name, func(t *testing.T) {
			env, err := protocol.Build([]byte(c.WireBody), c.Protocol)
			if c.WantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, c.Check, "Check must be defined when WantErr is false")
			c.Check(t, env)
		})
	}
}
