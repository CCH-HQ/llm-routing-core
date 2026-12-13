// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package anthropicmessages

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
	"github.com/CCH-HQ/llm-routing-core/jsonview"
)

// DecodeContent decodes content from wire format.
func DecodeContent(x *structure.Exchange) error {
	content := decodeContent(x.Wire.Get("content"))
	if !structure.AnthropicClaudeEndpoint(x.Call.Endpoint) {

		for i := range content {
			if content[i].Type == v4.LanguageModelContentTypeReasoning {
				delete(content[i].ProviderMetadata, namespace)
			}
		}
	}
	if content == nil {
		content = []composite.Content{}
	}
	return x.Canonical.SetContent(content)
}

func nativeBlock(x *composite.PartExt) gjson.Result {
	if x == nil {
		return gjson.Result{}
	}
	if x.ServerToolCall != nil {
		return gjson.ParseBytes(x.ServerToolCall.Native)
	}
	if x.ServerToolResult != nil {
		return gjson.ParseBytes(x.ServerToolResult.Native)
	}
	return gjson.Result{}
}

func encodeContentBlock(x *structure.Exchange, c composite.Content) ([]map[string]any, map[string]bool, bool, error) {
	switch c.Type {
	case v4.LanguageModelContentTypeText:
		var extCits []ext.Citation
		if c.Ext != nil {
			extCits = c.Ext.Citation
		}
		cits := structure.EffectiveCitations(extCits, c.ProviderMetadata)
		blocks, urls, audited := textBlocks(x, structure.Deref(c.Text), cits)
		return blocks, urls, audited || len(cits) > 0, nil
	case v4.LanguageModelContentTypeFile:

		if g, ok := structure.GeneratedImageOf(structure.Deref(c.MediaType), c.Data); ok {
			return []map[string]any{plainTextBlock(g.Markdown())}, nil, false, nil
		}
		return nil, nil, false, nil
	case v4.LanguageModelContentTypeReasoning:
		if r := structure.AnthropicThinkingOption(c.ProviderMetadata, "redactedData", x.Call.Endpoint); r.Exists() {
			return []map[string]any{{"type": "redacted_thinking", "data": r.String()}}, nil, false, nil
		}
		return []map[string]any{{"type": "thinking", "thinking": structure.Deref(c.Text), "signature": structure.AnthropicResponseThinkingOption(c.ProviderMetadata, "signature", x.Call).String()}}, nil, false, nil
	case v4.LanguageModelContentTypeToolCall:
		if structure.Deref(c.ProviderExecuted) {

			if call := structure.GatewayCall(c.Ext); call != nil {
				return []map[string]any{gatewayCallBlock(call)}, nil, false, nil
			}
			nb, err := nativeBlocks(nativeBlock(c.Ext))
			return nb, nil, false, err
		}
		input := json.RawMessage(structure.Deref(c.Input))
		if !gjson.ValidBytes(input) || !gjson.ParseBytes(input).IsObject() {
			input = json.RawMessage("{}")
		}
		return []map[string]any{{"type": "tool_use", "id": structure.Deref(c.ToolCallID), "name": structure.Deref(c.ToolName), "input": input}}, nil, false, nil
	case v4.LanguageModelContentTypeToolResult:
		if result := structure.GatewayResult(c.Ext); result != nil {
			return []map[string]any{gatewayResultBlock(result)}, nil, false, nil
		}
		nb, err := nativeBlocks(nativeBlock(c.Ext))
		return nb, nil, false, err
	}
	return nil, nil, false, nil
}

func nativeBlocks(b gjson.Result) ([]map[string]any, error) {
	obj, err := nativeObject(b)
	if err != nil || obj == nil {
		return nil, err
	}
	return []map[string]any{obj}, nil
}

func nativeObject(b gjson.Result) (map[string]any, error) {
	if !b.IsObject() {
		return nil, nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(b.Raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// EncodeContent encodes content into wire format.
func EncodeContent(x *structure.Exchange) error {
	content, _, err := x.Canonical.Content()
	if err != nil {
		return err
	}
	blocks := []map[string]any{}
	var seenURLs map[string]bool
	hadCit := false
	for _, c := range content {
		if c.Type == v4.LanguageModelContentTypeSource {
			u := structure.Deref(c.URL)
			if u != "" {
				if !seenURLs[u] {
					if seenURLs == nil {
						seenURLs = map[string]bool{}
					}
					seenURLs[u] = true
					x.AuditLossy("content[].citations", "anthropic citations require native document_index or encrypted_index")
				}
			} else if !hadCit {
				x.AuditLossy("content[].citations", "anthropic citations require native document_index or encrypted_index")
			}
			continue
		}
		b, urls, cited, err := encodeContentBlock(x, c)
		if err != nil {
			return err
		}
		seenURLs, hadCit = urls, cited
		blocks = append(blocks, b...)
	}
	if err := x.Wire.Set("type", "message"); err != nil {
		return err
	}
	if err := x.Wire.Set("role", "assistant"); err != nil {
		return err
	}
	if err := x.Wire.SetContent("content", blocks, x.Canonical.PromptBytes()); err != nil {
		return err
	}
	return writeClientMessageDefaults(x)
}

// clientMessageDefaults are the members the official Message schema requires but allows null; the gateway writes null
// when it has no value. diagnostics and usage.speed are required since anthropic-sdk-go v2.21.0.
var clientMessageDefaults = []string{
	"container",
	"diagnostics",
	"stop_details",
	"stop_reason",
	"stop_sequence",
	"usage.cache_creation",
	"usage.cache_creation_input_tokens",
	"usage.cache_read_input_tokens",
	"usage.inference_geo",
	"usage.output_tokens_details",
	"usage.server_tool_use",
	"usage.service_tier",
	"usage.speed",
}

func writeClientMessageDefaults(x *structure.Exchange) error {
	w := x.Wire
	if !w.Get("id").Exists() {
		if err := w.Set("id", "msg_"+structure.GenerateID()); err != nil {
			return err
		}
	}
	if !w.Get("model").Exists() {
		if err := w.Set("model", x.Call.Model); err != nil {
			return err
		}
	}
	for _, path := range []string{"usage.input_tokens", "usage.output_tokens"} {
		if w.Get(path).Exists() {
			continue
		}
		if err := w.Set(path, 0); err != nil {
			return err
		}
	}
	for _, partial := range []struct{ object, a, b string }{
		{"usage.cache_creation", "ephemeral_1h_input_tokens", "ephemeral_5m_input_tokens"},
		{"usage.server_tool_use", "web_fetch_requests", "web_search_requests"},
	} {
		if !w.Get(partial.object).IsObject() {
			continue
		}
		for _, key := range []string{partial.a, partial.b} {
			if w.Get(partial.object + "." + key).Exists() {
				continue
			}
			if err := w.Set(partial.object+"."+key, 0); err != nil {
				return err
			}
		}
	}
	for _, path := range clientMessageDefaults {
		if w.Get(path).Exists() {
			continue
		}
		if err := w.SetRaw(path, []byte("null")); err != nil {
			return err
		}
	}
	return nil
}

// MapStopReason handles map stop reason.
func MapStopReason(s string) v4.LanguageModelFinishReasonUnified {
	switch s {
	case "pause_turn", "end_turn", "stop_sequence":
		return v4.LanguageModelFinishReasonUnifiedStop
	case "refusal", "sensitive":
		return v4.LanguageModelFinishReasonUnifiedContentFilter
	case "tool_use":
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	case "max_tokens", "model_context_window_exceeded":
		return v4.LanguageModelFinishReasonUnifiedLength
	}
	return v4.LanguageModelFinishReasonUnifiedOther
}

// DecodeFinishReason decodes finish reason from wire format.
func DecodeFinishReason(x *structure.Exchange) error {
	return x.Canonical.Set("finishReason.unified", MapStopReason(x.Wire.Get("stop_reason").String()))
}

// DecodeProviderMetadata decodes provider metadata from wire format.
func DecodeProviderMetadata(x *structure.Exchange) error {
	raw, err := structure.JSONStringify(providerMetadataOf(gjson.Parse(jsonview.Of(x.Wire.Body))))
	if err != nil {
		return err
	}
	return x.Canonical.SetRaw("providerMetadata."+namespace, []byte(raw))
}

// EncodeProviderMetadata encodes provider metadata into wire format.
func EncodeProviderMetadata(x *structure.Exchange) error {
	s := x.Canonical.Get("providerMetadata." + namespace + ".stopSequence")
	if !s.Exists() {
		return x.Wire.SetRaw("stop_sequence", []byte("null"))
	}
	return x.Wire.SetRaw("stop_sequence", []byte(s.Raw))
}

func usageOf(u gjson.Result) (v4.LanguageModelUsage, ext.UsageExtension) {
	input, output := u.Get("input_tokens").Int(), u.Get("output_tokens").Int()
	cw, cr := u.Get("cache_creation_input_tokens").Int(), u.Get("cache_read_input_tokens").Int()
	in, out, read, write, present, hasRead, hasWrite := catalog.AnthropicIterationTotals(u.Get("iterations"))
	if present {
		input, output = in, out
	}
	if hasRead {
		cr = read
	}
	if hasWrite {
		cw = write
	}
	usage := v4.LanguageModelUsage{
		InputTokens:  v4.LanguageModelUsageInputTokens{Total: structure.Ptr(input + cw + cr), NoCache: structure.Ptr(input), CacheRead: structure.Ptr(cr), CacheWrite: structure.Ptr(cw)},
		OutputTokens: v4.LanguageModelUsageOutputTokens{Total: structure.Ptr(output)},
		Raw:          json.RawMessage(u.Raw),
	}
	if r := u.Get("output_tokens_details.thinking_tokens"); r.Exists() && r.Type == gjson.Number {
		thinking := max(r.Int(), 0)
		usage.OutputTokens.Reasoning = structure.Ptr(thinking)
		usage.OutputTokens.Text = structure.Ptr(max(output-thinking, 0))
	}
	var x ext.UsageExtension
	if v := u.Get("cache_creation.ephemeral_5m_input_tokens"); v.Exists() {
		x.CacheWriteTokens5m = structure.Ptr(v.Int())
	}
	if v := u.Get("cache_creation.ephemeral_1h_input_tokens"); v.Exists() {
		x.CacheWriteTokens1h = structure.Ptr(v.Int())
	}
	if v := u.Get("server_tool_use.web_search_requests"); v.Exists() {
		x.WebSearchCalls = structure.Ptr(v.Int())
	}
	if v := u.Get("server_tool_use.web_fetch_requests"); v.Exists() {
		x.WebFetchCalls = structure.Ptr(v.Int())
	}
	advisorUsage(u, &x)
	return usage, x
}

func advisorUsage(u gjson.Result, x *ext.UsageExtension) {
	var in, out, read, write int64
	found := false
	for _, it := range u.Get("iterations").Array() {
		if it.Get("type").String() != "advisor_message" {
			continue
		}
		found = true
		read += it.Get("cache_read_input_tokens").Int()
		write += it.Get("cache_creation_input_tokens").Int()
		in += it.Get("input_tokens").Int() + it.Get("cache_read_input_tokens").Int() + it.Get("cache_creation_input_tokens").Int()
		out += it.Get("output_tokens").Int()
	}
	if !found {
		return
	}
	x.AdvisorInputTokens, x.AdvisorOutputTokens = structure.Ptr(in), structure.Ptr(out)
	x.AdvisorCacheReadTokens, x.AdvisorCacheWriteTokens = structure.Ptr(read), structure.Ptr(write)
}

// DecodeUsageTotals decodes usage totals from wire format.
func DecodeUsageTotals(x *structure.Exchange) error {
	u := x.Wire.Get("usage")
	if !u.IsObject() {
		return nil
	}
	usage, extension := usageOf(u)
	for path, v := range map[string]*int64{
		"usage.inputTokens.total": usage.InputTokens.Total, "usage.inputTokens.noCache": usage.InputTokens.NoCache,
		"usage.outputTokens.total": usage.OutputTokens.Total, "usage.outputTokens.text": usage.OutputTokens.Text,
		"ext.UsageExtension.advisorInputTokens":      extension.AdvisorInputTokens,
		"ext.UsageExtension.advisorOutputTokens":     extension.AdvisorOutputTokens,
		"ext.UsageExtension.advisorCacheReadTokens":  extension.AdvisorCacheReadTokens,
		"ext.UsageExtension.advisorCacheWriteTokens": extension.AdvisorCacheWriteTokens,
	} {
		if v == nil {
			continue
		}
		if err := x.Canonical.Set(path, *v); err != nil {
			return err
		}
	}
	return nil
}

func wireUsage(u *v4.LanguageModelUsage, x *ext.UsageExtension) map[string]any {
	out := map[string]any{
		"input_tokens":                max(0, structure.Deref(u.InputTokens.NoCache)),
		"cache_creation_input_tokens": structure.Deref(u.InputTokens.CacheWrite),
		"cache_read_input_tokens":     structure.Deref(u.InputTokens.CacheRead),
		"output_tokens":               structure.Deref(u.OutputTokens.Total),
		"output_tokens_details":       nil,
		"server_tool_use":             nil,
	}
	if u.OutputTokens.Reasoning != nil {
		out["output_tokens_details"] = map[string]any{"thinking_tokens": *u.OutputTokens.Reasoning}
	}
	if u.InputTokens.NoCache == nil && u.InputTokens.Total != nil {
		out["input_tokens"] = max(0, *u.InputTokens.Total-structure.Deref(u.InputTokens.CacheRead)-structure.Deref(u.InputTokens.CacheWrite))
	}
	if x != nil {
		if x.CacheWriteTokens5m != nil || x.CacheWriteTokens1h != nil {
			out["cache_creation"] = map[string]any{
				"ephemeral_5m_input_tokens": structure.Deref(x.CacheWriteTokens5m),
				"ephemeral_1h_input_tokens": structure.Deref(x.CacheWriteTokens1h),
			}
		}
		if x.WebSearchCalls != nil || x.WebFetchCalls != nil {
			out["server_tool_use"] = map[string]any{
				"web_search_requests": structure.Deref(x.WebSearchCalls),
				"web_fetch_requests":  structure.Deref(x.WebFetchCalls),
			}
		}
	}
	return out
}
