// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

func openedTestSession(t *testing.T) *streamEncoder {
	t.Helper()
	enc := newStreamEncoder()
	enc.SetResponseID("resp_gw_open")
	events, err := enc.OpenStream("gpt-6.1-sol")
	require.NoError(t, err)
	require.Len(t, events, 2)
	return enc
}

func encodedNames(events []protocol.EncodedStreamEvent) []string {
	names := make([]string, 0, len(events))
	for _, evt := range events {
		names = append(names, evt.EventName)
	}
	return names
}

func encodeOne(t *testing.T, enc protocol.StreamEncoder, evt *canonical.StreamEvent) []protocol.EncodedStreamEvent {
	t.Helper()
	events, err := protocol.EncodePreparedStreamEvents(enc, evt)
	require.NoError(t, err)
	return events
}

func TestOpenStreamWritesOpeningEventsOnce(t *testing.T) {
	enc := newStreamEncoder()
	enc.SetResponseID("resp_gw_open")
	enc.SetPreviousResponseID("resp_prev")
	events, err := enc.OpenStream("gpt-6.1-sol")
	require.NoError(t, err)
	require.Equal(t, []string{"response.created", "response.in_progress"}, encodedNames(events))
	for i, evt := range events {
		data := gjson.ParseBytes(evt.Data)
		require.Equal(t, evt.EventName, data.Get("type").String())
		require.EqualValues(t, i, data.Get("sequence_number").Int())
		require.Equal(t, "resp_gw_open", data.Get("response.id").String())
		require.Equal(t, "in_progress", data.Get("response.status").String())
		require.Equal(t, "gpt-6.1-sol", data.Get("response.model").String())
		require.Equal(t, "resp_prev", data.Get("response.previous_response_id").String())
		require.Equal(t, "[]", data.Get("response.output").Raw)
	}

	again, err := enc.OpenStream("gpt-6.1-sol")
	require.NoError(t, err)
	require.Empty(t, again)
}

func TestOpenStreamAfterFirstEventDoesNothing(t *testing.T) {
	enc := newStreamEncoder()
	require.Equal(t, []string{"response.created"}, encodedNames(encodeOne(t, enc, &canonical.StreamEvent{Type: canonical.StreamEventStart, Model: "gpt-6.1-sol"})))

	events, err := enc.OpenStream("gpt-6.1-sol")
	require.NoError(t, err)
	require.Empty(t, events)
	require.False(t, enc.SuppressRawStreamFrame("response.created", nil))
}

func TestOpenedStreamOwnsUpstreamFrames(t *testing.T) {
	enc := openedTestSession(t)

	require.True(t, enc.SuppressRawStreamFrame("response.created", nil))
	require.True(t, enc.SuppressRawStreamFrame("response.queued", nil))
	require.True(t, enc.SuppressRawStreamFrame("", []byte(`{"type":"response.in_progress"}`)))
	require.False(t, enc.SuppressRawStreamFrame("response.output_item.added", nil))
	require.False(t, enc.SuppressRawStreamFrame("response.completed", nil))

	added, _, err := enc.RewriteRawStreamFrame("response.output_item.added",
		[]byte(`{"type":"response.output_item.added","sequence_number":7,"output_index":0,"item":{"id":"cmp_up","type":"compaction","encrypted_content":""}}`))
	require.NoError(t, err)
	require.EqualValues(t, 2, gjson.GetBytes(added, "sequence_number").Int())
	require.Equal(t, "cmp_up", gjson.GetBytes(added, "item.id").String())
	enc.ObserveRawStreamFrame("response.output_item.added", added)

	// An upstream response id seen on the wire never replaces the session's.
	enc.ObserveRawStreamFrame("response.created", []byte(`{"type":"response.created","response":{"id":"resp_upstream"}}`))
	require.Equal(t, "resp_gw_open", enc.responseID)

	completed, _, err := enc.RewriteRawStreamFrame("response.completed",
		[]byte(`{"type":"response.completed","sequence_number":9,"response":{"id":"resp_upstream","object":"response","status":"completed","output":[{"id":"cmp_up","type":"compaction","encrypted_content":"blob"}],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`))
	require.NoError(t, err)
	require.EqualValues(t, 3, gjson.GetBytes(completed, "sequence_number").Int())
	require.Equal(t, "resp_gw_open", gjson.GetBytes(completed, "response.id").String())
	require.Equal(t, "blob", gjson.GetBytes(completed, "response.output.0.encrypted_content").String())
}

func TestOpenedStreamPassesDecodedPassthroughFrames(t *testing.T) {
	enc := openedTestSession(t)
	raw := func(eventType, data string) *canonical.StreamEvent {
		return &canonical.StreamEvent{Type: canonical.StreamEventPing, SourceProtocol: "openairesponses", RawEventType: eventType, RawData: []byte(data)}
	}
	require.Empty(t, encodeOne(t, enc, raw("response.created", `{"type":"response.created","sequence_number":0,"response":{"id":"resp_up","status":"in_progress","output":[]}}`)))
	require.Empty(t, encodeOne(t, enc, raw("response.in_progress", `{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_up","status":"in_progress","output":[]}}`)))

	compacting := encodeOne(t, enc, raw("response.compaction.compacting", `{"type":"response.compaction.compacting","sequence_number":2}`))
	require.Equal(t, []string{"response.compaction.compacting"}, encodedNames(compacting))
	require.EqualValues(t, 2, gjson.GetBytes(compacting[0].Data, "sequence_number").Int())
}

func TestOpenedStreamContinuesDecodedEvents(t *testing.T) {
	enc := openedTestSession(t)

	require.Empty(t, encodeOne(t, enc, &canonical.StreamEvent{Type: canonical.StreamEventStart, SourceProtocol: canonical.StreamSourceGateway, Model: "gpt-6.1-sol"}))
	items := encodeOne(t, enc, &canonical.StreamEvent{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, ProviderItems: []canonical.ContentBlock{{
		Type: canonical.ContentTypeCompaction, ItemID: "cmp_1", Compaction: &canonical.CompactionContent{EncryptedContent: "cchpcmp1_blob"},
	}}})
	require.Equal(t, []string{"response.output_item.added", "response.output_item.done"}, encodedNames(items))
	require.EqualValues(t, 2, gjson.GetBytes(items[0].Data, "sequence_number").Int())
	require.EqualValues(t, 3, gjson.GetBytes(items[1].Data, "sequence_number").Int())

	done := encodeOne(t, enc, &canonical.StreamEvent{Type: canonical.StreamEventDone, SourceProtocol: canonical.StreamSourceGateway,
		Usage: &canonical.Usage{InputTokens: 1200, OutputTokens: 300}, Delta: &canonical.StreamDelta{StopReason: canonical.StopReasonEnd}})
	require.Equal(t, []string{"response.completed"}, encodedNames(done))
	require.EqualValues(t, 4, gjson.GetBytes(done[0].Data, "sequence_number").Int())
	require.Equal(t, "resp_gw_open", gjson.GetBytes(done[0].Data, "response.id").String())
	require.Equal(t, "cchpcmp1_blob", gjson.GetBytes(done[0].Data, "response.output.0.encrypted_content").String())
}

func TestStreamProgressRepeatsInProgressUntilOutput(t *testing.T) {
	enc := newStreamEncoder()
	none, err := enc.StreamProgress()
	require.NoError(t, err)
	require.Empty(t, none, "a session that was not opened has no progress events")

	enc.SetResponseID("resp_gw_open")
	_, err = enc.OpenStream("gpt-6.1-sol")
	require.NoError(t, err)
	for want := int64(2); want <= 3; want++ {
		progress, err := enc.StreamProgress()
		require.NoError(t, err)
		require.Equal(t, []string{"response.in_progress"}, encodedNames(progress))
		data := gjson.ParseBytes(progress[0].Data)
		require.Equal(t, want, data.Get("sequence_number").Int())
		require.Equal(t, "resp_gw_open", data.Get("response.id").String())
		require.Equal(t, "[]", data.Get("response.output").Raw)
	}

	encodeOne(t, enc, &canonical.StreamEvent{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, ProviderItems: []canonical.ContentBlock{{
		Type: canonical.ContentTypeCompaction, ItemID: "cmp_1", Compaction: &canonical.CompactionContent{EncryptedContent: "blob"},
	}}})
	after, err := enc.StreamProgress()
	require.NoError(t, err)
	require.Empty(t, after, "no in-progress event once output started")
}

func TestOpenedStreamFailsOnTheOpenedResponse(t *testing.T) {
	enc := openedTestSession(t)
	_, err := enc.StreamProgress()
	require.NoError(t, err)

	failed := encodeOne(t, enc, &canonical.StreamEvent{Type: canonical.StreamEventError, Error: &canonical.StreamError{
		Type: "invalid_request_error", Code: "context_length_exceeded", Message: "Your input exceeds the context window of this model.",
	}})
	require.Equal(t, []string{"response.failed"}, encodedNames(failed))
	data := gjson.ParseBytes(failed[0].Data)
	require.EqualValues(t, 3, data.Get("sequence_number").Int())
	require.Equal(t, "resp_gw_open", data.Get("response.id").String())
	require.Equal(t, "failed", data.Get("response.status").String())
	require.Equal(t, "context_length_exceeded", data.Get("response.error.code").String())
	require.Equal(t, "Your input exceeds the context window of this model.", data.Get("response.error.message").String())
}

func TestUnopenedStreamLeavesUpstreamFramesAlone(t *testing.T) {
	enc := newStreamEncoder()
	enc.SetResponseID("resp_gw")
	frame := []byte(`{"type":"response.created","sequence_number":0,"response":{"id":"resp_up","status":"in_progress","output":[]}}`)
	out, _, err := enc.RewriteRawStreamFrame("response.created", frame)
	require.NoError(t, err)
	require.JSONEq(t, string(frame), string(out))
	require.False(t, enc.SuppressRawStreamFrame("response.created", frame))
}
