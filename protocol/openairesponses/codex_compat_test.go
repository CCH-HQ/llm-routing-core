// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestCodexUnnamedFunctionCallOutputRoundTrip(t *testing.T) {
	adapter := NewAdapter()
	raw := []byte(`{"model":"gpt-5.4","stream":true,"input":[` +
		`{"type":"function_call_output","id":"fco_page_1","name":"codex_apps_open_page","namespace":"agent","output":"{\"page_id\":null}"},` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}` +
		`]}`)

	req, err := adapter.DecodeRequest(raw, http.Header{})
	require.NoError(t, err)
	require.Len(t, req.Messages, 2)

	blk := req.Messages[0].Content[0]
	require.Equal(t, canonical.ContentTypeToolResult, blk.Type)
	assert.Equal(t, "fco_page_1", blk.ItemID)
	require.NotNil(t, blk.ToolResult)
	assert.Empty(t, blk.ToolResult.ToolCallID)
	assert.Equal(t, `{"page_id":null}`, blk.ToolResult.Content)
	assert.Equal(t, "codex_apps_open_page", blk.ProviderScopedFields["provider.openai.item.name"])
	assert.Equal(t, "agent", blk.ProviderScopedFields["provider.openai.item.namespace"])

	encoded, err := adapter.EncodeRequest(req)
	require.NoError(t, err)
	item0 := gjson.GetBytes(encoded, "input.0")
	assert.Equal(t, "function_call_output", item0.Get("type").String())
	assert.Equal(t, "fco_page_1", item0.Get("id").String())
	assert.Equal(t, "codex_apps_open_page", item0.Get("name").String())
	assert.Equal(t, "agent", item0.Get("namespace").String())
	assert.False(t, item0.Get("call_id").Exists(), "must not synthesize empty call_id: %s", item0.Raw)

	// Whitespace-only call_id is normalized identically to omitted call_id.
	wsRaw := []byte(`{"model":"gpt-5.4","stream":true,"input":[` +
		`{"type":"function_call_output","id":"fco_ws_1","call_id":"   ","name":"codex_apps_open_page","namespace":"agent","output":"{\"page_id\":null}"}` +
		`]}`)
	wsReq, err := adapter.DecodeRequest(wsRaw, http.Header{})
	require.NoError(t, err)
	require.Empty(t, wsReq.Messages[0].Content[0].ToolResult.ToolCallID)
	wsEnc, err := adapter.EncodeRequest(wsReq)
	require.NoError(t, err)
	wsItem := gjson.GetBytes(wsEnc, "input.0")
	assert.False(t, wsItem.Get("call_id").Exists(), "must not emit whitespace-only call_id: %s", wsItem.Raw)
}

func TestCodexConfigurationUpdateAndEncryptedFieldsRoundTrip(t *testing.T) {
	adapter := NewAdapter()
	configUpdate := `{"type":"configuration_update","id":"cfg_1","reasoning":{"effort":"high"}}`
	fnCall := `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"shell","arguments":"{\"cmd\":\"ls\"}","encrypted_content":"enc_fc_blob","encrypted_function_args":["enc_arg_1"]}`
	fnOut := `{"type":"function_call_output","id":"fco_1","call_id":"call_1","output":"ok","encrypted_content":"enc_fco_blob"}`
	msg := `{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"done"}],"encrypted_content":"enc_msg_blob"}`
	raw := []byte(`{"model":"gpt-5.4","prompt_cache_options":{"retention":"24h"},"input":[` +
		configUpdate + `,` + fnCall + `,` + fnOut + `,` + msg + `]}`)

	assert.Empty(t, adapter.UnknownRequestMembers(raw))

	req, err := adapter.DecodeRequest(raw, http.Header{})
	require.NoError(t, err)
	assert.Empty(t, req.UnknownFields)
	assert.Contains(t, req.ProviderScopedFields, "provider.openai.prompt_cache_options")

	blocks := blocksOf(req)
	require.Len(t, blocks, 4)
	assert.Equal(t, canonical.ContentTypeConfigurationUpdate, blocks[0].Type)
	proto, ok := blocks[0].Type.NativeProtocol()
	assert.True(t, ok)
	assert.Equal(t, canonical.ProtocolOpenAIResponses, proto)
	require.NotNil(t, blocks[0].ConfigurationUpdate)
	assert.Equal(t, "cfg_1", blocks[0].ItemID)

	assert.Equal(t, "enc_fc_blob", blocks[1].ProviderScopedFields["provider.openai.item.encrypted_content"])
	assert.Equal(t, []any{"enc_arg_1"}, blocks[1].ProviderScopedFields["provider.openai.item.encrypted_function_args"])
	assert.Equal(t, "enc_fco_blob", blocks[2].ProviderScopedFields["provider.openai.item.encrypted_content"])
	assert.Equal(t, "enc_msg_blob", blocks[3].ProviderScopedFields["provider.openai.item.encrypted_content"])
	assert.True(t, blocks[1].CarriesEncryptedHistory(), "function_call with encrypted_content/encrypted_function_args must report encrypted history")
	assert.True(t, blocks[2].CarriesEncryptedHistory(), "function_call_output with encrypted_content must report encrypted history")
	assert.True(t, blocks[3].CarriesEncryptedHistory(), "message with encrypted_content must report encrypted history")
	assert.True(t, (canonical.ContentBlock{
		Type:                 canonical.ContentTypeToolCall,
		ProviderScopedFields: map[string]any{"provider.openai.item.encrypted_function_args": []any{"enc_only"}},
	}).CarriesEncryptedHistory(), "function_call with only encrypted_function_args must report encrypted history")

	encoded, err := adapter.EncodeRequest(req)
	require.NoError(t, err)
	input := gjson.GetBytes(encoded, "input").Array()
	require.Len(t, input, 4)
	assert.JSONEq(t, configUpdate, input[0].Raw)
	assert.Equal(t, "enc_fc_blob", input[1].Get("encrypted_content").String())
	assert.Equal(t, `["enc_arg_1"]`, input[1].Get("encrypted_function_args").Raw)
	assert.Equal(t, "enc_fco_blob", input[2].Get("encrypted_content").String())
	assert.Equal(t, "enc_msg_blob", input[3].Get("encrypted_content").String())

	view := adapter.ReadRequestView(raw, http.Header{})
	require.Len(t, view.Messages, 4)
	assert.Equal(t, canonical.ContentTypeConfigurationUpdate, view.Messages[0].Blocks[0].Type)
}

func TestCodexCompactionAliasesAndOutputEncryptedFields(t *testing.T) {
	adapter := NewAdapter()
	for _, alias := range []string{"compaction", "compaction_summary", "context_compaction"} {
		t.Run("input/"+alias, func(t *testing.T) {
			raw := []byte(`{"model":"gpt-5.4","input":[{"type":"` + alias + `","id":"cmp_1","encrypted_content":"gAAAA_blob"}]}`)
			req, err := adapter.DecodeRequest(raw, http.Header{})
			require.NoError(t, err)
			require.Len(t, req.Messages, 1)
			blk := req.Messages[0].Content[0]
			assert.Equal(t, canonical.ContentTypeCompaction, blk.Type)
			assert.Equal(t, "gAAAA_blob", blk.Compaction.EncryptedContent)

			view := adapter.ReadRequestView(raw, http.Header{})
			require.Len(t, view.Messages, 1)
			assert.Equal(t, canonical.ContentTypeCompaction, view.Messages[0].Blocks[0].Type)
		})

		t.Run("output/"+alias, func(t *testing.T) {
			body := []byte(`{"id":"resp_1","object":"response","model":"gpt-5.4","status":"completed","output":[{"id":"cmp_1","type":"` + alias + `","encrypted_content":"gAAAA_out"}]}`)
			resp, err := adapter.DecodeResponse(body, http.Header{})
			require.NoError(t, err)
			require.Len(t, resp.Choices, 1)
			blk := resp.Choices[0].Message.Content[0]
			assert.Equal(t, canonical.ContentTypeCompaction, blk.Type)
			assert.Equal(t, "gAAAA_out", blk.Compaction.EncryptedContent)
		})

		t.Run("stream/"+alias, func(t *testing.T) {
			frame := `{"type":"response.output_item.done","output_index":0,"sequence_number":2,"item":{"id":"cmp_1","type":"` + alias + `","encrypted_content":"gAAAA_stream"}}`
			events, err := adapter.NewStreamDecoder().DecodeStreamEvent("response.output_item.done", []byte(frame))
			require.NoError(t, err)
			var items []canonical.ContentBlock
			for _, evt := range events {
				items = append(items, evt.ProviderItems...)
			}
			require.Len(t, items, 1)
			assert.Equal(t, canonical.ContentTypeCompaction, items[0].Type)
			assert.Equal(t, "gAAAA_stream", items[0].Compaction.EncryptedContent)
		})
	}

	// Output function_call carrying encrypted_function_args & encrypted_content round-trips.
	respBody := []byte(`{"id":"resp_fc","object":"response","model":"gpt-5.4","status":"completed","output":[` +
		`{"id":"fc_out","type":"function_call","call_id":"call_1","name":"shell","arguments":"{}","encrypted_content":"enc_fc_out","encrypted_function_args":["enc_a"]}` +
		`]}`)
	resp, err := adapter.DecodeResponse(respBody, http.Header{})
	require.NoError(t, err)
	blk := resp.Choices[0].Message.Content[0]
	assert.Equal(t, "enc_fc_out", blk.ProviderScopedFields["provider.openai.item.encrypted_content"])
	assert.Equal(t, []any{"enc_a"}, blk.ProviderScopedFields["provider.openai.item.encrypted_function_args"])

	reencoded, err := adapter.EncodeResponse(resp)
	require.NoError(t, err)
	assert.Equal(t, "enc_fc_out", gjson.GetBytes(reencoded, "output.0.encrypted_content").String())
	assert.Equal(t, `["enc_a"]`, gjson.GetBytes(reencoded, "output.0.encrypted_function_args").Raw)
}
