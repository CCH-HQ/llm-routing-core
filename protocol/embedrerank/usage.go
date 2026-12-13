// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"fmt"
	"sort"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

var usageSetters = map[catgen.UsageTarget]func(u *canonical.Usage, v int64){
	catgen.UsageTargetInputTokens:      func(u *canonical.Usage, v int64) { u.InputTokens = v },
	catgen.UsageTargetImageInputTokens: func(u *canonical.Usage, v int64) { u.ImageInputTokens = v },
	catgen.UsageTargetImageInputCount:  func(u *canonical.Usage, v int64) { u.ImageInputCount = v },
	catgen.UsageTargetImageInputPixels: func(u *canonical.Usage, v int64) { u.ImageInputPixels = v },
	catgen.UsageTargetAudioInputTokens: func(u *canonical.Usage, v int64) { u.InputAudioTokens = v },
	catgen.UsageTargetAudioInputMillis: func(u *canonical.Usage, v int64) { u.AudioInputMillis = v },
	catgen.UsageTargetVideoInputTokens: func(u *canonical.Usage, v int64) { u.VideoInputTokens = v },
	catgen.UsageTargetVideoInputMillis: func(u *canonical.Usage, v int64) { u.VideoInputMillis = v },
	catgen.UsageTargetVideoInputPixels: func(u *canonical.Usage, v int64) { u.VideoInputPixels = v },
	catgen.UsageTargetDocumentInputTokens: func(u *canonical.Usage, v int64) {
		u.DocumentInputTokens = v
	},
	catgen.UsageTargetInputCharacters: func(u *canonical.Usage, v int64) { u.InputCharacters = v },
	catgen.UsageTargetRerankSearchUnits: func(u *canonical.Usage, v int64) {
		u.RerankSearchUnits = v
	},
}

// UsageOf handles usage of.
func UsageOf(ep *catgen.Endpoint, body []byte) (canonical.Usage, error) {
	if ep == nil || ep.Usage == nil {
		return canonical.Usage{}, nil
	}
	values, err := catalog.EvaluateBody(ep.Usage, body, catalog.UsageSources{})
	if err != nil {
		return canonical.Usage{}, err
	}
	targets := make([]string, 0, len(values.Values))
	for target := range values.Values {
		targets = append(targets, string(target))
	}
	sort.Strings(targets)
	var out canonical.Usage
	for _, target := range targets {
		set, ok := usageSetters[catgen.UsageTarget(target)]
		if !ok {
			return canonical.Usage{}, fmt.Errorf("usage target %s is not an embedding or rerank metering field", target)
		}
		set(&out, values.Values[catgen.UsageTarget(target)])
	}
	out.TotalTokens = out.InputTokens
	return out, nil
}
