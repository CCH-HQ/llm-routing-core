package canonical

import (
	"encoding/json"
	"unicode/utf8"
)

const CitationSourceGateway = "gateway"

type Citation struct {
	Type string

	URL string

	Title string

	CitedText string

	StartIndex int
	EndIndex   int
	HasRange   bool

	SourceProtocol string

	Raw json.RawMessage
}

// CitationSpan handles citation span.
func CitationSpan(citation Citation, blockText string) (int, int) {
	length := utf8.RuneCountInString(blockText)
	if !citation.HasRange {
		return 0, length
	}
	start, end := citation.StartIndex, citation.EndIndex
	if start < 0 {
		start = 0
	}
	if end > length {
		end = length
	}
	if start > end {
		start = end
	}
	return start, end
}
