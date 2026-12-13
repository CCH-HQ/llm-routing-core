// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlegeneratecontent

import (
	"slices"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type groundingSupport struct {
	start, end int
	text       string
	chunks     []int
}

type grounding struct {
	queries  []string
	chunks   []map[string]any
	supports []groundingSupport
}

func (g *grounding) addCall(call *ext.ServerToolCall) {
	if call.Kind != ext.ServerToolCallKindWebSearch {
		return
	}
	if q := structure.CallInput(call, "query"); q != "" && !slices.Contains(g.queries, q) {
		g.queries = append(g.queries, q)
	}
}

func (g *grounding) addResult(result *ext.ServerToolResult) {
	for _, r := range result.Results {
		g.chunkIndex(r.URL, structure.Deref(r.Title))
	}
	if doc := result.Document; doc != nil {
		g.chunkIndex(doc.URL, structure.Deref(doc.Title))
	}
}

func (g *grounding) chunkIndex(uri, title string) int {
	for i, c := range g.chunks {
		if c["uri"] == uri {
			return i
		}
	}
	chunk := map[string]any{"uri": uri}
	if title != "" {
		chunk["title"] = title
	}
	g.chunks = append(g.chunks, chunk)
	return len(g.chunks) - 1
}

func (g *grounding) addSource(uri, title string) {
	if uri == "" {
		return
	}
	g.chunkIndex(uri, title)
}

func (g *grounding) addSupport(c ext.Citation, text string, startByte, endByte int) {
	url := structure.Deref(c.URL)
	if url == "" {
		return
	}
	index := g.chunkIndex(url, structure.Deref(c.Title))
	startByte = structure.ClampByteOffset(text, startByte)
	endByte = max(structure.ClampByteOffset(text, endByte), startByte)
	if startByte >= endByte {
		return
	}
	if n := len(g.supports); n > 0 && g.supports[n-1].start == startByte && g.supports[n-1].end == endByte {
		if !slices.Contains(g.supports[n-1].chunks, index) {
			g.supports[n-1].chunks = append(g.supports[n-1].chunks, index)
		}
		return
	}
	g.supports = append(g.supports, groundingSupport{start: startByte, end: endByte, text: text[startByte:endByte], chunks: []int{index}})
}

func (g *grounding) metadata() map[string]any {
	if len(g.queries) == 0 && len(g.chunks) == 0 {
		return nil
	}
	chunks := make([]map[string]any, 0, len(g.chunks))
	for _, c := range g.chunks {
		chunks = append(chunks, map[string]any{"web": c})
	}
	supports := make([]map[string]any, 0, len(g.supports))
	for _, s := range g.supports {
		supports = append(supports, map[string]any{
			"segment":               map[string]any{"startIndex": s.start, "endIndex": s.end, "text": s.text},
			"groundingChunkIndices": s.chunks,
		})
	}
	out := map[string]any{"groundingChunks": chunks, "groundingSupports": supports}
	if len(g.queries) > 0 {
		out["webSearchQueries"] = g.queries
	}
	return out
}
