// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

// Package xairesponses provides xairesponses primitives.
package xairesponses

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/openai_responses"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pkgPath   = "pkg/convert/xai_responses."
	namespace = "xai"
)

var dialect = openairesponses.Dialect{Namespace: namespace}

var modelsWithoutReasoningEffort = regexp.MustCompile(`^grok-4\.20(-\d{4})?-(non-)?reasoning$`)

// ApplyReasoning handles apply reasoning.
func ApplyReasoning(x *structure.Exchange) error {
	effort := x.Canonical.Get("providerOptions." + namespace + ".reasoningEffort").String()
	level := x.Canonical.Get("reasoning").String()
	if effort == "" && level != "" && level != string(v4.LanguageModelCallOptionsReasoningProviderDefault) {
		resolved, registered := x.ResolveReasoningEffort("reasoning.effort", level, nil)
		switch {
		case registered:
			effort = resolved
		case modelsWithoutReasoningEffort.MatchString(x.Call.Model):
			x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not supported by this model.", level)})
		case level == "none":
			effort = "none"
		default:
			xhigh := "high"
			if x.Call.Model == "grok-4.6" {
				xhigh = "xhigh"
			}
			mapped, ok := map[string]string{"minimal": "low", "low": "low", "medium": "medium", "high": "high", "xhigh": xhigh}[level]
			if !ok {
				x.Warn(structure.Warning{Type: "unsupported", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not supported by this model.", level)})
				break
			}
			if mapped != level {
				x.Warn(structure.Warning{Type: "compatibility", Feature: "reasoning", Details: fmt.Sprintf("reasoning %q is not directly supported by this model. mapped to effort %q.", level, mapped)})
			}
			effort = mapped
		}
	}
	if effort == "" && level == "" && !modelsWithoutReasoningEffort.MatchString(x.Call.Model) {
		cfg := x.Canonical.Get("ext.ReasoningConfig")
		if effort = cfg.Get("effort").String(); effort != "" {
			effort, _ = x.ResolveReasoningEffort("reasoning.effort", effort, nil)
		} else {
			thinkingOff := strings.EqualFold(strings.TrimSpace(cfg.Get("mode").String()), "disabled") ||
				(cfg.Get("enabled").IsBool() && !cfg.Get("enabled").Bool())
			if thinkingOff && x.Call.HasReasoningEfforts() {
				effort, _ = x.ResolveReasoningEffort("reasoning.effort", "none", nil)
			}
		}
	}
	if effort != "" {
		if err := x.Wire.Set("reasoning.effort", effort); err != nil {
			return err
		}
	}
	if store := x.Canonical.Get("ext.SessionFacts.store"); store.Exists() && !store.Bool() {
		include := []string{}
		for _, v := range x.Wire.Get("include").Array() {
			if v.String() == "reasoning.encrypted_content" {
				return nil
			}
			include = append(include, v.String())
		}
		return x.Wire.Set("include", append(include, "reasoning.encrypted_content"))
	}
	return nil
}

// DecodeReasoning decodes reasoning from wire format.
func DecodeReasoning(x *structure.Exchange) error {
	e := x.Wire.Get("reasoning.effort")
	if e.Type != gjson.String {
		return nil
	}
	eff := ext.ReasoningConfigEffort(e.Str)
	if err := x.Canonical.Set("ext.ReasoningConfig", ext.ReasoningConfig{Effort: &eff}); err != nil {
		return err
	}
	switch v4.LanguageModelCallOptionsReasoning(e.Str) {
	case v4.LanguageModelCallOptionsReasoningNone, v4.LanguageModelCallOptionsReasoningLow, v4.LanguageModelCallOptionsReasoningMedium,
		v4.LanguageModelCallOptionsReasoningHigh, v4.LanguageModelCallOptionsReasoningXhigh:
		return x.Canonical.Set("reasoning", e.Str)
	}
	return x.Canonical.Set("providerOptions."+namespace+".reasoningEffort", e.Str)
}

func usageOf(u gjson.Result) v4.LanguageModelUsage {
	input, cached := u.Get("input_tokens").Int(), u.Get("input_tokens_details.cached_tokens").Int()
	output, reasoning := u.Get("output_tokens").Int(), u.Get("output_tokens_details.reasoning_tokens").Int()
	total, noCache := input, input-cached
	if cached > input {
		total, noCache = input+cached, input
	}
	textTokens := max(int64(0), output-reasoning)
	return v4.LanguageModelUsage{
		InputTokens:  v4.LanguageModelUsageInputTokens{Total: structure.Ptr(total), NoCache: structure.Ptr(noCache), CacheRead: structure.Ptr(cached)},
		OutputTokens: v4.LanguageModelUsageOutputTokens{Total: structure.Ptr(output), Text: structure.Ptr(textTokens), Reasoning: structure.Ptr(reasoning)},
		Raw:          []byte(u.Raw),
	}
}

// ConvertUsage handles convert usage.
func ConvertUsage(x *structure.Exchange) error {
	u := x.Wire.Get("usage")
	if !u.Exists() {
		return nil
	}
	usage := usageOf(u)
	if err := x.Canonical.Set("usage.inputTokens.total", *usage.InputTokens.Total); err != nil {
		return err
	}
	if u.Get("output_tokens").Int() < u.Get("output_tokens_details.reasoning_tokens").Int() {
		if err := x.Canonical.Set("usage.outputTokens.text", int64(0)); err != nil {
			return err
		}
	}
	return x.Canonical.Set("usage.inputTokens.noCache", *usage.InputTokens.NoCache)
}

func wireUsage(u *v4.LanguageModelUsage) map[string]any {
	in := structure.Deref(u.InputTokens.Total)
	if u.InputTokens.Total == nil {
		in = structure.Deref(u.InputTokens.NoCache) + structure.Deref(u.InputTokens.CacheRead)
	}
	return map[string]any{
		"input_tokens":               in,
		"input_tokens_details":       map[string]int64{"cached_tokens": structure.Deref(u.InputTokens.CacheRead)},
		"output_tokens":              structure.Deref(u.OutputTokens.Total),
		"output_tokens_details":      map[string]int64{"reasoning_tokens": structure.Deref(u.OutputTokens.Reasoning)},
		"total_tokens":               in + structure.Deref(u.OutputTokens.Total),
		"num_sources_used":           int64(0),
		"num_server_side_tools_used": int64(0),
	}
}

type streamUsageDecoder struct{}

func newStreamUsageDecoder(structure.Call) structure.StreamDecoder { return streamUsageDecoder{} }

func (streamUsageDecoder) DecodeFrame(f structure.Frame, out *structure.StreamDecodeOutput) error {
	if !gjson.ValidBytes(f.Data) {
		return nil
	}
	v := gjson.ParseBytes(f.Data)
	switch v.Get("type").String() {
	case "response.done", "response.completed", "response.incomplete", "response.failed":
	default:
		return nil
	}
	u := v.Get("response.usage")
	if !u.Exists() {
		return nil
	}
	raw, err := structure.MarshalRaw(usageOf(u))
	if err != nil {
		return err
	}
	out.SetFinish("usage", raw)
	return nil
}

func (streamUsageDecoder) Close(*structure.StreamDecodeOutput) error { return nil }

type streamUsageEncoder struct{}

func newStreamUsageEncoder(structure.Call) structure.StreamEncoder { return streamUsageEncoder{} }

func (streamUsageEncoder) EncodeEvent(*composite.StreamEvent, *structure.StreamEncodeOutput) error {
	return nil
}

func (streamUsageEncoder) WriteFinish(evt *composite.StreamEvent, out *structure.StreamEncodeOutput) error {
	u := evt.LanguageModelStreamPart.Usage
	if u == nil {
		return nil
	}
	w := &structure.Wire{Body: out.Frames[out.FinishCarrier].Data}
	if err := w.Set("response.usage", wireUsage(u)); err != nil {
		return err
	}
	out.Frames[out.FinishCarrier].Data = w.Body
	return nil
}

func (streamUsageEncoder) Close(*structure.StreamEncodeOutput) error { return nil }

// MapFinishReason handles map finish reason.
func MapFinishReason(s string) v4.LanguageModelFinishReasonUnified {
	switch s {
	case "stop", "completed":
		return v4.LanguageModelFinishReasonUnifiedStop
	case "length", "max_output_tokens":
		return v4.LanguageModelFinishReasonUnifiedLength
	case "tool_calls", "function_call":
		return v4.LanguageModelFinishReasonUnifiedToolCalls
	case "content_filter":
		return v4.LanguageModelFinishReasonUnifiedContentFilter
	}
	return v4.LanguageModelFinishReasonUnifiedOther
}

type finishReasonDecoder struct {
	hasFunction           bool
	hasInProgressFunction bool
	streamError           bool
}

func newFinishReasonDecoder(structure.Call) structure.StreamDecoder { return &finishReasonDecoder{} }

func isCompletedXAIFunctionCall(item gjson.Result, respIncomplete bool) bool {
	status := item.Get("status").String()
	if openairesponses.IsIncompleteItemStatus(status) || (respIncomplete && status == "in_progress") {
		return false
	}
	return item.Get("type").String() == "function_call" &&
		structure.CompleteArguments(item.Get("arguments").String())
}

func (f *finishReasonDecoder) DecodeFrame(fr structure.Frame, out *structure.StreamDecodeOutput) error {
	if len(fr.Data) == 0 || string(fr.Data) == "[DONE]" {
		return nil
	}
	set := func(unified v4.LanguageModelFinishReasonUnified, raw *string) error {
		b, err := structure.MarshalRaw(v4.LanguageModelFinishReason{Unified: unified, Raw: raw})
		if err != nil {
			return err
		}
		out.SetFinish("finishReason", b)
		return nil
	}
	if !gjson.ValidBytes(fr.Data) {
		f.streamError = true
		return set(v4.LanguageModelFinishReasonUnifiedError, nil)
	}
	v := gjson.ParseBytes(fr.Data)
	switch typ := v.Get("type").String(); typ {
	case "response.output_item.done":
		item := v.Get("item")
		if isCompletedXAIFunctionCall(item, true) {
			f.hasFunction = true
		} else if isCompletedXAIFunctionCall(item, false) {
			f.hasInProgressFunction = true
		}
	case "response.done", "response.completed", "response.incomplete":
		r := v.Get("response")
		status := r.Get("status").String()
		respIncomplete := typ == "response.incomplete" || status == "incomplete"
		for _, it := range r.Get("output").Array() {
			if isCompletedXAIFunctionCall(it, true) {
				f.hasFunction = true
			} else if !respIncomplete && isCompletedXAIFunctionCall(it, false) {
				f.hasInProgressFunction = true
			}
		}
		if f.streamError {
			return nil
		}
		if typ == "response.incomplete" {
			reason := r.Get("incomplete_details.reason").String()
			if reason == "" {
				return set(v4.LanguageModelFinishReasonUnifiedOther, structure.Ptr("incomplete"))
			}
			return set(MapFinishReason(reason), structure.Ptr(reason))
		}
		if status == "" {
			return nil
		}
		hasFunc := f.hasFunction || (!respIncomplete && f.hasInProgressFunction)
		if hasFunc {
			return set(v4.LanguageModelFinishReasonUnifiedToolCalls, structure.Ptr(status))
		}
		return set(MapFinishReason(status), structure.Ptr(status))
	case "response.failed":
		if e := v.Get("response.error"); e.Exists() && e.Type != gjson.Null {
			f.streamError = true
		}
		if reason := v.Get("response.incomplete_details.reason").String(); reason != "" {
			return set(MapFinishReason(reason), structure.Ptr(reason))
		}
		return set(v4.LanguageModelFinishReasonUnifiedError, structure.Ptr("error"))
	case "error":
		f.streamError = true
		return set(v4.LanguageModelFinishReasonUnifiedError, structure.Ptr("error"))
	}
	return nil
}

func (f *finishReasonDecoder) Close(*structure.StreamDecodeOutput) error { return nil }

// Register handles register.
func Register(r *structure.Registry) {
	r.OutputReader("xai_responses", openairesponses.ReadStreamOutput)
	dialect.RegisterShared(r, pkgPath)
	r.Func(pkgPath+"ConvertInput", ConvertInput)
	r.Func(pkgPath+"ConvertResponseFormat", ConvertResponseFormat)
	r.Func(pkgPath+"DecodeResponseFormat", DecodeResponseFormat)
	r.Func(pkgPath+"WarnUnsupportedSettings", WarnUnsupportedSettings)
	r.Func(pkgPath+"DecodeOutput", DecodeOutput)
	r.Func(pkgPath+"DecodeProviderMetadata", DecodeProviderMetadata)
	r.Func(pkgPath+"EncodeProviderMetadata", EncodeProviderMetadata)
	r.Decoder(pkgPath+"DecodeStreamEvent", newEventDecoder)
	r.Func(pkgPath+"ApplyReasoning", ApplyReasoning)
	r.Func(pkgPath+"DecodeReasoning", DecodeReasoning)
	r.Func(pkgPath+"ConvertUsage", ConvertUsage)
	r.Decoder(pkgPath+"DecodeStreamUsage", newStreamUsageDecoder)
	r.Encoder(pkgPath+"EncodeStreamUsage", newStreamUsageEncoder)
	r.Decoder(pkgPath+"DecodeStreamFinishReason", newFinishReasonDecoder)
	r.Encoder(pkgPath+"EncodeStreamFinishReason", openairesponses.NewFinishReasonEncoder)
}
