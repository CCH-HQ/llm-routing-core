// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package convert_test

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type streamPBTSpec struct{ codec, endpoint, model string }

var streamPBTSpecs = []streamPBTSpec{
	{"anthropic_messages", "anthropic.conversation.anthropic_messages.create", "claude-sonnet-4-5"},
	{"openai_chat", "openai.conversation.chat_completions.create", "gpt-4o"},
	{"openai_responses", "openai.conversation.responses.create", "gpt-4o"},
	{"google_generate_content", "google.conversation.gemini_generate_content.create", "gemini-2.5-pro"},
	{"google_interactions", "google.conversation.interactions.create", "gemini-2.5-flash"},
	{"google_interactions", "google.conversation.interactions.create~v1", "gemini-2.5-flash"},
}

func TestPropertyConversationStreamCrossCodecLifecycle(t *testing.T) {
	eng := convert.NewDefault()
	rapid.Check(t, func(rt *rapid.T) {
		src := rapid.SampledFrom(streamPBTSpecs).Draw(rt, "src")
		dst := rapid.SampledFrom(streamPBTSpecs).Draw(rt, "dst")
		withReasoning := rapid.Bool().Draw(rt, "reasoning")
		withTools := rapid.Bool().Draw(rt, "tools")
		textA := convPBTStr(rt, "txt_a")
		textB := convPBTStr(rt, "txt_b")
		thought := convPBTStr(rt, "thought")
		inTok := int64(rapid.IntRange(10, 200).Draw(rt, "in_tok"))
		outTok := int64(rapid.IntRange(5, 120).Draw(rt, "out_tok"))

		srcCodec, err := eng.Codec(src.codec)
		if err != nil {
			rt.Fatalf("src codec %s: %v", src.codec, err)
		}
		dstCodec, err := eng.Codec(dst.codec)
		if err != nil {
			rt.Fatalf("dst codec %s: %v", dst.codec, err)
		}

		srcEnc, err := srcCodec.NewStreamEncoder(structure.Call{Model: src.model, Endpoint: src.endpoint, Streaming: true})
		if err != nil {
			rt.Fatalf("src NewStreamEncoder: %v", err)
		}
		events := buildSyntheticStreamEvents(withReasoning, withTools, thought, textA, textB, inTok, outTok)
		var srcFrames []structure.Frame
		for _, ev := range events {
			fs, encErr := srcEnc.Encode(ev)
			if encErr != nil {
				rt.Fatalf("src Encode(%s): %v", ev.Type, encErr)
			}
			srcFrames = append(srcFrames, fs...)
		}
		tail, err := srcEnc.Close()
		if err != nil {
			rt.Fatalf("src Close: %v", err)
		}
		srcFrames = append(srcFrames, tail...)
		if len(srcFrames) == 0 {
			rt.Fatalf("src %s produced 0 frames", src.codec)
		}

		srcDec, err := srcCodec.NewStreamDecoder(structure.Call{Model: src.model, Endpoint: src.endpoint, Streaming: true, ClientCodec: dst.codec})
		if err != nil {
			rt.Fatalf("src NewStreamDecoder: %v", err)
		}
		var midEvents []*composite.StreamEvent
		for _, f := range srcFrames {
			evs, decErr := srcDec.Decode(f)
			if decErr != nil {
				rt.Fatalf("src Decode frame (%s %s): %v", f.Event, f.Data, decErr)
			}
			midEvents = append(midEvents, evs...)
		}
		closedEvs, err := srcDec.Close()
		if err != nil {
			rt.Fatalf("src Close decoder: %v", err)
		}
		midEvents = append(midEvents, closedEvs...)

		dstEnc, err := dstCodec.NewStreamEncoder(structure.Call{Model: dst.model, Endpoint: dst.endpoint, Streaming: true})
		if err != nil {
			rt.Fatalf("dst NewStreamEncoder: %v", err)
		}
		var dstFrames []structure.Frame
		for _, ev := range midEvents {
			fs, encErr := dstEnc.Encode(ev)
			if encErr != nil {
				rt.Fatalf("dst %s Encode(%s): %v", dst.codec, ev.Type, encErr)
			}
			dstFrames = append(dstFrames, fs...)
		}
		dstTail, err := dstEnc.Close()
		if err != nil {
			rt.Fatalf("dst %s Close: %v", dst.codec, err)
		}
		dstFrames = append(dstFrames, dstTail...)
		if len(dstFrames) == 0 {
			rt.Fatalf("dst %s produced 0 frames", dst.codec)
		}
		for i, f := range dstFrames {
			raw := strings.TrimSpace(string(f.Data))
			if raw != "" && raw != "[DONE]" && !gjson.Valid(raw) {
				rt.Fatalf("dst %s frame[%d] invalid JSON: %s", dst.codec, i, raw)
			}
		}

		dstDec, err := dstCodec.NewStreamDecoder(structure.Call{Model: dst.model, Endpoint: dst.endpoint, Streaming: true})
		if err != nil {
			rt.Fatalf("dst NewStreamDecoder: %v", err)
		}
		var finalEvents []*composite.StreamEvent
		for _, f := range dstFrames {
			evs, decErr := dstDec.Decode(f)
			if decErr != nil {
				rt.Fatalf("dst %s Decode(%s): %v", dst.codec, f.Event, decErr)
			}
			finalEvents = append(finalEvents, evs...)
		}
		finalTail, err := dstDec.Close()
		if err != nil {
			rt.Fatalf("dst %s Close decoder: %v", dst.codec, err)
		}
		finalEvents = append(finalEvents, finalTail...)

		var gotText strings.Builder
		var gotCalls int
		var sawFinish bool
		for _, ev := range finalEvents {
			switch ev.Type {
			case v4.LanguageModelStreamPartTypeTextDelta:
				if ev.Delta != nil {
					gotText.WriteString(*ev.Delta)
				}
			case v4.LanguageModelStreamPartTypeToolCall:
				gotCalls++
			case v4.LanguageModelStreamPartTypeFinish:
				sawFinish = true
			}
		}
		if gotText.String() != textA+textB {
			rt.Fatalf("%s -> %s text = %q, want %q", src.codec, dst.codec, gotText.String(), textA+textB)
		}
		if withTools && gotCalls != 2 {
			rt.Fatalf("%s -> %s tool calls = %d, want 2", src.codec, dst.codec, gotCalls)
		}
		if !sawFinish {
			rt.Fatalf("%s -> %s missing finish event", src.codec, dst.codec)
		}
	})
}

func buildSyntheticStreamEvents(withReasoning, withTools bool, thought, textA, textB string, inTok, outTok int64) []*composite.StreamEvent {
	str := func(s string) *string { return &s }
	i64 := func(v int64) *int64 { return &v }
	tot := inTok + outTok
	var out []*composite.StreamEvent
	out = append(out, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{
		Type: v4.LanguageModelStreamPartTypeResponseMetadata, ID: str("resp_pbt_1"), ModelID: str("gpt-4o"),
	}})
	if withReasoning {
		meta := convPBTReasoningMeta()
		out = append(out,
			&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningStart, ID: str("r_0"), ProviderMetadata: meta}},
			&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningDelta, ID: str("r_0"), Delta: str(thought)}},
			&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeReasoningEnd, ID: str("r_0"), ProviderMetadata: meta}},
		)
	}
	out = append(out,
		&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextStart, ID: str("t_0")}},
		&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: str("t_0"), Delta: str(textA)}},
		&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextDelta, ID: str("t_0"), Delta: str(textB)}},
		&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeTextEnd, ID: str("t_0")}},
	)
	unified := v4.LanguageModelFinishReasonUnifiedStop
	if withTools {
		unified = v4.LanguageModelFinishReasonUnifiedToolCalls
		for idx, name := range []string{"lookup_weather", "catalog_books"} {
			cid := "call_pbt_" + string(rune('a'+idx))
			argA, argB := `{"city":`, `"Paris"}`
			full := `{"city":"Paris"}`
			out = append(out,
				&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputStart, ID: str(cid), ToolName: str(name)}},
				&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: str(cid), Delta: str(argA)}},
				&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputDelta, ID: str(cid), Delta: str(argB)}},
				&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolInputEnd, ID: str(cid)}},
				&composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: v4.LanguageModelStreamPartTypeToolCall, ToolCallID: str(cid), ToolName: str(name), Input: str(full)}},
			)
		}
	}
	out = append(out, &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{
		Type:         v4.LanguageModelStreamPartTypeFinish,
		FinishReason: &v4.LanguageModelFinishReason{Unified: unified},
		Usage: &v4.LanguageModelUsage{
			InputTokens:  v4.LanguageModelUsageInputTokens{Total: i64(inTok), NoCache: i64(inTok)},
			OutputTokens: v4.LanguageModelUsageOutputTokens{Total: i64(outTok), Text: i64(outTok)},
		},
	}})
	_ = tot
	return out
}
