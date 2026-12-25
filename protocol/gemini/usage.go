package gemini

import (
	"encoding/json"
	"strings"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type geminiUsageMetadata struct {
	PromptTokenCount        int                        `json:"promptTokenCount"`
	CandidatesTokenCount    int                        `json:"candidatesTokenCount"`
	TotalTokenCount         int                        `json:"totalTokenCount"`
	CachedContentTokenCount int                        `json:"cachedContentTokenCount,omitempty"`
	ThoughtsTokenCount      int                        `json:"thoughtsTokenCount,omitempty"`
	ToolUsePromptTokenCount int                        `json:"toolUsePromptTokenCount,omitempty"`
	PromptTokensDetails     []geminiModalityTokenCount `json:"promptTokensDetails,omitempty"`
	CacheTokensDetails      []geminiModalityTokenCount `json:"cacheTokensDetails,omitempty"`
	CandidatesTokensDetails []geminiModalityTokenCount `json:"candidatesTokensDetails,omitempty"`
}

type geminiModalityTokenCount struct {
	Modality   string `json:"modality"`
	TokenCount int    `json:"tokenCount"`
}

type geminiGroundingMetadata struct {
	WebSearchQueries  []string                 `json:"webSearchQueries,omitempty"`
	SearchEntryPoint  json.RawMessage          `json:"searchEntryPoint,omitempty"`
	GroundingChunks   []geminiGroundingChunk   `json:"groundingChunks,omitempty"`
	GroundingSupports []geminiGroundingSupport `json:"groundingSupports,omitempty"`
}

type geminiGroundingChunk struct {
	Web  json.RawMessage `json:"web,omitempty"`
	Maps json.RawMessage `json:"maps,omitempty"`
}

func modalityTokens(details []geminiModalityTokenCount, modality string) int64 {
	var total int64
	for _, d := range details {
		if strings.EqualFold(d.Modality, modality) {
			total += int64(d.TokenCount)
		}
	}
	return total
}

func canonicalUsageFromGemini(meta *geminiUsageMetadata, candidates []geminiCandidate) canonical.Usage {
	var out canonical.Usage
	if meta != nil {
		out.InputTokens = int64(meta.PromptTokenCount) + int64(meta.ToolUsePromptTokenCount)
		out.OutputTokens = int64(meta.CandidatesTokenCount) + int64(meta.ThoughtsTokenCount)
		out.TotalTokens = int64(meta.TotalTokenCount)
		out.ReasoningTokens = int64(meta.ThoughtsTokenCount)
		out.CacheReadTokens = int64(meta.CachedContentTokenCount)
		out.ImageInputTokens = modalityTokens(meta.PromptTokensDetails, "IMAGE")
		out.InputAudioTokens = modalityTokens(meta.PromptTokensDetails, "AUDIO")
		out.VideoInputTokens = modalityTokens(meta.PromptTokensDetails, "VIDEO")
		out.DocumentInputTokens = modalityTokens(meta.PromptTokensDetails, "DOCUMENT")
		out.ImageCacheReadTokens = modalityTokens(meta.CacheTokensDetails, "IMAGE")
		out.AudioCacheReadTokens = modalityTokens(meta.CacheTokensDetails, "AUDIO")
		out.ImageOutputTokens = modalityTokens(meta.CandidatesTokensDetails, "IMAGE")
		out.OutputAudioTokens = modalityTokens(meta.CandidatesTokensDetails, "AUDIO")
	}
	for i := range candidates {
		candidate := &candidates[i]

		for _, part := range candidate.Content.Parts {
			if part.Thought || part.InlineData == nil {
				continue
			}
			baseMIME, _, _ := strings.Cut(part.InlineData.MimeType, ";")
			mime := strings.ToLower(strings.TrimSpace(baseMIME))
			if !strings.HasPrefix(mime, "image/") || mime == "image/svg+xml" {
				continue
			}
			w, h, _ := canonical.DecodeImageDimensions(part.InlineData.Data)
			out.AddImageOutput(canonical.ImageOutputFact{Count: 1, Width: w, Height: h})
		}
		grounding := candidate.GroundingMetadata
		if grounding == nil {
			continue
		}
		hasWeb := len(grounding.SearchEntryPoint) > 0
		hasMaps := false
		for _, chunk := range grounding.GroundingChunks {
			hasWeb = hasWeb || len(chunk.Web) > 0
			hasMaps = hasMaps || len(chunk.Maps) > 0
		}
		switch {
		case len(grounding.WebSearchQueries) > 0:
			out.GoogleSearchGroundingCalls += int64(len(grounding.WebSearchQueries))
		case hasWeb:
			out.GoogleSearchGroundingCalls++
		}
		if hasMaps {
			out.GoogleMapsGroundingCalls++
		}
	}
	return out
}

func geminiUsageMetadataFrom(usage canonical.Usage) *geminiUsageMetadata {
	return &geminiUsageMetadata{
		PromptTokenCount:        int(usage.InputTokens),
		CandidatesTokenCount:    int(max(usage.OutputTokens-usage.ReasoningTokens, 0)),
		TotalTokenCount:         totalGeminiTokens(usage),
		CachedContentTokenCount: int(usage.CacheReadTokens),
		ThoughtsTokenCount:      int(usage.ReasoningTokens),
	}
}
