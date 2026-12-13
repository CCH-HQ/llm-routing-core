// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package ollamachat

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

// ParseFinishReason 把 Ollama /api/chat 的 done_reason 映射为 Canonical 统一结束原因。
// Ollama 在工具调用回合仍返回 done_reason="stop",因此存在 tool_calls 且 done_reason != "length" 时映射为 tool-calls。
func ParseFinishReason(raw string, hasToolCalls bool) v4.LanguageModelFinishReasonUnified {
	if raw == "length" {
		return v4.LanguageModelFinishReasonUnifiedLength
	}
	if hasToolCalls {
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	}
	switch raw {
	case "stop":
		return v4.LanguageModelFinishReasonUnifiedStop
	case "error":
		return v4.LanguageModelFinishReasonUnifiedError
	}
	return v4.LanguageModelFinishReasonUnifiedOther
}

func wireDoneReason(u v4.LanguageModelFinishReasonUnified) string {
	switch u {
	case v4.LanguageModelFinishReasonUnifiedLength:
		return "length"
	case v4.LanguageModelFinishReasonUnifiedError:
		return "error"
	}
	return "stop"
}

func wireDoneReasonFrom(fr v4.LanguageModelFinishReason) string {
	if fr.Raw != nil {
		switch *fr.Raw {
		case "stop", "length", "load", "unload", "error":
			return *fr.Raw
		}
	}
	return wireDoneReason(fr.Unified)
}

// ParseUsage 把 Ollama 顶层计量字段(prompt_eval_count 含缓存、prompt_eval_cached_count、eval_count)转为 V4 LanguageModelUsage。
func ParseUsage(doc gjson.Result) v4.LanguageModelUsage {
	inTotal := max(doc.Get("prompt_eval_count").Int(), 0)
	cached := max(doc.Get("prompt_eval_cached_count").Int(), 0)
	outTotal := max(doc.Get("eval_count").Int(), 0)
	var u v4.LanguageModelUsage
	u.InputTokens.Total = structure.Ptr(inTotal)
	u.InputTokens.NoCache = structure.Ptr(max(inTotal-cached, 0))
	u.InputTokens.CacheRead = structure.Ptr(cached)
	u.OutputTokens.Total = structure.Ptr(outTotal)
	u.OutputTokens.Text = structure.Ptr(outTotal)
	rawMap := map[string]int64{
		"prompt_eval_count": inTotal,
		"eval_count":        outTotal,
	}
	if cached > 0 {
		rawMap["prompt_eval_cached_count"] = cached
	}
	if b, err := json.Marshal(rawMap); err == nil {
		u.Raw = b
	}
	return u
}

// DecodeResponseContent 把 Ollama /api/chat 响应解码为 Canonical content。
func DecodeResponseContent(x *structure.Exchange) error {
	doc := gjson.ParseBytes(x.Wire.Bytes())
	if errMsg := doc.Get("error"); errMsg.Type == gjson.String && errMsg.Str != "" {
		return fmt.Errorf("ollama upstream error: %s", errMsg.Str)
	}
	msg := doc.Get("message")
	if !msg.IsObject() {
		return fmt.Errorf("ollama response missing message object")
	}
	var out []composite.Content
	if th := msg.Get("thinking").String(); th != "" {
		out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeReasoning,
			Text: structure.Ptr(th),
		}})
	}
	if txt := msg.Get("content").String(); txt != "" {
		out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type: v4.LanguageModelContentTypeText,
			Text: structure.Ptr(txt),
		}})
	}
	seenIDs := map[string]bool{}
	for _, tc := range msg.Get("tool_calls").Array() {
		id := tc.Get("id").String()
		if id == "" || seenIDs[id] {
			id = "call_" + structure.GenerateID()
		}
		seenIDs[id] = true
		args := normalizeArgumentsObject(json.RawMessage(tc.Get("function.arguments").Raw))
		out = append(out, composite.Content{LanguageModelContent: v4.LanguageModelContent{
			Type:       v4.LanguageModelContentTypeToolCall,
			ToolCallID: structure.Ptr(id),
			ToolName:   structure.Ptr(tc.Get("function.name").String()),
			Input:      structure.Ptr(string(args)),
		}})
	}
	if out == nil {
		out = []composite.Content{}
	}
	return x.Canonical.SetContent(out)
}

// EncodeResponseContent 把 Canonical 响应写成客户端期望的 Ollama /api/chat JSON 对象。
func EncodeResponseContent(x *structure.Exchange) error {
	content, _, err := x.Canonical.Content()
	if err != nil {
		return err
	}
	var textBuf, thinkBuf strings.Builder
	var calls []outToolCall
	for _, c := range content {
		switch c.Type {
		case v4.LanguageModelContentTypeReasoning:
			thinkBuf.WriteString(structure.Deref(c.Text))
		case v4.LanguageModelContentTypeText:
			textBuf.WriteString(structure.Deref(c.Text))
		case v4.LanguageModelContentTypeToolCall:
			if structure.Deref(c.ProviderExecuted) || (c.Ext != nil && c.Ext.ServerToolCall != nil) {
				continue
			}
			id := structure.Deref(c.ToolCallID)
			if id == "" {
				id = "call_" + structure.GenerateID()
			}
			argsObj := normalizeArgumentsObject(json.RawMessage(structure.Deref(c.Input)))
			calls = append(calls, outToolCall{
				ID: id,
				Function: outFunction{
					Index:     len(calls),
					Name:      structure.Deref(c.ToolName),
					Arguments: argsObj,
				},
			})
		}
	}
	msg := outMessage{
		Role:      "assistant",
		Content:   textBuf.String(),
		Thinking:  thinkBuf.String(),
		ToolCalls: calls,
	}
	if !x.Wire.Get("model").Exists() {
		_ = x.Wire.Set("model", x.Call.Model)
	}
	if !x.Wire.Get("created_at").Exists() {
		_ = x.Wire.Set("created_at", time.Now().UTC().Format(time.RFC3339Nano))
	}
	_ = x.Wire.Set("done", true)
	return x.Wire.Set("message", msg)
}

// DecodeUsage 解码 Ollama 顶层 token 计数。
func DecodeUsage(x *structure.Exchange) error {
	doc := gjson.ParseBytes(x.Wire.Bytes())
	return x.Canonical.Set("usage", ParseUsage(doc))
}

// EncodeUsage 写出 Ollama 顶层 prompt_eval_count / prompt_eval_cached_count / eval_count。
func EncodeUsage(x *structure.Exchange) error {
	var u v4.LanguageModelUsage
	if raw := x.Canonical.Get("usage"); raw.IsObject() {
		_ = json.Unmarshal([]byte(raw.Raw), &u)
	}
	inTotal := structure.Deref(u.InputTokens.Total)
	cached := structure.Deref(u.InputTokens.CacheRead)
	outTotal := structure.Deref(u.OutputTokens.Total)
	if err := x.Wire.Set("prompt_eval_count", inTotal); err != nil {
		return err
	}
	if cached > 0 {
		_ = x.Wire.Set("prompt_eval_cached_count", cached)
	}
	return x.Wire.Set("eval_count", outTotal)
}

// DecodeFinishReason 解码 done_reason(含 tool_calls 修正)。
func DecodeFinishReason(x *structure.Exchange) error {
	raw := x.Wire.Get("done_reason").String()
	hasTools := len(x.Wire.Get("message.tool_calls").Array()) > 0
	fr := v4.LanguageModelFinishReason{
		Unified: ParseFinishReason(raw, hasTools),
	}
	if raw != "" {
		fr.Raw = structure.Ptr(raw)
	}
	return x.Canonical.Set("finishReason", fr)
}

// EncodeFinishReason 写出 done_reason 与 done:true。
func EncodeFinishReason(x *structure.Exchange) error {
	var fr v4.LanguageModelFinishReason
	if raw := x.Canonical.Get("finishReason"); raw.IsObject() {
		_ = json.Unmarshal([]byte(raw.Raw), &fr)
	}
	_ = x.Wire.Set("done", true)
	return x.Wire.Set("done_reason", wireDoneReasonFrom(fr))
}

// DecodeResponseTimestamp 解码 created_at(RFC3339)。
func DecodeResponseTimestamp(x *structure.Exchange) error {
	if s := x.Wire.Get("created_at").String(); s != "" {
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return x.Canonical.Set("response.timestamp", t.UTC())
		}
	}
	return nil
}

// EncodeResponseTimestamp 写出 created_at(RFC3339Nano)。
func EncodeResponseTimestamp(x *structure.Exchange) error {
	ts := time.Now().UTC().Format(time.RFC3339Nano)
	if v := x.Canonical.Get("response.timestamp"); v.Exists() && v.String() != "" {
		ts = v.String()
	}
	return x.Wire.Set("created_at", ts)
}

// DecodeProviderMetadata 保存纳秒级耗时指标(total_duration / load_duration / prompt_eval_duration / eval_duration)。
func DecodeProviderMetadata(x *structure.Exchange) error {
	md := map[string]any{}
	for _, k := range []string{"total_duration", "load_duration", "prompt_eval_duration", "eval_duration"} {
		if v := x.Wire.Get(k); v.Type == gjson.Number && v.Int() > 0 {
			md[k] = v.Int()
		}
	}
	if len(md) == 0 {
		return nil
	}
	return x.Canonical.Set("providerMetadata."+namespace, md)
}

// EncodeProviderMetadata 回写纳秒级耗时指标。
func EncodeProviderMetadata(x *structure.Exchange) error {
	for _, k := range []string{"total_duration", "load_duration", "prompt_eval_duration", "eval_duration"} {
		if v := x.Canonical.Get("providerMetadata." + namespace + "." + k); v.Type == gjson.Number && v.Int() > 0 {
			_ = x.Wire.Set(k, v.Int())
		}
	}
	return nil
}
