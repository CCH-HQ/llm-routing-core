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

func TestBridgeOpenAIResponsesCompactionStreamRoundTrip(t *testing.T) {
	bound := bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create")

	for _, itemType := range []string{"compaction", "compaction_summary", "context_compaction"} {
		t.Run(itemType, func(t *testing.T) {
			dec := bound.NewStreamDecoder()
			enc := bound.NewStreamEncoder()
			if setter, ok := enc.(interface{ SetResponseID(string) }); ok {
				setter.SetResponseID("resp_cchp_cmp")
			}
			if setter, ok := enc.(interface{ SetPreviousResponseID(string) }); ok {
				setter.SetPreviousResponseID("resp_cchp_prev")
			}

			compactionItem := `{"id":"cmp_1","type":"` + itemType + `","encrypted_content":"gAAAA_compaction_blob","metadata":{"turn_id":"turn-3"},"internal_chat_message_metadata_passthrough":{"turn_id":"turn-3"}}`
			upstreamFrames := []struct {
				ev   string
				data string
			}{
				{"response.created", `{"type":"response.created","sequence_number":0,"response":{"id":"resp_up","object":"response","status":"in_progress","model":"gpt-5.4","output":[]}}`},
				{"response.in_progress", `{"type":"response.in_progress","sequence_number":1,"response":{"id":"resp_up","object":"response","status":"in_progress","model":"gpt-5.4","output":[]}}`},
				{"response.compaction.compacting", `{"type":"response.compaction.compacting","sequence_number":2}`},
				{"response.output_item.added", `{"type":"response.output_item.added","sequence_number":3,"output_index":0,"item":{"id":"cmp_1","type":"` + itemType + `","encrypted_content":""}}`},
				{"response.output_item.done", `{"type":"response.output_item.done","sequence_number":4,"output_index":0,"item":` + compactionItem + `}`},
				{"response.completed", `{"type":"response.completed","sequence_number":5,"response":{"id":"resp_up","object":"response","status":"completed","model":"gpt-5.4","output":[` + compactionItem + `],"usage":{"input_tokens":400000,"output_tokens":1200,"total_tokens":401200}}}`},
			}

			var decoded []*canonical.StreamEvent
			for _, f := range upstreamFrames {
				evs, err := dec.DecodeStreamEvent(f.ev, []byte(f.data))
				if err != nil {
					t.Fatalf("DecodeStreamEvent(%s): %v", f.ev, err)
				}
				decoded = append(decoded, evs...)
			}

			var compactionEvts []*canonical.StreamEvent
			for _, evt := range decoded {
				if evt.Type == canonical.StreamEventDelta && len(evt.ProviderItems) > 0 {
					compactionEvts = append(compactionEvts, evt)
				}
			}
			if len(compactionEvts) != 1 {
				t.Fatalf("decoded compaction delta events = %d, want 1 (all decoded: %+v)", len(compactionEvts), decoded)
			}
			block := compactionEvts[0].ProviderItems[0]
			if block.Type != canonical.ContentTypeCompaction || block.ItemID != "cmp_1" || block.Compaction == nil || block.Compaction.EncryptedContent != "gAAAA_compaction_blob" {
				t.Fatalf("decoded compaction block = %+v", block)
			}
			if isMetadataOnly(compactionEvts[0]) {
				t.Fatal("compaction event carrying ProviderItems must not be treated as metadata-only")
			}

			var encoded []protocol.EncodedStreamEvent
			for _, evt := range decoded {
				prepared, err := enc.PrepareStreamEvents(evt)
				if err != nil {
					t.Fatalf("PrepareStreamEvents(%s): %v", evt.Type, err)
				}
				encoded = append(encoded, prepared.Events()...)
				prepared.Commit()
			}

			var (
				addedItem     gjson.Result
				doneItem      gjson.Result
				completedResp gjson.Result
			)
			for _, f := range encoded {
				typ := gjson.GetBytes(f.Data, "type").String()
				switch typ {
				case "response.output_item.added":
					addedItem = gjson.GetBytes(f.Data, "item")
				case "response.output_item.done":
					doneItem = gjson.GetBytes(f.Data, "item")
				case "response.completed":
					completedResp = gjson.GetBytes(f.Data, "response")
				}
			}
			if !addedItem.IsObject() || addedItem.Get("type").String() != "compaction" || addedItem.Get("id").String() != "cmp_1" {
				t.Fatalf("encoded response.output_item.added item = %s, want compaction cmp_1", addedItem.Raw)
			}
			if !doneItem.IsObject() || doneItem.Get("type").String() != "compaction" ||
				doneItem.Get("id").String() != "cmp_1" ||
				doneItem.Get("encrypted_content").String() != "gAAAA_compaction_blob" ||
				doneItem.Get("metadata.turn_id").String() != "turn-3" ||
				doneItem.Get("internal_chat_message_metadata_passthrough.turn_id").String() != "turn-3" {
				t.Fatalf("encoded response.output_item.done item = %s, want complete compaction item", doneItem.Raw)
			}
			if !completedResp.IsObject() {
				t.Fatalf("missing response.completed frame in %+v", encoded)
			}
			output := completedResp.Get("output").Array()
			if len(output) != 1 {
				t.Fatalf("response.completed.response.output len = %d (%s), want 1", len(output), completedResp.Get("output").Raw)
			}
			if output[0].Get("type").String() != "compaction" ||
				output[0].Get("id").String() != "cmp_1" ||
				output[0].Get("encrypted_content").String() != "gAAAA_compaction_blob" ||
				output[0].Get("metadata.turn_id").String() != "turn-3" ||
				output[0].Get("internal_chat_message_metadata_passthrough.turn_id").String() != "turn-3" {
				t.Fatalf("response.completed.response.output[0] = %s, want complete compaction item", output[0].Raw)
			}
			if completedResp.Get("id").String() != "resp_cchp_cmp" || completedResp.Get("previous_response_id").String() != "resp_cchp_prev" {
				t.Fatalf("completed identity = id=%q prev=%q", completedResp.Get("id").String(), completedResp.Get("previous_response_id").String())
			}
		})
	}
}

func TestBridgeOpenAIResponsesCompactionOnlyInCompleted(t *testing.T) {
	bound := bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create")
	dec := bound.NewStreamDecoder()
	enc := bound.NewStreamEncoder()

	upstreamFrames := []struct {
		ev   string
		data string
	}{
		{"response.created", `{"type":"response.created","sequence_number":0,"response":{"id":"resp_up","object":"response","status":"in_progress","model":"gpt-5.4","output":[]}}`},
		{"response.output_item.added", `{"type":"response.output_item.added","sequence_number":1,"output_index":0,"item":{"id":"cmp_only_done","type":"compaction","encrypted_content":""}}`},
		{"response.completed", `{"type":"response.completed","sequence_number":2,"response":{"id":"resp_up","object":"response","status":"completed","model":"gpt-5.4","output":[{"id":"cmp_only_done","type":"compaction","encrypted_content":"gAAAA_from_completed"}],"usage":{"input_tokens":100,"output_tokens":20,"total_tokens":120}}}`},
	}

	var encoded []protocol.EncodedStreamEvent
	for _, f := range upstreamFrames {
		evs, err := dec.DecodeStreamEvent(f.ev, []byte(f.data))
		if err != nil {
			t.Fatalf("DecodeStreamEvent(%s): %v", f.ev, err)
		}
		for _, evt := range evs {
			prepared, err := enc.PrepareStreamEvents(evt)
			if err != nil {
				t.Fatalf("PrepareStreamEvents(%s): %v", evt.Type, err)
			}
			encoded = append(encoded, prepared.Events()...)
			prepared.Commit()
		}
	}

	var completedOutput gjson.Result
	for _, f := range encoded {
		if gjson.GetBytes(f.Data, "type").String() == "response.completed" {
			completedOutput = gjson.GetBytes(f.Data, "response.output")
		}
	}
	if len(completedOutput.Array()) != 1 || completedOutput.Get("0.encrypted_content").String() != "gAAAA_from_completed" {
		t.Fatalf("response.completed output = %s, want compaction item from completed", completedOutput.Raw)
	}
}
