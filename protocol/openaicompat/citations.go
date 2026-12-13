package openaicompat

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type oaiAnnotation struct {
	Type        string          `json:"type"`
	URLCitation *oaiURLCitation `json:"url_citation,omitempty"`
	raw         json.RawMessage
}

type oaiURLCitation struct {
	URL        string `json:"url"`
	Title      string `json:"title,omitempty"`
	StartIndex int    `json:"start_index"`
	EndIndex   int    `json:"end_index"`
}

type oaiAnnotationFields struct {
	Type        string          `json:"type"`
	URLCitation *oaiURLCitation `json:"url_citation,omitempty"`
}

// UnmarshalJSON handles unmarshal JSON.
func (a *oaiAnnotation) UnmarshalJSON(data []byte) error {
	var fields oaiAnnotationFields
	if err := sonic.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("openai decode annotation: %w", err)
	}
	a.Type = fields.Type
	a.URLCitation = fields.URLCitation
	a.raw = append(json.RawMessage(nil), data...)
	return nil
}

// MarshalJSON handles marshal JSON.
func (a oaiAnnotation) MarshalJSON() ([]byte, error) {
	if len(a.raw) > 0 {
		return a.raw, nil
	}
	return sonic.Marshal(oaiAnnotationFields{Type: a.Type, URLCitation: a.URLCitation})
}

func canonicalCitationsFromOAI(annotations []oaiAnnotation) []canonical.Citation {
	if len(annotations) == 0 {
		return nil
	}
	out := make([]canonical.Citation, 0, len(annotations))
	for _, annotation := range annotations {
		citation := canonical.Citation{
			Type:           annotation.Type,
			SourceProtocol: "openaicompat",
			Raw:            annotation.raw,
		}
		if annotation.URLCitation != nil {
			citation.URL = annotation.URLCitation.URL
			citation.Title = annotation.URLCitation.Title
			citation.StartIndex = annotation.URLCitation.StartIndex
			citation.EndIndex = annotation.URLCitation.EndIndex
			citation.HasRange = true
		}
		out = append(out, citation)
	}
	return out
}

func oaiAnnotationsForBlock(block canonical.ContentBlock, offset int) []oaiAnnotation {
	var out []oaiAnnotation
	for _, citation := range block.Citations {
		if citation.SourceProtocol == "openaicompat" && len(citation.Raw) > 0 {
			out = append(out, oaiAnnotation{Type: citation.Type, raw: citation.Raw})
			continue
		}
		if citation.URL == "" {
			continue
		}
		start, end := canonical.CitationSpan(citation, block.Text)
		out = append(out, oaiAnnotation{
			Type: "url_citation",
			URLCitation: &oaiURLCitation{
				URL:        citation.URL,
				Title:      citation.Title,
				StartIndex: offset + start,
				EndIndex:   offset + end,
			},
		})
	}
	return out
}

func runeLen(text string) int {
	return utf8.RuneCountInString(text)
}
