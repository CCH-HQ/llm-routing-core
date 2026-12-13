// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/imageinput"
)

func TestTightenRatiosAndDigestChange(t *testing.T) {
	orig := anthropicCond(t, nil)
	orig.MaxPixels = 64_000_000
	origDigest := orig.Digest()

	// 普通图片拒绝：字节上限减半、宽高上限乘 0.75、像素上限减半、张数上限不变。
	t1, changed := imageinput.Tighten(orig, imageinput.TightenOptions{TooManyImages: false})
	if !changed {
		t.Fatal("expected Tighten to report changed=true")
	}
	if t1.MaxImageBytes != orig.MaxImageBytes/2 {
		t.Errorf("MaxImageBytes = %d, want %d", t1.MaxImageBytes, orig.MaxImageBytes/2)
	}
	if t1.MaxRequestBytes != orig.MaxRequestBytes/2 {
		t.Errorf("MaxRequestBytes = %d, want %d", t1.MaxRequestBytes, orig.MaxRequestBytes/2)
	}
	if t1.MaxWidth != 6000 || t1.MaxHeight != 6000 {
		t.Errorf("MaxWidth/MaxHeight = (%d, %d), want (6000, 6000)", t1.MaxWidth, t1.MaxHeight)
	}
	if t1.ManyImages == nil || t1.ManyImages.MaxWidth != 2250 || t1.ManyImages.MaxHeight != 2250 {
		t.Errorf("ManyImages = %+v, want 2250x2250", t1.ManyImages)
	}
	if t1.MaxPixels != 32_000_000 {
		t.Errorf("MaxPixels = %d, want 32000000", t1.MaxPixels)
	}
	if t1.EffectiveMaxLongEdge != 1176 || t1.EffectiveMaxPixels != 614656 {
		t.Errorf("Effective = (%d, %d), want (1176, 614656)", t1.EffectiveMaxLongEdge, t1.EffectiveMaxPixels)
	}
	if t1.MaxImages != orig.MaxImages {
		t.Errorf("MaxImages = %d, want unchanged %d", t1.MaxImages, orig.MaxImages)
	}
	if t1.Digest() == origDigest {
		t.Fatal("tightened condition must have a different Digest")
	}
	// 原条件不得被修改。
	if orig.MaxWidth != 8000 || orig.ManyImages.MaxWidth != 3000 {
		t.Fatal("original condition was mutated")
	}

	// 错误指向张数时，张数上限也减半。
	t2, changed := imageinput.Tighten(orig, imageinput.TightenOptions{TooManyImages: true})
	if !changed || t2.MaxImages != orig.MaxImages/2 {
		t.Fatalf("TooManyImages MaxImages = %d, want %d", t2.MaxImages, orig.MaxImages/2)
	}
	if t2.Digest() == t1.Digest() {
		t.Fatal("TooManyImages tighten must produce distinct Digest")
	}

	// 最小尺寸底线保护：收紧后的最大尺寸不得低于 MinWidth / MinHeight / MinPixels。
	tiny := imageinput.Condition{
		Enabled:   true,
		MaxWidth:  12,
		MaxHeight: 12,
		MinWidth:  11,
		MinHeight: 11,
		MaxPixels: 250,
		MinPixels: 196,
	}
	tightTiny, _ := imageinput.Tighten(tiny, imageinput.TightenOptions{})
	if tightTiny.MaxWidth < 11 || tightTiny.MaxHeight < 11 || tightTiny.MaxPixels < 196 {
		t.Fatalf("tightened below min limits: %+v", tightTiny)
	}
}
