// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput_test

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/CCH-HQ/llm-routing-core/imageinput"
)

// violatesHardLimits 报告 w×h 是否违反条件里的硬性尺寸、像素与长宽比限制(§5.2),返回违反的那一项。
func violatesHardLimits(cond imageinput.Condition, totalImages, w, h int) string {
	maxW, maxH := cond.EffectiveMaxDims(totalImages)
	switch {
	case maxW > 0 && int64(w) > maxW:
		return "maxWidth"
	case maxH > 0 && int64(h) > maxH:
		return "maxHeight"
	case cond.MaxPixels > 0 && int64(w)*int64(h) > cond.MaxPixels:
		return "maxPixels"
	case cond.MinWidth > 0 && int64(w) < cond.MinWidth:
		return "minWidth"
	case cond.MinHeight > 0 && int64(h) < cond.MinHeight:
		return "minHeight"
	case cond.MinPixels > 0 && int64(w)*int64(h) < cond.MinPixels:
		return "minPixels"
	case cond.MaxAspectRatio > 0 && float64(max(w, h)) > cond.MaxAspectRatio*float64(min(w, h)):
		return "maxAspectRatio"
	}
	return ""
}

// TestDecideOutputMeetsHardLimitsProperty 是 Decide 的性质测试：在互相不矛盾的随机限制下，
//   - 决定处理(缩小、补白)的图片，输出尺寸满足全部硬性限制，长宽比按整数像素严格不超过上限(不因取整超出)；
//   - 原图违反硬性限制时，不会不做任何说明就保持原样：要么是必需处理，要么写明跳过原因。
func TestDecideOutputMeetsHardLimitsProperty(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cond := imageinput.Condition{
			Enabled:   true,
			Formats:   []string{"image/jpeg", "image/png", "image/webp"},
			MaxWidth:  rapid.Int64Range(512, 8000).Draw(t, "maxWidth"),
			MaxHeight: rapid.Int64Range(512, 8000).Draw(t, "maxHeight"),
			Resize:    imageinput.ResizeSettings{Enabled: true},
			AspectPad: imageinput.AspectPadSettings{Enabled: true},
			Compress:  imageinput.CompressSettings{Enabled: true, Quality: 85, ThresholdBytes: 102400},
			Transcode: imageinput.TranscodeSettings{Enabled: true, FlattenAlpha: true, AnimatedFrames: 4},
		}
		if rapid.Bool().Draw(t, "hasMaxPixels") {
			cond.MaxPixels = rapid.Int64Range(1_000_000, 40_000_000).Draw(t, "maxPixels")
		}
		if rapid.Bool().Draw(t, "hasMin") {
			cond.MinWidth = rapid.Int64Range(1, 200).Draw(t, "minWidth")
			cond.MinHeight = rapid.Int64Range(1, 200).Draw(t, "minHeight")
			cond.MinPixels = rapid.Int64Range(0, 40_000).Draw(t, "minPixels")
		}
		if rapid.Bool().Draw(t, "hasAspect") {
			cond.MaxAspectRatio = float64(rapid.IntRange(15, 200).Draw(t, "aspectTenths")) / 10
		}
		if rapid.Bool().Draw(t, "hasMany") {
			edge := rapid.Int64Range(512, 2000).Draw(t, "manyEdge")
			cond.ManyImages = &imageinput.ManyImagesLimits{Above: 20, MaxWidth: edge, MaxHeight: edge}
		}
		in := imageinput.DecideInput{
			ActualFormat: rapid.SampledFrom([]string{"image/jpeg", "image/png"}).Draw(t, "format"),
			Width:        rapid.IntRange(1, 12000).Draw(t, "width"),
			Height:       rapid.IntRange(1, 12000).Draw(t, "height"),
			Pages:        1,
			TotalImages:  rapid.IntRange(1, 40).Draw(t, "totalImages"),
		}
		in.DeclaredMediaType = in.ActualFormat
		in.DecodedBytes = int64(in.Width) * int64(in.Height) / 4

		d := imageinput.Decide(in, cond)
		if d.NeedFetchURL || d.FrameCount > 0 || d.SkipReason != "" {
			return
		}
		if d.KeepOriginal || d.FixMediaTypeOnly {
			if v := violatesHardLimits(cond, in.TotalImages, in.Width, in.Height); v != "" && !d.Required {
				t.Fatalf("%dx%d violates %s but is kept without a reason: %+v", in.Width, in.Height, v, d)
			}
			return
		}
		if v := violatesHardLimits(cond, in.TotalImages, d.OutputWidth, d.OutputHeight); v != "" {
			t.Fatalf("input %dx%d -> output %dx%d violates %s (cond %+v, actions %v)",
				in.Width, in.Height, d.OutputWidth, d.OutputHeight, v, cond, d.Actions)
		}
		if d.ResizeWidth > d.OutputWidth || d.ResizeHeight > d.OutputHeight || d.ResizeWidth < 1 || d.ResizeHeight < 1 {
			t.Fatalf("content %dx%d does not fit the canvas %dx%d", d.ResizeWidth, d.ResizeHeight, d.OutputWidth, d.OutputHeight)
		}
	})
}
