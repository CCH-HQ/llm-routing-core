// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

const providerItemsAdditionalTools = `{"type":"additional_tools","id":"at_fixture","role":"developer","tools":[{"type":"namespace","name":"functions","description":"Local tools","tools":[{"type":"function","name":"exec_command","description":"Run a command","parameters":{"type":"object","properties":{"cmd":{"type":"string"}},"required":["cmd"]},"strict":false},{"type":"custom","name":"apply_patch","description":"Apply a patch","format":{"type":"grammar","syntax":"lark","definition":"start: /.+/"}}]}]}`

const providerItemsAgentMessage = `{"type":"agent_message","id":"am_fixture","author":"/root/worker","recipient":"/root","content":[{"type":"input_text","text":"subtask finished"},{"type":"encrypted_content","encrypted_content":"gAAAAB-opaque-agent"}],"internal_chat_message_metadata_passthrough":{"turn_id":"turn-2","create_time":1759800000}}`

const providerItemsCompaction = `{"type":"compaction","id":"cmp_fixture","encrypted_content":"gAAAAB-opaque-compaction","internal_chat_message_metadata_passthrough":{"turn_id":"turn-1"}}`

const providerItemsTrigger = `{"type":"compaction_trigger"}`

func providerItemsRequest() []byte {
	return []byte(`{"model":"gpt-5-codex","stream":true,"client_metadata":{"x-codex-turn-metadata":"{}"},"input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"run the tests"}]},` +
		providerItemsAdditionalTools + `,` + providerItemsAgentMessage + `,` + providerItemsCompaction + `,` + providerItemsTrigger + `]}`)
}

func blocksOf(req *canonical.Request) []canonical.ContentBlock {
	var out []canonical.ContentBlock
	for _, msg := range req.Messages {
		out = append(out, msg.Content...)
	}
	return out
}

func TestDecodeRequestProviderItemsTyped(t *testing.T) {
	req, err := NewAdapter().DecodeRequest(providerItemsRequest(), http.Header{})
	require.NoError(t, err)

	blocks := blocksOf(req)
	require.Len(t, blocks, 5)
	assert.Equal(t, canonical.ContentTypeText, blocks[0].Type)

	addition := blocks[1]
	require.Equal(t, canonical.ContentTypeToolAddition, addition.Type)
	assert.Equal(t, "at_fixture", addition.ItemID)
	require.NotNil(t, addition.ToolAddition)
	assert.Equal(t, "developer", addition.ToolAddition.Role)
	require.Len(t, addition.ToolAddition.Tools, 1)
	namespace := addition.ToolAddition.Tools[0]
	assert.Equal(t, "namespace", namespace.Type)
	assert.Equal(t, "functions", namespace.Name)
	require.Len(t, namespace.Tools, 2)
	assert.Equal(t, "exec_command", namespace.Tools[0].Name)
	assert.Equal(t, false, namespace.Tools[0].Config["strict"])
	assert.Equal(t, "object", namespace.Tools[0].Parameters["type"])
	assert.Equal(t, "custom", namespace.Tools[1].Type)
	assert.Contains(t, namespace.Tools[1].Config, "format")

	agent := blocks[2]
	require.Equal(t, canonical.ContentTypeAgentMessage, agent.Type)
	require.NotNil(t, agent.AgentMessage)
	assert.Equal(t, "/root/worker", agent.AgentMessage.Author)
	assert.Equal(t, "/root", agent.AgentMessage.Recipient)
	require.Len(t, agent.AgentMessage.Parts, 2)
	assert.Equal(t, canonical.AgentMessagePart{Type: canonical.AgentMessagePartText, Text: "subtask finished"}, agent.AgentMessage.Parts[0])
	assert.Equal(t, canonical.AgentMessagePart{Type: canonical.AgentMessagePartEncrypted, EncryptedContent: "gAAAAB-opaque-agent"}, agent.AgentMessage.Parts[1])
	assert.Equal(t, map[string]any{"turn_id": "turn-2", "create_time": int64(1759800000)},
		agent.ProviderScopedFields["provider.openai.item.internal_chat_message_metadata_passthrough"])

	compaction := blocks[3]
	require.Equal(t, canonical.ContentTypeCompaction, compaction.Type)
	require.NotNil(t, compaction.Compaction)
	assert.Equal(t, "gAAAAB-opaque-compaction", compaction.Compaction.EncryptedContent)
	assert.Equal(t, "cmp_fixture", compaction.ItemID)
	assert.Contains(t, compaction.ProviderScopedFields, "provider.openai.item.internal_chat_message_metadata_passthrough")

	assert.Equal(t, canonical.ContentTypeCompactionTrigger, blocks[4].Type)

	assert.Contains(t, req.ProviderScopedFields, "provider.openai.client_metadata")
	for _, unknown := range req.UnknownFields {
		assert.NotEqual(t, "client_metadata", unknown.WireName)
	}
	var itemAudits []string
	for _, entry := range req.FieldAudit {
		if entry.FieldClass == canonical.FieldClassSDKUnknown {
			t.Fatalf("unexpected sdk_unknown audit: %+v", entry)
		}
		if entry.MappingName == "provider.openai.item.internal_chat_message_metadata_passthrough" {
			itemAudits = append(itemAudits, entry.WirePath)
		}
	}
	assert.Equal(t, []string{
		"$.input[2].internal_chat_message_metadata_passthrough",
		"$.input[3].internal_chat_message_metadata_passthrough",
	}, itemAudits)
}

func TestEncodeRequestProviderItemsRoundTrip(t *testing.T) {
	adapter := NewAdapter()
	req, err := adapter.DecodeRequest(providerItemsRequest(), http.Header{})
	require.NoError(t, err)
	encoded, err := adapter.EncodeRequest(req)
	require.NoError(t, err)

	input := gjson.GetBytes(encoded, "input").Array()
	require.Len(t, input, 5)
	assert.JSONEq(t, providerItemsAdditionalTools, input[1].Raw)
	assert.JSONEq(t, providerItemsAgentMessage, input[2].Raw)
	assert.JSONEq(t, providerItemsCompaction, input[3].Raw)
	assert.JSONEq(t, providerItemsTrigger, input[4].Raw)

	again, err := adapter.DecodeRequest(encoded, http.Header{})
	require.NoError(t, err)
	assert.Equal(t, blocksOf(req)[1:], blocksOf(again)[1:])
}

func TestDecodeRequestChatStyleMessages(t *testing.T) {
	adapter := NewAdapter()
	req, err := adapter.DecodeRequest([]byte(`{"model":"gpt-5","stream":true,"service_tier":"priority","max_completion_tokens":256,"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hello"}]}`), http.Header{})
	require.NoError(t, err)
	assert.Empty(t, req.UnknownFields)
	assert.Equal(t, 256, req.MaxTokens)
	require.Len(t, req.Messages, 2)
	assert.Equal(t, "hello", req.Messages[1].Content[0].Text)
	assert.True(t, req.ExtractedMappings.Contains("conversation.messages"))

	encoded, err := adapter.EncodeRequest(req)
	require.NoError(t, err)
	assert.Equal(t, "hello", gjson.GetBytes(encoded, "input.0.content.0.text").String())
	assert.False(t, gjson.GetBytes(encoded, "messages").Exists())

	req, err = adapter.DecodeRequest([]byte(`{"model":"gpt-5","input":"hi","messages":[{"role":"user","content":"x"}]}`), http.Header{})
	require.NoError(t, err)
	require.Len(t, req.UnknownFields, 1)
	assert.Equal(t, "messages", req.UnknownFields[0].WireName)
}

func TestDecodeRequestMaxCompletionTokens(t *testing.T) {
	adapter := NewAdapter()
	req, err := adapter.DecodeRequest([]byte(`{"model":"gpt-5","max_completion_tokens":512,"input":"hi"}`), http.Header{})
	require.NoError(t, err)
	assert.Equal(t, 512, req.MaxTokens)
	assert.Empty(t, req.UnknownFields)
	assert.True(t, req.ExtractedMappings.Contains("generation.max_output_tokens"))

	encoded, err := adapter.EncodeRequest(req)
	require.NoError(t, err)
	assert.Equal(t, int64(512), gjson.GetBytes(encoded, "max_output_tokens").Int())
	assert.False(t, gjson.GetBytes(encoded, "max_completion_tokens").Exists())

	req, err = adapter.DecodeRequest([]byte(`{"model":"gpt-5","max_output_tokens":64,"max_completion_tokens":512,"input":"hi"}`), http.Header{})
	require.NoError(t, err)
	assert.Equal(t, 64, req.MaxTokens)
}

const providerItemsCompactionOutput = `{"id":"cmp_out","type":"compaction","encrypted_content":"gAAAAB-opaque-output","metadata":{"turn_id":"turn-3"},"internal_chat_message_metadata_passthrough":{"turn_id":"turn-3"}}`

func TestCompactionOutputItemRoundTrip(t *testing.T) {
	adapter := NewAdapter()
	body := []byte(`{"id":"resp_fixture","object":"response","model":"gpt-5-codex","status":"completed","output":[` + providerItemsCompactionOutput +
		`],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}`)
	resp, err := adapter.DecodeResponse(body, http.Header{})
	require.NoError(t, err)
	require.Len(t, resp.Choices, 1)
	block := resp.Choices[0].Message.Content[0]
	require.Equal(t, canonical.ContentTypeCompaction, block.Type)
	assert.Equal(t, "gAAAAB-opaque-output", block.Compaction.EncryptedContent)
	assert.Equal(t, map[string]any{"turn_id": "turn-3"}, block.ProviderScopedFields["provider.openai.item.metadata"])

	encoded, err := adapter.EncodeResponse(resp)
	require.NoError(t, err)
	assert.JSONEq(t, providerItemsCompactionOutput, gjson.GetBytes(encoded, "output.0").Raw)
}

func TestStreamOutputItemDoneCompactionSnapshot(t *testing.T) {
	frame := `{"type":"response.output_item.done","output_index":0,"sequence_number":7,"item":` + providerItemsCompactionOutput + `}`
	events, err := NewAdapter().NewStreamDecoder().DecodeStreamEvent("response.output_item.done", []byte(frame))
	require.NoError(t, err)
	var items []canonical.ContentBlock
	for _, evt := range events {
		items = append(items, evt.ProviderItems...)
	}
	require.Len(t, items, 1)
	assert.Equal(t, canonical.ContentTypeCompaction, items[0].Type)
	assert.Equal(t, "cmp_out", items[0].ItemID)
	assert.Equal(t, "gAAAAB-opaque-output", items[0].Compaction.EncryptedContent)
}

func TestItemProviderScopedMappingsCopy(t *testing.T) {
	mappings := ItemProviderScopedMappings()
	mappings["metadata"] = "changed"
	assert.Equal(t, "provider.openai.item.metadata", ItemProviderScopedMappings()["metadata"])
	raw, err := json.Marshal(ItemProviderScopedMappings())
	require.NoError(t, err)
	assert.Contains(t, string(raw), "internal_chat_message_metadata_passthrough")
}

const (
	codexMessage      = `{"type":"message","id":"msg_1","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"checking"}],"internal_chat_message_metadata_passthrough":{"turn_id":"turn-1","create_time":1759800000,"content_item_kinds":["text"]}}`
	codexReasoning    = `{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"gAAAAB-reasoning","internal_chat_message_metadata_passthrough":{"turn_id":"turn-1"}}`
	codexCustomCall   = `{"type":"custom_tool_call","id":"ctc_1","status":"completed","call_id":"call_patch","name":"apply_patch","input":"*** Begin Patch\n*** End Patch","internal_chat_message_metadata_passthrough":{"turn_id":"turn-1","create_time":1759800001}}`
	codexCustomOutput = `{"type":"custom_tool_call_output","id":"ctco_1","call_id":"call_patch","output":[{"type":"input_text","text":"Success"}],"internal_chat_message_metadata_passthrough":{"turn_id":"turn-1"}}`
	codexFunctionCall = `{"type":"function_call","id":"fc_1","call_id":"call_exec","name":"exec_command","namespace":"functions","arguments":"{\"cmd\":\"ls\"}"}`
	codexFuncOutput   = `{"type":"function_call_output","id":"fco_1","name":"exec_command","namespace":"functions","call_id":"call_exec","output":"README.md"}`
)

func TestCodexStandardItemsRoundTrip(t *testing.T) {
	adapter := NewAdapter()
	body := []byte(`{"model":"gpt-5-codex","tools":[{"type":"custom","name":"apply_patch","description":"Apply a patch","format":{"type":"grammar","syntax":"lark","definition":"start: /.+/"}},` +
		`{"type":"namespace","name":"functions","description":"Local tools","tools":[{"type":"function","name":"exec_command","parameters":{"type":"object"},"strict":false}]}],"input":[` +
		codexMessage + `,` + codexReasoning + `,` + codexCustomCall + `,` + codexCustomOutput + `,` + codexFunctionCall + `,` + codexFuncOutput + `]}`)
	req, err := adapter.DecodeRequest(body, http.Header{})
	require.NoError(t, err)

	blocks := blocksOf(req)
	require.Len(t, blocks, 6)
	assert.Equal(t, "commentary", blocks[0].ProviderScopedFields["provider.openai.item.phase"])
	call := blocks[2].ToolCall
	require.NotNil(t, call)
	assert.True(t, call.Freeform)
	assert.Equal(t, "*** Begin Patch\n*** End Patch", call.Input)
	assert.JSONEq(t, `{"input":"*** Begin Patch\n*** End Patch"}`, call.Arguments)
	assert.Equal(t, "completed", blocks[2].ProviderScopedFields["provider.openai.item.status"])
	require.NotNil(t, blocks[3].ToolResult)
	assert.True(t, blocks[3].ToolResult.Freeform)
	assert.Equal(t, "Success", blocks[3].ToolResult.Content)
	assert.Equal(t, "functions", blocks[4].ToolCall.Namespace)
	assert.Equal(t, "functions", blocks[5].ProviderScopedFields["provider.openai.item.namespace"])
	require.Len(t, req.Tools, 2)
	assert.Equal(t, "custom", req.Tools[0].Type)
	assert.Equal(t, "namespace", req.Tools[1].Type)
	require.Len(t, req.Tools[1].Tools, 1)
	for _, entry := range req.FieldAudit {
		assert.NotEqual(t, canonical.FieldClassSDKUnknown, entry.FieldClass, "%+v", entry)
	}

	encoded, err := adapter.EncodeRequest(req)
	require.NoError(t, err)
	input := gjson.GetBytes(encoded, "input").Array()
	require.Len(t, input, 6)

	customOutputAsString := `{"type":"custom_tool_call_output","id":"ctco_1","call_id":"call_patch","output":"Success","internal_chat_message_metadata_passthrough":{"turn_id":"turn-1"}}`
	for i, want := range []string{codexMessage, codexReasoning, codexCustomCall, customOutputAsString, codexFunctionCall, codexFuncOutput} {
		got := input[i].Raw
		if i == 0 {

			assert.Equal(t, "", input[i].Get("type").String())
			got = gjsonSet(t, got, "type", "message")
		}
		assert.JSONEq(t, want, got, "item %d", i)
	}
	assert.JSONEq(t, `[{"type":"custom","name":"apply_patch","description":"Apply a patch","format":{"type":"grammar","syntax":"lark","definition":"start: /.+/"}},`+
		`{"type":"namespace","name":"functions","description":"Local tools","tools":[{"type":"function","name":"exec_command","parameters":{"type":"object"},"strict":false}]}]`,
		gjson.GetBytes(encoded, "tools").Raw)
}

func gjsonSet(t *testing.T, raw, key, value string) string {
	t.Helper()
	var obj map[string]any
	require.NoError(t, json.Unmarshal([]byte(raw), &obj))
	obj[key] = value
	out, err := json.Marshal(obj)
	require.NoError(t, err)
	return string(out)
}

func TestCustomToolCallOutputItemRoundTrip(t *testing.T) {
	adapter := NewAdapter()
	item := `{"id":"ctc_out","type":"custom_tool_call","status":"completed","call_id":"call_patch","name":"apply_patch","namespace":"functions","input":"*** Begin Patch","metadata":{"turn_id":"turn-3"}}`
	body := []byte(`{"id":"resp_fixture","object":"response","model":"gpt-5-codex","status":"completed","output":[` + item + `],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}`)
	resp, err := adapter.DecodeResponse(body, http.Header{})
	require.NoError(t, err)
	block := resp.Choices[0].Message.Content[0]
	require.NotNil(t, block.ToolCall)
	assert.True(t, block.ToolCall.Freeform)
	assert.Equal(t, "*** Begin Patch", block.ToolCall.Input)
	assert.Equal(t, canonical.StopReasonToolUse, resp.StopReason)

	encoded, err := adapter.EncodeResponse(resp)
	require.NoError(t, err)
	assert.JSONEq(t, item, gjson.GetBytes(encoded, "output.0").Raw)
}

func TestStreamCustomToolCallFreeform(t *testing.T) {
	decoder := NewAdapter().NewStreamDecoder()
	added := `{"type":"response.output_item.added","output_index":0,"item":{"id":"ctc_1","type":"custom_tool_call","call_id":"call_patch","name":"apply_patch","namespace":"functions","input":""}}`
	delta := `{"type":"response.custom_tool_call_input.delta","item_id":"ctc_1","output_index":0,"delta":"*** Begin"}`
	var deltas []canonical.ToolCallDelta
	for _, frame := range [][2]string{{"response.output_item.added", added}, {"response.custom_tool_call_input.delta", delta}} {
		events, err := decoder.DecodeStreamEvent(frame[0], []byte(frame[1]))
		require.NoError(t, err)
		for _, evt := range events {
			if evt.Delta != nil && evt.Delta.ToolCall != nil {
				deltas = append(deltas, *evt.Delta.ToolCall)
			}
		}
	}
	require.Len(t, deltas, 2)
	assert.True(t, deltas[0].Freeform)
	assert.Equal(t, "functions", deltas[0].Namespace)
	assert.True(t, deltas[1].Freeform)
	assert.Equal(t, "*** Begin", deltas[1].Arguments)
}

func TestCodexDeveloperMessagePreservesInstructionMetadataRoundTrip(t *testing.T) {
	adapter := NewAdapter()
	devBase := `{"type":"message","id":"msg_dev_1","role":"developer","content":[{"type":"input_text","text":"You are Codex."}],"internal_chat_message_metadata_passthrough":{"turn_id":"turn-1","content_item_kinds":["model.base_instructions"]}}`
	devCtx := `{"type":"message","role":"developer","content":[{"type":"input_text","text":"Workspace AGENTS.md"}],"internal_chat_message_metadata_passthrough":{"turn_id":"turn-1","content_item_kinds":["model.instructions"]}}`
	plainDev := `{"type":"message","role":"developer","content":[{"type":"input_text","text":"plain developer note"}]}`
	plainSys := `{"type":"message","role":"system","content":[{"type":"input_text","text":"plain hoisted system note"}]}`
	userMsg := `{"type":"message","role":"user","content":[{"type":"input_text","text":"fix tests"}]}`

	body := []byte(`{"model":"gpt-5.4","input":[` + devBase + `,` + devCtx + `,` + plainDev + `,` + plainSys + `,` + userMsg + `]}`)
	req, err := adapter.DecodeRequest(body, http.Header{})
	require.NoError(t, err)
	require.Len(t, req.Messages, 5)
	assert.Equal(t, canonical.RoleDeveloper, req.Messages[0].Role)
	assert.Equal(t, canonical.RoleDeveloper, req.Messages[1].Role)
	assert.Equal(t, canonical.RoleDeveloper, req.Messages[2].Role)
	assert.Equal(t, canonical.RoleSystem, req.Messages[3].Role)
	assert.Equal(t, canonical.RoleUser, req.Messages[4].Role)

	encoded, err := adapter.EncodeRequest(req)
	require.NoError(t, err)

	// Plain system message without item metadata is still hoisted into top-level instructions.
	assert.Equal(t, "plain hoisted system note", gjson.GetBytes(encoded, "instructions").String())

	// Developer messages (with or without item metadata) stay in input[] with role=developer and metadata intact.
	input := gjson.GetBytes(encoded, "input").Array()
	require.Len(t, input, 4)

	assert.Equal(t, "developer", input[0].Get("role").String())
	assert.Equal(t, "msg_dev_1", input[0].Get("id").String())
	assert.Equal(t, "You are Codex.", input[0].Get("content.0.text").String())
	assert.Equal(t, "input_text", input[0].Get("content.0.type").String())
	assert.JSONEq(t, `{"turn_id":"turn-1","content_item_kinds":["model.base_instructions"]}`, input[0].Get("internal_chat_message_metadata_passthrough").Raw)

	assert.Equal(t, "developer", input[1].Get("role").String())
	assert.Equal(t, "Workspace AGENTS.md", input[1].Get("content.0.text").String())
	assert.JSONEq(t, `{"turn_id":"turn-1","content_item_kinds":["model.instructions"]}`, input[1].Get("internal_chat_message_metadata_passthrough").Raw)

	assert.Equal(t, "developer", input[2].Get("role").String())
	assert.Equal(t, "plain developer note", input[2].Get("content.0.text").String())

	assert.Equal(t, "user", input[3].Get("role").String())
	assert.Equal(t, "fix tests", input[3].Get("content.0.text").String())
}

func TestDecodeInputItemsPreservesDeveloperRoleAndContentFidelity(t *testing.T) {
	raw := []byte(`[
		{"type":"message","role":"developer","content":[{"type":"input_text","text":"dev rule 1"},{"type":"text","text":"dev rule 2"}]},
		{"type":"message","role":"system","content":[{"type":"input_text","text":"sys rule"}]},
		{"type":"message","role":"user","content":[{"type":"input_image","image_url":"https://example.com/a.png","file_id":"file_123","detail":"high"}]},
		{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"cannot comply"}]}
	]`)

	msgs, err := DecodeInputItems(raw)
	require.NoError(t, err)
	require.Len(t, msgs, 4)

	assert.Equal(t, canonical.RoleDeveloper, msgs[0].Role)
	require.Len(t, msgs[0].Content, 2)
	assert.Equal(t, "dev rule 1", msgs[0].Content[0].Text)
	assert.Equal(t, "dev rule 2", msgs[0].Content[1].Text)

	assert.Equal(t, canonical.RoleSystem, msgs[1].Role)
	require.Len(t, msgs[1].Content, 1)
	assert.Equal(t, "sys rule", msgs[1].Content[0].Text)

	assert.Equal(t, canonical.RoleUser, msgs[2].Role)
	require.Len(t, msgs[2].Content, 1)
	require.NotNil(t, msgs[2].Content[0].Image)
	assert.Equal(t, "https://example.com/a.png", msgs[2].Content[0].Image.URL)
	assert.Equal(t, "file_123", msgs[2].Content[0].Image.FileID)
	assert.Equal(t, "high", msgs[2].Content[0].Image.Detail)

	assert.Equal(t, canonical.RoleAssistant, msgs[3].Role)
	require.Len(t, msgs[3].Content, 1)
	assert.Equal(t, "cannot comply", msgs[3].Content[0].Text)

	// Verify EncodeRequest preserves developer role and input_image file_id/detail on round-trip.
	encoded, err := NewAdapter().EncodeRequest(&canonical.Request{
		Model:    "gpt-6.1-sol",
		Messages: msgs,
	})
	require.NoError(t, err)
	assert.Equal(t, "sys rule", gjson.GetBytes(encoded, "instructions").String())
	encodedInput := gjson.GetBytes(encoded, "input").Array()
	require.Len(t, encodedInput, 3)
	assert.Equal(t, "developer", encodedInput[0].Get("role").String())
	assert.Equal(t, "https://example.com/a.png", encodedInput[1].Get("content.0.image_url").String())
	assert.Equal(t, "file_123", encodedInput[1].Get("content.0.file_id").String())
	assert.Equal(t, "high", encodedInput[1].Get("content.0.detail").String())
}
