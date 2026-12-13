// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package catalog_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func schemaUsageTargets(t *testing.T) []catgen.UsageTarget {
	t.Helper()
	p := filepath.Join("..", "..", "spec", "schema", "common.schema.json")
	raw, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		t.Skipf("shared test data not available outside monorepo: %s", p)
	}
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Defs struct {
			UsageTarget struct {
				Enum []catgen.UsageTarget `json:"enum"`
			} `json:"usageTarget"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if len(schema.Defs.UsageTarget.Enum) == 0 {
		t.Fatal("usageTarget enum not found")
	}
	return schema.Defs.UsageTarget.Enum
}

func TestCanonicalUsageCoversEveryTarget(t *testing.T) {
	for _, target := range schemaUsageTargets(t) {
		if !target.Valid() {
			t.Fatalf("schema target %q is not a generated UsageTarget", target)
		}
		if target == catgen.UsageTargetImageOutputCountBySizeQuality {
			continue
		}
		in := catalog.Usage{Values: map[catgen.UsageTarget]int64{target: 7}}
		u, err := catalog.CanonicalUsage(in)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if u.IsZero() {
			t.Fatalf("%s: value dropped", target)
		}
	}
}

func TestCanonicalUsageTokensAndVideo(t *testing.T) {
	in := catalog.Usage{Values: map[catgen.UsageTarget]int64{
		catgen.UsageTargetInputTokens:                100,
		catgen.UsageTargetCachedInputTokens:          30,
		catgen.UsageTargetCacheWriteTokens5m:         10,
		catgen.UsageTargetCacheWriteTokens1h:         5,
		catgen.UsageTargetOutputTokens:               40,
		catgen.UsageTargetReasoningTokens:            15,
		catgen.UsageTargetVideoOutputMillis:          9000,
		catgen.UsageTargetVideoOutputMillis720p:      4000,
		catgen.UsageTargetVideoOutputMillis720pAudio: 1000,
		catgen.UsageTargetVideoOutputMillisAudio:     3000,
	}, BySizeQuality: map[string]int64{"1024x1536_low": 2}}
	u, err := catalog.CanonicalUsage(in)
	if err != nil {
		t.Fatal(err)
	}
	tok := u.Tokens
	if *tok.InputTokens.Total != 100 || *tok.InputTokens.CacheRead != 30 || *tok.InputTokens.CacheWrite != 15 || *tok.InputTokens.NoCache != 55 {
		t.Fatalf("input tokens = %+v", tok.InputTokens)
	}
	if *tok.OutputTokens.Total != 40 || *tok.OutputTokens.Reasoning != 15 || *tok.OutputTokens.Text != 25 {
		t.Fatalf("output tokens = %+v", tok.OutputTokens)
	}
	if *u.Ext.CacheWriteTokens5m != 10 || *u.Ext.CacheWriteTokens1h != 5 {
		t.Fatalf("cache write split = %v %v", *u.Ext.CacheWriteTokens5m, *u.Ext.CacheWriteTokens1h)
	}
	if u.VideoOutputMillis() != 9000 {
		t.Fatalf("video millis = %d", u.VideoOutputMillis())
	}
	var tier720, tier720Audio, unsizedAudio int64
	for _, seg := range u.Ext.VideoOutputs {
		audio := seg.WithAudio != nil && *seg.WithAudio
		switch {
		case seg.Resolution != nil && *seg.Resolution == "720p" && audio:
			tier720Audio += seg.Millis
		case seg.Resolution != nil && *seg.Resolution == "720p":
			tier720 += seg.Millis
		case seg.Resolution == nil && audio:
			unsizedAudio += seg.Millis
		}
	}
	if tier720 != 3000 || tier720Audio != 1000 || unsizedAudio != 2000 {
		t.Fatalf("segments = %+v", u.Ext.VideoOutputs)
	}
	if u.Ext.ImageOutputCountBySizeQuality["1024x1536_low"] != 2 {
		t.Fatalf("by size quality = %+v", u.Ext.ImageOutputCountBySizeQuality)
	}
}
