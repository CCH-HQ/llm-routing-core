// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestToolResultTextBlocksJoinedWithNewline(t *testing.T) {
	codec, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	body := `{"model":"claude-sonnet-4-5","max_tokens":64,"messages":[` +
		`{"role":"user","content":[{"type":"text","text":"q"}]},` +
		`{"role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":[` +
		`{"type":"text","text":"line one"},{"type":"text","text":"line two"},{"type":"text","text":"line three"}]}]}]}`
	req, _, err := codec.DecodeRequest(structure.Call{Model: "claude-sonnet-4-5", ClientCodec: "anthropic_messages"}, &structure.Wire{Body: []byte(body)})
	if err != nil {
		t.Fatal(err)
	}
	var output string
	for _, m := range req.Language.Prompt {
		for _, p := range m.Tool {
			if p.Output != nil {
				output = string(p.Output.Value)
			}
		}
	}
	if want := `"line one\nline two\nline three"`; output != want {
		t.Fatalf("tool result output = %s, want %s", output, want)
	}
}

func TestStreamEncoderPreservesSignatureOnlyThinkingBlock(t *testing.T) {
	codec, err := convert.NewDefault().Codec("anthropic_messages")
	if err != nil {
		t.Fatal(err)
	}
	enc, err := codec.NewStreamEncoder(structure.Call{Model: "claude-sonnet-4-5", Streaming: true})
	if err != nil {
		t.Fatal(err)
	}
	meta := map[string]json.RawMessage{"anthropic": json.RawMessage(`{"signature":"sig_omitted_1"}`)}
	stop := v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedStop}
	events := []*composite.StreamEvent{
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeStreamStart}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningStart, ID: structure.Ptr("r_1"), ProviderMetadata: meta}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningEnd, ID: structure.Ptr("r_1")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextStart, ID: structure.Ptr("t_1")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: structure.Ptr("t_1"), Delta: structure.Ptr("done")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextEnd, ID: structure.Ptr("t_1")}},
		{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeFinish, FinishReason: &stop}},
	}
	var out strings.Builder
	for _, evt := range events {
		frames, err := enc.Encode(evt)
		if err != nil {
			t.Fatalf("encode %s: %v", evt.Type, err)
		}
		for _, f := range frames {
			out.WriteString(f.Event + ": " + string(f.Data) + "\n")
		}
	}
	frames, err := enc.Close()
	if err != nil {
		t.Fatalf("close: %v", err)
	}
	for _, f := range frames {
		out.WriteString(f.Event + ": " + string(f.Data) + "\n")
	}
	got := out.String()
	if !strings.Contains(got, `"signature":"","thinking":"","type":"thinking"`) || !strings.Contains(got, `"signature":"sig_omitted_1","type":"signature_delta"`) {
		t.Fatalf("stream output lost omitted thinking block or signature:\n%s", got)
	}
}
