// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/bridge"
	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	proto "github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestConvertAndBridgeCodexUnnamedToolOutputAndEncryptedFields(t *testing.T) {
	wire := []byte(`{"model":"gpt-5.4","store":false,"input":[` +
		`{"type":"configuration_update","id":"cfg_1","reasoning":{"effort":"high"}},` +
		`{"type":"function_call","id":"fc_1","call_id":"call_1","name":"shell","arguments":"{\"cmd\":\"pwd\"}","encrypted_content":"enc_fc","encrypted_function_args":["enc_a"]},` +
		`{"type":"function_call_output","id":"fco_page_1","name":"codex_apps_open_page","namespace":"agent","output":"{\"page_id\":null}","encrypted_content":"enc_fco"}` +
		`]}`)

	codec, err := convert.NewDefault().Codec("openai_responses")
	require.NoError(t, err)
	call := structure.Call{Model: "gpt-5.4", ClientCodec: "openai_responses"}

	// 1. Direct convert decode -> encode round-trip.
	decoded, _, err := codec.DecodeRequest(call, &structure.Wire{Body: wire})
	require.NoError(t, err)
	reencoded, _, err := codec.EncodeRequest(call, decoded)
	require.NoError(t, err)

	input := gjson.GetBytes(reencoded.Body, "input").Array()
	require.Len(t, input, 3)
	assert.Equal(t, "configuration_update", input[0].Get("type").String())
	assert.Equal(t, "high", input[0].Get("reasoning.effort").String())
	assert.Equal(t, "enc_fc", input[1].Get("encrypted_content").String())
	assert.Equal(t, `["enc_a"]`, input[1].Get("encrypted_function_args").Raw)
	assert.Equal(t, "function_call_output", input[2].Get("type").String())
	assert.Equal(t, "fco_page_1", input[2].Get("id").String())
	assert.Equal(t, "codex_apps_open_page", input[2].Get("name").String())
	assert.Equal(t, "agent", input[2].Get("namespace").String())
	assert.Equal(t, "enc_fco", input[2].Get("encrypted_content").String())
	assert.False(t, input[2].Get("call_id").Exists(), "must not synthesize empty call_id: %s", input[2].Raw)

	// 2. Canonical -> bridge -> convert -> Responses wire round-trip.
	req, err := proto.NewAdapter().DecodeRequest(wire, http.Header{})
	require.NoError(t, err)
	comp, err := bridge.OldRequestToComposite(req)
	require.NoError(t, err)
	bridgedWire, _, err := codec.EncodeRequest(call, comp)
	require.NoError(t, err)

	bInput := gjson.GetBytes(bridgedWire.Body, "input").Array()
	require.Len(t, bInput, 3)
	assert.Equal(t, "configuration_update", bInput[0].Get("type").String())
	assert.Equal(t, "enc_fc", bInput[1].Get("encrypted_content").String())
	assert.Equal(t, `["enc_a"]`, bInput[1].Get("encrypted_function_args").Raw)
	assert.Equal(t, "fco_page_1", bInput[2].Get("id").String())
	assert.Equal(t, "codex_apps_open_page", bInput[2].Get("name").String())
	assert.Equal(t, "agent", bInput[2].Get("namespace").String())
	assert.False(t, bInput[2].Get("call_id").Exists(), "bridged output must not synthesize empty call_id: %s", bInput[2].Raw)

	// 3. ApplyCompositeRequest preserves configuration_update, encrypted fields, and tool result metadata.
	roundTrip := &canonical.Request{ClientFormat: canonical.FormatOpenAIResponses}
	require.NoError(t, bridge.ApplyCompositeRequest(roundTrip, comp))
	require.Len(t, roundTrip.Messages, 3)
	assert.Equal(t, canonical.ContentTypeConfigurationUpdate, roundTrip.Messages[0].Content[0].Type)
	assert.Equal(t, "enc_fc", roundTrip.Messages[1].Content[0].ProviderScopedFields["provider.openai.item.encrypted_content"])
	assert.Equal(t, []any{"enc_a"}, roundTrip.Messages[1].Content[0].ProviderScopedFields["provider.openai.item.encrypted_function_args"])
	trBlock := roundTrip.Messages[2].Content[0]
	assert.Equal(t, "fco_page_1", trBlock.ItemID)
	assert.Equal(t, "codex_apps_open_page", trBlock.ProviderScopedFields["provider.openai.item.name"])
	assert.Equal(t, "agent", trBlock.ProviderScopedFields["provider.openai.item.namespace"])

	// 4. Whitespace-only call_id is normalized identically to omitted call_id.
	wsWire := []byte(`{"model":"gpt-5.4","store":false,"input":[` +
		`{"type":"function_call_output","id":"fco_ws_1","call_id":"   ","name":"codex_apps_open_page","namespace":"agent","output":"{\"page_id\":null}"}` +
		`]}`)
	wsDecoded, _, err := codec.DecodeRequest(call, &structure.Wire{Body: wsWire})
	require.NoError(t, err)
	wsReencoded, _, err := codec.EncodeRequest(call, wsDecoded)
	require.NoError(t, err)
	wsItem := gjson.GetBytes(wsReencoded.Body, "input.0")
	assert.Equal(t, "fco_ws_1", wsItem.Get("id").String())
	assert.Equal(t, "codex_apps_open_page", wsItem.Get("name").String())
	assert.Equal(t, "agent", wsItem.Get("namespace").String())
	assert.False(t, wsItem.Get("call_id").Exists(), "whitespace-only call_id must not be re-emitted: %s", wsItem.Raw)
}
