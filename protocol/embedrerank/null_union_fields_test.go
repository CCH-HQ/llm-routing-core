// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package embedrerank

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

// Mirrors convert/retrieval TestNullUnionFieldsAndNonNumericScoresInRetrievalDecoders: a null or
// wrongly typed union field is not that union member, on both decoders.
func TestNullUnionFieldsInEmbedRerankDecoders(t *testing.T) {
	item, err := rerankItem(gjson.Parse(`{"text": null, "image": "https://example.com/a.png"}`))
	require.NoError(t, err)
	require.Equal(t, []canonical.ContentBlock{imagePart("https://example.com/a.png")}, item.Parts)

	dsParts, err := dashScopeContentParts(gjson.Parse(`{"text": null, "image": "https://example.com/a.png", "video": null, "multi_images": [null, "https://example.com/b.png"]}`))
	require.NoError(t, err)
	require.Equal(t, []canonical.ContentBlock{imagePart("https://example.com/a.png"), imagePart("https://example.com/b.png")}, dsParts)

	jPart, err := jinaInputPart(gjson.Parse(`{"text": null, "image": "https://example.com/b.png"}`))
	require.NoError(t, err)
	require.Equal(t, imagePart("https://example.com/b.png"), jPart)

	gIn, err := geminiContentInput(gjson.Parse(`{"parts":[{"text":null,"inlineData":{"mimeType":"image/png","data":"aGVsbG8="}}]}`))
	require.NoError(t, err)
	require.Equal(t, []canonical.ContentBlock{geminiMediaPart("image/png", "aGVsbG8=", "")}, gIn.Parts)

	vIn, err := vertexMultimodalInput(gjson.Parse(`{"text":"sunset","image":null,"video":null}`))
	require.NoError(t, err)
	require.Equal(t, []canonical.ContentBlock{textPart("sunset")}, vIn.Parts)

	oIn, err := decodeOllamaEmbedItem(gjson.Parse(`{"text":"hello","video":null}`), 0)
	require.NoError(t, err)
	require.Equal(t, []canonical.ContentBlock{textPart("hello")}, oIn.Parts)
}

func TestGeminiPartWithoutKnownMemberNamesEveryAcceptedKind(t *testing.T) {
	for _, part := range []string{`{}`, `{"text":1}`, `{"text":null}`, `{"inlineData":"x"}`, `{"fileData":[]}`, `{"functionResponse":"x"}`} {
		_, err := geminiContentInput(gjson.Parse(`{"parts":[` + part + `]}`))
		require.EqualError(t, err, "content.parts[0] has no text, inlineData, fileData or functionResponse", part)
	}
}
