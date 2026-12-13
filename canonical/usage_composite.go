package canonical

import (
	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
)

// Composite handles composite.
func (u Usage) Composite() composite.Usage {
	var out composite.Usage
	read := u.CachedInputTokens
	if read == 0 {
		read = u.CacheReadTokens
	}
	write := max(u.CacheWriteTokens, u.CacheWriteTokens5m+u.CacheWriteTokens1h)
	in, out2 := &out.Tokens.InputTokens, &out.Tokens.OutputTokens
	in.Total, in.CacheRead, in.CacheWrite = ptr(u.InputTokens), ptr(read), ptr(write)
	in.NoCache = ptr(max(u.InputTokens-read-write, 0))
	out2.Total, out2.Reasoning = ptr(u.OutputTokens), ptr(u.ReasoningTokens)
	out2.Text = ptr(max(u.OutputTokens-u.ReasoningTokens, 0))

	x := &out.Ext
	for _, f := range []struct {
		dst **int64
		v   int64
	}{
		{&x.CacheWriteTokens5m, u.CacheWriteTokens5m},
		{&x.CacheWriteTokens1h, u.CacheWriteTokens1h},
		{&x.CacheStorageTokenMillis, u.CacheStorageTokenMillis},
		{&x.InputCharacters, u.InputCharacters},
		{&x.ImageInputCount, u.ImageInputCount},
		{&x.ImageInputTokens, u.ImageInputTokens},
		{&x.ImageInputPixels, u.ImageInputPixels},
		{&x.ImageCacheReadTokens, u.ImageCacheReadTokens},
		{&x.ImageOutputCount, u.ImageOutputCount},
		{&x.ImageOutputTokens, u.ImageOutputTokens},
		{&x.ImageOutputCount512px, u.ImageOutputCount512px},
		{&x.ImageOutputCount1024px, u.ImageOutputCount1024px},
		{&x.ImageOutputCount2048px, u.ImageOutputCount2048px},
		{&x.ImageOutputCount4096px, u.ImageOutputCount4096px},
		{&x.ImageOutputCount8192px, u.ImageOutputCount8192px},
		{&x.ImageOutputCountLow, u.ImageOutputCountLow},
		{&x.ImageOutputCountMedium, u.ImageOutputCountMedium},
		{&x.ImageOutputCountHigh, u.ImageOutputCountHigh},
		{&x.ImageOutputCountHd, u.ImageOutputCountHD},
		{&x.ImageOutputCountXhigh, u.ImageOutputCountXHigh},
		{&x.ImageOutputCountMax, u.ImageOutputCountMax},
		{&x.ImageOutputMegapixelMillis, u.ImageOutputMegapixelMillis},
		{&x.AudioInputMillis, u.AudioInputMillis},
		{&x.AudioInputTokens, u.InputAudioTokens},
		{&x.AudioCacheReadTokens, u.AudioCacheReadTokens},
		{&x.AudioCacheWriteTokens, u.AudioCacheWriteTokens},
		{&x.AudioOutputMillis, u.AudioOutputMillis},
		{&x.AudioOutputTokens, u.OutputAudioTokens},
		{&x.SpeechInputChars, u.SpeechInputChars},
		{&x.SessionDurationMillis, u.SessionDurationMillis},
		{&x.VideoInputMillis, u.VideoInputMillis},
		{&x.VideoInputTokens, u.VideoInputTokens},
		{&x.VideoInputPixels, u.VideoInputPixels},
		{&x.DocumentInputTokens, u.DocumentInputTokens},
		{&x.VideoEmbeddingsEssential, u.VideoEmbeddingsEssential},
		{&x.VideoEmbeddingsStandard, u.VideoEmbeddingsStandard},
		{&x.VideoEmbeddingsPlus, u.VideoEmbeddingsPlus},
		{&x.RerankSearchUnits, u.RerankSearchUnits},
		{&x.WebSearchCalls, u.WebSearchCalls},
		{&x.WebSearchImageCalls, u.WebSearchImageCalls},
		{&x.WebFetchCalls, u.WebFetchCalls},
		{&x.GoogleSearchGroundingCalls, u.GoogleSearchGroundingCalls},
		{&x.GoogleMapsGroundingCalls, u.GoogleMapsGroundingCalls},
		{&x.FileSearchCalls, u.FileSearchCalls},
		{&x.ContainerMibMillis, u.ContainerMiBMillis},
		{&x.ContainerSessionMinutes1gb, u.ContainerSessionMinutes1GB},
		{&x.ContainerSessionMinutes4gb, u.ContainerSessionMinutes4GB},
		{&x.ContainerSessionMinutes16gb, u.ContainerSessionMinutes16GB},
		{&x.ContainerSessionMinutes64gb, u.ContainerSessionMinutes64GB},
		{&x.AdvisorInputTokens, u.AdvisorInputTokens},
		{&x.AdvisorOutputTokens, u.AdvisorOutputTokens},
		{&x.AdvisorCacheReadTokens, u.AdvisorCacheReadTokens},
		{&x.AdvisorCacheWriteTokens, u.AdvisorCacheWriteTokens},
		{&x.FileStorageMibMillis, u.FileStorageMiBMillis},
		{&x.MusicSongs, u.MusicSongs},
	} {
		if f.v != 0 {
			*f.dst = ptr(f.v)
		}
	}
	sizes := [5]string{"512px", "1024px", "2048px", "4096px", "8192px"}
	qualities := [6]string{ImageQualityLow, ImageQualityMedium, ImageQualityHigh, ImageQualityHD, ImageQualityXHigh, ImageQualityMax}
	cells := [5][6]int64{
		{u.ImageOutputCount512pxLow, u.ImageOutputCount512pxMedium, u.ImageOutputCount512pxHigh, u.ImageOutputCount512pxHD, u.ImageOutputCount512pxXHigh, u.ImageOutputCount512pxMax},
		{u.ImageOutputCount1024pxLow, u.ImageOutputCount1024pxMedium, u.ImageOutputCount1024pxHigh, u.ImageOutputCount1024pxHD, u.ImageOutputCount1024pxXHigh, u.ImageOutputCount1024pxMax},
		{u.ImageOutputCount2048pxLow, u.ImageOutputCount2048pxMedium, u.ImageOutputCount2048pxHigh, u.ImageOutputCount2048pxHD, u.ImageOutputCount2048pxXHigh, u.ImageOutputCount2048pxMax},
		{u.ImageOutputCount4096pxLow, u.ImageOutputCount4096pxMedium, u.ImageOutputCount4096pxHigh, u.ImageOutputCount4096pxHD, u.ImageOutputCount4096pxXHigh, u.ImageOutputCount4096pxMax},
		{u.ImageOutputCount8192pxLow, u.ImageOutputCount8192pxMedium, u.ImageOutputCount8192pxHigh, u.ImageOutputCount8192pxHD, u.ImageOutputCount8192pxXHigh, u.ImageOutputCount8192pxMax},
	}
	for b := range cells {
		for q, n := range cells[b] {
			if n == 0 {
				continue
			}
			if x.ImageOutputCountBySizeQuality == nil {
				x.ImageOutputCountBySizeQuality = map[string]int64{}
			}
			x.ImageOutputCountBySizeQuality[sizes[b]+"_"+qualities[q]] = n
		}
	}
	return out
}

func ptr[T any](v T) *T { return &v }
