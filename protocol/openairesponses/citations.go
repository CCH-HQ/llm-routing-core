package openairesponses

import (
	"encoding/json"
	"fmt"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type responsesAnnotationFields struct {
	Type       string `json:"type"`
	URL        string `json:"url"`
	Title      string `json:"title"`
	StartIndex *int   `json:"start_index"`
	EndIndex   *int   `json:"end_index"`
}

func canonicalCitationFromResponses(raw json.RawMessage) (canonical.Citation, error) {
	var fields responsesAnnotationFields
	if err := sonic.Unmarshal(raw, &fields); err != nil {
		return canonical.Citation{}, fmt.Errorf("decode responses annotation: %w", err)
	}
	citation := canonical.Citation{
		Type:           fields.Type,
		URL:            fields.URL,
		Title:          fields.Title,
		SourceProtocol: "openairesponses",
		Raw:            append(json.RawMessage(nil), raw...),
	}
	if fields.StartIndex != nil && fields.EndIndex != nil {
		citation.StartIndex = *fields.StartIndex
		citation.EndIndex = *fields.EndIndex
		citation.HasRange = true
	}
	return citation, nil
}

func canonicalCitationsFromResponses(annotations []json.RawMessage) ([]canonical.Citation, error) {
	if len(annotations) == 0 {
		return nil, nil
	}
	out := make([]canonical.Citation, 0, len(annotations))
	for _, annotation := range annotations {
		citation, err := canonicalCitationFromResponses(annotation)
		if err != nil {
			return nil, err
		}
		out = append(out, citation)
	}
	return out, nil
}

type responsesURLCitation struct {
	Type       string `json:"type"`
	URL        string `json:"url"`
	Title      string `json:"title"`
	StartIndex int    `json:"start_index"`
	EndIndex   int    `json:"end_index"`
}

func responsesAnnotationsForBlock(block canonical.ContentBlock) ([]json.RawMessage, error) {
	var out []json.RawMessage
	for _, citation := range block.Citations {
		if citation.SourceProtocol == "openairesponses" && len(citation.Raw) > 0 {
			out = append(out, citation.Raw)
			continue
		}
		if citation.URL == "" {
			continue
		}
		start, end := canonical.CitationSpan(citation, block.Text)
		encoded, err := sonic.Marshal(responsesURLCitation{
			Type:       "url_citation",
			URL:        citation.URL,
			Title:      citation.Title,
			StartIndex: start,
			EndIndex:   end,
		})
		if err != nil {
			return nil, fmt.Errorf("encode responses annotation: %w", err)
		}
		out = append(out, encoded)
	}
	return out, nil
}
