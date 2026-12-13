package gemini

import (
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/bytedance/sonic"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
)

type geminiGroundingSupport struct {
	Segment               geminiGroundingSegment `json:"segment"`
	GroundingChunkIndices []int                  `json:"groundingChunkIndices"`
}

type geminiGroundingSegment struct {
	StartIndex int    `json:"startIndex"`
	EndIndex   int    `json:"endIndex"`
	Text       string `json:"text"`
}

type geminiGroundingWeb struct {
	URI   string `json:"uri"`
	Title string `json:"title,omitempty"`
}

type groundingBuilder struct {
	queries  []string
	sources  []geminiGroundingWeb
	supports []geminiGroundingSupport
}

func (g *groundingBuilder) addServerTool(block canonical.ContentBlock) {
	if call := block.ServerToolCall; call != nil && call.ExecutedBy == canonical.ServerToolExecutedByGateway && call.Kind == canonical.ServerToolWebSearch {
		var input struct {
			Query string `json:"query"`
		}
		if len(call.Input) > 0 && sonic.Unmarshal(call.Input, &input) == nil && input.Query != "" && !slices.Contains(g.queries, input.Query) {
			g.queries = append(slices.Clone(g.queries), input.Query)
		}
	}
	if result := block.ServerToolResult; result != nil && result.ExecutedBy == canonical.ServerToolExecutedByGateway {
		for _, item := range result.Results {
			g.sourceIndex(item.URL, item.Title)
		}
		if doc := result.Document; doc != nil {
			g.sourceIndex(doc.URL, doc.Title)
		}
	}
}

func (g *groundingBuilder) sourceIndex(uri, title string) int {
	for i, source := range g.sources {
		if source.URI == uri {
			return i
		}
	}
	g.sources = append(slices.Clone(g.sources), geminiGroundingWeb{URI: uri, Title: title})
	return len(g.sources) - 1
}

func (g *groundingBuilder) addSupport(citation canonical.Citation, text string, startByte, endByte int) {
	if citation.URL == "" || startByte >= endByte {
		return
	}
	index := g.sourceIndex(citation.URL, citation.Title)
	segment := geminiGroundingSegment{StartIndex: startByte, EndIndex: endByte, Text: text[startByte:endByte]}
	supports := append([]geminiGroundingSupport(nil), g.supports...)
	if n := len(supports); n > 0 && supports[n-1].Segment == segment {
		supports[n-1].GroundingChunkIndices = append(append([]int(nil), supports[n-1].GroundingChunkIndices...), index)
	} else {
		supports = append(supports, geminiGroundingSupport{Segment: segment, GroundingChunkIndices: []int{index}})
	}
	g.supports = supports
}

func (g *groundingBuilder) metadata() (*geminiGroundingMetadata, error) {
	if len(g.queries) == 0 && len(g.sources) == 0 {
		return nil, nil
	}
	out := &geminiGroundingMetadata{WebSearchQueries: g.queries, GroundingSupports: g.supports}
	for _, source := range g.sources {
		web, err := sonic.Marshal(source)
		if err != nil {
			return nil, fmt.Errorf("gemini encode grounding chunk: %w", err)
		}
		out.GroundingChunks = append(out.GroundingChunks, geminiGroundingChunk{Web: json.RawMessage(web)})
	}
	return out, nil
}

func encodeGatewayGrounding(blocks []canonical.ContentBlock) (*geminiGroundingMetadata, error) {
	var g groundingBuilder
	var text []byte
	for _, block := range blocks {
		switch block.Type {
		case canonical.ContentTypeServerToolCall, canonical.ContentTypeServerToolResult:
			g.addServerTool(block)
		case canonical.ContentTypeText:
			offset := len(text)
			text = append(text, block.Text...)
			for _, citation := range block.Citations {
				if citation.SourceProtocol != canonical.CitationSourceGateway {
					continue
				}
				start, end := canonical.CitationSpan(citation, block.Text)
				g.addSupport(citation, string(text), offset+byteOffset(block.Text, start), offset+byteOffset(block.Text, end))
			}
		}
	}
	return g.metadata()
}

func trailingBytes(text string, runes int) int {
	n := 0
	for i := len(text); i > 0 && runes > 0; runes-- {
		_, size := utf8.DecodeLastRuneInString(text[:i])
		i -= size
		n += size
	}
	return n
}

func (e *geminiStreamEncoder) observeGrounding(evt *canonical.StreamEvent) bool {
	if evt.Delta != nil && evt.Delta.Text != "" {
		e.text += evt.Delta.Text
	}
	handled := false
	for _, block := range evt.ContentDelta {
		if block.Type == canonical.ContentTypeServerToolCall || block.Type == canonical.ContentTypeServerToolResult {
			e.grounding.addServerTool(block)
			handled = true
		}
	}
	for _, citation := range evt.Citations {
		if citation.SourceProtocol != canonical.CitationSourceGateway {
			continue
		}
		handled = true
		end := len(e.text)
		start := end
		if citation.HasRange {
			start = end - trailingBytes(e.text, citation.EndIndex-citation.StartIndex)
		}
		e.grounding.addSupport(citation, e.text, start, end)
	}
	hasContent := (evt.Delta != nil && (evt.Delta.Text != "" || evt.Delta.ToolCall != nil || evt.Delta.StopReason != "")) ||
		len(evt.ReasoningDelta) > 0 || len(evt.ToolCallDelta) > 0 || evt.Type == canonical.StreamEventDone || evt.Usage != nil
	return handled && !hasContent
}

func (e *geminiStreamEncoder) withGrounding(events []protocol.EncodedStreamEvent) ([]protocol.EncodedStreamEvent, error) {
	metadata, err := e.grounding.metadata()
	if err != nil || metadata == nil {
		return events, err
	}
	out := make([]protocol.EncodedStreamEvent, len(events))
	copy(out, events)
	for i := len(out) - 1; i >= 0; i-- {

		var chunk geminiResponse
		if err := sonic.Unmarshal(out[i].Data, &chunk); err != nil {
			return nil, fmt.Errorf("gemini stream grounding: decode encoded frame: %w", err)
		}
		if len(chunk.Candidates) == 0 {
			continue
		}
		chunk.Candidates[0].GroundingMetadata = metadata
		data, err := sonic.Marshal(chunk)
		if err != nil {
			return nil, err
		}
		out[i] = protocol.EncodedStreamEvent{EventName: out[i].EventName, Data: data}
		return out, nil
	}
	return out, nil
}
