// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

const finishPartJSON = `{"type":"finish","finishReason":{"unified":"stop"},
  "usage":{"inputTokens":{"total":9},"outputTokens":{"total":4}},
  "ext":{"UsageExtension":{"audioInputTokens":2},"StreamPosition":{"sequenceNumber":7}}}`

func TestStreamEvent_JSON(t *testing.T) {
	var e StreamEvent
	if err := json.Unmarshal([]byte(finishPartJSON), &e); err != nil {
		t.Fatal(err)
	}
	if e.Type != v4.LanguageModelStreamPartTypeFinish || *e.Ext.UsageExtension.AudioInputTokens != 2 {
		t.Fatalf("decoded: %+v", e)
	}
	e.WireReceivedAt = time.Unix(1, 0)
	e.RawEventType = "message_delta"
	e.RawData = json.RawMessage(`{"secret":1}`)
	e.RawFrame = []byte("data: x\n\n")
	e.RawFrameSibling = true
	e.UsageSemantics = UsageCumulativeSnapshot
	e.UsageDelta = &Usage{Ext: ext.UsageExtension{WebSearchCalls: ptr[int64](1)}}
	e.ToolNamespace = "artifact_session"
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(&e)
	if err != nil {
		t.Fatal(err)
	}
	semanticJSONEqual(t, []byte(finishPartJSON), out)

	u, ok := e.Usage()
	if !ok || *u.Tokens.InputTokens.Total != 9 || *u.Ext.AudioInputTokens != 2 {
		t.Fatalf("Usage: %+v", u)
	}
	var plain StreamEvent
	if _, ok := plain.Usage(); ok {
		t.Fatal("a part without usage reports usage")
	}
	plain.SetUsage(u)
	if *plain.LanguageModelStreamPart.Usage.OutputTokens.Total != 4 || *plain.Ext.UsageExtension.AudioInputTokens != 2 {
		t.Fatalf("SetUsage: %+v", plain)
	}

	c := e.Clone()
	c.RawFrame[0] = 'X'
	c.UsageDelta.Ext.WebSearchCalls = ptr[int64](5)
	*c.Ext.StreamPosition.SequenceNumber = 1
	if e.RawFrame[0] == 'X' || *e.UsageDelta.Ext.WebSearchCalls != 1 || *e.Ext.StreamPosition.SequenceNumber != 7 {
		t.Fatal("Clone shares state with the original")
	}
	if !c.WireReceivedAt.Equal(e.WireReceivedAt) || !c.RawFrameSibling || c.ToolNamespace != "artifact_session" {
		t.Fatal("Clone lost shell fields")
	}
}
