// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput_test

import (
	"reflect"
	"slices"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/imageinput"
)

func mustEndpointLimits(t *testing.T, key string) *catgen.ImageInputLimits {
	t.Helper()
	ep, ok := catalog.Endpoint(key)
	if !ok {
		t.Fatalf("catalog missing endpoint %q", key)
	}
	if ep.ImageInput == nil {
		t.Fatalf("endpoint %q missing ImageInput", key)
	}
	return ep.ImageInput
}

// limit_overrides 的 JSON 解析与校验只在 internal/platform/config.ParseImageInputLimitOverrides(与官方
// JSON Schema 对照测试);这里只测它的结果到 LimitOverrides 的转换。
func TestOverridesFromLimits(t *testing.T) {
	t.Run("nil_or_empty", func(t *testing.T) {
		if ov := imageinput.OverridesFromLimits(nil); ov != nil {
			t.Fatalf("OverridesFromLimits(nil) = %+v, want nil", ov)
		}
		if ov := imageinput.OverridesFromLimits(&catgen.ImageInputLimits{}); ov != nil {
			t.Fatalf("OverridesFromLimits(empty) = %+v, want nil", ov)
		}
	})

	t.Run("full_override", func(t *testing.T) {
		in := &catgen.ImageInputLimits{
			Formats:              []string{"image/jpeg", "image/png"},
			Animated:             catgen.ImageInputAnimatedReject,
			Sources:              []catgen.ImageInputSource{catgen.ImageInputSourceBase64},
			MaxImageBytes:        4194304,
			ImageBytesMeasure:    catgen.ImageInputBytesMeasureDecoded,
			MaxRequestBytes:      16000000,
			MaxImages:            4,
			MaxImagesRules:       []catgen.ImageInputMaxImagesRule{{WhenMaxInputTokensAtMost: 128000, MaxImages: 2}},
			MaxWidth:             4096,
			MaxHeight:            4096,
			MaxPixels:            16000000,
			MinWidth:             16,
			MinHeight:            16,
			MinPixels:            256,
			MaxAspectRatio:       100,
			ManyImages:           &catgen.ImageInputManyImages{Above: 10, MaxWidth: 2000, MaxHeight: 2000},
			EffectiveMaxLongEdge: 1024,
			EffectiveMaxPixels:   1048576,
			EffectiveRules:       []catgen.ImageInputEffectiveRule{{Models: []string{"*4-7*"}, EffectiveMaxLongEdge: 2048, EffectiveMaxPixels: 2097152}},
		}
		ov := imageinput.OverridesFromLimits(in)
		if ov == nil {
			t.Fatal("OverridesFromLimits returned nil for a full override")
		}
		// 转换后再合并到空目录上，应原样得到输入。
		if got := imageinput.MergeLimits(nil, ov); !reflect.DeepEqual(got, in) {
			t.Fatalf("MergeLimits(nil, OverridesFromLimits(in)) = %+v\nwant %+v", got, in)
		}
		// 切片是复制的，修改输入不影响结果。
		in.Formats[0] = "image/gif"
		in.EffectiveRules[0].Models[0] = "changed"
		if ov.Formats[0] != "image/jpeg" || ov.EffectiveRules[0].Models[0] != "*4-7*" {
			t.Fatalf("OverridesFromLimits shares slices with its input: %+v", ov)
		}
	})
}

func TestMergeLimitsRules(t *testing.T) {
	base := mustEndpointLimits(t, "anthropic.conversation.anthropic_messages.create")
	origFormats := slices.Clone(base.Formats)

	ov := imageinput.OverridesFromLimits(&catgen.ImageInputLimits{
		Formats:        []string{"image/jpeg", "image/webp"},
		Sources:        []catgen.ImageInputSource{catgen.ImageInputSourceBase64},
		MaxImageBytes:  2097152,
		MaxImages:      4,
		EffectiveRules: []catgen.ImageInputEffectiveRule{{Models: []string{"*custom*"}, EffectiveMaxLongEdge: 1024}},
	})

	merged := imageinput.MergeLimits(base, ov)

	// 确认标量覆盖生效，未覆盖的目录标量保留。
	if merged.MaxImageBytes != 2097152 {
		t.Errorf("MaxImageBytes = %d, want 2097152", merged.MaxImageBytes)
	}
	if merged.MaxImages != 4 {
		t.Errorf("MaxImages = %d, want 4", merged.MaxImages)
	}
	if merged.MaxWidth != 8000 || merged.MaxHeight != 8000 {
		t.Errorf("unmodified MaxWidth/MaxHeight = (%d, %d), want (8000, 8000)", merged.MaxWidth, merged.MaxHeight)
	}
	// 确认 formats、sources、effectiveRules 整体替换而非追加。
	if !slices.Equal(merged.Formats, []string{"image/jpeg", "image/webp"}) {
		t.Errorf("Formats = %v", merged.Formats)
	}
	if !slices.Equal(merged.Sources, []catgen.ImageInputSource{catgen.ImageInputSourceBase64}) {
		t.Errorf("Sources = %v", merged.Sources)
	}
	if len(merged.EffectiveRules) != 1 || merged.EffectiveRules[0].EffectiveMaxLongEdge != 1024 {
		t.Errorf("EffectiveRules = %+v", merged.EffectiveRules)
	}
	// 确认原目录值未被原地修改。
	if !slices.Equal(base.Formats, origFormats) {
		t.Errorf("base.Formats was mutated: %v", base.Formats)
	}
}

func TestEffectiveRulesAndMaxImagesRulesSelection(t *testing.T) {
	anthropic := mustEndpointLimits(t, "anthropic.conversation.anthropic_messages.create")

	tests := []struct {
		name           string
		model          string
		maxInputTokens int64
		wantLongEdge   int64
		wantPixels     int64
		wantMaxImages  int64
	}{
		{"claude_4_5_200k", "claude-sonnet-4-5-20250929", 200000, 1568, 1229312, 100},
		{"claude_4_5_1m", "claude-sonnet-4-5-20250929", 1000000, 1568, 1229312, 600},
		{"claude_4_7_standard", "claude-opus-4-7", 1000000, 2576, 3750656, 600},
		{"claude_4_7_bedrock_prefix", "us.anthropic.claude-opus-4-7-v1:0", 200000, 2576, 3750656, 100},
		{"claude_4_7_vertex_suffix", "claude-opus-4-7@20260401", 200000, 2576, 3750656, 100},
		{"claude_4_8_dot", "claude-4.8-opus", 1000000, 2576, 3750656, 600},
		{"claude_5_sonnet", "claude-sonnet-5-5", 1000000, 2576, 3750656, 600},
		{"unknown_window_uses_base_max_images", "claude-opus-4-7", 0, 2576, 3750656, 600},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cond := imageinput.ResolveCondition(anthropic, nil, imageinput.DefaultSettings(), imageinput.ModelInfo{
				Name:           tc.model,
				MaxInputTokens: tc.maxInputTokens,
			})
			if cond.EffectiveMaxLongEdge != tc.wantLongEdge || cond.EffectiveMaxPixels != tc.wantPixels {
				t.Errorf("effective = (%d, %d), want (%d, %d)",
					cond.EffectiveMaxLongEdge, cond.EffectiveMaxPixels, tc.wantLongEdge, tc.wantPixels)
			}
			if cond.MaxImages != tc.wantMaxImages {
				t.Errorf("MaxImages = %d, want %d", cond.MaxImages, tc.wantMaxImages)
			}
		})
	}

	// 任务 22 关键场景：limit_overrides 把 maxImages 设为 4 时，即使 200k 模型命中 maxImagesRules(100)，生效值也必须是 4。
	t.Run("override_max_images_caps_rule", func(t *testing.T) {
		ov := imageinput.OverridesFromLimits(&catgen.ImageInputLimits{MaxImages: 4})
		cond := imageinput.ResolveCondition(anthropic, ov, imageinput.DefaultSettings(), imageinput.ModelInfo{
			Name:           "claude-sonnet-4-5",
			MaxInputTokens: 200000,
		})
		if cond.MaxImages != 4 {
			t.Fatalf("MaxImages = %d, want 4", cond.MaxImages)
		}
	})

	// 多档 maxImagesRules 命中时取阈值最紧（最小 whenMaxInputTokensAtMost）的一条。
	t.Run("multiple_max_images_rules_picks_tightest", func(t *testing.T) {
		limits := &catgen.ImageInputLimits{
			MaxImages: 600,
			MaxImagesRules: []catgen.ImageInputMaxImagesRule{
				{WhenMaxInputTokensAtMost: 200000, MaxImages: 100},
				{WhenMaxInputTokensAtMost: 64000, MaxImages: 30},
				{WhenMaxInputTokensAtMost: 128000, MaxImages: 60},
			},
		}
		if got := imageinput.SelectMaxImages(limits, 32000); got != 30 {
			t.Errorf("32k -> %d, want 30", got)
		}
		if got := imageinput.SelectMaxImages(limits, 100000); got != 60 {
			t.Errorf("100k -> %d, want 60", got)
		}
		if got := imageinput.SelectMaxImages(limits, 200000); got != 100 {
			t.Errorf("200k -> %d, want 100", got)
		}
		if got := imageinput.SelectMaxImages(limits, 500000); got != 600 {
			t.Errorf("500k -> %d, want 600", got)
		}
	})
}

func TestConditionDigestDeterminismAndSensitivity(t *testing.T) {
	anthropic := mustEndpointLimits(t, "anthropic.conversation.anthropic_messages.create")
	baseSettings := imageinput.DefaultSettings()

	// 两个命中相同有效分辨率与张数上限的模型，处理条件摘要必须完全相同（§5.1）。
	c1 := imageinput.ResolveCondition(anthropic, nil, baseSettings, imageinput.ModelInfo{
		Name: "claude-sonnet-4-5", MaxInputTokens: 200000,
	})
	c2 := imageinput.ResolveCondition(anthropic, nil, baseSettings, imageinput.ModelInfo{
		Name: "claude-haiku-4-5", MaxInputTokens: 200000,
	})
	if c1.Digest() != c2.Digest() {
		t.Fatalf("same effective limits produced different digests: %s vs %s", c1.Digest(), c2.Digest())
	}

	// 命中 Claude 4.7 高有效分辨率后，摘要必须不同。
	c47 := imageinput.ResolveCondition(anthropic, nil, baseSettings, imageinput.ModelInfo{
		Name: "claude-opus-4-7", MaxInputTokens: 200000,
	})
	if c1.Digest() == c47.Digest() {
		t.Fatal("different effective resolutions must produce different digests")
	}

	// 非处理结果字段（wait.*、url.max_bytes、url.timeout_ms）变化不得影响摘要。
	otherTiming := baseSettings
	otherTiming.Wait.OptionalMs = 9999
	otherTiming.Wait.RequiredMs = 60000
	otherTiming.URL.MaxBytes = 50 << 20
	otherTiming.URL.TimeoutMs = 30000
	cTiming := imageinput.ResolveCondition(anthropic, nil, otherTiming, imageinput.ModelInfo{
		Name: "claude-sonnet-4-5", MaxInputTokens: 200000,
	})
	if c1.Digest() != cTiming.Digest() {
		t.Fatalf("operational settings changed digest: %s vs %s", c1.Digest(), cTiming.Digest())
	}

	// formats / sources 顺序不同但集合相同时，摘要必须相同。
	reordered := c1.Clone()
	reordered.Formats = []string{"image/webp", "image/gif", "image/png", "image/jpeg"}
	reordered.Sources = []catgen.ImageInputSource{catgen.ImageInputSourceURL, catgen.ImageInputSourceFile, catgen.ImageInputSourceBase64}
	if c1.Digest() != reordered.Digest() {
		t.Fatalf("reordered format/source sets changed digest: %s vs %s", c1.Digest(), reordered.Digest())
	}

	// 修改任一处理参数（如压缩质量）必须改变摘要。
	diffQuality := c1.Clone()
	diffQuality.Compress.Quality = 75
	if c1.Digest() == diffQuality.Digest() {
		t.Fatal("quality change must change digest")
	}

	// SingleImageDigest：M 在 manyImages.above(20) 以内跨轮次保持不变，越过 20 时变化。
	d5 := c1.SingleImageDigest(imageinput.SingleImageDigestOpts{TotalImages: 5})
	d20 := c1.SingleImageDigest(imageinput.SingleImageDigestOpts{TotalImages: 20})
	d21 := c1.SingleImageDigest(imageinput.SingleImageDigestOpts{TotalImages: 21})
	dCoord := c1.SingleImageDigest(imageinput.SingleImageDigestOpts{TotalImages: 5, CoordinateSensitive: true})
	dOverride := c1.SingleImageDigest(imageinput.SingleImageDigestOpts{TotalImages: 5, ByteTargetOverride: 500000})
	dInline := c1.SingleImageDigest(imageinput.SingleImageDigestOpts{TotalImages: 5, NeedInline: true})
	if d5 != d20 {
		t.Fatalf("SingleImageDigest changed below manyImages.above: %s vs %s", d5, d20)
	}
	if d20 == d21 {
		t.Fatal("SingleImageDigest must change when crossing manyImages.above")
	}
	if d5 == dCoord || d5 == dOverride || d5 == dInline {
		t.Fatal("SingleImageDigest must distinguish coordinateSensitive, byteTargetOverride, and needInline")
	}
}

func TestBase64ByteConversions(t *testing.T) {
	if got := imageinput.MaxDecodedBytesForBase64(10 * 1024 * 1024); got != 7864320 {
		t.Fatalf("10 MiB base64 -> %d decoded, want 7864320", got)
	}
	if got := imageinput.Base64EncodedLen(7864320); got != 10*1024*1024 {
		t.Fatalf("7864320 decoded -> %d base64, want %d", got, 10*1024*1024)
	}
	if got := imageinput.Base64EncodedLen(7864321); got <= 10*1024*1024 {
		t.Fatalf("7864321 decoded -> %d base64 should exceed 10 MiB", got)
	}
	if got := imageinput.MaxDecodedBytesForBase64(10); got != 6 {
		t.Fatalf("10 base64 -> %d decoded, want 6", got)
	}
}
