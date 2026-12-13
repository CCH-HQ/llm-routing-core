package gemini

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

type geminiCitationMetadata struct {
	Citations       []json.RawMessage `json:"citations,omitempty"`
	CitationSources []json.RawMessage `json:"citationSources,omitempty"`
}

func (m *geminiCitationMetadata) items() []json.RawMessage {
	if m == nil {
		return nil
	}
	if len(m.Citations) > 0 {
		return m.Citations
	}
	return m.CitationSources
}

type geminiCitationFields struct {
	StartIndex *int   `json:"startIndex"`
	EndIndex   *int   `json:"endIndex"`
	URI        string `json:"uri"`
	Title      string `json:"title"`
}

type geminiEncodedCitation struct {
	StartIndex int    `json:"startIndex"`
	EndIndex   int    `json:"endIndex"`
	URI        string `json:"uri,omitempty"`
	Title      string `json:"title,omitempty"`
}

func decodeGeminiCitation(raw json.RawMessage) (geminiCitationFields, canonical.Citation, error) {
	var fields geminiCitationFields
	if err := sonic.Unmarshal(raw, &fields); err != nil {
		return geminiCitationFields{}, canonical.Citation{}, fmt.Errorf("decode gemini citation: %w", err)
	}
	return fields, canonical.Citation{
		Type:           "citation",
		URL:            fields.URI,
		Title:          fields.Title,
		SourceProtocol: "gemini",
		Raw:            append(json.RawMessage(nil), raw...),
	}, nil
}

func streamCitationsFromGemini(metadata *geminiCitationMetadata) ([]canonical.Citation, error) {
	items := metadata.items()
	if len(items) == 0 {
		return nil, nil
	}
	out := make([]canonical.Citation, 0, len(items))
	for _, raw := range items {
		_, citation, err := decodeGeminiCitation(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, citation)
	}
	return out, nil
}

func attachGeminiCitations(msg *canonical.Message, metadata *geminiCitationMetadata) error {
	items := metadata.items()
	if len(items) == 0 {
		return nil
	}
	type textSpan struct {
		index      int
		byteOffset int
	}
	var spans []textSpan
	offset := 0
	for i, block := range msg.Content {
		if block.Type != canonical.ContentTypeText {
			continue
		}
		spans = append(spans, textSpan{index: i, byteOffset: offset})
		offset += len(block.Text)
	}
	if len(spans) == 0 {
		return nil
	}
	for _, raw := range items {
		fields, citation, err := decodeGeminiCitation(raw)
		if err != nil {
			return err
		}
		start, end := 0, offset
		if fields.StartIndex != nil {
			start = *fields.StartIndex
		}
		if fields.EndIndex != nil {
			end = *fields.EndIndex
		}
		target := spans[0]
		for _, span := range spans {
			if span.byteOffset <= start {
				target = span
			}
		}
		block := &msg.Content[target.index]
		citation.StartIndex = runeOffset(block.Text, start-target.byteOffset)
		citation.EndIndex = runeOffset(block.Text, end-target.byteOffset)
		citation.HasRange = true
		block.Citations = append(block.Citations, citation)
	}
	return nil
}

func runeOffset(text string, byteIndex int) int {
	if byteIndex <= 0 {
		return 0
	}
	if byteIndex >= len(text) {
		return utf8.RuneCountInString(text)
	}
	return utf8.RuneCountInString(text[:byteIndex])
}

func byteOffset(text string, runeIndex int) int {
	if runeIndex <= 0 {
		return 0
	}
	count := 0
	for i := range text {
		if count == runeIndex {
			return i
		}
		count++
	}
	return len(text)
}

func encodeGeminiCitations(blocks []canonical.ContentBlock) (*geminiCitationMetadata, error) {
	var citations []json.RawMessage
	offset := 0
	for _, block := range blocks {
		if block.Type != canonical.ContentTypeText {
			continue
		}
		for _, citation := range block.Citations {
			if citation.SourceProtocol == "gemini" && len(citation.Raw) > 0 {
				citations = append(citations, citation.Raw)
				continue
			}

			if citation.URL == "" || citation.SourceProtocol == canonical.CitationSourceGateway {
				continue
			}
			start, end := canonical.CitationSpan(citation, block.Text)
			encoded, err := sonic.Marshal(geminiEncodedCitation{
				StartIndex: offset + byteOffset(block.Text, start),
				EndIndex:   offset + byteOffset(block.Text, end),
				URI:        citation.URL,
				Title:      citation.Title,
			})
			if err != nil {
				return nil, fmt.Errorf("encode gemini citation: %w", err)
			}
			citations = append(citations, encoded)
		}
		offset += len(block.Text)
	}
	if len(citations) == 0 {
		return nil, nil
	}
	return &geminiCitationMetadata{Citations: citations}, nil
}
