// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package composite

import (
	"encoding/json"
	"reflect"
	"testing"
)

const languageRequestJSON = `{
  "prompt": [
    {"role": "system", "content": "be terse", "ext": {"SystemBlock": {"text": "be terse", "carrier": "anthropic_system", "sourceIndex": 0}}},
    {"role": "user", "content": [
      {"type": "text", "text": "describe <this> & that 图片 😀"},
      {"type": "file", "mediaType": "image/png", "data": {"type": "url", "url": "https://example.com/a.png"}}
    ], "ext": {"MessageSource": {"sourceRole": "developer", "sourceCodec": "openai_chat"}}},
    {"role": "assistant", "content": [
      {"type": "reasoning", "text": "thinking", "ext": {"ReasoningSignature": {"sourceCodec": "anthropic_messages", "signature": "sig"}}},
      {"type": "reasoning-file", "mediaType": "image/png", "data": {"type": "data", "data": "iVBORw0K"}},
      {"type": "text", "text": "see https://example.com", "ext": {"Citation": [{"url": "https://example.com", "anchor": {"start": 4, "end": 23}}]}},
      {"type": "file", "mediaType": "text/plain", "data": {"type": "text", "text": "inline"}},
      {"type": "tool-call", "toolCallId": "call_1", "toolName": "search", "input": {"q": "go", "limit": 5}, "providerExecuted": true,
       "ext": {"ServerToolCall": {"id": "call_1", "kind": "web_search", "executedBy": "upstream"}}}
    ]},
    {"role": "tool", "content": [
      {"type": "tool-result", "toolCallId": "call_1", "toolName": "search", "output": {"type": "content", "value": [
        {"type": "text", "text": "found"},
        {"type": "file", "mediaType": "image/png", "data": {"type": "reference", "reference": {"openai": "file_1"}}}
      ]}},
      {"type": "tool-approval-response", "approvalId": "ap_1", "approved": false, "reason": "no"}
    ]}
  ],
  "maxOutputTokens": 256,
  "temperature": 0.5,
  "stopSequences": ["END"],
  "tools": [{"type": "function", "name": "search", "inputSchema": {"type": "object"}}],
  "providerOptions": {"anthropic": {"thinking": {"type": "enabled"}}},
  "ext": {
    "ReasoningConfig": {"effort": "max", "budgetTokens": 2048},
    "MultiChoiceRequest": {"n": 2, "wireField": "n"},
    "GatewayFacts": {"serviceTier": "priority", "metadata": {"k": "v"}},
    "ClientCallback": {"url": "https://client.example/cb", "wireField": "callback_url"},
    "TaskRef": {"taskId": "cchp_01J", "assetIndex": 1},
    "MediaRef": [{"role": "first_frame", "url": "https://example.com/f.png"}]
  }
}`

const languageResponseJSON = `{
  "content": [
    {"type": "text", "text": "hello", "ext": {"ItemIdentity": {"itemId": "msg_1", "itemType": "message"}}},
    {"type": "reasoning", "text": "r"},
    {"type": "tool-call", "toolCallId": "c1", "toolName": "f", "input": "{\"a\":1}"}
  ],
  "finishReason": {"unified": "stop", "raw": "end_turn"},
  "usage": {"inputTokens": {"total": 10, "noCache": 7, "cacheRead": 3}, "outputTokens": {"total": 5, "reasoning": 2}, "raw": {"prompt_tokens": 10}},
  "warnings": [],
  "ext": {
    "UsageExtension": {"cacheWriteTokens5m": 1, "webSearchCalls": 2, "videoOutputs": [{"millis": 8000, "width": 1280, "height": 720, "fps": 24, "withAudio": true, "mode": "pro"}]},
    "ResponseFacts": {"finalModel": "m-1"},
    "MediaTask": {"taskId": "cchp_01J", "kind": "video", "deliveryMode": "async", "createdAt": "2026-10-08T12:00:00Z"},
    "TaskStatus": {"state": "succeeded", "progressPpm": 1000000},
    "MediaAsset": [{"index": 0, "role": "video", "mimeType": "video/mp4", "width": 1280, "widthSource": "upstream", "durationMillis": 8000, "durationMillisSource": "probe", "upstreamUrl": "https://cdn.example/v.mp4"}]
  }
}`

func semanticJSONEqual(t *testing.T, want, got []byte) {
	t.Helper()
	var w, g any
	if err := json.Unmarshal(want, &w); err != nil {
		t.Fatalf("want is not JSON: %v", err)
	}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got is not JSON: %v\n%s", err, got)
	}
	if !reflect.DeepEqual(w, g) {
		t.Fatalf("JSON differs\nwant: %s\ngot:  %s", want, got)
	}
}
