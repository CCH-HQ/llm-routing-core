// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
)

type Usage struct {
	InputTokens       int64
	OutputTokens      int64
	TotalTokens       int64
	ImageInputTokens  int64
	ImageOutputTokens int64

	ImagePartialCount int64

	OutputCount           int64
	OutputCountBySize     [5]int64
	OutputMegapixelMillis int64
	OutputCountByQuality  [6]int64

	OutputCells [5][6]int64
}

var (
	sizeBuckets = [5]int64{512, 1024, 2048, 4096, 8192}
	sizeNames   = [5]string{"512px", "1024px", "2048px", "4096px", "8192px"}
	qualities   = [6]string{QualityLow, QualityMedium, QualityHigh, QualityHD, QualityXHigh, QualityMax}
)

type OutputFact struct {
	Count  int64
	Width  int64
	Height int64

	Quality string
}

func sizeBucket(longest int64) int64 {
	switch {
	case longest <= 0:
		return 0
	case longest <= 512:
		return 512
	case longest <= 1024:
		return 1024
	case longest <= 2048:
		return 2048
	case longest <= 4096:
		return 4096
	default:
		return 8192
	}
}

func bucketIndex(bucket int64) int {
	for i, b := range sizeBuckets {
		if b == bucket {
			return i
		}
	}
	return -1
}

func qualityIndex(quality string) int {
	for i, q := range qualities {
		if q == quality {
			return i
		}
	}
	return len(qualities) - 1
}

// AddOutput handles add output.
func (u *Usage) AddOutput(f OutputFact) {
	n := f.Count
	if n <= 0 {
		return
	}
	u.OutputCount += n
	longest := int64(0)
	if f.Width > 0 && f.Height > 0 {
		longest = max(f.Width, f.Height)
	}
	b := bucketIndex(sizeBucket(longest))
	if b >= 0 {
		u.OutputCountBySize[b] += n
	}
	if f.Width > 0 && f.Height > 0 {
		u.OutputMegapixelMillis += n * ((f.Width*f.Height + 999) / 1000)
	}
	quality := NormalizeQuality(f.Quality)
	if quality == "" {
		return
	}
	q := qualityIndex(quality)
	u.OutputCountByQuality[q] += n
	if b >= 0 {
		u.OutputCells[b][q] += n
	}
}

func imagesUsage(images []Image, size, quality string) Usage {
	var u Usage
	for _, image := range images {
		u.AddOutput(imageFact(image, size, quality))
	}
	return u
}

func imageFact(image Image, size, quality string) OutputFact {
	fact := OutputFact{Count: 1, Width: int64(image.Width), Height: int64(image.Height), Quality: firstNonEmpty(image.Quality, quality)}
	if fact.Width <= 0 || fact.Height <= 0 {
		fact.Width, fact.Height, _ = ParseSize(firstNonEmpty(image.Size, size))
	}
	return fact
}

// MaxUsage handles max usage.
func MaxUsage(a, b Usage) Usage {
	out := Usage{
		InputTokens:           max(a.InputTokens, b.InputTokens),
		OutputTokens:          max(a.OutputTokens, b.OutputTokens),
		TotalTokens:           max(a.TotalTokens, b.TotalTokens),
		ImageInputTokens:      max(a.ImageInputTokens, b.ImageInputTokens),
		ImageOutputTokens:     max(a.ImageOutputTokens, b.ImageOutputTokens),
		ImagePartialCount:     max(a.ImagePartialCount, b.ImagePartialCount),
		OutputCount:           max(a.OutputCount, b.OutputCount),
		OutputMegapixelMillis: max(a.OutputMegapixelMillis, b.OutputMegapixelMillis),
	}
	for i := range out.OutputCountBySize {
		out.OutputCountBySize[i] = max(a.OutputCountBySize[i], b.OutputCountBySize[i])
	}
	for i := range out.OutputCountByQuality {
		out.OutputCountByQuality[i] = max(a.OutputCountByQuality[i], b.OutputCountByQuality[i])
	}
	for i := range out.OutputCells {
		for j := range out.OutputCells[i] {
			out.OutputCells[i][j] = max(a.OutputCells[i][j], b.OutputCells[i][j])
		}
	}
	return out
}

// SumUsage handles sum usage.
func SumUsage(a, b Usage) Usage {
	out := Usage{
		InputTokens:           a.InputTokens + b.InputTokens,
		OutputTokens:          a.OutputTokens + b.OutputTokens,
		TotalTokens:           a.TotalTokens + b.TotalTokens,
		ImageInputTokens:      a.ImageInputTokens + b.ImageInputTokens,
		ImageOutputTokens:     a.ImageOutputTokens + b.ImageOutputTokens,
		ImagePartialCount:     a.ImagePartialCount + b.ImagePartialCount,
		OutputCount:           a.OutputCount + b.OutputCount,
		OutputMegapixelMillis: a.OutputMegapixelMillis + b.OutputMegapixelMillis,
	}
	for i := range out.OutputCountBySize {
		out.OutputCountBySize[i] = a.OutputCountBySize[i] + b.OutputCountBySize[i]
	}
	for i := range out.OutputCountByQuality {
		out.OutputCountByQuality[i] = a.OutputCountByQuality[i] + b.OutputCountByQuality[i]
	}
	for i := range out.OutputCells {
		for j := range out.OutputCells[i] {
			out.OutputCells[i][j] = a.OutputCells[i][j] + b.OutputCells[i][j]
		}
	}
	return out
}

// Composite handles composite.
func (u Usage) Composite() composite.Usage {
	var out composite.Usage
	in, outTokens := &out.Tokens.InputTokens, &out.Tokens.OutputTokens
	in.Total, in.CacheRead, in.CacheWrite, in.NoCache = ptr(u.InputTokens), ptr(int64(0)), ptr(int64(0)), ptr(max(u.InputTokens, 0))
	outTokens.Total, outTokens.Reasoning, outTokens.Text = ptr(u.OutputTokens), ptr(int64(0)), ptr(max(u.OutputTokens, 0))
	x := &out.Ext
	for _, f := range []struct {
		dst **int64
		v   int64
	}{
		{&x.ImageInputTokens, u.ImageInputTokens},
		{&x.ImageOutputCount, u.OutputCount},
		{&x.ImageOutputTokens, u.ImageOutputTokens},
		{&x.ImageOutputCount512px, u.OutputCountBySize[0]},
		{&x.ImageOutputCount1024px, u.OutputCountBySize[1]},
		{&x.ImageOutputCount2048px, u.OutputCountBySize[2]},
		{&x.ImageOutputCount4096px, u.OutputCountBySize[3]},
		{&x.ImageOutputCount8192px, u.OutputCountBySize[4]},
		{&x.ImageOutputCountLow, u.OutputCountByQuality[0]},
		{&x.ImageOutputCountMedium, u.OutputCountByQuality[1]},
		{&x.ImageOutputCountHigh, u.OutputCountByQuality[2]},
		{&x.ImageOutputCountHd, u.OutputCountByQuality[3]},
		{&x.ImageOutputCountXhigh, u.OutputCountByQuality[4]},
		{&x.ImageOutputCountMax, u.OutputCountByQuality[5]},
		{&x.ImageOutputMegapixelMillis, u.OutputMegapixelMillis},
	} {
		if f.v != 0 {
			*f.dst = ptr(f.v)
		}
	}
	for b := range u.OutputCells {
		for q, n := range u.OutputCells[b] {
			if n == 0 {
				continue
			}
			if x.ImageOutputCountBySizeQuality == nil {
				x.ImageOutputCountBySizeQuality = map[string]int64{}
			}
			x.ImageOutputCountBySizeQuality[sizeNames[b]+"_"+qualities[q]] = n
		}
	}
	return out
}

func usageFromComposite(c composite.Usage) Usage {
	in, outTokens := c.Tokens.InputTokens, c.Tokens.OutputTokens
	u := Usage{InputTokens: deref(in.Total), OutputTokens: deref(outTokens.Total)}
	u.TotalTokens = u.InputTokens + u.OutputTokens
	x := c.Ext
	u.ImageInputTokens = deref(x.ImageInputTokens)
	u.ImageOutputTokens = deref(x.ImageOutputTokens)
	u.OutputCount = deref(x.ImageOutputCount)
	u.OutputCountBySize = [5]int64{deref(x.ImageOutputCount512px), deref(x.ImageOutputCount1024px), deref(x.ImageOutputCount2048px), deref(x.ImageOutputCount4096px), deref(x.ImageOutputCount8192px)}
	u.OutputCountByQuality = [6]int64{deref(x.ImageOutputCountLow), deref(x.ImageOutputCountMedium), deref(x.ImageOutputCountHigh), deref(x.ImageOutputCountHd), deref(x.ImageOutputCountXhigh), deref(x.ImageOutputCountMax)}
	u.OutputMegapixelMillis = deref(x.ImageOutputMegapixelMillis)
	for b := range u.OutputCells {
		for q := range u.OutputCells[b] {
			u.OutputCells[b][q] = x.ImageOutputCountBySizeQuality[sizeNames[b]+"_"+qualities[q]]
		}
	}
	return u
}

func ptr[T any](v T) *T { return &v }

func deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}
