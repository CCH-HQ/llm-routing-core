// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var tokenTargets = map[catgen.UsageTarget]bool{
	catgen.UsageTargetInputTokens:        true,
	catgen.UsageTargetOutputTokens:       true,
	catgen.UsageTargetCachedInputTokens:  true,
	catgen.UsageTargetReasoningTokens:    true,
	catgen.UsageTargetCacheWriteTokens5m: true,
	catgen.UsageTargetCacheWriteTokens1h: true,
}

var videoTierTargets = map[string][2]catgen.UsageTarget{
	"480p":  {catgen.UsageTargetVideoOutputMillis480p, catgen.UsageTargetVideoOutputMillis480pAudio},
	"540p":  {catgen.UsageTargetVideoOutputMillis540p, catgen.UsageTargetVideoOutputMillis540pAudio},
	"720p":  {catgen.UsageTargetVideoOutputMillis720p, catgen.UsageTargetVideoOutputMillis720pAudio},
	"768p":  {catgen.UsageTargetVideoOutputMillis768p, catgen.UsageTargetVideoOutputMillis768pAudio},
	"1080p": {catgen.UsageTargetVideoOutputMillis1080p, catgen.UsageTargetVideoOutputMillis1080pAudio},
	"2k":    {catgen.UsageTargetVideoOutputMillis2k, catgen.UsageTargetVideoOutputMillis2kAudio},
	"4k":    {catgen.UsageTargetVideoOutputMillis4k, catgen.UsageTargetVideoOutputMillis4kAudio},
}

var VideoTiers = []string{"480p", "540p", "720p", "768p", "1080p", "2k", "4k"}

var videoTargets = func() map[catgen.UsageTarget]bool {
	out := map[catgen.UsageTarget]bool{
		catgen.UsageTargetVideoOutputMillis:      true,
		catgen.UsageTargetVideoOutputMillisAudio: true,
	}
	for _, pair := range videoTierTargets {
		out[pair[0]], out[pair[1]] = true, true
	}
	return out
}()

var extFields = func() map[string]int {
	out := map[string]int{}
	t := reflect.TypeFor[ext.UsageExtension]()
	for i := range t.NumField() {
		if t.Field(i).Type == reflect.TypeFor[*int64]() {
			out[strings.ToLower(t.Field(i).Name)] = i
		}
	}
	return out
}()

func extField(target catgen.UsageTarget) (int, bool) {
	var buf [64]byte
	key := buf[:0]
	for i := 0; i < len(target); i++ {
		if target[i] != '_' {
			key = append(key, target[i])
		}
	}
	i, ok := extFields[string(key)]
	return i, ok
}

// CanonicalUsage handles canonical usage.
func CanonicalUsage(in Usage) (composite.Usage, error) {
	var u composite.Usage
	ptr := func(v int64) *int64 { return &v }
	get := func(target catgen.UsageTarget) (int64, bool) { return in.Get(target) }

	if v, ok := get(catgen.UsageTargetInputTokens); ok {
		u.Tokens.InputTokens.Total = ptr(v)
	}
	if v, ok := get(catgen.UsageTargetCachedInputTokens); ok {
		u.Tokens.InputTokens.CacheRead = ptr(v)
	}
	w5, ok5 := get(catgen.UsageTargetCacheWriteTokens5m)
	w1, ok1 := get(catgen.UsageTargetCacheWriteTokens1h)
	if ok5 || ok1 {
		u.Tokens.InputTokens.CacheWrite = ptr(w5 + w1)
	}
	if total := u.Tokens.InputTokens.Total; total != nil {
		u.Tokens.InputTokens.NoCache = ptr(max(*total-deref(u.Tokens.InputTokens.CacheRead)-deref(u.Tokens.InputTokens.CacheWrite), 0))
	}
	if v, ok := get(catgen.UsageTargetOutputTokens); ok {
		u.Tokens.OutputTokens.Total = ptr(v)
	}
	if v, ok := get(catgen.UsageTargetReasoningTokens); ok {
		u.Tokens.OutputTokens.Reasoning = ptr(v)
	}
	if total := u.Tokens.OutputTokens.Total; total != nil {
		u.Tokens.OutputTokens.Text = ptr(max(*total-deref(u.Tokens.OutputTokens.Reasoning), 0))
	}

	x := reflect.ValueOf(&u.Ext).Elem()
	for target, v := range in.Values {
		if videoTargets[target] || (tokenTargets[target] && target != catgen.UsageTargetCacheWriteTokens5m && target != catgen.UsageTargetCacheWriteTokens1h) {
			continue
		}
		i, ok := extField(target)
		if !ok {
			return composite.Usage{}, fmt.Errorf("%w: usage target %q has no ext.UsageExtension field", ErrUsageRule, target)
		}
		x.Field(i).Set(reflect.ValueOf(ptr(v)))
	}
	u.Ext.VideoOutputs = videoSegments(in)
	if len(in.BySizeQuality) > 0 {
		u.Ext.ImageOutputCountBySizeQuality = make(map[string]int64, len(in.BySizeQuality))
		for k, v := range in.BySizeQuality {
			u.Ext.ImageOutputCountBySizeQuality[k] = v
		}
	}
	return u, nil
}

func videoSegments(in Usage) []ext.VideoOutputSegment {
	hasVideo := false
	for target := range videoTargets {
		if _, ok := in.Values[target]; ok {
			hasVideo = true
			break
		}
	}
	if !hasVideo {
		return nil
	}
	var segs []ext.VideoOutputSegment
	add := func(millis int64, resolution string, audio bool) {
		if millis <= 0 {
			return
		}
		seg := ext.VideoOutputSegment{Millis: millis}
		if resolution != "" {
			seg.Resolution = &resolution
		}
		if audio {
			seg.WithAudio = &audio
		}
		segs = append(segs, seg)
	}
	var sized, sizedAudio int64
	for _, tier := range VideoTiers {
		pair := videoTierTargets[tier]
		all, _ := in.Get(pair[0])
		audio, _ := in.Get(pair[1])

		all = max(all, audio)
		add(audio, tier, true)
		add(all-audio, tier, false)
		sized += all
		sizedAudio += audio
	}
	total, _ := in.Get(catgen.UsageTargetVideoOutputMillis)
	totalAudio, _ := in.Get(catgen.UsageTargetVideoOutputMillisAudio)
	unsized := max(max(total, totalAudio)-sized, 0)
	unsizedAudio := min(max(totalAudio-sizedAudio, 0), unsized)
	add(unsizedAudio, "", true)
	add(unsized-unsizedAudio, "", false)
	return segs
}

func deref(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
