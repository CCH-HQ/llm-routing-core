package gemini

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/protocol/jsonfacts"
)

var _ protocol.ResponseFactsReader = (*Adapter)(nil)

var (
	geminiResponseSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "candidates", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "promptFeedback", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "usageMetadata", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "modelVersion", Kind: jsonfacts.KindString},
	)
	geminiCandidateSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "content", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "finishReason", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "groundingMetadata", Kind: jsonfacts.KindObject},
		jsonfacts.F{Name: "citationMetadata", Kind: jsonfacts.KindObject},
	)

	geminiCitationMetadataSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "citations", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "citationSources", Kind: jsonfacts.KindArray},
	)
	geminiCitationSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "startIndex", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "endIndex", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "uri", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "title", Kind: jsonfacts.KindString},
	)
	geminiPromptFeedbackSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "blockReason", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "blockReasonMessage", Kind: jsonfacts.KindString},
	)
	geminiGroundingSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "webSearchQueries", Kind: jsonfacts.KindStringSlice},
		jsonfacts.F{Name: "searchEntryPoint", Kind: jsonfacts.KindAny},
		jsonfacts.F{Name: "groundingChunks", Kind: jsonfacts.KindArray},
	)
	geminiGroundingChunkSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "web", Kind: jsonfacts.KindAny},
		jsonfacts.F{Name: "maps", Kind: jsonfacts.KindAny},
	)
	geminiUsageMetadataSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "promptTokenCount", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "candidatesTokenCount", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "totalTokenCount", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "cachedContentTokenCount", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "thoughtsTokenCount", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "toolUsePromptTokenCount", Kind: jsonfacts.KindInt},
		jsonfacts.F{Name: "promptTokensDetails", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "cacheTokensDetails", Kind: jsonfacts.KindArray},
		jsonfacts.F{Name: "candidatesTokensDetails", Kind: jsonfacts.KindArray},
	)
	geminiModalityTokenSpec = jsonfacts.NewSpec(
		jsonfacts.F{Name: "modality", Kind: jsonfacts.KindString},
		jsonfacts.F{Name: "tokenCount", Kind: jsonfacts.KindInt},
	)

	geminiNonConversationProbe = jsonfacts.Names("predictions", "name")
)

// ReadResponseFacts handles read response facts.
func (a *Adapter) ReadResponseFacts(body []byte, _ http.Header) (*canonical.Response, bool, error) {
	resp, handled, err := readGeminiResponseFacts(body)
	return jsonfacts.DeclineDuplicates(resp, handled, err)
}

func readGeminiResponseFacts(body []byte) (*canonical.Response, bool, error) {
	if !jsonfacts.Readable(body) {
		return nil, false, nil
	}
	root := gjson.Parse(jsonfacts.BodyView(body))
	probe := jsonfacts.Collect(root, geminiNonConversationProbe)
	if probe.Get("predictions").Exists() || probe.Get("name").Exists() {
		if looksLikeGeminiImagePredictResponse(body) || looksLikeGeminiVeoResponse(body) {
			return nil, false, nil
		}
	}
	f, err := jsonfacts.Validate(root, geminiResponseSpec)
	if err != nil {
		return nil, true, fmt.Errorf("decode gemini response: %w", err)
	}
	if _, err := jsonfacts.Validate(f.Get("promptFeedback"), geminiPromptFeedbackSpec); err != nil {
		return nil, true, fmt.Errorf("decode gemini response: %w", err)
	}
	meta, err := readGeminiUsageMetadata(f.Get("usageMetadata"))
	if err != nil {
		return nil, true, fmt.Errorf("decode gemini response: %w", err)
	}
	var (
		candidates   []geminiCandidate
		finishReason string
		toolCalls    int
	)
	_, err = jsonfacts.EachElement(f.Get("candidates"), func(candidate gjson.Result) error {
		if err := jsonfacts.ObjectElement(candidate); err != nil {
			return err
		}
		first := len(candidates) == 0
		billing, facts, err := readGeminiCandidate(candidate)
		if err != nil {
			return err
		}
		if first {
			finishReason, toolCalls = facts.finishReason, facts.toolCalls

			if facts.hasText {
				if err := validateGeminiCitations(candidate); err != nil {
					return err
				}
			}
		}
		candidates = append(candidates, billing)
		return nil
	})
	if err != nil {
		return nil, true, fmt.Errorf("decode gemini response: %w", err)
	}
	if len(candidates) == 0 {

		return nil, false, nil
	}
	stop := decodeFinishReason(finishReason)

	if stop == canonical.StopReasonEnd && toolCalls > 0 {
		stop = canonical.StopReasonToolUse
	}
	return &canonical.Response{
		Shallow:    true,
		Facts:      canonical.ResponseFacts{ToolCallCount: toolCalls, ChoiceCount: 1},
		ID:         syntheticResponseID(body),
		Model:      strings.Clone(jsonfacts.String(f.Get("modelVersion"))),
		StopReason: stop,
		Usage:      canonicalUsageFromGemini(meta, candidates),
	}, true, nil
}

type geminiCandidateFacts struct {
	finishReason string

	toolCalls int

	hasText bool
}

func readGeminiCandidate(candidate gjson.Result) (geminiCandidate, geminiCandidateFacts, error) {
	var (
		out   geminiCandidate
		facts geminiCandidateFacts
	)
	cf, err := jsonfacts.Validate(candidate, geminiCandidateSpec)
	if err != nil {
		return out, facts, err
	}
	content, err := jsonfacts.Validate(cf.Get("content"), geminiContentSpec)
	if err != nil {
		return out, facts, err
	}
	if _, err := jsonfacts.Validate(cf.Get("citationMetadata"), geminiCitationMetadataSpec); err != nil {
		return out, facts, err
	}
	_, err = jsonfacts.EachElement(content.Get("parts"), func(part gjson.Result) error {
		partFacts, err := readGeminiResponsePart(part)
		if err != nil {
			return err
		}
		if partFacts.inline != nil {
			out.Content.Parts = append(out.Content.Parts, geminiPart{Thought: partFacts.thought, InlineData: partFacts.inline})
		}
		if partFacts.toolCall {
			facts.toolCalls++
		}
		if !partFacts.thought && partFacts.text {
			facts.hasText = true
		}
		return nil
	})
	if err != nil {
		return out, facts, err
	}
	facts.finishReason = jsonfacts.String(cf.Get("finishReason"))
	grounding := cf.Get("groundingMetadata")
	gf, err := jsonfacts.Validate(grounding, geminiGroundingSpec)
	if err != nil {
		return out, facts, err
	}
	if grounding.IsObject() {
		meta := &geminiGroundingMetadata{WebSearchQueries: jsonfacts.StringSlice(gf.Get("webSearchQueries"))}
		if entry := gf.Get("searchEntryPoint"); entry.Exists() {
			meta.SearchEntryPoint = json.RawMessage(entry.Raw)
		}
		_, err = jsonfacts.EachElement(gf.Get("groundingChunks"), func(chunk gjson.Result) error {
			if err := jsonfacts.ObjectElement(chunk); err != nil {
				return err
			}
			chf, err := jsonfacts.Validate(chunk, geminiGroundingChunkSpec)
			if err != nil {
				return err
			}
			var item geminiGroundingChunk
			if web := chf.Get("web"); web.Exists() {
				item.Web = json.RawMessage(web.Raw)
			}
			if maps := chf.Get("maps"); maps.Exists() {
				item.Maps = json.RawMessage(maps.Raw)
			}
			meta.GroundingChunks = append(meta.GroundingChunks, item)
			return nil
		})
		if err != nil {
			return out, facts, err
		}
		out.GroundingMetadata = meta
	}
	return out, facts, nil
}

func validateGeminiCitations(candidate gjson.Result) error {
	cf := jsonfacts.Collect(candidate, geminiCandidateSpec)
	metadata := jsonfacts.Collect(cf.Get("citationMetadata"), geminiCitationMetadataSpec)
	for _, field := range []string{"citations", "citationSources"} {
		if _, err := jsonfacts.EachElement(metadata.Get(field), func(citation gjson.Result) error {
			if err := jsonfacts.ObjectElement(citation); err != nil {
				return err
			}
			_, err := jsonfacts.Validate(citation, geminiCitationSpec)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

type geminiResponsePartFacts struct {
	thought  bool
	inline   *geminiBlob
	toolCall bool

	text         bool
	functionCall bool
}

func readGeminiResponsePart(part gjson.Result) (geminiResponsePartFacts, error) {
	var out geminiResponsePartFacts
	if err := jsonfacts.ObjectElement(part); err != nil {
		return out, err
	}
	pf, err := jsonfacts.Validate(part, geminiPartSpec)
	if err != nil {
		return out, err
	}
	for _, key := range []string{"inlineData", "inline_data"} {
		blob := pf.Get(key)
		bf, err := jsonfacts.Validate(blob, geminiBlobSpec)
		if err != nil {
			return out, err
		}
		if out.inline == nil && blob.IsObject() {
			out.inline = &geminiBlob{MimeType: strings.Clone(firstNonEmpty(jsonfacts.String(bf.Get("mimeType")), jsonfacts.String(bf.Get("mime_type"))))}
		}
	}
	fileData := false
	for _, key := range []string{"fileData", "file_data"} {
		if _, err := jsonfacts.Validate(pf.Get(key), geminiFileDataSpec); err != nil {
			return out, err
		}
		fileData = fileData || pf.Get(key).IsObject()
	}
	functionCall := false
	for _, key := range []string{"functionCall", "function_call"} {
		if _, err := jsonfacts.Validate(pf.Get(key), geminiFunctionCallSpec); err != nil {
			return out, err
		}
		functionCall = functionCall || pf.Get(key).IsObject()
	}
	for _, key := range []string{"functionResponse", "function_response"} {
		if _, err := jsonfacts.Validate(pf.Get(key), geminiFunctionRespSpec); err != nil {
			return out, err
		}
	}
	out.thought = jsonfacts.Bool(pf.Get("thought"))
	out.text = jsonfacts.String(pf.Get("text")) != ""
	out.functionCall = functionCall
	out.toolCall = !out.thought && !out.text && out.inline == nil && !fileData && functionCall
	return out, nil
}

func readGeminiUsageMetadata(v gjson.Result) (*geminiUsageMetadata, error) {
	uf, err := jsonfacts.Validate(v, geminiUsageMetadataSpec)
	if err != nil || !v.IsObject() {
		return nil, err
	}
	meta := &geminiUsageMetadata{
		PromptTokenCount:        jsonfacts.Int(uf.Get("promptTokenCount")),
		CandidatesTokenCount:    jsonfacts.Int(uf.Get("candidatesTokenCount")),
		TotalTokenCount:         jsonfacts.Int(uf.Get("totalTokenCount")),
		CachedContentTokenCount: jsonfacts.Int(uf.Get("cachedContentTokenCount")),
		ThoughtsTokenCount:      jsonfacts.Int(uf.Get("thoughtsTokenCount")),
		ToolUsePromptTokenCount: jsonfacts.Int(uf.Get("toolUsePromptTokenCount")),
	}
	details := []struct {
		key string
		dst *[]geminiModalityTokenCount
	}{
		{"promptTokensDetails", &meta.PromptTokensDetails},
		{"cacheTokensDetails", &meta.CacheTokensDetails},
		{"candidatesTokensDetails", &meta.CandidatesTokensDetails},
	}
	for _, detail := range details {
		_, err := jsonfacts.EachElement(uf.Get(detail.key), func(item gjson.Result) error {
			if err := jsonfacts.ObjectElement(item); err != nil {
				return err
			}
			mf, err := jsonfacts.Validate(item, geminiModalityTokenSpec)
			if err != nil {
				return err
			}
			*detail.dst = append(*detail.dst, geminiModalityTokenCount{
				Modality:   jsonfacts.String(mf.Get("modality")),
				TokenCount: jsonfacts.Int(mf.Get("tokenCount")),
			})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return meta, nil
}
