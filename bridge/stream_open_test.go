// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

// An opened bridge session hands the stream to the wrapped Responses encoder: the decoded upstream compaction
// continues the opening events' response id and sequence, and the upstream's own opening events are not repeated.
func TestBridgeOpenedResponsesStreamKeepsOpeningIdentity(t *testing.T) {
	bound := bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create")
	dec := bound.NewStreamDecoder()
	enc := bound.NewStreamEncoder()
	enc.(interface{ SetResponseID(string) }).SetResponseID("resp_cchp_open")

	opener, ok := enc.(protocol.StreamOpener)
	if !ok {
		t.Fatalf("bridge stream encoder %T does not open streams", enc)
	}
	opening, err := opener.OpenStream("gpt-5.4")
	if err != nil {
		t.Fatalf("OpenStream: %v", err)
	}
	progress, err := opener.StreamProgress()
	if err != nil {
		t.Fatalf("StreamProgress: %v", err)
	}
	encoded := append(append([]protocol.EncodedStreamEvent(nil), opening...), progress...)

	compactionItem := `{"id":"cmp_1","type":"compaction","encrypted_content":"gAAAA_compaction_blob"}`
	for _, f := range []struct{ ev, data string }{
		{"response.created", `{"type":"response.created","sequence_number":0,"response":{"id":"resp_up","object":"response","status":"in_progress","model":"gpt-5.4","output":[]}}`},
		{"response.in_progress", `{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_up","object":"response","status":"in_progress","model":"gpt-5.4","output":[]}}`},
		{"response.output_item.added", `{"type":"response.output_item.added","sequence_number":2,"output_index":0,"item":{"id":"cmp_1","type":"compaction","encrypted_content":""}}`},
		{"response.output_item.done", `{"type":"response.output_item.done","sequence_number":3,"output_index":0,"item":` + compactionItem + `}`},
		{"response.completed", `{"type":"response.completed","sequence_number":4,"response":{"id":"resp_up","object":"response","status":"completed","model":"gpt-5.4","output":[` + compactionItem + `],"usage":{"input_tokens":400000,"output_tokens":1200,"total_tokens":401200}}}`},
	} {
		events, err := dec.DecodeStreamEvent(f.ev, []byte(f.data))
		if err != nil {
			t.Fatalf("DecodeStreamEvent(%s): %v", f.ev, err)
		}
		for _, evt := range events {
			prepared, err := enc.PrepareStreamEvents(evt)
			if err != nil {
				t.Fatalf("PrepareStreamEvents(%s): %v", evt.Type, err)
			}
			encoded = append(encoded, prepared.Events()...)
			prepared.Commit()
		}
	}

	var types []string
	compactions := 0
	for i, e := range encoded {
		data := gjson.ParseBytes(e.Data)
		types = append(types, data.Get("type").String())
		if got := data.Get("sequence_number").Int(); got != int64(i) {
			t.Fatalf("event %d (%s) sequence_number = %d, want %d; events=%v", i, types[i], got, i, types)
		}
		if id := data.Get("response.id"); id.Exists() && id.String() != "resp_cchp_open" {
			t.Fatalf("event %d (%s) response.id = %q, want the opened id", i, types[i], id.String())
		}
		if types[i] == "response.output_item.done" && data.Get("item.type").String() == "compaction" &&
			data.Get("item.encrypted_content").String() == "gAAAA_compaction_blob" {
			compactions++
		}
	}
	if types[0] != "response.created" || types[1] != "response.in_progress" || types[2] != "response.in_progress" {
		t.Fatalf("stream does not start with the opening and progress events: %v", types)
	}
	for _, typ := range types[3:] {
		if typ == "response.created" || typ == "response.in_progress" {
			t.Fatalf("upstream opening event repeated after the opening: %v", types)
		}
	}
	if compactions != 1 || types[len(types)-1] != "response.completed" {
		t.Fatalf("stream = %v (compaction items %d), want one compaction item then response.completed", types, compactions)
	}

	// The opened bridge stays on the wrapped encoder: a canonical start does not reach its own conversion encoder.
	if more, err := enc.PrepareStreamEvents(&canonical.StreamEvent{Type: canonical.StreamEventStart, Model: "gpt-5.4"}); err != nil || len(more.Events()) != 0 {
		t.Fatalf("start after the opening = %v, %v; want nothing", more, err)
	}
}
