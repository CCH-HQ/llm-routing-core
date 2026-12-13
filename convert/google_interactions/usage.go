// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googleinteractions

import (
	"encoding/json"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func modalityTokens(list gjson.Result, modality string) (int64, bool) {
	var sum int64
	found := false
	for _, e := range list.Array() {
		if e.Get("modality").String() == modality {
			sum += e.Get("tokens").Int()
			found = true
		}
	}
	return sum, found
}

func groundingCount(list gjson.Result, typ string) (int64, bool) {
	var sum int64
	found := false
	for _, e := range list.Array() {
		if e.Get("type").String() == typ {
			sum += e.Get("count").Int()
			found = true
		}
	}
	return sum, found
}

// UsageOf handles usage of.
func UsageOf(u gjson.Result) (v4.LanguageModelUsage, ext.UsageExtension) {
	var usage v4.LanguageModelUsage
	var x ext.UsageExtension
	if !u.IsObject() {
		return usage, x
	}
	in, cached, out, thought := u.Get("total_input_tokens"), u.Get("total_cached_tokens"), u.Get("total_output_tokens"), u.Get("total_thought_tokens")
	toolUse := u.Get("total_tool_use_tokens")
	if in.Exists() || toolUse.Exists() {
		total := in.Int() + toolUse.Int()
		usage.InputTokens.Total = structure.Ptr(total)
		usage.InputTokens.NoCache = structure.Ptr(total - cached.Int())
	}
	if cached.Exists() {
		usage.InputTokens.CacheRead = structure.Ptr(cached.Int())
	}
	if out.Exists() || thought.Exists() {
		usage.OutputTokens.Total = structure.Ptr(out.Int() + thought.Int())
	}
	if out.Exists() {
		usage.OutputTokens.Text = structure.Ptr(out.Int())
	}
	if thought.Exists() {
		usage.OutputTokens.Reasoning = structure.Ptr(thought.Int())
	}
	usage.Raw = []byte(u.Raw)
	set := func(dst **int64, n int64, ok bool) {
		if ok {
			*dst = structure.Ptr(n)
		}
	}
	inputs, outputs, caches := u.Get("input_tokens_by_modality"), u.Get("output_tokens_by_modality"), u.Get("cached_tokens_by_modality")
	n, ok := modalityTokens(inputs, "image")
	set(&x.ImageInputTokens, n, ok)
	n, ok = modalityTokens(inputs, "audio")
	set(&x.AudioInputTokens, n, ok)
	n, ok = modalityTokens(inputs, "video")
	set(&x.VideoInputTokens, n, ok)
	n, ok = modalityTokens(outputs, "image")
	set(&x.ImageOutputTokens, n, ok)
	n, ok = modalityTokens(outputs, "audio")
	set(&x.AudioOutputTokens, n, ok)
	n, ok = modalityTokens(outputs, "video")
	set(&x.VideoOutputTokens, n, ok)
	n, ok = modalityTokens(caches, "image")
	set(&x.ImageCacheReadTokens, n, ok)
	n, ok = modalityTokens(caches, "audio")
	set(&x.AudioCacheReadTokens, n, ok)
	grounding := u.Get("grounding_tool_count")
	n, ok = groundingCount(grounding, "google_search")
	set(&x.GoogleSearchGroundingCalls, n, ok)
	n, ok = groundingCount(grounding, "google_maps")
	set(&x.GoogleMapsGroundingCalls, n, ok)
	return usage, x
}

func hasUsageExtension(x ext.UsageExtension) bool {
	for _, p := range []*int64{
		x.ImageInputTokens, x.AudioInputTokens, x.VideoInputTokens, x.ImageOutputTokens, x.AudioOutputTokens, x.VideoOutputTokens,
		x.ImageCacheReadTokens, x.AudioCacheReadTokens, x.GoogleSearchGroundingCalls, x.GoogleMapsGroundingCalls, x.ImageOutputCount,
	} {
		if p != nil {
			return true
		}
	}
	return false
}

// WireUsage handles wire usage.
func WireUsage(u *v4.LanguageModelUsage, x *ext.UsageExtension) map[string]any {
	out := map[string]any{}
	var in, toolUse, cached, text, thought int64
	if u != nil {
		// This first-turn subtotal is already included in total_input_tokens.
		if initial := gjson.GetBytes(u.Raw, "initial_input_tokens"); initial.Type == gjson.Number {
			out["initial_input_tokens"] = initial.Int()
		}
		in = structure.Deref(u.InputTokens.Total)
		if u.InputTokens.Total == nil {
			in = structure.Deref(u.InputTokens.NoCache) + structure.Deref(u.InputTokens.CacheRead)
		}
		// Canonical input includes tool prompts. Split them back out on the Interactions wire.
		if tool := gjson.GetBytes(u.Raw, "total_tool_use_tokens"); tool.Type == gjson.Number {
			toolUse = min(max(0, tool.Int()), max(0, in))
			out["total_tool_use_tokens"] = toolUse
		}
		cached = structure.Deref(u.InputTokens.CacheRead)
		thought = structure.Deref(u.OutputTokens.Reasoning)
		text = structure.Deref(u.OutputTokens.Text)
		if u.OutputTokens.Text == nil {
			text = max(0, structure.Deref(u.OutputTokens.Total)-thought)
		}
	}
	out["total_input_tokens"] = in - toolUse
	out["total_cached_tokens"] = cached
	out["total_output_tokens"] = text
	out["total_thought_tokens"] = thought
	out["total_tokens"] = in + text + thought
	if x == nil {
		return out
	}
	modalities := func(pairs ...any) []map[string]any {
		var list []map[string]any
		for i := 0; i < len(pairs); i += 2 {
			if p := pairs[i+1].(*int64); p != nil {
				list = append(list, map[string]any{"modality": pairs[i].(string), "tokens": *p})
			}
		}
		return list
	}
	if list := modalities("image", x.ImageInputTokens, "audio", x.AudioInputTokens, "video", x.VideoInputTokens); list != nil {
		out["input_tokens_by_modality"] = list
	}
	if list := modalities("image", x.ImageOutputTokens, "audio", x.AudioOutputTokens, "video", x.VideoOutputTokens); list != nil {
		out["output_tokens_by_modality"] = list
	}
	if list := modalities("image", x.ImageCacheReadTokens, "audio", x.AudioCacheReadTokens); list != nil {
		out["cached_tokens_by_modality"] = list
	}
	var grounding []map[string]any
	if x.GoogleSearchGroundingCalls != nil {
		grounding = append(grounding, map[string]any{"type": "google_search", "count": *x.GoogleSearchGroundingCalls})
	}
	if x.GoogleMapsGroundingCalls != nil {
		grounding = append(grounding, map[string]any{"type": "google_maps", "count": *x.GoogleMapsGroundingCalls})
	}
	if grounding != nil {
		out["grounding_tool_count"] = grounding
	}
	return out
}

func usageForEndpoint(endpoint string, u *v4.LanguageModelUsage, x *ext.UsageExtension) map[string]any {
	out := WireUsage(u, x)
	if isBetaEndpoint(endpoint) {
		delete(out, "initial_input_tokens")
	}
	return out
}

var usageExtensionFields = []string{
	"imageInputTokens", "audioInputTokens", "videoInputTokens", "imageOutputTokens", "audioOutputTokens", "videoOutputTokens",
	"imageCacheReadTokens", "audioCacheReadTokens", "googleSearchGroundingCalls", "googleMapsGroundingCalls",
}

// DecodeUsage decodes usage from wire format.
func DecodeUsage(x *structure.Exchange) error {
	u := x.Wire.Get("usage")
	if !u.IsObject() {
		return nil
	}
	usage, ux := UsageOf(u)
	if err := x.Canonical.Set("usage", usage); err != nil {
		return err
	}
	raw, err := structure.MarshalRaw(ux)
	if err != nil {
		return err
	}
	for _, field := range usageExtensionFields {
		if v := gjson.GetBytes(raw, field); v.Exists() {
			if err := x.Canonical.SetRaw("ext.UsageExtension."+field, []byte(v.Raw)); err != nil {
				return err
			}
		}
	}
	return nil
}

// EncodeUsage encodes usage into wire format.
func EncodeUsage(x *structure.Exchange) error {
	var usage *v4.LanguageModelUsage
	if raw := x.Canonical.Get("usage"); raw.IsObject() {
		usage = &v4.LanguageModelUsage{}
		if err := json.Unmarshal([]byte(raw.Raw), usage); err != nil {
			return err
		}
	}
	var ux *ext.UsageExtension
	if raw := x.Canonical.Get("ext.UsageExtension"); raw.IsObject() {
		ux = &ext.UsageExtension{}
		if err := json.Unmarshal([]byte(raw.Raw), ux); err != nil {
			return err
		}
	}
	if usage == nil && ux == nil {
		return nil
	}
	return x.Wire.Set("usage", usageForEndpoint(x.Call.Endpoint, usage, ux))
}
