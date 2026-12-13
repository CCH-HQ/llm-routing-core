package openairesponses

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func TestStreamEncoderWritesCompactionItems(t *testing.T) {
	encoder := NewAdapter().NewStreamEncoder()
	var names []string
	var datas []string
	encode := func(evt *canonical.StreamEvent) {
		t.Helper()
		events, err := protocol.EncodePreparedStreamEvents(encoder, evt)
		require.NoError(t, err)
		for _, e := range events {
			names = append(names, e.EventName)
			datas = append(datas, string(e.Data))
		}
	}
	encode(&canonical.StreamEvent{Type: canonical.StreamEventStart, SourceProtocol: canonical.StreamSourceGateway, Model: "gpt-6.1-sol"})
	encode(&canonical.StreamEvent{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, ProviderItems: []canonical.ContentBlock{{
		Type: canonical.ContentTypeCompaction, ItemID: "cmp_1", Compaction: &canonical.CompactionContent{EncryptedContent: "cchpcmp1_blob"},
	}}})
	encode(&canonical.StreamEvent{Type: canonical.StreamEventDone, SourceProtocol: canonical.StreamSourceGateway,
		Usage: &canonical.Usage{InputTokens: 1200, OutputTokens: 300}, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonEnd}})

	require.Equal(t, []string{"response.created", "response.output_item.added", "response.output_item.done", "response.completed"}, names)
	require.Equal(t, "compaction", gjson.Get(datas[1], "item.type").String())
	require.Equal(t, "", gjson.Get(datas[1], "item.encrypted_content").String())
	require.Equal(t, `{"id":"cmp_1","type":"compaction","encrypted_content":"cchpcmp1_blob"}`, gjson.Get(datas[2], "item").Raw)
	require.Equal(t, gjson.Get(datas[1], "output_index").Int(), gjson.Get(datas[2], "output_index").Int())
	completed := gjson.Get(datas[3], "response")
	require.Equal(t, "completed", completed.Get("status").String())
	require.Equal(t, `[{"id":"cmp_1","type":"compaction","encrypted_content":"cchpcmp1_blob"}]`, completed.Get("output").Raw)
	require.EqualValues(t, 1200, completed.Get("usage.input_tokens").Int())
	require.EqualValues(t, 300, completed.Get("usage.output_tokens").Int())
	require.EqualValues(t, 1500, completed.Get("usage.total_tokens").Int())
	require.NotEmpty(t, completed.Get("id").String())
}
