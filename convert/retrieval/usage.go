// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"fmt"
	"sort"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var usageSetters = map[catgen.UsageTarget]func(u *Usage, v int64){
	catgen.UsageTargetInputTokens:      func(u *Usage, v int64) { u.InputTokens = v },
	catgen.UsageTargetImageInputTokens: func(u *Usage, v int64) { u.ImageInputTokens = v },
	catgen.UsageTargetImageInputCount:  func(u *Usage, v int64) { u.ImageInputCount = v },
	catgen.UsageTargetImageInputPixels: func(u *Usage, v int64) { u.ImageInputPixels = v },
	catgen.UsageTargetAudioInputTokens: func(u *Usage, v int64) { u.AudioInputTokens = v },
	catgen.UsageTargetAudioInputMillis: func(u *Usage, v int64) { u.AudioInputMillis = v },
	catgen.UsageTargetVideoInputTokens: func(u *Usage, v int64) { u.VideoInputTokens = v },
	catgen.UsageTargetVideoInputMillis: func(u *Usage, v int64) { u.VideoInputMillis = v },
	catgen.UsageTargetVideoInputPixels: func(u *Usage, v int64) { u.VideoInputPixels = v },
	catgen.UsageTargetDocumentInputTokens: func(u *Usage, v int64) {
		u.DocumentInputTokens = v
	},
	catgen.UsageTargetInputCharacters:   func(u *Usage, v int64) { u.InputCharacters = v },
	catgen.UsageTargetRerankSearchUnits: func(u *Usage, v int64) { u.RerankSearchUnits = v },
}

// UsageOf handles usage of.
func UsageOf(ep *catgen.Endpoint, body []byte) (Usage, error) {
	if ep == nil || ep.Usage == nil {
		return Usage{}, nil
	}
	values, err := catalog.EvaluateBody(ep.Usage, body, catalog.UsageSources{})
	if err != nil {
		return Usage{}, err
	}
	targets := make([]string, 0, len(values.Values))
	for target := range values.Values {
		targets = append(targets, string(target))
	}
	sort.Strings(targets)
	var out Usage
	for _, target := range targets {
		set, ok := usageSetters[catgen.UsageTarget(target)]
		if !ok {
			return Usage{}, fmt.Errorf("usage target %s is not an embedding or rerank metering field", target)
		}
		set(&out, values.Values[catgen.UsageTarget(target)])
	}
	return out, nil
}

type counter struct {
	view func(u *Usage) *int64
	comp func(u *composite.Usage) **int64
}

var counters = []counter{
	{func(u *Usage) *int64 { return &u.ImageInputTokens }, func(u *composite.Usage) **int64 { return &u.Ext.ImageInputTokens }},
	{func(u *Usage) *int64 { return &u.ImageInputCount }, func(u *composite.Usage) **int64 { return &u.Ext.ImageInputCount }},
	{func(u *Usage) *int64 { return &u.ImageInputPixels }, func(u *composite.Usage) **int64 { return &u.Ext.ImageInputPixels }},
	{func(u *Usage) *int64 { return &u.AudioInputTokens }, func(u *composite.Usage) **int64 { return &u.Ext.AudioInputTokens }},
	{func(u *Usage) *int64 { return &u.AudioInputMillis }, func(u *composite.Usage) **int64 { return &u.Ext.AudioInputMillis }},
	{func(u *Usage) *int64 { return &u.VideoInputTokens }, func(u *composite.Usage) **int64 { return &u.Ext.VideoInputTokens }},
	{func(u *Usage) *int64 { return &u.VideoInputMillis }, func(u *composite.Usage) **int64 { return &u.Ext.VideoInputMillis }},
	{func(u *Usage) *int64 { return &u.VideoInputPixels }, func(u *composite.Usage) **int64 { return &u.Ext.VideoInputPixels }},
	{func(u *Usage) *int64 { return &u.DocumentInputTokens }, func(u *composite.Usage) **int64 { return &u.Ext.DocumentInputTokens }},
	{func(u *Usage) *int64 { return &u.InputCharacters }, func(u *composite.Usage) **int64 { return &u.Ext.InputCharacters }},
	{func(u *Usage) *int64 { return &u.RerankSearchUnits }, func(u *composite.Usage) **int64 { return &u.Ext.RerankSearchUnits }},
	{func(u *Usage) *int64 { return &u.VideoEmbeddingsEssential }, func(u *composite.Usage) **int64 { return &u.Ext.VideoEmbeddingsEssential }},
	{func(u *Usage) *int64 { return &u.VideoEmbeddingsStandard }, func(u *composite.Usage) **int64 { return &u.Ext.VideoEmbeddingsStandard }},
	{func(u *Usage) *int64 { return &u.VideoEmbeddingsPlus }, func(u *composite.Usage) **int64 { return &u.Ext.VideoEmbeddingsPlus }},
}

// CompositeUsage handles composite usage.
func (u Usage) CompositeUsage() composite.Usage {
	var out composite.Usage
	if u.InputTokens != 0 {
		v := u.InputTokens
		out.Tokens.InputTokens.Total = &v
	}
	for _, c := range counters {
		if v := *c.view(&u); v != 0 {
			field := c.comp(&out)
			*field = &v
		}
	}
	return out
}

// UsageFromComposite handles usage from composite.
func UsageFromComposite(cu composite.Usage) Usage {
	var out Usage
	if cu.Tokens.InputTokens.Total != nil {
		out.InputTokens = *cu.Tokens.InputTokens.Total
	}
	for _, c := range counters {
		if p := *c.comp(&cu); p != nil {
			field := c.view(&out)
			*field = *p
		}
	}
	return out
}
