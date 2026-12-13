package canonical

type ResponseFacts struct {
	ToolCallCount int

	ChoiceCount int
}

// ToolCallCount handles tool call count.
func (r *Response) ToolCallCount() int {
	if r == nil {
		return 0
	}
	if r.Shallow {
		return r.Facts.ToolCallCount
	}
	n := 0
	for _, choice := range r.Choices {
		for _, block := range choice.Message.Content {
			if block.Type == ContentTypeToolCall {
				n++
			}
		}
	}
	return n
}

// ChoiceCount handles choice count.
func (r *Response) ChoiceCount() int {
	if r == nil {
		return 0
	}
	if r.Shallow {
		return r.Facts.ChoiceCount
	}
	return len(r.Choices)
}
