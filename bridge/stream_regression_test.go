// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/anthropic"
	"github.com/CCH-HQ/llm-routing-core/protocol/bedrockconverse"
	"github.com/CCH-HQ/llm-routing-core/protocol/openairesponses"
)

func TestBridgeBedrockStreamMetadataBeforeMessageStopKeepsDoneAndStopReason(t *testing.T) {
	bedIn := bindTo(t, bedrockconverse.NewAdapter(), "amazon_bedrock.conversation.converse.create")
	dec := bedIn.NewStreamDecoder()

	var all []*canonical.StreamEvent
	for _, f := range []struct {
		ev   string
		data string
	}{
		{"messageStart", `{"role":"assistant"}`},
		{"contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"hello"}}`},
		{"contentBlockStop", `{"contentBlockIndex":0}`},
		{"metadata", `{"usage":{"inputTokens":11,"outputTokens":4,"totalTokens":15}}`},
		{"messageStop", `{"stopReason":"max_tokens"}`},
	} {
		evs, err := dec.DecodeStreamEvent(f.ev, []byte(f.data))
		if err != nil {
			t.Fatalf("DecodeStreamEvent(%s): %v", f.ev, err)
		}
		all = append(all, evs...)
	}

	var doneEvt *canonical.StreamEvent
	for _, ev := range all {
		if ev.Type == canonical.StreamEventDone {
			doneEvt = ev
		}
	}
	if doneEvt == nil {
		t.Fatalf("missing StreamEventDone when metadata arrived before messageStop: %+v", all)
	}
	if doneEvt.FinishReason != string(canonical.StopReasonMaxTokens) {
		t.Fatalf("FinishReason = %q, want %q", doneEvt.FinishReason, canonical.StopReasonMaxTokens)
	}
	if doneEvt.Usage == nil || doneEvt.Usage.InputTokens != 11 || doneEvt.Usage.OutputTokens != 4 {
		t.Fatalf("Usage = %+v, want input=11 output=4", doneEvt.Usage)
	}
}

func TestBridgeStreamEncoderMarksTruncatedToolCallInterrupted(t *testing.T) {
	anthOut := bindTo(t, anthropic.NewAdapter(), "anthropic.conversation.anthropic_messages.create")
	anthEnc := anthOut.NewStreamEncoder()

	respOut := bindTo(t, openairesponses.NewAdapter(), "openai.conversation.responses.create")
	respEnc := respOut.NewStreamEncoder()

	stream := []*canonical.StreamEvent{
		{Type: canonical.StreamEventStart, ResponseID: "resp_cut", Model: "claude-sonnet-4-5"},
		{
			Type: canonical.StreamEventDelta,
			ToolCallDelta: []canonical.ToolCallDelta{{
				ID:        "call_cut",
				Name:      "lookup",
				Arguments: `{"query":"unclosed`,
			}},
		},
		{
			Type:         canonical.StreamEventDone,
			FinishReason: string(canonical.StopReasonMaxTokens),
			Delta:        &canonical.StreamDelta{StopReason: canonical.StopReasonMaxTokens},
			Usage:        &canonical.Usage{InputTokens: 10, OutputTokens: 20},
		},
	}

	var anthWire strings.Builder
	var respFrames []protocol.EncodedStreamEvent
	for _, ev := range stream {
		pAnth, err := anthEnc.PrepareStreamEvents(ev)
		if err != nil {
			t.Fatalf("anthropic PrepareStreamEvents: %v", err)
		}
		for _, f := range pAnth.Events() {
			anthWire.Write(f.Data)
			anthWire.WriteByte('\n')
		}

		pResp, err := respEnc.PrepareStreamEvents(ev)
		if err != nil {
			t.Fatalf("responses PrepareStreamEvents: %v", err)
		}
		respFrames = append(respFrames, pResp.Events()...)
	}

	if strings.Contains(anthWire.String(), `"type":"tool_use"`) {
		t.Fatalf("truncated tool call must not fabricate completed Anthropic tool_use block:\n%s", anthWire.String())
	}

	var toolDoneStatus string
	for _, f := range respFrames {
		if gjson.GetBytes(f.Data, "type").String() == "response.output_item.done" &&
			gjson.GetBytes(f.Data, "item.type").String() == "function_call" {
			toolDoneStatus = gjson.GetBytes(f.Data, "item.status").String()
		}
	}
	if toolDoneStatus != "incomplete" {
		t.Fatalf("responses function_call status = %q, want incomplete", toolDoneStatus)
	}
}
