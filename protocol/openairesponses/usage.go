package openairesponses

import (
	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type responsesBillingItem struct {
	Type    string `json:"type"`
	Size    string `json:"size,omitempty"`
	Quality string `json:"quality,omitempty"`
	Result  string `json:"result,omitempty"`
}

type responsesBillingTool struct {
	Type    string `json:"type"`
	Size    string `json:"size,omitempty"`
	Quality string `json:"quality,omitempty"`
	Model   string `json:"model,omitempty"`
}

func imageGenerationCallFact(item responsesBillingItem, toolSize, toolQuality string) canonical.ImageOutputFact {
	fact := canonical.ImageOutputFact{Count: 1, Quality: item.Quality}
	if fact.Quality == "" {
		fact.Quality = toolQuality
	}
	if w, h, ok := canonical.DecodeImageDimensions(item.Result); ok {
		fact.Width, fact.Height = w, h
		return fact
	}
	size := item.Size
	if size == "" || size == "auto" {
		size = toolSize
	}
	fact.Width, fact.Height, _ = canonical.ParseImageSize(size)
	return fact
}

type responsesBillingView struct {
	Usage  responseUsage          `json:"usage"`
	Output []responsesBillingItem `json:"output"`
	Tools  []responsesBillingTool `json:"tools"`
}

func canonicalUsageFromResponseBody(raw []byte) (canonical.Usage, error) {
	var view responsesBillingView
	if err := sonic.Unmarshal(raw, &view); err != nil {
		return canonical.Usage{}, err
	}
	return canonicalUsageFromView(view), nil
}

func canonicalUsageFromView(view responsesBillingView) canonical.Usage {
	usage := view.Usage
	out := canonical.Usage{
		InputTokens:     int64(usage.InputTokens),
		OutputTokens:    int64(usage.OutputTokens),
		TotalTokens:     int64(usage.TotalTokens),
		CacheReadTokens: int64(responseCachedTokens(usage.InputTokensDetails)),
		ReasoningTokens: int64(responseReasoningTokens(usage.OutputTokensDetails)),
	}
	if usage.InputTokensDetails != nil {
		out.ImageInputTokens = int64(usage.InputTokensDetails.ImageTokens)
		out.InputAudioTokens = int64(usage.InputTokensDetails.AudioTokens)
	}
	if usage.OutputTokensDetails != nil {
		out.OutputAudioTokens = int64(usage.OutputTokensDetails.AudioTokens)
	}

	imageToolSize, imageToolQuality := "", ""
	for _, tool := range view.Tools {
		if tool.Type == "image_generation" {
			imageToolSize = tool.Size
			imageToolQuality = tool.Quality
		}
	}
	for _, item := range view.Output {
		switch item.Type {
		case "web_search_call":
			out.WebSearchCalls++
		case "file_search_call":
			out.FileSearchCalls++
		case "image_generation_call":
			out.AddImageOutput(imageGenerationCallFact(item, imageToolSize, imageToolQuality))
		}
	}
	return out
}
