// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses_test

import (
	"testing"

	"github.com/tidwall/gjson"

	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestStreamEncodeDecodeCompactionRoundTrip(t *testing.T) {
	c, err := convert.NewDefault().Codec("openai_responses")
	if err != nil {
		t.Fatal(err)
	}
	for _, itemType := range []string{"compaction", "compaction_summary", "context_compaction"} {
		t.Run(itemType, func(t *testing.T) {
			in := []string{
				`{"type":"response.created","response":{"id":"resp_cmp","object":"response","status":"in_progress","model":"gpt-5.4","output":[]}}`,
				`{"type":"response.output_item.added","output_index":0,"item":{"id":"cmp_1","type":"` + itemType + `","encrypted_content":""}}`,
				`{"type":"response.output_item.done","output_index":0,"item":{"id":"cmp_1","type":"` + itemType + `","encrypted_content":"gAAAA_enc","metadata":{"turn":"t1"},"internal_chat_message_metadata_passthrough":{"turn":"t1"},"vendor_extra":{"flag":true}}}`,
				`{"type":"response.completed","response":{"id":"resp_cmp","object":"response","status":"completed","model":"gpt-5.4","output":[{"id":"cmp_1","type":"` + itemType + `","encrypted_content":"gAAAA_enc","metadata":{"turn":"t1"},"internal_chat_message_metadata_passthrough":{"turn":"t1"},"vendor_extra":{"flag":true}}],"usage":{"input_tokens":100,"output_tokens":20,"total_tokens":120}}}`,
			}
			evs := decodeStream(t, "openai_responses", in...)

			var customCount int
			for _, ev := range evs {
				if ev.Type == v4.LanguageModelStreamPartTypeCustom {
					customCount++
				}
			}
			if customCount != 1 {
				t.Fatalf("custom compaction parts = %d, want 1", customCount)
			}

			enc, err := c.NewStreamEncoder(structure.Call{Model: "gpt-5.4", Streaming: true, ClientCodec: "openai_responses"})
			if err != nil {
				t.Fatal(err)
			}
			var out []structure.Frame
			for _, ev := range evs {
				f, err := enc.Encode(ev)
				if err != nil {
					t.Fatalf("Encode(%s): %v", ev.Type, err)
				}
				out = append(out, f...)
			}
			tail, err := enc.Close()
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, tail...)

			var added, done, completed gjson.Result
			for _, f := range out {
				switch gjson.GetBytes(f.Data, "type").String() {
				case "response.output_item.added":
					added = gjson.GetBytes(f.Data, "item")
				case "response.output_item.done":
					done = gjson.GetBytes(f.Data, "item")
				case "response.completed":
					completed = gjson.GetBytes(f.Data, "response")
				}
			}
			if added.Get("type").String() != "compaction" || added.Get("id").String() != "cmp_1" {
				t.Fatalf("added = %s, want compaction cmp_1", added.Raw)
			}
			if done.Get("type").String() != "compaction" || done.Get("id").String() != "cmp_1" ||
				done.Get("encrypted_content").String() != "gAAAA_enc" ||
				done.Get("metadata.turn").String() != "t1" ||
				done.Get("internal_chat_message_metadata_passthrough.turn").String() != "t1" ||
				!done.Get("vendor_extra.flag").Bool() {
				t.Fatalf("done = %s, want full compaction item", done.Raw)
			}
			if len(completed.Get("output").Array()) != 1 ||
				completed.Get("output.0.encrypted_content").String() != "gAAAA_enc" ||
				!completed.Get("output.0.vendor_extra.flag").Bool() {
				t.Fatalf("completed output = %s, want 1 compaction item", completed.Get("output").Raw)
			}
		})
	}
}
