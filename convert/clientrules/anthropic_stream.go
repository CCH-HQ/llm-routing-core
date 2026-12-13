// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package clientrules

import (
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
)

func jsonType(doc string) string { return gjson.Get(doc, "type").String() }

func mutate(sample, old, replacement string) string {
	if !strings.Contains(sample, old) {
		panic(fmt.Sprintf("clientrules: example does not contain %q", old))
	}
	return strings.Replace(sample, old, replacement, 1)
}

const (
	antStart       = `{"type":"message_start","message":{"id":"msg_01teapot","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":0}}}`
	antThinkStart  = `{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`
	antThinkDelta  = `{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"the lamp is warm"}}`
	antThinkSig    = `{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"c2lnbmVkLXRlYXBvdA=="}}`
	antThinkStop   = `{"type":"content_block_stop","index":0}`
	antTextStart   = `{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`
	antTextDelta   = `{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Brewing the teapot."}}`
	antTextStop    = `{"type":"content_block_stop","index":1}`
	antToolStart   = `{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_01lamp","name":"brew_teapot","input":{}}}`
	antToolDelta   = `{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"leaves\":\"oolong\"}"}}`
	antToolStop    = `{"type":"content_block_stop","index":2}`
	antMessageEnd  = `{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":21}}`
	antMessageStop = `{"type":"message_stop"}`
)

var antStream = sseEvents(antStart, antThinkStart, antThinkDelta, antThinkSig, antThinkStop, antTextStart, antTextDelta,
	antTextStop, antToolStart, antToolDelta, antToolStop, antMessageEnd, antMessageStop)

var antTextStream = sseEvents(antStart,
	`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"The lamp is on."}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":5}}`,
	antMessageStop)

type antBlock struct {
	kind      string
	open      bool
	input     strings.Builder
	signature bool
	id        string
	name      string
}

type antWalk struct {
	events        []gjson.Result
	sawStart      bool
	sawStop       bool
	sawError      bool
	stopReason    gjson.Result
	messageDeltas int
	blocks        map[int64]*antBlock
	order         []int64

	openToolAtStopReason int64
}

func walkAnthropic(x Exchange) antWalk {
	w := antWalk{blocks: map[int64]*antBlock{}, openToolAtStopReason: -1}
	for _, f := range dataFrames(streamFrames(x)) {
		ev := f.JSON()
		if !ev.Exists() {
			continue
		}
		w.events = append(w.events, ev)
		index := ev.Get("index").Int()
		switch ev.Get("type").String() {
		case "message_start":
			w.sawStart = true
		case "content_block_start":
			w.blocks[index] = &antBlock{
				kind: ev.Get("content_block.type").String(),
				open: true,
				id:   ev.Get("content_block.id").String(),
				name: ev.Get("content_block.name").String(),
			}
			w.order = append(w.order, index)
		case "content_block_delta":
			if b := w.blocks[index]; b != nil {
				switch ev.Get("delta.type").String() {
				case "input_json_delta":
					b.input.WriteString(ev.Get("delta.partial_json").String())
				case "signature_delta":
					b.signature = b.signature || ev.Get("delta.signature").String() != ""
				}
			}
		case "content_block_stop":
			if b := w.blocks[index]; b != nil {
				b.open = false
			}
		case "message_delta":
			w.messageDeltas++
			if reason := ev.Get("delta.stop_reason"); isString(reason) {
				w.stopReason = reason
				for _, i := range w.order {
					if b := w.blocks[i]; b != nil && b.kind == "tool_use" && b.open && w.openToolAtStopReason < 0 {
						w.openToolAtStopReason = i
					}
				}
			}
		case "message_stop":
			w.sawStop = true
		case "error":
			w.sawError = true
		}
	}
	return w
}

func antEach(x Exchange, check func(ev gjson.Result) error) error {
	for i, ev := range walkAnthropic(x).events {
		if err := check(ev); err != nil {
			return fmt.Errorf("event %d (%s): %w", i, ev.Get("type").String(), err)
		}
	}
	return nil
}

var antStreamSurface = []Surface{SurfaceStream}

func init() {
	Register(
		Rule{
			ID: "anthropic.stream.event_line_equals_type", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "每个 data 事件都带 event: 行,且其值等于 JSON 的 type",
			Research: []string{"CLI-004", "CLI-248", "CLI-429"}, Effect: EffectDrop,
			Sources: []Source{
				claudeCode("5692402", "SDK 的流迭代器只对 event 为 message_start、content_block_* 等列出的名字的帧做 JSON.parse 并产出,其余帧不产出"),
				anthropicTS("src/core/streaming.ts:72", "sse.event 为 null 的帧直接 continue"),
				pi(piAnthropic+":783", "event 不在 ANTHROPIC_MESSAGE_EVENTS 六个名字里的帧被跳过,判断用的是 SSE 的 event 字段而不是 data.type"),
			},
			Check: func(x Exchange) error {
				return eachFrame(dataFrames(streamFrames(x)), func(_ int, f Frame) error {
					typ := f.JSON().Get("type").String()
					if !f.HasEvent {
						return fmt.Errorf("data event of type %q has no event: line", typ)
					}
					if f.Event != typ {
						return fmt.Errorf("event: %q differs from data.type %q", f.Event, typ)
					}
					return nil
				})
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{
				{Body: mutate(antStream, "event: message_start\n", "")},
				{Body: mutate(antStream, "event: message_stop\n", "event: message\n")},
			},
		},
		Rule{
			ID: "anthropic.stream.data_is_one_json_line", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "每个事件只有一行 data:,内容是一份完整的 JSON 对象",
			Research: []string{"CLI-429"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedAnthropic+":720", "逐行读取,对每一行去掉 data: 前缀后直接 serde_json::from_str,跨行的 data 或非 JSON 的 data 行报 DeserializeResponse"),
				pi(piAnthropic+":788", "对事件的 data 做 JSON 解析,失败时抛 Could not parse Anthropic SSE event"),
			},
			Check: func(x Exchange) error {
				return eachFrame(streamFrames(x), func(_ int, f Frame) error {
					if len(f.DataLines) == 0 {
						return nil
					}
					if len(f.DataLines) > 1 {
						return fmt.Errorf("event has %d data: lines", len(f.DataLines))
					}

					if !f.IsDone() && !f.JSON().IsObject() {
						return fmt.Errorf("data is not a JSON object: %s", clip(f.Data))
					}
					return nil
				})
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{
				{Body: mutate(antStream, `data: {"type":"message_stop"}`, "data: {\"type\":\ndata: \"message_stop\"}")},
				{Body: antStream + "event: ping\ndata: ping\n\n"},
			},
		},
		Rule{
			ID: "anthropic.stream.known_event_and_block_types", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "事件、内容块与增量的 type 只取 Zed 的封闭枚举里的值",
			Research: []string{"CLI-429"}, Effect: EffectCrash,
			Sources: []Source{
				zed(zedAnthropic+":1195", "Event 是按 type 标记的封闭枚举:message_start、content_block_start、content_block_delta、content_block_stop、message_delta、message_stop、ping、error,其他值反序列化失败"),
				zed(zedAnthropic+":857", "ResponseContent 只有 text、thinking、redacted_thinking、tool_use、compaction"),
				zed(zedAnthropic+":1219", "ContentDelta 只有 text_delta、thinking_delta、signature_delta、input_json_delta、compaction_delta"),
			},
			Conflict: "Claude Code 需要 Anthropic 上游的 server_tool_use 块与 citations_delta 原样到达(载荷偏移 13387900 处理 citations_delta)," +
				"Zed 遇到它们整条流报错。两者可由请求区分:Zed 的 User-Agent 是 Zed/<版本>(crates/zed/src/main.rs:513),Claude Code 是 claude-cli/<版本>。",
			Check: func(x Exchange) error {
				events := []string{"message_start", "content_block_start", "content_block_delta", "content_block_stop", "message_delta", "message_stop", "ping", "error"}
				blocks := []string{"text", "thinking", "redacted_thinking", "tool_use", "compaction"}
				deltas := []string{"text_delta", "thinking_delta", "signature_delta", "input_json_delta", "compaction_delta"}
				return antEach(x, func(ev gjson.Result) error {
					typ := ev.Get("type").String()
					switch {
					case !contains(events, typ):
						return fmt.Errorf("event type %q is outside Zed's Event enum", typ)
					case typ == "content_block_start" && !contains(blocks, ev.Get("content_block.type").String()):
						return fmt.Errorf("content block type %q is outside Zed's ResponseContent enum", ev.Get("content_block.type").String())
					case typ == "content_block_delta" && !contains(deltas, ev.Get("delta.type").String()):
						return fmt.Errorf("delta type %q is outside Zed's ContentDelta enum", ev.Get("delta.type").String())
					}
					return nil
				})
			},
			Accepted: []Example{{Body: antStream}},
			Rejected: []Example{
				{Body: mutate(antStream, `"content_block":{"type":"text","text":""}`, `"content_block":{"type":"server_tool_use","id":"srvtoolu_01","name":"web_search","input":{}}`)},
				{Body: mutate(antStream, `"delta":{"type":"text_delta","text":"Brewing the teapot."}`, `"delta":{"type":"citations_delta","citation":{"type":"char_location"}}`)},
			},
		},
		Rule{
			ID: "anthropic.stream.error_event_shape", Format: AnthropicMessages, Surfaces: antStreamSurface,
			Summary:  "流内 error 事件带对象类型的 error,且 error.type 与 error.message 都是非空字符串",
			Research: []string{"CLI-034", "CLI-225", "CLI-325"}, Effect: EffectWrongError,
			Sources: []Source{
				zed(zedAnthropic+":1214", "Event::Error 的 error 按 ApiError 反序列化,type 与 message 是必填的 String(:1286)"),
				fantasy("providers/anthropic/error.go:108", "wrapStreamError 从 error.type 与 error.message 识别流内错误并按类型决定是否重试"),
			},
			Check: func(x Exchange) error {
				return antEach(x, func(ev gjson.Result) error {
					if ev.Get("type").String() != "error" {
						return nil
					}
					e := ev.Get("error")
					switch {
					case !e.IsObject():
						return fmt.Errorf("error event has no error object: %s", clip(ev.Raw))
					case !isString(e.Get("type")) || e.Get("type").String() == "":
						return errors.New("error.type is not a non-empty string")
					case !isString(e.Get("message")) || e.Get("message").String() == "":
						return errors.New("error.message is not a non-empty string")
					}
					return nil
				})
			},
			Accepted: []Example{{Body: sseEvents(antStart, `{"type":"error","error":{"type":"overloaded_error","message":"the kettle ran dry"}}`)}},
			Rejected: []Example{
				{Body: sseEvents(antStart, `{"type":"error","error":"the kettle ran dry"}`)},
				{Body: sseEvents(antStart, `{"type":"error","error":{"message":"the kettle ran dry"}}`)},
			},
		},
	)
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}
