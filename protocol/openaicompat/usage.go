package openaicompat

import "github.com/CCH-HQ/llm-routing-core/canonical"

// Chat token counters are cumulative. Citation-derived search counts are per-chunk.
func setChatChunkUsage(event *canonical.StreamEvent, top, choice *oaiUsage, searches int64) {
	if top == nil {
		top = choice
	}
	if top != nil {
		usage := canonicalUsageFromOAI(top)
		event.Usage = &usage
		event.UsageSemantics = canonical.StreamUsageCumulativeSnapshot
	}
	event.UsageDelta.WebSearchCalls = searches
}

func canonicalUsageFromOAI(usage *oaiUsage) canonical.Usage {
	if usage == nil {
		return canonical.Usage{}
	}
	out := canonical.Usage{
		InputTokens:       int64(usage.PromptTokens),
		OutputTokens:      int64(usage.CompletionTokens),
		TotalTokens:       int64(usage.TotalTokens),
		CacheReadTokens:   int64(usagePromptCachedTokens(usage)),
		ReasoningTokens:   int64(usageCompletionReasoningTokens(usage)),
		InputAudioTokens:  int64(usagePromptAudioTokens(usage)),
		OutputAudioTokens: int64(usageCompletionAudioTokens(usage)),
	}
	if usage.PromptTokensDetails != nil {
		out.ImageInputTokens = int64(usage.PromptTokensDetails.ImageTokens)
	}
	if usage.CompletionTokensDetails != nil {
		out.ImageOutputTokens = int64(usage.CompletionTokensDetails.ImageTokens)
	}
	return out
}

func webSearchCallsFromAnnotations(annotations []oaiAnnotation) int64 {
	for _, annotation := range annotations {
		if annotation.Type == "url_citation" {
			return 1
		}
	}
	return 0
}

func imageBlocksOf(message canonical.Message) []canonical.ImageContent {
	var out []canonical.ImageContent
	for _, block := range message.Content {
		if block.Type == canonical.ContentTypeImage && block.Image != nil {
			out = append(out, *block.Image)
		}
	}
	return out
}

func canonicalImageUsage(usage *oaiImageUsage, images []canonical.ImageContent, size, quality string) canonical.Usage {
	var out canonical.Usage
	if usage != nil {
		out.InputTokens = int64(usage.InputTokens)
		out.OutputTokens = int64(usage.OutputTokens)
		out.TotalTokens = int64(usage.TotalTokens)
		out.ImageOutputTokens = int64(usage.OutputTokens)
		if usage.OutputTokensDetails != nil {
			out.ImageOutputTokens = int64(usage.OutputTokensDetails.ImageTokens)
		}
		if usage.InputTokensDetails != nil {
			out.ImageInputTokens = int64(usage.InputTokensDetails.ImageTokens)
		}
	}
	for _, image := range images {
		fact := canonical.ImageOutputFact{Count: 1, Width: int64(image.Width), Height: int64(image.Height), Quality: firstNonEmptyString(image.Quality, quality)}
		if fact.Width <= 0 || fact.Height <= 0 {
			fact.Width, fact.Height, _ = canonical.ParseImageSize(firstNonEmptyString(image.Size, size))
		}
		out.AddImageOutput(fact)
	}
	return out
}
