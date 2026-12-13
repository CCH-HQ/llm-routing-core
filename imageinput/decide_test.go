// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput_test

import (
	"slices"
	"testing"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/imageinput"
)

func anthropicCond(t *testing.T, modify func(*imageinput.Settings)) imageinput.Condition {
	t.Helper()
	settings := imageinput.DefaultSettings()
	if modify != nil {
		modify(&settings)
	}
	return imageinput.ResolveCondition(
		mustEndpointLimits(t, "anthropic.conversation.anthropic_messages.create"),
		nil,
		settings,
		imageinput.ModelInfo{Name: "claude-sonnet-4-5", MaxInputTokens: 200000},
	)
}

func openaiCond(t *testing.T, modify func(*imageinput.Settings)) imageinput.Condition {
	t.Helper()
	settings := imageinput.DefaultSettings()
	if modify != nil {
		modify(&settings)
	}
	return imageinput.ResolveCondition(
		mustEndpointLimits(t, "openai.conversation.chat_completions.create"),
		nil,
		settings,
		imageinput.ModelInfo{Name: "gpt-4o"},
	)
}

func dashscopeCond(t *testing.T, modify func(*imageinput.Settings)) imageinput.Condition {
	t.Helper()
	settings := imageinput.DefaultSettings()
	if modify != nil {
		modify(&settings)
	}
	return imageinput.ResolveCondition(
		mustEndpointLimits(t, "dashscope.conversation.chat_completions.create"),
		nil,
		settings,
		imageinput.ModelInfo{Name: "qwen-vl-max"},
	)
}

func TestDecideRulesTable(t *testing.T) {
	anthropic := anthropicCond(t, nil)
	openai := openaiCond(t, nil)
	dashscope := dashscopeCond(t, nil)
	bedrock := imageinput.ResolveCondition(
		mustEndpointLimits(t, "amazon_bedrock.conversation.anthropic_messages.create"),
		nil,
		imageinput.DefaultSettings(),
		imageinput.ModelInfo{Name: "claude-sonnet-4-5", MaxInputTokens: 200000},
	)
	ark := imageinput.ResolveCondition(
		mustEndpointLimits(t, "ark.conversation.chat_completions.create"),
		nil,
		imageinput.DefaultSettings(),
		imageinput.ModelInfo{Name: "doubao-vision"},
	)

	tests := []struct {
		name  string
		in    imageinput.DecideInput
		cond  imageinput.Condition
		check func(t *testing.T, d imageinput.Decision)
	}{
		{
			name: "master_disabled_keeps_original",
			in: imageinput.DecideInput{
				ActualFormat: "image/heic", Width: 10000, Height: 10000, DecodedBytes: 20 << 20,
			},
			cond: anthropicCond(t, func(s *imageinput.Settings) { s.Enabled = false }),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal || d.SkipReason != "" {
					t.Fatalf("got %+v, want KeepOriginal without skip reason", d)
				}
			},
		},
		{
			name: "rule1_file_source_kept",
			in: imageinput.DecideInput{
				Source: catgen.ImageInputSourceFile, ActualFormat: "image/png", Width: 4000, Height: 4000, DecodedBytes: 5 << 20,
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal || !d.HasAction(imageinput.ActionKeep) {
					t.Fatalf("file source must keep original: %+v", d)
				}
			},
		},
		{
			name: "rule1_url_disabled_kept_with_skip_reason",
			in: imageinput.DecideInput{
				Source: catgen.ImageInputSourceURL,
			},
			cond: bedrock, // url.enabled 默认为 false
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal || d.SkipReason != imageinput.SkipReasonURLDisabled {
					t.Fatalf("got %+v, want KeepOriginal + url_disabled", d)
				}
			},
		},
		{
			name: "rule1_url_enabled_bedrock_requires_fetch",
			in: imageinput.DecideInput{
				Source: catgen.ImageInputSourceURL,
			},
			cond: func() imageinput.Condition {
				c := bedrock.Clone()
				c.URLEnabled = true
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.NeedFetchURL || !d.Required {
					t.Fatalf("got %+v, want NeedFetchURL=true Required=true on Bedrock", d)
				}
			},
		},
		{
			name: "rule1_url_enabled_anthropic_optional_fetch",
			in: imageinput.DecideInput{
				Source: catgen.ImageInputSourceURL,
			},
			cond: anthropicCond(t, func(s *imageinput.Settings) { s.URL.Enabled = true }),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.NeedFetchURL || d.Required {
					t.Fatalf("got %+v, want NeedFetchURL=true Required=false on Anthropic", d)
				}
			},
		},
		{
			name: "rule1_url_fetched_small_on_bedrock_inline_only",
			in: imageinput.DecideInput{
				Source: catgen.ImageInputSourceURL, URLFetched: true,
				ActualFormat: "image/jpeg", Width: 800, Height: 600, DecodedBytes: 50_000,
			},
			cond: func() imageinput.Condition {
				c := bedrock.Clone()
				c.URLEnabled = true
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.InlineOnly || !d.Required || !d.HasAction(imageinput.ActionInlineURL) {
					t.Fatalf("got %+v, want InlineOnly=true Required=true", d)
				}
			},
		},
		{
			name: "rule1_url_fetched_mismatched_declared_mime_on_bedrock_prefers_inline_only",
			in: imageinput.DecideInput{
				Source: catgen.ImageInputSourceURL, URLFetched: true,
				DeclaredMediaType: "image/png", ActualFormat: "image/jpeg",
				Width: 800, Height: 600, DecodedBytes: 50_000,
			},
			cond: func() imageinput.Condition {
				c := bedrock.Clone()
				c.URLEnabled = true
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.InlineOnly || d.FixMediaTypeOnly || !d.Required || d.OutputFormat != "image/jpeg" {
					t.Fatalf("got %+v, want InlineOnly=true FixMediaTypeOnly=false OutputFormat=image/jpeg", d)
				}
			},
		},
		{
			name: "rule1_url_fetched_mismatched_declared_mime_plus_optional_compress_on_bedrock_fallback_inline_only",
			in: imageinput.DecideInput{
				Source: catgen.ImageInputSourceURL, URLFetched: true,
				DeclaredMediaType: "image/png", ActualFormat: "image/jpeg",
				Width: 800, Height: 600, DecodedBytes: 200_000,
			},
			cond: func() imageinput.Condition {
				c := bedrock.Clone()
				c.URLEnabled = true
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.NeedsPixelWork() || !d.Required || !d.EnforceMinSaving || !d.FallbackInlineOnly || d.FallbackFixMediaType {
					t.Fatalf("got %+v, want FallbackInlineOnly=true and FallbackFixMediaType=false", d)
				}
			},
		},
		{
			name: "rule2_unsupported_format_heic_transcodes_required",
			in: imageinput.DecideInput{
				ActualFormat: "image/heic", DeclaredMediaType: "image/heic",
				Width: 800, Height: 600, DecodedBytes: 50_000,
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if d.KeepOriginal || !d.Required || !d.HasAction(imageinput.ActionTranscode) {
					t.Fatalf("got %+v, want required transcode", d)
				}
				if d.OutputFormat != "image/jpeg" || d.TargetBytes != 7864320 || d.EnforceMinSaving {
					t.Fatalf("got fmt=%q target=%d minSaving=%v", d.OutputFormat, d.TargetBytes, d.EnforceMinSaving)
				}
			},
		},
		{
			name: "rule2_mismatched_declared_media_type_fix_only",
			in: imageinput.DecideInput{
				ActualFormat: "image/jpeg", DeclaredMediaType: "image/png",
				Width: 800, Height: 600, DecodedBytes: 50_000,
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.FixMediaTypeOnly || !d.Required || d.NeedsPixelWork() || d.OutputFormat != "image/jpeg" || !d.HasAction(imageinput.ActionFixMediaType) {
					t.Fatalf("got %+v, want FixMediaTypeOnly to image/jpeg", d)
				}
			},
		},
		{
			name: "rule2_mismatched_media_type_plus_optional_compress_falls_back_to_fix",
			in: imageinput.DecideInput{
				ActualFormat: "image/jpeg", DeclaredMediaType: "image/png",
				Width: 800, Height: 600, DecodedBytes: 200_000,
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.NeedsPixelWork() || !d.Required || !d.EnforceMinSaving || !d.FallbackFixMediaType {
					t.Fatalf("got %+v, want optional pixel compress with FallbackFixMediaType", d)
				}
			},
		},
		{
			name: "rule3_animated_reject_openai_required_frame_grid",
			in: imageinput.DecideInput{
				ActualFormat: "image/gif", DeclaredMediaType: "image/gif",
				Width: 400, Height: 300, Pages: 10, DecodedBytes: 40_000,
			},
			cond: openai,
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.Required || !d.HasAction(imageinput.ActionFrameGrid) {
					t.Fatalf("got %+v, want required frame_grid", d)
				}
				if d.FrameCount != 4 || d.FrameCols != 2 || d.FrameRows != 2 {
					t.Fatalf("frame grid = %d (%dx%d), want 4 (2x2)", d.FrameCount, d.FrameCols, d.FrameRows)
				}
				if d.OutputWidth != 800 || d.OutputHeight != 600 {
					t.Fatalf("output dims = %dx%d, want 800x600", d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule3_animated_first_frame_anthropic_no_other_trigger_keeps_original",
			in: imageinput.DecideInput{
				ActualFormat: "image/gif", DeclaredMediaType: "image/gif",
				Width: 400, Height: 300, Pages: 10, DecodedBytes: 40_000,
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal || d.FrameCount != 0 {
					t.Fatalf("got %+v, want KeepOriginal when animated=first_frame without other trigger", d)
				}
			},
		},
		{
			name: "rule3_animated_first_frame_anthropic_other_trigger_creates_frame_grid",
			in: imageinput.DecideInput{
				ActualFormat: "image/gif", DeclaredMediaType: "image/gif",
				Width: 1000, Height: 1000, Pages: 10, DecodedBytes: 250_000, // 超过 100 KB 阈值
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if d.KeepOriginal || !d.HasAction(imageinput.ActionFrameGrid) || !d.HasAction(imageinput.ActionCompress) {
					t.Fatalf("got %+v, want frame_grid + compress", d)
				}
				if d.FrameCount != 4 || d.FrameCols != 2 || d.FrameRows != 2 {
					t.Fatalf("frame grid = %d (%dx%d)", d.FrameCount, d.FrameCols, d.FrameRows)
				}
				// 2000x2000 帧图超出 Anthropic 有效像素 1229312 -> 缩到 1108x1108。
				if int64(d.OutputWidth)*int64(d.OutputHeight) > 1229312 {
					t.Fatalf("frame grid output %dx%d exceeds effective pixels", d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule3_animated_accept_no_other_trigger_keeps_original",
			in: imageinput.DecideInput{
				ActualFormat: "image/gif", Width: 400, Height: 300, Pages: 6, DecodedBytes: 40_000,
			},
			cond: func() imageinput.Condition {
				c := openai.Clone()
				c.Animated = catgen.ImageInputAnimatedAccept
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal {
					t.Fatalf("got %+v, want KeepOriginal for animated=accept", d)
				}
			},
		},
		{
			name: "rule3_animated_grid_expansion_replaces_stale_min_size_pad_action",
			in: imageinput.DecideInput{
				ActualFormat: "image/webp", DeclaredMediaType: "image/webp",
				Width: 8, Height: 8, Pages: 4, DecodedBytes: 20_000,
			},
			cond: func() imageinput.Condition {
				c := dashscope.Clone()
				c.Animated = catgen.ImageInputAnimatedFirstFrame
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.Required || !d.HasAction(imageinput.ActionFrameGrid) {
					t.Fatalf("got %+v, want Required + frame_grid", d)
				}
				if d.HasAction(imageinput.ActionMinSizePad) || d.PadAnchor != imageinput.PadAnchorNone {
					t.Fatalf("stale min_size_pad leaked after 2x2 grid expansion to 16x16: %+v", d)
				}
				if d.OutputWidth != 16 || d.OutputHeight != 16 {
					t.Fatalf("output dims = %dx%d, want 16x16", d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule3_animated_grid_expansion_replaces_stale_aspect_pad_action",
			in: imageinput.DecideInput{
				ActualFormat: "image/webp", DeclaredMediaType: "image/webp",
				Width: 10, Height: 2500, Pages: 2, DecodedBytes: 20_000,
			},
			cond: func() imageinput.Condition {
				c := dashscope.Clone()
				c.Animated = catgen.ImageInputAnimatedFirstFrame
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.Required || !d.HasAction(imageinput.ActionFrameGrid) {
					t.Fatalf("got %+v, want Required + frame_grid", d)
				}
				if d.HasAction(imageinput.ActionAspectPad) || d.PadAnchor != imageinput.PadAnchorNone {
					t.Fatalf("stale aspect_pad leaked after 2x1 grid expansion to 20x2500: %+v", d)
				}
				if d.OutputWidth != 20 || d.OutputHeight != 2500 {
					t.Fatalf("output dims = %dx%d, want 20x2500", d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule4_alpha_alone_does_not_trigger",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", DeclaredMediaType: "image/png",
				Width: 400, Height: 400, HasAlpha: true, DecodedBytes: 40_000,
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal {
					t.Fatalf("alpha alone must not trigger processing: %+v", d)
				}
			},
		},
		{
			name: "rule4_and_8_alpha_flatten_true_outputs_jpeg_with_white_fill",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 400, Height: 400, HasAlpha: true, DecodedBytes: 200_000,
			},
			cond: anthropic, // flatten_alpha 默认为 true
			check: func(t *testing.T, d imageinput.Decision) {
				if d.OutputFormat != "image/jpeg" || !d.FlattenAlpha || !d.HasAction(imageinput.ActionFlattenAlpha) {
					t.Fatalf("got %+v, want jpeg + flatten_alpha", d)
				}
			},
		},
		{
			name: "rule4_and_8_alpha_flatten_false_prefers_webp",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 400, Height: 400, HasAlpha: true, DecodedBytes: 200_000,
			},
			cond: anthropicCond(t, func(s *imageinput.Settings) { s.Transcode.FlattenAlpha = false }),
			check: func(t *testing.T, d imageinput.Decision) {
				if d.OutputFormat != "image/webp" || d.FlattenAlpha {
					t.Fatalf("got %+v, want webp without flatten", d)
				}
			},
		},
		{
			name: "rule4_and_8_alpha_flatten_false_jpeg_only_endpoint_still_flattens",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 400, Height: 400, HasAlpha: true, DecodedBytes: 200_000,
			},
			cond: func() imageinput.Condition {
				c := anthropicCond(t, func(s *imageinput.Settings) { s.Transcode.FlattenAlpha = false })
				c.Formats = []string{"image/jpeg"}
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if d.OutputFormat != "image/jpeg" || !d.FlattenAlpha {
					t.Fatalf("got %+v, want jpeg with forced flatten", d)
				}
			},
		},
		{
			name: "rule5_aspect_ratio_center_pad",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 3000, Height: 10, DecodedBytes: 20_000,
			},
			cond: dashscope, // maxAspectRatio = 200
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.Required || !d.HasAction(imageinput.ActionAspectPad) || d.PadAnchor != imageinput.PadAnchorCenter {
					t.Fatalf("got %+v, want required aspect_pad center", d)
				}
				if d.ResizeWidth != 3000 || d.ResizeHeight != 10 || d.OutputWidth != 3000 || d.OutputHeight != 15 {
					t.Fatalf("dims = resize %dx%d out %dx%d, want 3000x10 -> 3000x15",
						d.ResizeWidth, d.ResizeHeight, d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule5_and_6_aspect_pad_plus_hard_resize_scales_content_and_canvas",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 10000, Height: 10, DecodedBytes: 20_000,
			},
			cond: func() imageinput.Condition {
				c := dashscope.Clone()
				c.MaxWidth = 4000
				c.MaxHeight = 4000
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.HasAction(imageinput.ActionAspectPad) || !d.HasAction(imageinput.ActionResize) {
					t.Fatalf("got %+v, want aspect_pad + resize", d)
				}
				if d.ResizeWidth != 4000 || d.ResizeHeight != 4 || d.OutputWidth != 4000 || d.OutputHeight != 20 {
					t.Fatalf("dims = resize %dx%d out %dx%d, want 4000x4 -> 4000x20",
						d.ResizeWidth, d.ResizeHeight, d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule6_effective_resolution_pixel_cap_binds_2880x1800",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 2880, Height: 1800, DecodedBytes: 4_800_000,
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if d.Required || !d.HasAction(imageinput.ActionResize) || !d.ShrunkToEffectiveResolution {
					t.Fatalf("got %+v, want optional resize to effective resolution", d)
				}
				// 1568x980 = 1,536,640 像素超出 Anthropic 有效像素 1,229,312，故按像素预算缩到 1402x876。
				if d.OutputWidth != 1402 || d.OutputHeight != 876 || int64(d.OutputWidth)*int64(d.OutputHeight) > 1229312 {
					t.Fatalf("output dims = %dx%d, want 1402x876 (<= 1229312 px)", d.OutputWidth, d.OutputHeight)
				}
				// §5.2 第 9 条：缩小到有效分辨率的结果不受最小节省比例限制。
				if d.EnforceMinSaving {
					t.Fatal("shrink to effective resolution must not enforce min saving percent")
				}
			},
		},
		{
			name: "rule6_effective_resolution_long_edge_binds_2880x1200",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 2880, Height: 1200, DecodedBytes: 3_000_000,
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if d.Required || !d.HasAction(imageinput.ActionResize) || !d.ShrunkToEffectiveResolution || d.EnforceMinSaving {
					t.Fatalf("got %+v, want optional effective resize without min saving", d)
				}
				if d.OutputWidth != 1568 || d.OutputHeight != 653 {
					t.Fatalf("output dims = %dx%d, want 1568x653", d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule6_effective_long_edge_only_2880x1800_to_1568x980",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 2880, Height: 1800, DecodedBytes: 4_800_000,
			},
			cond: func() imageinput.Condition {
				c := anthropic.Clone()
				c.EffectiveMaxPixels = 0
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if d.OutputWidth != 1568 || d.OutputHeight != 980 || !d.ShrunkToEffectiveResolution || d.EnforceMinSaving {
					t.Fatalf("got %+v, want 1568x980 effective resize", d)
				}
			},
		},
		{
			name: "rule6_many_images_triggers_hard_resize_above_20",
			in: imageinput.DecideInput{
				ActualFormat: "image/jpeg", Width: 4000, Height: 4000, DecodedBytes: 500_000, TotalImages: 21,
			},
			cond: anthropicCond(t, func(s *imageinput.Settings) { s.Compress.Enabled = false }),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.Required || !d.HasAction(imageinput.ActionResize) {
					t.Fatalf("got %+v, want required resize under manyImages", d)
				}
				if d.OutputWidth != 3000 || d.OutputHeight != 3000 {
					t.Fatalf("output dims = %dx%d, want 3000x3000", d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule6_min_width_height_pad_required",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 5, Height: 8, DecodedBytes: 500,
			},
			cond: dashscope, // minWidth = 11, minHeight = 11
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.Required || !d.HasAction(imageinput.ActionMinSizePad) || d.PadAnchor != imageinput.PadAnchorCenter {
					t.Fatalf("got %+v, want required min_size_pad center", d)
				}
				if d.ResizeWidth != 5 || d.ResizeHeight != 8 || d.OutputWidth != 11 || d.OutputHeight != 11 {
					t.Fatalf("dims = resize %dx%d out %dx%d, want 5x8 -> 11x11",
						d.ResizeWidth, d.ResizeHeight, d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule6_min_pixels_pad_required",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 10, Height: 10, DecodedBytes: 500,
			},
			cond: ark, // minPixels = 196
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.Required || !d.HasAction(imageinput.ActionMinSizePad) {
					t.Fatalf("got %+v, want required min_size_pad", d)
				}
				if int64(d.OutputWidth)*int64(d.OutputHeight) < 196 {
					t.Fatalf("output pixels = %d < 196", d.OutputWidth*d.OutputHeight)
				}
			},
		},
		{
			name: "rule6_compress_max_long_edge_optional_enforces_min_saving",
			in: imageinput.DecideInput{
				ActualFormat: "image/jpeg", Width: 2000, Height: 1000, DecodedBytes: 80_000,
			},
			cond: openaiCond(t, func(s *imageinput.Settings) { s.Compress.MaxLongEdge = 1000 }),
			check: func(t *testing.T, d imageinput.Decision) {
				if d.Required || !d.HasAction(imageinput.ActionResize) || !d.EnforceMinSaving || d.MinSavingPercent != 10 {
					t.Fatalf("got %+v, want optional resize with EnforceMinSaving=true", d)
				}
				if d.OutputWidth != 1000 || d.OutputHeight != 500 {
					t.Fatalf("output dims = %dx%d, want 1000x500", d.OutputWidth, d.OutputHeight)
				}
			},
		},
		{
			name: "rule7_exceeds_max_image_bytes_base64_measure_required",
			in: imageinput.DecideInput{
				ActualFormat: "image/jpeg", Width: 1000, Height: 1000, DecodedBytes: 8_000_000, // base64 ~10.67 MB > 10 MiB
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.Required || !d.HasAction(imageinput.ActionCompress) || d.TargetBytes != 7864320 || d.EnforceMinSaving {
					t.Fatalf("got %+v, want required compress with target 7864320", d)
				}
			},
		},
		{
			name: "rule7_exceeds_threshold_optional_compress",
			in: imageinput.DecideInput{
				ActualFormat: "image/jpeg", Width: 800, Height: 600, DecodedBytes: 150_000,
			},
			cond: anthropic,
			check: func(t *testing.T, d imageinput.Decision) {
				if d.Required || !d.HasAction(imageinput.ActionCompress) || d.TargetBytes != 0 || !d.EnforceMinSaving || d.MinSavingPercent != 10 {
					t.Fatalf("got %+v, want optional compress with target 0 and minSaving 10", d)
				}
				if d.OutputFormat != "image/jpeg" {
					t.Fatalf("jpeg must stay jpeg when accepted, got %q", d.OutputFormat)
				}
			},
		},
		{
			name: "switch_disabled_blocks_required_transcode",
			in: imageinput.DecideInput{
				ActualFormat: "image/heic", Width: 800, Height: 600, DecodedBytes: 50_000,
			},
			cond: anthropicCond(t, func(s *imageinput.Settings) { s.Transcode.Enabled = false }),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal || d.SkipReason != imageinput.SkipReasonDisabledBySetting {
					t.Fatalf("got %+v, want KeepOriginal + disabled_by_setting", d)
				}
			},
		},
		{
			name: "switch_disabled_blocks_required_resize",
			in: imageinput.DecideInput{
				ActualFormat: "image/jpeg", Width: 9000, Height: 4000, DecodedBytes: 500_000,
			},
			cond: anthropicCond(t, func(s *imageinput.Settings) { s.Resize.Enabled = false }),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal || d.SkipReason != imageinput.SkipReasonDisabledBySetting {
					t.Fatalf("got %+v, want KeepOriginal + disabled_by_setting", d)
				}
			},
		},
		{
			name: "switch_disabled_blocks_required_aspect_pad",
			in: imageinput.DecideInput{
				ActualFormat: "image/png", Width: 3000, Height: 10, DecodedBytes: 50_000,
			},
			cond: dashscopeCond(t, func(s *imageinput.Settings) { s.AspectPad.Enabled = false }),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal || d.SkipReason != imageinput.SkipReasonDisabledBySetting {
					t.Fatalf("got %+v, want KeepOriginal + disabled_by_setting", d)
				}
			},
		},
		{
			name: "switch_disabled_blocks_required_compress",
			in: imageinput.DecideInput{
				ActualFormat: "image/jpeg", Width: 1000, Height: 1000, DecodedBytes: 9_000_000,
			},
			cond: anthropicCond(t, func(s *imageinput.Settings) { s.Compress.Enabled = false }),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal || d.SkipReason != imageinput.SkipReasonDisabledBySetting {
					t.Fatalf("got %+v, want KeepOriginal + disabled_by_setting", d)
				}
			},
		},
		{
			name: "image_api_no_pad_no_frame_grid",
			in: imageinput.DecideInput{
				ActualFormat: "image/gif", Width: 3000, Height: 10, Pages: 8, DecodedBytes: 50_000, ImageAPI: true,
			},
			cond: func() imageinput.Condition {
				c := openai.Clone()
				c.MaxAspectRatio = 200
				return c
			}(),
			check: func(t *testing.T, d imageinput.Decision) {
				if !d.KeepOriginal || d.FrameCount != 0 || d.PadAnchor != imageinput.PadAnchorNone {
					t.Fatalf("image API must not pad or make frame grid: %+v", d)
				}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := imageinput.Decide(tc.in, tc.cond)
			tc.check(t, d)
		})
	}
}

func TestCoordinateSensitiveAndOversizedImageNeverResize(t *testing.T) {
	anthropic := anthropicCond(t, nil)
	dashscope := dashscopeCond(t, nil)

	flags := []struct {
		name string
		set  func(*imageinput.DecideInput)
	}{
		{"coordinate_sensitive", func(in *imageinput.DecideInput) { in.CoordinateSensitive = true }},
		{"oversized_image_error", func(in *imageinput.DecideInput) { in.OversizedImage = "error" }},
		{"anthropic_transformations", func(in *imageinput.DecideInput) { in.HasTransformations = true }},
	}

	for _, f := range flags {
		t.Run(f.name+"/hard_limit_exceeded_keeps_dimensions", func(t *testing.T) {
			in := imageinput.DecideInput{
				ActualFormat: "image/png", Width: 9000, Height: 5000, DecodedBytes: 50_000,
			}
			f.set(&in)
			d := imageinput.Decide(in, anthropic)
			if !d.KeepOriginal || d.OutputWidth != 9000 || d.OutputHeight != 5000 {
				t.Fatalf("must not resize: %+v", d)
			}
			if d.SkipReason != imageinput.SkipReasonCoordinateSensitive {
				t.Fatalf("SkipReason = %q, want coordinate_sensitive", d.SkipReason)
			}
		})

		t.Run(f.name+"/same_size_transcode_and_compress_allowed", func(t *testing.T) {
			in := imageinput.DecideInput{
				ActualFormat: "image/heic", Width: 4000, Height: 3000, DecodedBytes: 9_000_000,
			}
			f.set(&in)
			d := imageinput.Decide(in, anthropic)
			if d.KeepOriginal || !d.HasAction(imageinput.ActionTranscode) || !d.HasAction(imageinput.ActionCompress) {
				t.Fatalf("same-size transcode + compress must still proceed: %+v", d)
			}
			if d.HasAction(imageinput.ActionResize) || d.ResizeWidth != 4000 || d.ResizeHeight != 3000 || d.OutputWidth != 4000 || d.OutputHeight != 3000 {
				t.Fatalf("dimensions must remain 4000x3000, got resize=%dx%d out=%dx%d",
					d.ResizeWidth, d.ResizeHeight, d.OutputWidth, d.OutputHeight)
			}
		})

		t.Run(f.name+"/aspect_pad_only_right_or_bottom_top_left_anchor", func(t *testing.T) {
			in := imageinput.DecideInput{
				ActualFormat: "image/png", Width: 3000, Height: 10, DecodedBytes: 20_000,
			}
			f.set(&in)
			d := imageinput.Decide(in, dashscope)
			if d.PadAnchor != imageinput.PadAnchorTopLeft {
				t.Fatalf("PadAnchor = %q, want top_left", d.PadAnchor)
			}
			if d.ResizeWidth != 3000 || d.ResizeHeight != 10 || d.OutputWidth != 3000 || d.OutputHeight != 15 {
				t.Fatalf("unexpected dims: %+v", d)
			}
		})
	}
}

// TestMinSizePadKeepsAspectRatioLimit 校验补白到最小尺寸之后仍满足长宽比上限：
// 10×100 在长宽比上限 3、最小高度 200 时，先补成 34×100，再补高到 34×200（长宽比 5.88），
// 最后把宽补到 67，输出 67×200（长宽比 2.985）。
func TestMinSizePadKeepsAspectRatioLimit(t *testing.T) {
	cond := anthropicCond(t, nil).Clone()
	cond.MaxAspectRatio = 3
	cond.MinHeight = 200
	cond.MinWidth = 0
	cond.MinPixels = 0

	d := imageinput.Decide(imageinput.DecideInput{
		ActualFormat: "image/png", Width: 10, Height: 100, DecodedBytes: 2_000,
	}, cond)
	if d.KeepOriginal || !d.Required {
		t.Fatalf("min-size pad must be required processing: %+v", d)
	}
	if !d.HasAction(imageinput.ActionMinSizePad) || !d.HasAction(imageinput.ActionAspectPad) {
		t.Fatalf("want min-size pad and aspect pad actions: %+v", d.Actions)
	}
	if d.OutputHeight < 200 {
		t.Fatalf("OutputHeight = %d, want >= 200", d.OutputHeight)
	}
	if ratio := float64(max(d.OutputWidth, d.OutputHeight)) / float64(min(d.OutputWidth, d.OutputHeight)); ratio > 3 {
		t.Fatalf("output %dx%d has aspect ratio %.3f > 3", d.OutputWidth, d.OutputHeight, ratio)
	}
	if d.OutputWidth != 67 || d.OutputHeight != 200 {
		t.Fatalf("output = %dx%d, want 67x200", d.OutputWidth, d.OutputHeight)
	}

	// 关闭长宽比补白时，补白到最小尺寸造成的长宽比超限无法修正，记为被设置阻止。
	// 60×100 本身在长宽比上限以内，补高到 60×200 后长宽比 3.33 才超限。
	blocked := cond.Clone()
	blocked.AspectPad.Enabled = false
	bd := imageinput.Decide(imageinput.DecideInput{
		ActualFormat: "image/png", Width: 60, Height: 100, DecodedBytes: 2_000,
	}, blocked)
	if bd.SkipReason != imageinput.SkipReasonDisabledBySetting {
		t.Fatalf("SkipReason = %q, want disabled_by_setting: %+v", bd.SkipReason, bd)
	}
}

func TestFrameIndicesAndMeetsMinSaving(t *testing.T) {
	if got := imageinput.FrameIndices(10, 1); !slices.Equal(got, []int{0}) {
		t.Fatalf("FrameIndices(10, 1) = %v, want [0]", got)
	}
	if got := imageinput.FrameIndices(10, 4); !slices.Equal(got, []int{0, 3, 6, 9}) {
		t.Fatalf("FrameIndices(10, 4) = %v, want [0 3 6 9]", got)
	}
	if got := imageinput.FrameIndices(3, 4); !slices.Equal(got, []int{0, 1, 2}) {
		t.Fatalf("FrameIndices(3, 4) = %v, want [0 1 2]", got)
	}

	if !imageinput.MeetsMinSaving(1000, 900, 10) {
		t.Error("10% exact saving should pass")
	}
	if imageinput.MeetsMinSaving(1000, 901, 10) {
		t.Error("9.9% saving should fail 10% threshold")
	}
	if imageinput.MeetsMinSaving(1000, 1001, 0) {
		t.Error("larger output must fail even with 0% threshold")
	}
}
