package canonical

type RerankRequest struct {
	Query RerankItem

	Documents []RerankItem

	TopN *int

	ReturnDocuments bool

	MaxTokensPerDoc *int

	Instruction string

	Truncate *bool

	RecordIDs []string

	Extras Extras
}

type RerankItem struct {
	Parts []ContentBlock
}

// Text handles text.
func (it RerankItem) Text() string {
	text := ""
	for _, part := range it.Parts {
		if part.Type != ContentTypeText {
			continue
		}
		if text != "" {
			text += "\n"
		}
		text += part.Text
	}
	return text
}

func (it RerankItem) TextOnly() bool {
	for _, part := range it.Parts {
		if part.Type != ContentTypeText {
			return false
		}
	}
	return true
}

// TextRerankItem handles text rerank item.
func TextRerankItem(text string) RerankItem {
	return RerankItem{Parts: []ContentBlock{{Type: ContentTypeText, Text: text}}}
}

// DocumentTexts handles document texts.
func (r *RerankRequest) DocumentTexts() []string {
	if r == nil {
		return nil
	}
	out := make([]string, len(r.Documents))
	for i, doc := range r.Documents {
		out[i] = doc.Text()
	}
	return out
}

type RerankResult struct {
	Results         []RerankHit
	ReturnDocuments bool

	RecordIDs []string

	ID string
}

type RerankHit struct {
	Index    int
	ID       string
	Score    float64
	Document *RerankItem

	RelevantSpans []RerankSpan
}

type RerankSpan struct {
	Start int
	End   int
	Score float64
}
