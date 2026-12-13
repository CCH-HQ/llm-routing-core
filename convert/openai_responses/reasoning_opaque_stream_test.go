// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openairesponses_test

import (
	"encoding/json"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestStreamEncodesReasoningItemWithOnlyEncryptedContent(t *testing.T) {
	enc, err := codec(t).NewStreamEncoder(structure.Call{Model: "m", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	part := func(p v4.LanguageModelStreamPart) *composite.StreamEvent {
		return &composite.StreamEvent{LanguageModelStreamPart: p}
	}
	started := map[string]json.RawMessage{"openai": json.RawMessage(`{"itemId":"rs_lamp"}`)}
	ended := map[string]json.RawMessage{"openai": json.RawMessage(`{"reasoningEncryptedContent":"sealed-teapot","itemId":"rs_lamp"}`)}
	events := []*composite.StreamEvent{
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningStart, ID: structure.Ptr("reasoning-rs_lamp"), ProviderMetadata: started}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningEnd, ID: structure.Ptr("reasoning-rs_lamp"), ProviderMetadata: ended}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextStart, ID: structure.Ptr("1")}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("1"), Delta: structure.Ptr("The lamp is on.")}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextEnd, ID: structure.Ptr("1")}),
		part(v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}}),
	}
	var frames []gjson.Result
	for _, ev := range events {
		fs, err := enc.Encode(ev)
		if err != nil {
			t.Fatalf("encode %s: %v", ev.Type, err)
		}
		for _, f := range fs {
			frames = append(frames, gjson.ParseBytes(f.Data))
		}
	}
	const item = `{"encrypted_content":"sealed-teapot","id":"rs_lamp","summary":[],"type":"reasoning"}`
	var added, done, completed gjson.Result
	for _, f := range frames {
		switch typ := f.Get("type").String(); {
		case typ == "response.output_item.added" && f.Get("item.type").String() == "reasoning":
			added = f
		case typ == "response.output_item.done" && f.Get("item.type").String() == "reasoning":
			done = f
		case typ == "response.completed":
			completed = f
		case typ == "response.reasoning_summary_part.added", typ == "response.reasoning_summary_text.delta",
			typ == "response.reasoning_summary_text.done", typ == "response.reasoning_summary_part.done":
			t.Fatalf("a reasoning item without a summary must not produce summary events: %s", f.Raw)
		}
	}
	if added.Get("item").Raw != item || added.Get("output_index").Int() != 0 {
		t.Fatalf("output_item.added = %s", added.Raw)
	}
	if done.Get("item").Raw != item || done.Get("output_index").Int() != 0 {
		t.Fatalf("output_item.done = %s", done.Raw)
	}
	output := completed.Get("response.output")
	if got := output.Get("#.type").Raw; got != `["reasoning","message"]` {
		t.Fatalf("completed output types = %s: %s", got, completed.Raw)
	}
	if output.Get("0").Raw != item {
		t.Fatalf("completed reasoning item = %s", output.Get("0").Raw)
	}
	if output.Get("1.content.0.text").String() != "The lamp is on." {
		t.Fatalf("completed message = %s", output.Get("1").Raw)
	}
}

func TestStreamSkipsReasoningWithoutTextAndPayload(t *testing.T) {
	enc, err := codec(t).NewStreamEncoder(structure.Call{Model: "m", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []v4.LanguageModelStreamPartType{v4.LanguageModelStreamPartTypeReasoningStart, v4.LanguageModelStreamPartTypeReasoningEnd} {
		fs, err := enc.Encode(&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: typ, ID: structure.Ptr("reasoning-1")}})
		if err != nil {
			t.Fatalf("encode %s: %v", typ, err)
		}
		for _, f := range fs {
			if gjson.GetBytes(f.Data, "item.type").String() == "reasoning" {
				t.Fatalf("unexpected reasoning item: %s", f.Data)
			}
		}
	}
}
