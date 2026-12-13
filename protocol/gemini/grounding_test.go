package gemini

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func gatewaySearchBlocks() []canonical.ContentBlock {
	return []canonical.ContentBlock{
		{Type: canonical.ContentTypeServerToolCall, ServerToolCall: &canonical.ServerToolCall{ID: "srvtoolu_a", Kind: canonical.ServerToolWebSearch, Input: json.RawMessage(`{"query":"go"}`), ExecutedBy: canonical.ServerToolExecutedByGateway}},
		{Type: canonical.ContentTypeServerToolResult, ServerToolResult: &canonical.ServerToolResult{CallID: "srvtoolu_a", Kind: canonical.ServerToolWebSearch, Results: []canonical.WebResult{{URL: "https://go.dev", Title: "Go"}}, ExecutedBy: canonical.ServerToolExecutedByGateway}},
	}
}

func TestEncodeResponseGatewayGrounding(t *testing.T) {
	content := append(gatewaySearchBlocks(), canonical.ContentBlock{Type: canonical.ContentTypeText, Text: "Go 很快. ok", Citations: []canonical.Citation{
		{URL: "https://go.dev", Title: "Go", SourceProtocol: canonical.CitationSourceGateway, StartIndex: 0, EndIndex: 5, HasRange: true},
	}})
	body, err := NewAdapter().EncodeResponse(&canonical.Response{Choices: []canonical.Choice{{Message: canonical.Message{Role: canonical.RoleAssistant, Content: content}}}})
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Candidates []struct {
			GroundingMetadata *struct {
				WebSearchQueries  []string          `json:"webSearchQueries"`
				GroundingChunks   []json.RawMessage `json:"groundingChunks"`
				GroundingSupports []struct {
					Segment struct {
						StartIndex int    `json:"startIndex"`
						EndIndex   int    `json:"endIndex"`
						Text       string `json:"text"`
					} `json:"segment"`
					GroundingChunkIndices []int `json:"groundingChunkIndices"`
				} `json:"groundingSupports"`
			} `json:"groundingMetadata"`
			CitationMetadata json.RawMessage `json:"citationMetadata"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatal(err)
	}
	grounding := decoded.Candidates[0].GroundingMetadata
	if grounding == nil || len(grounding.WebSearchQueries) != 1 || grounding.WebSearchQueries[0] != "go" || len(grounding.GroundingChunks) != 1 {
		t.Fatalf("grounding = %s", body)
	}
	support := grounding.GroundingSupports[0]

	if support.Segment.Text != "Go 很快" || support.Segment.EndIndex != 9 || support.GroundingChunkIndices[0] != 0 {
		t.Fatalf("support = %+v", support)
	}
	if len(decoded.Candidates[0].CitationMetadata) != 0 {
		t.Fatalf("gateway citations must not be written to citationMetadata: %s", body)
	}
}

func TestStreamGatewayGrounding(t *testing.T) {
	enc := NewAdapter().NewStreamEncoder()
	blocks := gatewaySearchBlocks()
	events := []*canonical.StreamEvent{
		{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, SubEvents: []canonical.StreamSubEvent{{Type: canonical.SubEventServerToolCompleted}}, ContentDelta: blocks},
		{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, Delta: &canonical.StreamDelta{Text: "Go is fast"}},
		{Type: canonical.StreamEventDelta, SourceProtocol: canonical.StreamSourceGateway, Citations: []canonical.Citation{{URL: "https://go.dev", SourceProtocol: canonical.CitationSourceGateway, StartIndex: 0, EndIndex: 10, HasRange: true}}},
		{Type: canonical.StreamEventDone, SourceProtocol: canonical.StreamSourceGateway, Usage: &canonical.Usage{InputTokens: 2, OutputTokens: 3}},
	}
	var frames []string
	for _, evt := range events {
		prepared, err := enc.PrepareStreamEvents(evt)
		if err != nil {
			t.Fatal(err)
		}
		for _, encoded := range prepared.Events() {
			frames = append(frames, string(encoded.Data))
		}
		prepared.Commit()
	}
	if len(frames) != 2 || !strings.Contains(frames[0], `"text":"Go is fast"`) {
		t.Fatalf("frames = %v", frames)
	}
	if !strings.Contains(frames[1], `"groundingMetadata"`) || !strings.Contains(frames[1], `"text":"Go is fast"`) || !strings.Contains(frames[1], `"webSearchQueries":["go"]`) {
		t.Fatalf("terminal frame = %s", frames[1])
	}
}
