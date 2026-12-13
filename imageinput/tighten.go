// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imageinput

// TightenOptions 控制 §10 上游图片拒绝后的收紧行为。
type TightenOptions struct {
	// TooManyImages 为 true 表示上游错误指向图片张数超限（例如 "Too many images"），张数上限减半。
	TooManyImages bool
	// CurrentImageCount 是本次请求中的图片张数；仅在端点未配置 MaxImages（为 0）且 TooManyImages 为 true 时用于推导收紧后的张数上限。
	CurrentImageCount int
}

// Tighten 按设计文档 §10 计算收紧一次后的新处理条件，并报告条件是否发生变化：
//   - 字节上限减半（MaxImageBytes、MaxRequestBytes）；
//   - 宽高上限乘 0.75（MaxWidth、MaxHeight、ManyImages.MaxWidth、ManyImages.MaxHeight、EffectiveMaxLongEdge）；
//   - 像素上限减半（MaxPixels、EffectiveMaxPixels）；
//   - 错误指向张数时，张数上限减半（MaxImages）。
//
// 收紧不修改入参，且不会把宽高/像素上限压低到 MinWidth / MinHeight / MinPixels 以下。
// 调用方通过 next.Digest() 获得收紧后处理条件的新摘要。
func Tighten(cond Condition, opts TightenOptions) (Condition, bool) {
	next := cond.Clone()
	changed := false

	halve := func(p *int64, floor int64) {
		if *p <= 0 {
			return
		}
		v := max(int64(1), *p/2)
		if floor > 0 && v < floor {
			v = floor
		}
		if v < *p {
			*p = v
			changed = true
		}
	}
	threeQuarters := func(p *int64, floor int64) {
		if *p <= 0 {
			return
		}
		v := max(int64(1), (*p*3)/4)
		if floor > 0 && v < floor {
			v = floor
		}
		if v < *p {
			*p = v
			changed = true
		}
	}

	// 字节上限减半。
	halve(&next.MaxImageBytes, 0)
	halve(&next.MaxRequestBytes, 0)

	// 宽高上限乘 0.75。
	threeQuarters(&next.MaxWidth, next.MinWidth)
	threeQuarters(&next.MaxHeight, next.MinHeight)
	if next.ManyImages != nil {
		threeQuarters(&next.ManyImages.MaxWidth, next.MinWidth)
		threeQuarters(&next.ManyImages.MaxHeight, next.MinHeight)
	}
	threeQuarters(&next.EffectiveMaxLongEdge, max(next.MinWidth, next.MinHeight))

	// 像素上限减半。
	halve(&next.MaxPixels, next.MinPixels)
	halve(&next.EffectiveMaxPixels, next.MinPixels)

	// 错误指向张数时，张数上限减半。
	if opts.TooManyImages {
		if next.MaxImages > 0 {
			halve(&next.MaxImages, 0)
		} else if opts.CurrentImageCount > 1 {
			next.MaxImages = max(int64(1), int64(opts.CurrentImageCount)/2)
			changed = true
		}
	}

	return next, changed
}
