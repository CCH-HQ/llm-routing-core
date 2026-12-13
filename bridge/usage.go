// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package bridge

import (
	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func usageFields(x *ext.UsageExtension, u *canonical.Usage) []struct {
	ext *(*int64)
	old *int64
} {
	return []struct {
		ext *(*int64)
		old *int64
	}{
		{&x.CacheWriteTokens5m, &u.CacheWriteTokens5m},
		{&x.CacheWriteTokens1h, &u.CacheWriteTokens1h},
		{&x.CacheStorageTokenMillis, &u.CacheStorageTokenMillis},
		{&x.AudioInputTokens, &u.InputAudioTokens},
		{&x.AudioOutputTokens, &u.OutputAudioTokens},
		{&x.AudioCacheReadTokens, &u.AudioCacheReadTokens},
		{&x.AudioCacheWriteTokens, &u.AudioCacheWriteTokens},
		{&x.SessionDurationMillis, &u.SessionDurationMillis},
		{&x.AudioInputMillis, &u.AudioInputMillis},
		{&x.AudioOutputMillis, &u.AudioOutputMillis},
		{&x.SpeechInputChars, &u.SpeechInputChars},
		{&x.ImageInputCount, &u.ImageInputCount},
		{&x.ImageInputTokens, &u.ImageInputTokens},
		{&x.ImageCacheReadTokens, &u.ImageCacheReadTokens},
		{&x.ImageOutputCount, &u.ImageOutputCount},
		{&x.ImageOutputTokens, &u.ImageOutputTokens},
		{&x.ImageOutputCount512px, &u.ImageOutputCount512px},
		{&x.ImageOutputCount1024px, &u.ImageOutputCount1024px},
		{&x.ImageOutputCount2048px, &u.ImageOutputCount2048px},
		{&x.ImageOutputCount4096px, &u.ImageOutputCount4096px},
		{&x.ImageOutputCount8192px, &u.ImageOutputCount8192px},
		{&x.VideoInputMillis, &u.VideoInputMillis},
		{&x.VideoInputTokens, &u.VideoInputTokens},
		{&x.DocumentInputTokens, &u.DocumentInputTokens},
		{&x.WebSearchCalls, &u.WebSearchCalls},
		{&x.WebSearchImageCalls, &u.WebSearchImageCalls},
		{&x.WebFetchCalls, &u.WebFetchCalls},
		{&x.GoogleSearchGroundingCalls, &u.GoogleSearchGroundingCalls},
		{&x.GoogleMapsGroundingCalls, &u.GoogleMapsGroundingCalls},
		{&x.FileSearchCalls, &u.FileSearchCalls},
		{&x.ContainerMibMillis, &u.ContainerMiBMillis},
		{&x.ContainerSessionMinutes1gb, &u.ContainerSessionMinutes1GB},
		{&x.ContainerSessionMinutes4gb, &u.ContainerSessionMinutes4GB},
		{&x.ContainerSessionMinutes16gb, &u.ContainerSessionMinutes16GB},
		{&x.ContainerSessionMinutes64gb, &u.ContainerSessionMinutes64GB},
		{&x.FileStorageMibMillis, &u.FileStorageMiBMillis},
		{&x.MusicSongs, &u.MusicSongs},
	}
}

// OldUsage handles old usage.
func OldUsage(tokens *v4.LanguageModelUsage, x *ext.UsageExtension) canonical.Usage {
	var u canonical.Usage
	if tokens != nil {
		in, out := tokens.InputTokens, tokens.OutputTokens
		u.CacheReadTokens = deref(in.CacheRead)
		u.CacheWriteTokens = deref(in.CacheWrite)
		u.InputTokens = deref(in.Total)
		if in.Total == nil {
			u.InputTokens = deref(in.NoCache) + u.CacheReadTokens + u.CacheWriteTokens
		}
		u.OutputTokens = deref(out.Total)
		if out.Total == nil {
			u.OutputTokens = deref(out.Text) + deref(out.Reasoning)
		}
		u.ReasoningTokens = deref(out.Reasoning)
		u.TotalTokens = u.InputTokens + u.OutputTokens
	}
	if x != nil {
		for _, f := range usageFields(x, &u) {
			*f.old = deref(*f.ext)
		}
	}
	return u
}

// CompositeUsage handles composite usage.
func CompositeUsage(u canonical.Usage) (v4.LanguageModelUsage, ext.UsageExtension) {
	read := u.CacheReadTokens
	if read == 0 {
		read = u.CachedInputTokens
	}
	write := max(u.CacheWriteTokens, u.CacheWriteTokens5m+u.CacheWriteTokens1h)
	tokens := v4.LanguageModelUsage{
		InputTokens: v4.LanguageModelUsageInputTokens{
			Total: ptr(u.InputTokens), NoCache: ptr(max(u.InputTokens-read-write, 0)), CacheRead: ptr(read), CacheWrite: ptr(write),
		},
		OutputTokens: v4.LanguageModelUsageOutputTokens{
			Total: ptr(u.OutputTokens), Text: ptr(max(u.OutputTokens-u.ReasoningTokens, 0)), Reasoning: ptr(u.ReasoningTokens),
		},
	}
	var x ext.UsageExtension
	for _, f := range usageFields(&x, &u) {
		if *f.old != 0 {
			*f.ext = ptr(*f.old)
		}
	}
	return tokens, x
}

func usageSet(x ext.UsageExtension) bool {
	var u canonical.Usage
	for _, f := range usageFields(&x, &u) {
		if deref(*f.ext) != 0 {
			return true
		}
	}
	return false
}

const anthropicRefusal = "refusal"

func oldStopReason(fr v4.LanguageModelFinishReason) canonical.StopReason {
	switch fr.Unified {
	case v4.LanguageModelFinishReasonUnifiedStop:
		return canonical.StopReasonEnd
	case v4.LanguageModelFinishReasonUnifiedLength:
		return canonical.StopReasonMaxTokens
	case v4.LanguageModelFinishReasonUnifiedToolCalls:
		return canonical.StopReasonToolUse
	case v4.LanguageModelFinishReasonUnifiedContentFilter:
		if deref(fr.Raw) == anthropicRefusal {
			return anthropicRefusal
		}
		return "content_filter"
	case v4.LanguageModelFinishReasonUnifiedError:
		return "error"
	}
	if fr.Raw != nil && *fr.Raw != "" {
		return canonical.StopReason(*fr.Raw)
	}
	return canonical.StopReasonEnd
}

func compositeFinishReason(r canonical.StopReason) v4.LanguageModelFinishReason {
	out := v4.LanguageModelFinishReason{Unified: v4.LanguageModelFinishReasonUnifiedOther}
	if r != "" {
		out.Raw = ptr(string(r))
	}
	switch r {
	case canonical.StopReasonEnd, canonical.StopReasonStop, "", "stop_sequence", "pause_turn", "STOP", "completed":
		out.Unified = v4.LanguageModelFinishReasonUnifiedStop
	case canonical.StopReasonMaxTokens, "length", "MAX_TOKENS", "max_output_tokens", "model_context_window_exceeded":
		out.Unified = v4.LanguageModelFinishReasonUnifiedLength
	case canonical.StopReasonToolUse, "tool_calls", "function_call":
		out.Unified = v4.LanguageModelFinishReasonUnifiedToolCalls
	case "content_filter", anthropicRefusal, "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
		out.Unified = v4.LanguageModelFinishReasonUnifiedContentFilter
	case "error", "MALFORMED_FUNCTION_CALL":
		out.Unified = v4.LanguageModelFinishReasonUnifiedError
	}
	return out
}
