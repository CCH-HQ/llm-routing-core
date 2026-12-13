package canonical

import (
	"math"
	"math/bits"
	"reflect"
)

func (u Usage) IsZero() bool {
	return u == Usage{}
}

// SubUsage handles sub usage.
func SubUsage(a, b Usage) Usage {
	var out Usage
	va, vb, vo := reflect.ValueOf(a), reflect.ValueOf(b), reflect.ValueOf(&out).Elem()
	for i := 0; i < vo.NumField(); i++ {
		vo.Field(i).SetInt(va.Field(i).Int() - vb.Field(i).Int())
	}
	return out
}

func imageOutputCells(u *Usage) []*int64 {
	return []*int64{
		&u.ImageOutputMegapixelMillis, &u.ImagePartialCount,
		&u.ImageOutputCountLow, &u.ImageOutputCountMedium, &u.ImageOutputCountHigh,
		&u.ImageOutputCountHD, &u.ImageOutputCountXHigh, &u.ImageOutputCountMax,
		&u.ImageOutputCount512pxLow, &u.ImageOutputCount512pxMedium, &u.ImageOutputCount512pxHigh,
		&u.ImageOutputCount512pxHD, &u.ImageOutputCount512pxXHigh, &u.ImageOutputCount512pxMax,
		&u.ImageOutputCount1024pxLow, &u.ImageOutputCount1024pxMedium, &u.ImageOutputCount1024pxHigh,
		&u.ImageOutputCount1024pxHD, &u.ImageOutputCount1024pxXHigh, &u.ImageOutputCount1024pxMax,
		&u.ImageOutputCount2048pxLow, &u.ImageOutputCount2048pxMedium, &u.ImageOutputCount2048pxHigh,
		&u.ImageOutputCount2048pxHD, &u.ImageOutputCount2048pxXHigh, &u.ImageOutputCount2048pxMax,
		&u.ImageOutputCount4096pxLow, &u.ImageOutputCount4096pxMedium, &u.ImageOutputCount4096pxHigh,
		&u.ImageOutputCount4096pxHD, &u.ImageOutputCount4096pxXHigh, &u.ImageOutputCount4096pxMax,
		&u.ImageOutputCount8192pxLow, &u.ImageOutputCount8192pxMedium, &u.ImageOutputCount8192pxHigh,
		&u.ImageOutputCount8192pxHD, &u.ImageOutputCount8192pxXHigh, &u.ImageOutputCount8192pxMax,
	}
}

func mergeImageOutputCells(out *Usage, a, b Usage, op func(x, y int64) int64) {
	dst, left, right := imageOutputCells(out), imageOutputCells(&a), imageOutputCells(&b)
	for i := range dst {
		*dst[i] = op(*left[i], *right[i])
	}
}

// MaxUsage handles max usage.
func MaxUsage(a, b Usage) Usage {
	out := maxUsageBase(a, b)
	mergeImageOutputCells(&out, a, b, func(x, y int64) int64 { return max(x, y) })
	return out
}

// SumUsage handles sum usage.
func SumUsage(a, b Usage) Usage {
	out := sumUsageBase(a, b)
	mergeImageOutputCells(&out, a, b, func(x, y int64) int64 { return x + y })
	return out
}

func maxUsageBase(a, b Usage) Usage {
	return Usage{
		InputTokens:                 max(a.InputTokens, b.InputTokens),
		OutputTokens:                max(a.OutputTokens, b.OutputTokens),
		TotalTokens:                 max(a.TotalTokens, b.TotalTokens),
		ReasoningTokens:             max(a.ReasoningTokens, b.ReasoningTokens),
		CacheReadTokens:             max(a.CacheReadTokens, b.CacheReadTokens),
		CacheWriteTokens:            max(a.CacheWriteTokens, b.CacheWriteTokens),
		CacheWriteTokens5m:          max(a.CacheWriteTokens5m, b.CacheWriteTokens5m),
		CacheWriteTokens1h:          max(a.CacheWriteTokens1h, b.CacheWriteTokens1h),
		CachedInputTokens:           max(a.CachedInputTokens, b.CachedInputTokens),
		CacheStorageTokenMillis:     max(a.CacheStorageTokenMillis, b.CacheStorageTokenMillis),
		InputAudioTokens:            max(a.InputAudioTokens, b.InputAudioTokens),
		OutputAudioTokens:           max(a.OutputAudioTokens, b.OutputAudioTokens),
		AudioCacheReadTokens:        max(a.AudioCacheReadTokens, b.AudioCacheReadTokens),
		AudioCacheWriteTokens:       max(a.AudioCacheWriteTokens, b.AudioCacheWriteTokens),
		SessionDurationMillis:       max(a.SessionDurationMillis, b.SessionDurationMillis),
		AudioInputMillis:            max(a.AudioInputMillis, b.AudioInputMillis),
		AudioOutputMillis:           max(a.AudioOutputMillis, b.AudioOutputMillis),
		SpeechInputChars:            max(a.SpeechInputChars, b.SpeechInputChars),
		ImageInputCount:             max(a.ImageInputCount, b.ImageInputCount),
		ImageInputTokens:            max(a.ImageInputTokens, b.ImageInputTokens),
		ImageCacheReadTokens:        max(a.ImageCacheReadTokens, b.ImageCacheReadTokens),
		ImageOutputCount:            max(a.ImageOutputCount, b.ImageOutputCount),
		ImageOutputTokens:           max(a.ImageOutputTokens, b.ImageOutputTokens),
		ImageOutputCount512px:       max(a.ImageOutputCount512px, b.ImageOutputCount512px),
		ImageOutputCount1024px:      max(a.ImageOutputCount1024px, b.ImageOutputCount1024px),
		ImageOutputCount2048px:      max(a.ImageOutputCount2048px, b.ImageOutputCount2048px),
		ImageOutputCount4096px:      max(a.ImageOutputCount4096px, b.ImageOutputCount4096px),
		ImageOutputCount8192px:      max(a.ImageOutputCount8192px, b.ImageOutputCount8192px),
		VideoInputMillis:            max(a.VideoInputMillis, b.VideoInputMillis),
		VideoInputTokens:            max(a.VideoInputTokens, b.VideoInputTokens),
		DocumentInputTokens:         max(a.DocumentInputTokens, b.DocumentInputTokens),
		InputCharacters:             max(a.InputCharacters, b.InputCharacters),
		ImageInputPixels:            max(a.ImageInputPixels, b.ImageInputPixels),
		VideoInputPixels:            max(a.VideoInputPixels, b.VideoInputPixels),
		VideoEmbeddingsEssential:    max(a.VideoEmbeddingsEssential, b.VideoEmbeddingsEssential),
		VideoEmbeddingsStandard:     max(a.VideoEmbeddingsStandard, b.VideoEmbeddingsStandard),
		VideoEmbeddingsPlus:         max(a.VideoEmbeddingsPlus, b.VideoEmbeddingsPlus),
		RerankSearchUnits:           max(a.RerankSearchUnits, b.RerankSearchUnits),
		WebSearchCalls:              max(a.WebSearchCalls, b.WebSearchCalls),
		WebFetchCalls:               max(a.WebFetchCalls, b.WebFetchCalls),
		WebSearchImageCalls:         max(a.WebSearchImageCalls, b.WebSearchImageCalls),
		GoogleSearchGroundingCalls:  max(a.GoogleSearchGroundingCalls, b.GoogleSearchGroundingCalls),
		GoogleMapsGroundingCalls:    max(a.GoogleMapsGroundingCalls, b.GoogleMapsGroundingCalls),
		FileSearchCalls:             max(a.FileSearchCalls, b.FileSearchCalls),
		ContainerMiBMillis:          max(a.ContainerMiBMillis, b.ContainerMiBMillis),
		ContainerSessionMinutes1GB:  max(a.ContainerSessionMinutes1GB, b.ContainerSessionMinutes1GB),
		ContainerSessionMinutes4GB:  max(a.ContainerSessionMinutes4GB, b.ContainerSessionMinutes4GB),
		ContainerSessionMinutes16GB: max(a.ContainerSessionMinutes16GB, b.ContainerSessionMinutes16GB),
		ContainerSessionMinutes64GB: max(a.ContainerSessionMinutes64GB, b.ContainerSessionMinutes64GB),
		AdvisorInputTokens:          max(a.AdvisorInputTokens, b.AdvisorInputTokens),
		AdvisorOutputTokens:         max(a.AdvisorOutputTokens, b.AdvisorOutputTokens),
		AdvisorCacheReadTokens:      max(a.AdvisorCacheReadTokens, b.AdvisorCacheReadTokens),
		AdvisorCacheWriteTokens:     max(a.AdvisorCacheWriteTokens, b.AdvisorCacheWriteTokens),
		FileStorageMiBMillis:        max(a.FileStorageMiBMillis, b.FileStorageMiBMillis),
		MusicSongs:                  max(a.MusicSongs, b.MusicSongs),
	}
}

func sumUsageBase(a, b Usage) Usage {
	return Usage{
		InputTokens:                 a.InputTokens + b.InputTokens,
		OutputTokens:                a.OutputTokens + b.OutputTokens,
		TotalTokens:                 a.TotalTokens + b.TotalTokens,
		ReasoningTokens:             a.ReasoningTokens + b.ReasoningTokens,
		CacheReadTokens:             a.CacheReadTokens + b.CacheReadTokens,
		CacheWriteTokens:            a.CacheWriteTokens + b.CacheWriteTokens,
		CacheWriteTokens5m:          a.CacheWriteTokens5m + b.CacheWriteTokens5m,
		CacheWriteTokens1h:          a.CacheWriteTokens1h + b.CacheWriteTokens1h,
		CachedInputTokens:           a.CachedInputTokens + b.CachedInputTokens,
		CacheStorageTokenMillis:     a.CacheStorageTokenMillis + b.CacheStorageTokenMillis,
		InputAudioTokens:            a.InputAudioTokens + b.InputAudioTokens,
		OutputAudioTokens:           a.OutputAudioTokens + b.OutputAudioTokens,
		AudioCacheReadTokens:        a.AudioCacheReadTokens + b.AudioCacheReadTokens,
		AudioCacheWriteTokens:       a.AudioCacheWriteTokens + b.AudioCacheWriteTokens,
		SessionDurationMillis:       a.SessionDurationMillis + b.SessionDurationMillis,
		AudioInputMillis:            a.AudioInputMillis + b.AudioInputMillis,
		AudioOutputMillis:           a.AudioOutputMillis + b.AudioOutputMillis,
		SpeechInputChars:            a.SpeechInputChars + b.SpeechInputChars,
		ImageInputCount:             a.ImageInputCount + b.ImageInputCount,
		ImageInputTokens:            a.ImageInputTokens + b.ImageInputTokens,
		ImageCacheReadTokens:        a.ImageCacheReadTokens + b.ImageCacheReadTokens,
		ImageOutputCount:            a.ImageOutputCount + b.ImageOutputCount,
		ImageOutputTokens:           a.ImageOutputTokens + b.ImageOutputTokens,
		ImageOutputCount512px:       a.ImageOutputCount512px + b.ImageOutputCount512px,
		ImageOutputCount1024px:      a.ImageOutputCount1024px + b.ImageOutputCount1024px,
		ImageOutputCount2048px:      a.ImageOutputCount2048px + b.ImageOutputCount2048px,
		ImageOutputCount4096px:      a.ImageOutputCount4096px + b.ImageOutputCount4096px,
		ImageOutputCount8192px:      a.ImageOutputCount8192px + b.ImageOutputCount8192px,
		VideoInputMillis:            a.VideoInputMillis + b.VideoInputMillis,
		VideoInputTokens:            a.VideoInputTokens + b.VideoInputTokens,
		DocumentInputTokens:         a.DocumentInputTokens + b.DocumentInputTokens,
		InputCharacters:             a.InputCharacters + b.InputCharacters,
		ImageInputPixels:            a.ImageInputPixels + b.ImageInputPixels,
		VideoInputPixels:            a.VideoInputPixels + b.VideoInputPixels,
		VideoEmbeddingsEssential:    a.VideoEmbeddingsEssential + b.VideoEmbeddingsEssential,
		VideoEmbeddingsStandard:     a.VideoEmbeddingsStandard + b.VideoEmbeddingsStandard,
		VideoEmbeddingsPlus:         a.VideoEmbeddingsPlus + b.VideoEmbeddingsPlus,
		RerankSearchUnits:           a.RerankSearchUnits + b.RerankSearchUnits,
		WebSearchCalls:              a.WebSearchCalls + b.WebSearchCalls,
		WebFetchCalls:               a.WebFetchCalls + b.WebFetchCalls,
		WebSearchImageCalls:         a.WebSearchImageCalls + b.WebSearchImageCalls,
		GoogleSearchGroundingCalls:  a.GoogleSearchGroundingCalls + b.GoogleSearchGroundingCalls,
		GoogleMapsGroundingCalls:    a.GoogleMapsGroundingCalls + b.GoogleMapsGroundingCalls,
		FileSearchCalls:             a.FileSearchCalls + b.FileSearchCalls,
		ContainerMiBMillis:          a.ContainerMiBMillis + b.ContainerMiBMillis,
		ContainerSessionMinutes1GB:  a.ContainerSessionMinutes1GB + b.ContainerSessionMinutes1GB,
		ContainerSessionMinutes4GB:  a.ContainerSessionMinutes4GB + b.ContainerSessionMinutes4GB,
		ContainerSessionMinutes16GB: a.ContainerSessionMinutes16GB + b.ContainerSessionMinutes16GB,
		ContainerSessionMinutes64GB: a.ContainerSessionMinutes64GB + b.ContainerSessionMinutes64GB,
		AdvisorInputTokens:          a.AdvisorInputTokens + b.AdvisorInputTokens,
		AdvisorOutputTokens:         a.AdvisorOutputTokens + b.AdvisorOutputTokens,
		AdvisorCacheReadTokens:      a.AdvisorCacheReadTokens + b.AdvisorCacheReadTokens,
		AdvisorCacheWriteTokens:     a.AdvisorCacheWriteTokens + b.AdvisorCacheWriteTokens,
		FileStorageMiBMillis:        a.FileStorageMiBMillis + b.FileStorageMiBMillis,
		MusicSongs:                  a.MusicSongs + b.MusicSongs,
	}
}

// ImageSizeBucket handles image size bucket.
func ImageSizeBucket(longestEdge int64) int64 {
	switch {
	case longestEdge <= 0:
		return 0
	case longestEdge <= 512:
		return 512
	case longestEdge <= 1024:
		return 1024
	case longestEdge <= 2048:
		return 2048
	case longestEdge <= 4096:
		return 4096
	default:
		return 8192
	}
}

type ImageOutputFact struct {
	Count       int64
	Width       int64
	Height      int64
	LongestEdge int64

	Quality string
}

func (f ImageOutputFact) longest() int64 {
	if f.Width > 0 && f.Height > 0 {
		return max(f.Width, f.Height)
	}
	return f.LongestEdge
}

func addSatInt64(dst *int64, delta int64) {
	if delta <= 0 {
		return
	}
	if *dst > math.MaxInt64-delta {
		*dst = math.MaxInt64
		return
	}
	*dst += delta
}

func megapixelMillisFor(count, width, height int64) int64 {
	if count <= 0 || width <= 0 || height <= 0 {
		return 0
	}
	hi, lo := bits.Mul64(uint64(width), uint64(height))
	lo, carry := bits.Add64(lo, 999, 0)
	hi += carry
	if hi >= 1000 {
		return math.MaxInt64
	}
	perImage, _ := bits.Div64(hi, lo, 1000)
	if perImage > math.MaxInt64 {
		return math.MaxInt64
	}
	tHi, tLo := bits.Mul64(uint64(count), perImage)
	if tHi > 0 || tLo > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(tLo)
}

// AddImageOutput handles add image output.
func (u *Usage) AddImageOutput(f ImageOutputFact) {
	n := f.Count
	if n <= 0 {
		return
	}
	addSatInt64(&u.ImageOutputCount, n)
	bucket := ImageSizeBucket(f.longest())
	switch bucket {
	case 512:
		addSatInt64(&u.ImageOutputCount512px, n)
	case 1024:
		addSatInt64(&u.ImageOutputCount1024px, n)
	case 2048:
		addSatInt64(&u.ImageOutputCount2048px, n)
	case 4096:
		addSatInt64(&u.ImageOutputCount4096px, n)
	case 8192:
		addSatInt64(&u.ImageOutputCount8192px, n)
	}
	if f.Width > 0 && f.Height > 0 {
		addSatInt64(&u.ImageOutputMegapixelMillis, megapixelMillisFor(n, f.Width, f.Height))
	}
	quality := NormalizeImageQuality(f.Quality)
	if quality == "" {
		return
	}
	cells := imageOutputCells(u)

	q := imageQualityIndex(quality)
	addSatInt64(cells[2+q], n)
	if b := imageBucketIndex(bucket); b >= 0 {
		addSatInt64(cells[8+b*6+q], n)
	}
}

// SizeUnsizedImageOutputs handles size unsized image outputs.
func (u *Usage) SizeUnsizedImageOutputs(width, height int64, quality string) {
	unsized := u.ImageOutputCount - u.ImageOutputCount512px - u.ImageOutputCount1024px - u.ImageOutputCount2048px - u.ImageOutputCount4096px - u.ImageOutputCount8192px
	if unsized <= 0 || width <= 0 || height <= 0 {
		return
	}
	u.ImageOutputCount -= unsized
	cells := imageOutputCells(u)
	qualities := []string{ImageQualityLow, ImageQualityMedium, ImageQualityHigh, ImageQualityHD, ImageQualityXHigh, ImageQualityMax}
	for q, name := range qualities {
		sized := int64(0)
		for b := range 5 {
			sized += *cells[8+b*6+q]
		}
		n := min(*cells[2+q]-sized, unsized)
		if n <= 0 {
			continue
		}
		*cells[2+q] -= n
		unsized -= n
		u.AddImageOutput(ImageOutputFact{Count: n, Width: width, Height: height, Quality: name})
	}
	u.AddImageOutput(ImageOutputFact{Count: unsized, Width: width, Height: height, Quality: quality})
}

func imageQualityIndex(quality string) int {
	switch quality {
	case ImageQualityLow:
		return 0
	case ImageQualityMedium:
		return 1
	case ImageQualityHigh:
		return 2
	case ImageQualityHD:
		return 3
	case ImageQualityXHigh:
		return 4
	default:
		return 5
	}
}

func imageBucketIndex(bucket int64) int {
	switch bucket {
	case 512:
		return 0
	case 1024:
		return 1
	case 2048:
		return 2
	case 4096:
		return 3
	case 8192:
		return 4
	}
	return -1
}
