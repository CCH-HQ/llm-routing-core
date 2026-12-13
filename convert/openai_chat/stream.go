// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package openaichat

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// doneData 是 Chat Completions 流的结束标记。
const doneData = "[DONE]"

func event(t v4.LanguageModelStreamPartType) *composite.StreamEvent {
	return &composite.StreamEvent{LanguageModelStreamPart: v4.LanguageModelStreamPart{Type: t}}
}

// streamCall 是流里正在拼接的一个工具调用。
type streamCall struct {
	index    int64
	seq      int
	id       string
	name     string
	args     string
	started  bool
	finished bool
	// indexed 表示调用已经按分片的 index 登记(byIndex);没有带 index 的分片建立的调用为 false
	indexed bool
}

// chunkDecoder 对应 OpenAIChatLanguageModel.doStream 的 TransformStream(packages/openai/src/chat/
// openai-chat-language-model.ts)与 StreamingToolCallTracker(packages/provider-utils/src/
// streaming-tool-call-tracker.ts):首个带元数据的分片发 response-metadata;content 发 text-start /
// text-delta;reasoning_content(OpenAI 兼容上游)发 reasoning-*;tool_calls 按 index 拼接,id 与名字
// 齐全时发 tool-input-start,参数增量发 tool-input-delta,流结束时按 index 顺序发 tool-input-end 与
// tool-call;流结束时发 finish(结束原因与 usage 由引擎的 finish 规则补上)。
//
// 网关另外读 AI SDK 的 OpenAI provider 会拒绝的两类兼容上游分片:content 是类型化块的数组(Mistral 的
// text 与 thinking 块,见 typedContent),以及不规范的工具调用续传分片(见 resolveCall)。
type chunkDecoder struct {
	call            structure.Call
	metadataDone    bool
	textActive      bool
	reasoningActive bool
	calls           []*streamCall
	byIndex         map[int64]*streamCall
	// metadata 是 finish 片段的 providerMetadata.openai(各分片上的预测 token 数与 logprobs,后到覆盖)。
	metadata      map[string]json.RawMessage
	azureMetadata map[string]json.RawMessage
	// ended 表示上游给出了自己的终止信号:带 finish_reason 的分片、[DONE] 或错误分片。流结束时还没有它,这条流是
	// 被截断的(Close 给补发的片段标 Interrupted)。
	ended          bool
	hasError       bool
	seenSourceURLs map[string]bool
	seenToolIDs    map[string]bool
}

func newChunkDecoder(call structure.Call) structure.StreamDecoder {
	return &chunkDecoder{
		call:           call,
		byIndex:        map[int64]*streamCall{},
		metadata:       map[string]json.RawMessage{},
		azureMetadata:  map[string]json.RawMessage{},
		seenSourceURLs: map[string]bool{},
	}
}

func chunkFinishReason(v gjson.Result) string {
	if fr := v.Get("choices.0.finish_reason"); fr.Type == gjson.String && fr.Str != "" {
		return fr.Str
	}
	found := ""
	v.Get("choices").ForEach(func(_, ch gjson.Result) bool {
		if fr := ch.Get("finish_reason"); fr.Type == gjson.String && fr.Str != "" {
			found = fr.Str
			return false
		}
		return true
	})
	return found
}

func (d *chunkDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if string(f.Data) == doneData {
		d.ended = true
		return nil
	}
	if len(f.Data) == 0 {
		return nil
	}
	if !gjson.ValidBytes(f.Data) {
		return fmt.Errorf("invalid chat completion chunk")
	}
	v := gjson.ParseBytes(f.Data)
	if e := v.Get("error"); e.Exists() && e.Type != gjson.Null {
		d.ended = true
		d.hasError = true
		ev := event(v4.LanguageModelStreamPartTypeError)
		ev.Error = json.RawMessage(e.Raw)
		out.Events = append(out.Events, d.raw(ev, f))
		return nil
	}
	if rawErr, ok := streamWireError(v); ok {
		d.ended = true
		d.hasError = true
		ev := event(v4.LanguageModelStreamPartTypeError)
		ev.Error = rawErr
		out.Events = append(out.Events, d.raw(ev, f))
		return nil
	}
	if chunkFinishReason(v) != "" {
		d.ended = true
	}
	usage := v.Get("usage")
	if !usage.Exists() {
		usage = v.Get("x_groq.usage")
	}
	providerMetadata(usage, v.Get("choices.0"), d.metadata)
	enrichCompatMetadata(v, usage, v.Get("choices.0.delta"), d.metadata)
	azureWireMetadata(v.Get("prompt_filter_results"), v.Get("prompt_annotations"), v.Get("choices.0"), d.azureMetadata)
	d.emitStreamTopLevelCitations(v, out)
	if !d.metadataDone {
		id, model, created := v.Get("id"), v.Get("model"), v.Get("created")
		if id.String() != "" || model.String() != "" || created.Int() != 0 {
			d.metadataDone = true
			ev := event(v4.LanguageModelStreamPartTypeResponseMetadata)
			ev.ID = optString(id)
			ev.ModelID = optString(model)
			if created.Int() != 0 {
				ev.Timestamp = structure.Ptr(time.Unix(created.Int(), 0).UTC())
			}
			out.Events = append(out.Events, d.raw(ev, f))
		}
	}
	// 百度千帆 V2 web_search.enable_status=true 发出的信号分片(delta_tag="search_status",content="正在搜索")不是模型正文。
	if v.Get("choices.0.delta_tag").String() == "search_status" {
		return nil
	}
	delta := v.Get("choices.0.delta")
	if !delta.IsObject() {
		return nil
	}
	if text, ok := reasoningText(delta); ok {
		d.reasoning(text, f, out)
	} else if text, ok := reasoningDetailsText(delta); ok {
		d.reasoning(text, f, out)
	}
	switch c := delta.Get("content"); {
	case c.Type == gjson.String:
		d.text(c.Str, f, out)
	case c.IsArray():
		typedContent(c, func(text string, thinking bool) {
			if thinking {
				d.reasoning(text, f, out)
			} else {
				d.text(text, f, out)
			}
		})
	}
	for _, tc := range delta.Get("tool_calls").Array() {
		d.processToolDelta(tc, out)
	}
	if a := delta.Get("audio"); a.IsObject() {
		// 模型输出的音频增量(modalities 含 audio):data 是 base64 的 PCM16 片段,transcript 是转写片段。
		ev := event(v4.LanguageModelStreamPartTypeFile)
		ev.MediaType = structure.Ptr("audio/pcm")
		ev.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataTypeData, Data: a.Get("data").String()}
		x := &ext.AudioOutput{Data: a.Get("data").String(), MediaType: structure.Ptr("audio/pcm")}
		if id := a.Get("id"); id.Exists() {
			x.ID = structure.Ptr(id.String())
		}
		if t := a.Get("transcript"); t.Exists() {
			x.Transcript = structure.Ptr(t.String())
		}
		if exp := a.Get("expires_at"); exp.Exists() {
			x.ExpiresAt = structure.Ptr(exp.Int())
		}
		ev.Ext = &composite.StreamExt{AudioOutput: x}
		out.Events = append(out.Events, d.raw(ev, f))
	}
	// 生成的图片(OpenRouter 约定的 delta.images[]),每张图是完整的一块。
	for _, img := range delta.Get("images").Array() {
		file, ok := generatedImageContent(img.Get("image_url.url").String())
		if !ok {
			continue
		}
		ev := event(v4.LanguageModelStreamPartTypeFile)
		ev.MediaType = file.MediaType
		ev.Data = &v4.LanguageModelStreamPartData{Type: v4.LanguageModelStreamPartDataType(file.Data.Type), Data: file.Data.Data, URL: file.Data.URL}
		out.Events = append(out.Events, d.raw(ev, f))
	}
	for _, a := range delta.Get("annotations").Array() {
		if a.Get("type").String() != "url_citation" {
			continue
		}
		ev := event(v4.LanguageModelStreamPartTypeSource)
		ev.SourceType = structure.Ptr(v4.LanguageModelStreamPartSourceTypeURL)
		ev.ID = structure.Ptr(structure.GenerateID())
		ev.URL = structure.Ptr(a.Get("url_citation.url").String())
		ev.Title = optString(a.Get("url_citation.title"))
		ev.Ext = &composite.StreamExt{Citation: []ext.Citation{chatAnnotationCitation(a)}}
		out.Events = append(out.Events, ev)
	}
	return nil
}

// reasoningText 取 delta 或 message 里的推理文本:reasoning_content(DeepSeek、Moonshot 等)为空时取
// reasoning(OpenRouter、vLLM 等)。
func reasoningText(v gjson.Result) (string, bool) {
	if r := v.Get("reasoning_content"); r.Type == gjson.String && r.Str != "" {
		return r.Str, true
	}
	if r := v.Get("reasoning"); r.Type == gjson.String && r.Str != "" {
		return r.Str, true
	}
	return "", false
}

// typedContent 读 content 是类型化块数组的写法:Mistral 的 Chat Completions 在 delta.content 与
// message.content 里用 ContentChunk 数组承载正文与推理(官方 OpenAPI #/components/schemas/DeltaMessage、
// AssistantMessage、TextChunk、ThinkChunk):text 块的 text 是正文;thinking 块的 thinking 是块的数组,其中
// text 块的 text 依次拼接是推理文本。按数组顺序对每个非空的块调用 emit;其余类型的块(引用等)不承载文本。
func typedContent(content gjson.Result, emit func(text string, thinking bool)) {
	content.ForEach(func(_, block gjson.Result) bool {
		switch block.Get("type").String() {
		case "thinking":
			var text structure.TextJoin
			if inner := block.Get("thinking"); inner.IsArray() {
				inner.ForEach(func(_, c gjson.Result) bool {
					if t := c.Get("type"); !t.Exists() || t.Str == "text" {
						text.WriteString(c.Get("text").String())
					}
					return true
				})
			}
			if text.Len() > 0 {
				emit(text.String(), true)
			}
		case "text", "":
			// TextChunk 的 type 缺省是 text
			if t := block.Get("text"); t.Type == gjson.String && t.Str != "" {
				emit(t.Str, false)
			}
		}
		return true
	})
}

// reasoning 发出一段推理文本,需要时先发 reasoning-start。
func (d *chunkDecoder) reasoning(text string, f structure.Frame, out *structure.StreamDecodeOutput) {
	if !d.reasoningActive {
		d.reasoningActive = true
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeReasoningStart), "reasoning-0"))
	}
	ev := withID(event(v4.LanguageModelStreamPartTypeReasoningDelta), "reasoning-0")
	ev.Delta = structure.Ptr(text)
	out.Events = append(out.Events, d.raw(ev, f))
}

// text 发出一段正文:非空正文先结束进行中的推理,需要时先发 text-start。
func (d *chunkDecoder) text(text string, f structure.Frame, out *structure.StreamDecodeOutput) {
	if d.reasoningActive && text != "" {
		d.reasoningActive = false
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeReasoningEnd), "reasoning-0"))
	}
	if !d.textActive {
		d.textActive = true
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeTextStart), "0"))
	}
	ev := withID(event(v4.LanguageModelStreamPartTypeTextDelta), "0")
	ev.Delta = structure.Ptr(text)
	out.Events = append(out.Events, d.raw(ev, f))
}

func (d *chunkDecoder) raw(ev *composite.StreamEvent, f structure.Frame) *composite.StreamEvent {
	ev.RawEventType = f.Event
	ev.RawData = append(json.RawMessage(nil), f.Data...)
	return ev
}

func withID(ev *composite.StreamEvent, id string) *composite.StreamEvent {
	ev.ID = structure.Ptr(id)
	return ev
}

func (d *chunkDecoder) newCall(index int64) *streamCall {
	c := &streamCall{index: index, seq: len(d.calls)}
	d.calls = append(d.calls, c)
	return c
}

// completeArguments 报告参数文本已经是一个完整的 JSON 对象或数组。
func completeArguments(args string) bool {
	s := strings.TrimSpace(args)
	return s != "" && (s[0] == '{' || s[0] == '[') && gjson.Valid(s)
}

// unindexedCall 返回带 index 的续传分片所属的调用(建立它的分片没有带 index):按 id 找,分片没有 id 时取
// 唯一一个还没有 index 的调用;找不到时返回 nil。
func (d *chunkDecoder) unindexedCall(id string) *streamCall {
	var sole *streamCall
	n := 0
	for _, c := range d.calls {
		if c.indexed {
			continue
		}
		if id != "" && c.id == id {
			return c
		}
		sole = c
		n++
	}
	if id == "" && n == 1 {
		return sole
	}
	return nil
}

// resolveCall 返回分片所属的工具调用,没有时新建:先按 index,没有 index 时按 id。带名字的分片可以开始一个
// 新调用;没有名字的分片是续传,接在已有的调用上,已收到的 id 与名字不变。兼容上游的续传分片可能重复空的
// id 与空的名字、把 id 写成别的值(Mistral 的 ToolCall.id 缺省是字符串 "null",官方 OpenAPI
// #/components/schemas/ToolCall/properties/id/default),或者与建立调用的分片不一致地省略 index。
func (d *chunkDecoder) resolveCall(index gjson.Result, id, name, args string) *streamCall {
	if index.Exists() && index.Type == gjson.Number {
		i := index.Int()
		c := d.byIndex[i]
		if c != nil && name != "" && id != "" && c.id != "" && id != c.id {
			// 同一 index 上出现带名字的新调用 id:上一个调用已结束
			c = nil
		}
		if c == nil && name == "" {
			c = d.unindexedCall(id)
		}
		if c == nil {
			c = d.newCall(i)
		}
		c.index, c.indexed = i, true
		d.byIndex[i] = c
		return c
	}
	for _, c := range d.calls {
		if id != "" && c.id == id {
			return c
		}
	}
	n := len(d.calls)
	if n == 0 {
		return d.newCall(0)
	}
	last := d.calls[n-1]
	switch {
	case name == "":
		// 续传:没有 id 时接在最近的调用上;id 没有出现过时,只有一个调用才接上去
		if id == "" || n == 1 {
			return last
		}
	case id == "":
		// 带名字、没有 id:最近的调用还没有名字,或者名字相同且它的参数还没有写完(续传分片重复名字)时是续传,
		// 否则是另一个调用(并行调用既没有 index 也没有 id)
		if last.name == "" || last.name == name && (args == "" || !completeArguments(last.args)) {
			return last
		}
	}
	return d.newCall(int64(n))
}

// processToolDelta 找到分片所属的工具调用(resolveCall),拼接参数。
func (d *chunkDecoder) processToolDelta(tc gjson.Result, out *structure.StreamDecodeOutput) {
	id := tc.Get("id").String()
	name := tc.Get("function.name").String()
	args := tc.Get("function.arguments").String()
	c := d.resolveCall(tc.Get("index"), id, name, args)
	if id != "" && c.id == "" {
		c.id = id
	}
	if name != "" && c.name == "" {
		c.name = name
	}
	if !c.started && c.name != "" {
		if d.seenToolIDs == nil {
			d.seenToolIDs = map[string]bool{}
		}
		if c.id == "" || d.seenToolIDs[c.id] {
			c.id = structure.GenerateID()
		}
		d.seenToolIDs[c.id] = true
		c.started = true
		ev := event(v4.LanguageModelStreamPartTypeToolInputStart)
		ev.ID = structure.Ptr(c.id)
		ev.ToolName = structure.Ptr(c.name)
		out.Events = append(out.Events, ev)
		if c.args != "" {
			// 名字到达之前已累积的参数
			dv := event(v4.LanguageModelStreamPartTypeToolInputDelta)
			dv.ID = structure.Ptr(c.id)
			dv.Delta = structure.Ptr(c.args)
			out.Events = append(out.Events, dv)
		}
	}
	if args == "" {
		return
	}
	c.args += args
	if c.started {
		ev := event(v4.LanguageModelStreamPartTypeToolInputDelta)
		ev.ID = structure.Ptr(c.id)
		ev.Delta = structure.Ptr(args)
		out.Events = append(out.Events, ev)
	}
}

func (d *chunkDecoder) Close(out *structure.StreamDecodeOutput) error {
	if d.reasoningActive {
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeReasoningEnd), "reasoning-0"))
	}
	if d.textActive {
		out.Events = append(out.Events, withID(event(v4.LanguageModelStreamPartTypeTextEnd), "0"))
	}
	calls := append([]*streamCall(nil), d.calls...)
	sort.SliceStable(calls, func(i, j int) bool {
		if calls[i].index != calls[j].index {
			return calls[i].index < calls[j].index
		}
		return calls[i].seq < calls[j].seq
	})
	cutStream := !d.ended || d.hasError
	for _, c := range calls {
		if c.finished || c.name == "" {
			continue
		}
		c.finished = true
		end := event(v4.LanguageModelStreamPartTypeToolInputEnd)
		end.ID = structure.Ptr(c.id)
		call := event(v4.LanguageModelStreamPartTypeToolCall)
		call.ToolCallID = structure.Ptr(c.id)
		call.ToolName = structure.Ptr(c.name)
		call.Input = structure.Ptr(argumentsString(&c.args))
		// 流被截断或因流内错误中止时参数没有收全的调用标出来,客户端流不把它写成完成的调用
		call.Interrupted = cutStream && !structure.CompleteArguments(c.args)
		out.Events = append(out.Events, end, call)
	}
	fin := event(v4.LanguageModelStreamPartTypeFinish)
	fin.FinishReason = &v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
	fin.LanguageModelStreamPart.Usage = &v4.LanguageModelUsage{}
	md, err := structure.MarshalRaw(d.metadata)
	if err != nil {
		return err
	}
	fin.ProviderMetadata = map[string]json.RawMessage{namespace: md}
	if len(d.azureMetadata) > 0 {
		azMD, err := structure.MarshalRaw(d.azureMetadata)
		if err != nil {
			return err
		}
		fin.ProviderMetadata[azureNamespace] = azMD
	}
	fin.Interrupted = !d.ended && !d.hasError
	out.Events = append(out.Events, fin)
	return nil
}

// finishReasonDecoder 对应 doStream 里 finishReason 的累积与 mapOpenAIFinishReason
// (packages/openai/src/chat/map-openai-finish-reason.ts):最后一个非空 finish_reason 决定结束原因,
// 错误分片把结束原因改为 error。
type finishReasonDecoder struct{}

func newFinishReasonDecoder(structure.Call) structure.StreamDecoder { return finishReasonDecoder{} }

func (finishReasonDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if string(f.Data) == doneData || !gjson.ValidBytes(f.Data) {
		return nil
	}
	v := gjson.ParseBytes(f.Data)
	_, extraErr := streamWireError(v)
	if (v.Get("error").Exists() && v.Get("error").Type != gjson.Null) || extraErr {
		raw, err := structure.MarshalRaw(v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedError})
		if err != nil {
			return err
		}
		out.SetFinish("finishReason", raw)
		return nil
	}
	if flag := v.Get("choices.0.flag"); flag.Type == gjson.Number && flag.Int() >= 3 {
		rawStr := "content_filter"
		if fr := chunkFinishReason(v); fr != "" {
			rawStr = fr
		}
		raw, err := structure.MarshalRaw(v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedContentFilter, Raw: structure.Ptr(rawStr)})
		if err != nil {
			return err
		}
		out.SetFinish("finishReason", raw)
		return nil
	}
	fr := chunkFinishReason(v)
	if fr == "" {
		return nil
	}
	raw, err := structure.MarshalRaw(v4.LanguageModelFinishReason{Unified: MapFinishReason(fr), Raw: structure.Ptr(fr)})
	if err != nil {
		return err
	}
	out.SetFinish("finishReason", raw)
	return nil
}

func (finishReasonDecoder) Close(*structure.StreamDecodeOutput) error { return nil }

// MapFinishReason 对应 AI SDK mapOpenAIFinishReason。
func MapFinishReason(s string) v4.LanguageModelFinishReasonUnified {
	switch s {
	case "stop", "eos", "eos_token", "stop_sequence", "stopped":
		return v4.LanguageModelFinishReasonUnifiedStop
	case "length", "model_length", "token_limit":
		return v4.LanguageModelFinishReasonUnifiedLength
	case "content_filter", "sensitive":
		return v4.LanguageModelFinishReasonUnifiedContentFilter
	case "function_call", "tool_calls":
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	case "error":
		return v4.LanguageModelFinishReasonUnifiedError
	}
	return v4.LanguageModelFinishReasonUnifiedOther
}

// chunkEncoder 是 chunkDecoder 的客户端方向:把 V4 片段写成 chat.completion.chunk。第一个内容片段之前
// 先写 role 分片;工具调用按出现顺序分配 index;finish 片段写成带 finish_reason 的分片(结束原因与 usage 由引擎按
// inverse 规则写入,usage 随后由 SplitFinish 拆出);流结束写 [DONE]。
//
// usage 按官方的 stream_options.include_usage 写出(官方 OpenAPI
// #/components/schemas/ChatCompletionStreamOptions/anyOf/0/properties/include_usage 与
// #/components/schemas/CreateChatCompletionStreamResponse/properties/usage):客户端请求了它时,usage 在 [DONE] 之前
// 单独的一个分片里,这个分片的 choices 是空数组,其余分片的 usage 是 null;没有请求时所有分片都不带 usage。
// 流出错或被截断时没有 usage 分片("If the stream is interrupted, you may not receive the final usage chunk")。
type chunkEncoder struct {
	call      structure.Call
	id        string
	model     string
	created   int64
	roleSent  bool
	toolIndex map[string]int
	toolsSeen int
	// toolArgs 是各工具调用已经写出的参数增量;tool-call 的 input 是完整参数,增量没有覆盖的部分在
	// tool-call 时补写
	toolArgs map[string]string
	// contentRunes 是已经写出的 content 码点数,partStart 与 partText 是当前文本段(text-start 起)的起点与已写出正文;
	// 引用注解的区间按它们换算。
	contentRunes int
	partStart    int
	partText     strings.Builder
	includeUsage bool
}

func newChunkEncoder(call structure.Call) structure.StreamEncoder {
	e := &chunkEncoder{call: call, model: call.Model, created: time.Now().Unix(), toolIndex: map[string]int{}, toolArgs: map[string]string{}}
	if call.Request != nil {
		e.includeUsage = call.Request.Get("stream_options.include_usage").Bool()
	}
	return e
}

func (e *chunkEncoder) chunk(delta map[string]any) ([]byte, error) {
	if e.id == "" {
		e.id = "chatcmpl-" + structure.GenerateID()
	}
	c := map[string]any{
		"id":      e.id,
		"object":  "chat.completion.chunk",
		"created": e.created,
		"model":   e.model,
		"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": nil}},
	}
	if e.includeUsage {
		c["usage"] = nil
	}
	return structure.MarshalRaw(c)
}

// SplitFinish 实现 structure.FinishSplitter:finish 规则把 usage 写在带 finish_reason 的分片上,这里把它拆出来。
// 客户端请求了 include_usage 时 usage 写成随后的一个分片(同样的 id、created 与 model,choices 是空数组),
// 带 finish_reason 的分片的 usage 改成 null;没有请求时 usage 不写出。
func (e *chunkEncoder) SplitFinish(out *structure.StreamEncodeOutput) error {
	carrier := &out.Frames[out.FinishCarrier]
	usage := gjson.GetBytes(carrier.Data, "usage")
	w := &structure.Wire{Body: carrier.Data}
	if !e.includeUsage {
		if err := w.Delete("usage"); err != nil {
			return err
		}
		carrier.Data = w.Body
		return nil
	}
	if err := w.Set("usage", nil); err != nil {
		return err
	}
	carrier.Data = w.Body
	b, err := structure.MarshalRaw(map[string]any{
		"id":      e.id,
		"object":  "chat.completion.chunk",
		"created": e.created,
		"model":   e.model,
		"choices": []any{},
		"usage":   json.RawMessage(usage.Raw),
	})
	if err != nil {
		return err
	}
	out.Frames = slices.Insert(out.Frames, out.FinishCarrier+1, structure.Frame{Data: b})
	return nil
}

func (e *chunkEncoder) emit(out *structure.StreamEncodeOutput, delta map[string]any) error {
	if !e.roleSent {
		e.roleSent = true
		b, err := e.chunk(map[string]any{"role": "assistant", "content": ""})
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: b})
	}
	b, err := e.chunk(delta)
	if err != nil {
		return err
	}
	out.Frames = append(out.Frames, structure.Frame{Data: b})
	return nil
}

func (e *chunkEncoder) EncodeEvent(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	switch evt.Type {
	case v4.LanguageModelStreamPartTypeResponseMetadata:
		if evt.ID != nil && *evt.ID != "" {
			e.id = *evt.ID
		}
		if m := structure.ResponseModel(evt); m != "" {
			e.model = m
		}
		if evt.Timestamp != nil {
			e.created = evt.Timestamp.Unix()
		}
	case v4.LanguageModelStreamPartTypeTextStart:
		e.partStart = e.contentRunes
		e.partText.Reset()
	case v4.LanguageModelStreamPartTypeTextDelta:
		if structure.Deref(evt.Delta) == "" {
			return nil
		}
		e.partText.WriteString(*evt.Delta)
		e.contentRunes += utf8.RuneCountInString(*evt.Delta)
		return e.emit(out, map[string]any{"content": *evt.Delta})
	case v4.LanguageModelStreamPartTypeFile:
		// 模型输出的音频(ext.AudioOutput)写成 delta.audio;生成的图片写成正文的 markdown 图片链接,
		// 同时写 delta.images[]。
		if evt.Ext == nil || evt.Ext.AudioOutput == nil {
			g, ok := structure.GeneratedStreamImageOf(structure.Deref(evt.MediaType), evt.Data)
			if !ok {
				return nil
			}
			md := g.Markdown()
			e.contentRunes += utf8.RuneCountInString(md)
			e.partStart = e.contentRunes
			e.partText.Reset()
			return e.emit(out, map[string]any{"content": md, "images": []chatImage{chatImageOf(g)}})
		}
		a := evt.Ext.AudioOutput
		audio := map[string]any{}
		if a.ID != nil {
			audio["id"] = *a.ID
		}
		if a.Data != "" {
			audio["data"] = a.Data
		}
		if a.Transcript != nil {
			audio["transcript"] = *a.Transcript
		}
		if a.ExpiresAt != nil {
			audio["expires_at"] = *a.ExpiresAt
		}
		return e.emit(out, map[string]any{"audio": audio})
	case v4.LanguageModelStreamPartTypeSource:
		// 引用写成 delta.annotations(与官方搜索模型流及 AI SDK openaiChatChunkSchema 一致),
		// 区间按当前文本段与已写出全文码点换算(structure.StreamCitationSpan)。
		var cits []ext.Citation
		if evt.Ext != nil && len(evt.Ext.Citation) > 0 {
			cits = structure.URLCitations(evt.Ext.Citation)
		} else if evt.URL != nil && *evt.URL != "" {
			cits = []ext.Citation{{URL: evt.URL, Title: evt.Title}}
		}
		if len(cits) == 0 {
			return nil
		}
		partStr := e.partText.String()
		annotations := make([]map[string]any, 0, len(cits))
		for _, c := range cits {
			start, end := structure.StreamCitationSpan(c, partStr, e.partStart, e.contentRunes)
			annotations = append(annotations, urlCitation(c, start, end))
		}
		return e.emit(out, map[string]any{"annotations": annotations})
	case v4.LanguageModelStreamPartTypeReasoningDelta:
		if structure.Deref(evt.Delta) == "" {
			return nil
		}
		return e.emit(out, map[string]any{"reasoning_content": *evt.Delta})
	case v4.LanguageModelStreamPartTypeToolInputStart:
		if structure.ProviderExecuted(evt) {
			return nil
		}
		id := structure.Deref(evt.ID)
		idx := e.toolsSeen
		e.toolsSeen++
		e.toolIndex[id] = idx
		return e.emit(out, map[string]any{"tool_calls": []map[string]any{{
			"index": idx, "id": id, "type": "function",
			"function": map[string]any{"name": structure.Deref(evt.ToolName), "arguments": ""},
		}}})
	case v4.LanguageModelStreamPartTypeToolInputDelta:
		idx, ok := e.toolIndex[structure.Deref(evt.ID)]
		if !ok || structure.Deref(evt.Delta) == "" {
			return nil
		}
		e.toolArgs[structure.Deref(evt.ID)] += *evt.Delta
		return e.emit(out, map[string]any{"tool_calls": []map[string]any{{
			"index": idx, "function": map[string]any{"arguments": *evt.Delta},
		}}})
	case v4.LanguageModelStreamPartTypeToolCall:
		if evt.Interrupted || structure.ProviderExecuted(evt) {
			return nil
		}
		id := structure.Deref(evt.ToolCallID)
		if idx, streamed := e.toolIndex[id]; streamed {
			sent, input := e.toolArgs[id], argumentsString(evt.Input)
			rest, ok := strings.CutPrefix(input, sent)
			if sent != "" && !ok || rest == "" {
				return nil
			}
			e.toolArgs[id] = input
			return e.emit(out, map[string]any{"tool_calls": []map[string]any{{
				"index": idx, "function": map[string]any{"arguments": rest},
			}}})
		}
		idx := e.toolsSeen
		e.toolsSeen++
		e.toolIndex[id] = idx
		return e.emit(out, map[string]any{"tool_calls": []map[string]any{{
			"index": idx, "id": id, "type": "function",
			"function": map[string]any{"name": structure.Deref(evt.ToolName), "arguments": argumentsString(evt.Input)},
		}}})
	case v4.LanguageModelStreamPartTypeFinish:
		// 承载分片先不带 usage 成员:finish 规则在它上面写 usage 的各个计数,SplitFinish 再按 include_usage 拆出
		b, err := e.finishChunk(out)
		if err != nil {
			return err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: b})
		out.FinishCarrier = len(out.Frames) - 1
		// usage 的计数由 spec 规则写在承载帧上;total_tokens 没有 Canonical 对应,在这里写出(ClientTotalTokens)。
		w := &structure.Wire{Body: out.Frames[out.FinishCarrier].Data}
		if err := w.Set("usage.total_tokens", ClientTotalTokens(evt.LanguageModelStreamPart.Usage)); err != nil {
			return err
		}
		if strings.HasPrefix(e.call.Endpoint, azureEndpointPrefix) && len(evt.ProviderMetadata) > 0 {
			if rawAz, ok := evt.ProviderMetadata[azureNamespace]; ok && len(rawAz) > 0 {
				az := gjson.ParseBytes(rawAz)
				if pfr := az.Get("promptFilterResults"); pfr.IsArray() {
					if err := w.SetRaw("prompt_filter_results", []byte(pfr.Raw)); err != nil {
						return err
					}
				}
				if cfr := az.Get("contentFilterResults"); cfr.IsObject() {
					if err := w.SetRaw("choices.0.content_filter_results", []byte(cfr.Raw)); err != nil {
						return err
					}
				}
			}
		}
		out.Frames[out.FinishCarrier].Data = w.Body
	case v4.LanguageModelStreamPartTypeError:
		b, err := structure.MarshalRaw(map[string]any{"error": errorObject(evt.Error)})
		if err != nil {
			return err
		}
		// 错误帧带 SSE 事件名 error,客户端不必解析 data 就能区分错误与内容分片
		out.Frames = append(out.Frames, structure.Frame{Event: "error", Data: b})
	}
	return nil
}

// finishChunk 写带 finish_reason 的分片(结束原因由 finish 规则写入);流里没有内容时先写 role 分片。
func (e *chunkEncoder) finishChunk(out *structure.StreamEncodeOutput) ([]byte, error) {
	if !e.roleSent {
		e.roleSent = true
		b, err := e.chunk(map[string]any{"role": "assistant", "content": ""})
		if err != nil {
			return nil, err
		}
		out.Frames = append(out.Frames, structure.Frame{Data: b})
	}
	if e.id == "" {
		e.id = "chatcmpl-" + structure.GenerateID()
	}
	return structure.MarshalRaw(map[string]any{
		"id":      e.id,
		"object":  "chat.completion.chunk",
		"created": e.created,
		"model":   e.model,
		"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": nil}},
	})
}

// errorObject 把 V4 error 片段写成 OpenAI 的错误对象:type、message、param、code 四个成员都必需(官方 OpenAPI
// #/components/schemas/Error 的 required),param 与 code 是字符串或 null。来源给出错误类型时原样写出(OpenAI 的
// error.type 没有封闭的取值表),没有时按来源错误对应的状态码取(ErrorType)。来源的数字错误码是 HTTP 状态
// (google.rpc.Status.code),不是 OpenAI 的错误码,code 写 null。
func errorObject(raw json.RawMessage) map[string]any {
	se := structure.ReadStreamError(raw)
	obj := map[string]any{"message": se.Message, "type": se.Type, "param": nil, "code": nil}
	if se.Type == "" {
		obj["type"] = ErrorType(se.Status)
	}
	if se.Param != "" {
		obj["param"] = se.Param
	}
	if se.Code != "" {
		obj["code"] = se.Code
	}
	return obj
}

func (e *chunkEncoder) Close(out *structure.StreamEncodeOutput) error {
	out.Frames = append(out.Frames, structure.Frame{Data: []byte(doneData)})
	return nil
}

func normalizeRequestBody(body []byte) []byte {
	if st := gjson.GetBytes(body, "stop"); st.Type == gjson.String {
		if updated, err := sjson.SetBytes(body, "stop", []string{st.Str}); err == nil {
			return updated
		}
	}
	return body
}

// Register 登记本格式的全部结构函数与流式输出读取函数。
func Register(r *structure.Registry) {
	r.OutputReader("openai_chat", ReadStreamOutput)
	r.RequestKeys("openai_chat", normalizeRequestBody)
	r.RequestFinalizer("openai_chat", applyEndpointLimits)
	r.Func(pkgPath+"ConvertPrompt", ConvertPrompt)
	r.Func(pkgPath+"DecodePrompt", DecodePrompt)
	r.Func(pkgPath+"PrepareTools", PrepareTools)
	r.Func(pkgPath+"DecodeTools", DecodeTools)
	r.Func(pkgPath+"PrepareToolChoice", PrepareToolChoice)
	r.Func(pkgPath+"DecodeToolChoice", DecodeToolChoice)
	r.Func(pkgPath+"ConvertResponseFormat", ConvertResponseFormat)
	r.Func(pkgPath+"DecodeResponseFormat", DecodeResponseFormat)
	r.Func(pkgPath+"ApplyReasoning", ApplyReasoning)
	r.Func(pkgPath+"DecodeReasoning", DecodeReasoning)
	r.Func(pkgPath+"ApplyAudioOutput", ApplyAudioOutput)
	r.Func(pkgPath+"DecodeAudioOutput", DecodeAudioOutput)
	r.Func(pkgPath+"ApplyHeaders", ApplyHeaders)
	r.Func(pkgPath+"DecodeResponseContent", DecodeResponseContent)
	r.Func(pkgPath+"EncodeResponseContent", EncodeResponseContent)
	r.Func(pkgPath+"DecodeResponseTimestamp", DecodeResponseTimestamp)
	r.Func(pkgPath+"EncodeResponseTimestamp", EncodeResponseTimestamp)
	r.Func(pkgPath+"DecodeProviderMetadata", DecodeProviderMetadata)
	r.Func(pkgPath+"EncodeProviderMetadata", EncodeProviderMetadata)
	r.Decoder(pkgPath+"DecodeStreamChunk", newChunkDecoder)
	r.Decoder(pkgPath+"DecodeStreamFinishReason", newFinishReasonDecoder)
	r.Encoder(pkgPath+"EncodeStreamChunk", newChunkEncoder)
}
