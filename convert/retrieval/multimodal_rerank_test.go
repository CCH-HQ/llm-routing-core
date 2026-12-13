// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package retrieval

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMultimodalRerankResponsePreservesImageAndVideoDocuments(t *testing.T) {
	// 1. Jina multimodal rerank response with image + text documents when return_documents=true.
	jinaWire := []byte(`{
		"model": "jina-reranker-m0",
		"results": [
			{"index": 1, "relevance_score": 0.92, "document": {"image": "https://example.com/cat.png"}},
			{"index": 0, "relevance_score": 0.45, "document": {"text": "a tabby cat"}}
		],
		"usage": {"total_tokens": 128}
	}`)
	resp, err := decodeJinaRerankResponse(jinaWire, true)
	require.NoError(t, err)
	resp.Rerank.ReturnDocuments = true
	resp.Usage.InputTokens = 128

	outJina, err := encodeJinaRerankResponse(resp)
	require.NoError(t, err)
	require.Equal(t, "https://example.com/cat.png", gjson.GetBytes(outJina, "results.0.document.image").String())
	require.False(t, gjson.GetBytes(outJina, "results.0.document.text").Exists())
	require.Equal(t, "a tabby cat", gjson.GetBytes(outJina, "results.1.document.text").String())

	// 2. DashScope qwen3-vl-rerank response with video + data-URI image documents when return_documents=true.
	dsWire := []byte(`{
		"request_id": "req-vl-1",
		"output": {
			"results": [
				{"index": 0, "relevance_score": 0.98, "document": {"video": "https://example.com/clip.mp4"}},
				{"index": 1, "relevance_score": 0.81, "document": {"image": "data:image/jpeg;base64,aGVsbG8="}}
			]
		},
		"usage": {"total_tokens": 256}
	}`)
	dsResp, err := decodeDashScopeRerankResponse(dsWire, true)
	require.NoError(t, err)
	dsResp.Rerank.ReturnDocuments = true
	dsResp.Usage.InputTokens = 256

	outDS, err := encodeDashScopeRerankResponse(dsResp)
	require.NoError(t, err)
	require.Equal(t, "https://example.com/clip.mp4", gjson.GetBytes(outDS, "output.results.0.document.video").String())
	require.False(t, gjson.GetBytes(outDS, "output.results.0.document.text").Exists())
	require.Equal(t, "data:image/jpeg;base64,aGVsbG8=", gjson.GetBytes(outDS, "output.results.1.document.image").String())
}

func TestNullUnionFieldsAndNonNumericScoresInRetrievalDecoders(t *testing.T) {
	// 1. rerankItem with null union sibling field {"text": null, "image": "https://example.com/a.png"}.
	item, err := rerankItem(gjson.Parse(`{"text": null, "image": "https://example.com/a.png"}`))
	require.NoError(t, err)
	require.Len(t, item.Parts, 1)
	require.Equal(t, PartImage, item.Parts[0].Type)
	require.Equal(t, "https://example.com/a.png", item.Parts[0].URL)

	// 2. dashScopeContentParts must not append spurious empty TextPart when text is null.
	dsParts, err := dashScopeContentParts(gjson.Parse(`{"text": null, "image": "https://example.com/a.png", "video": null}`))
	require.NoError(t, err)
	require.Equal(t, []Part{{Type: PartImage, URL: "https://example.com/a.png"}}, dsParts)

	// 3. jinaInputPart with null union sibling field {"text": null, "image": "https://example.com/b.png"}.
	jPart, err := jinaInputPart(gjson.Parse(`{"text": null, "image": "https://example.com/b.png"}`))
	require.NoError(t, err)
	require.Equal(t, Part{Type: PartImage, URL: "https://example.com/b.png"}, jPart)

	// 4. geminiContentInput with null text and valid inlineData.
	gIn, err := geminiContentInput(gjson.Parse(`{"parts":[{"text":null,"inlineData":{"mimeType":"image/png","data":"aGVsbG8="}}]}`))
	require.NoError(t, err)
	require.Equal(t, []Part{{Type: PartImage, Data: "aGVsbG8=", MediaType: "image/png"}}, gIn.Parts)

	// 5. vertexMultimodalInput with null image/video alongside text must count as 1 modality, not 3.
	vIn, err := vertexMultimodalInput(gjson.Parse(`{"text":"sunset","image":null,"video":null}`))
	require.NoError(t, err)
	require.Equal(t, []Part{TextPart("sunset")}, vIn.Parts)

	// 6. decodeOllamaItem ignores video: null.
	oIn, err := decodeOllamaItem(gjson.Parse(`{"text":"hello","video":null}`), 0)
	require.NoError(t, err)
	require.Equal(t, []Part{TextPart("hello")}, oIn.Parts)

	// 7. decodeRerankResults rejects missing/null/string relevance_score via finiteNumber.
	_, err = decodeRerankResults(gjson.Parse(`[{"index":0,"relevance_score":null}]`), "relevance_score")
	require.Error(t, err)
	_, err = decodeRerankResults(gjson.Parse(`[{"index":0,"relevance_score":"high"}]`), "relevance_score")
	require.Error(t, err)
}

func TestDecodeRerankResultsRejectsInvalidIndices(t *testing.T) {
	for _, badIndex := range []string{`-1`, `1.5`, `2147483648`, `1e309`} {
		_, err := decodeRerankResults(gjson.Parse(`[{"index":`+badIndex+`,"relevance_score":0.9}]`), "relevance_score")
		require.ErrorContains(t, err, "results[0].index ("+badIndex+") must be a non-negative integer", badIndex)
	}
	result, err := decodeRerankResults(gjson.Parse(`[{"index":2147483647,"relevance_score":0.9}]`), "relevance_score")
	require.NoError(t, err)
	require.Equal(t, 2147483647, result.Results[0].Index)
}
