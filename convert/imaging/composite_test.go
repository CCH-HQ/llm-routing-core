// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	v4 "github.com/CCH-HQ/llm-routing-core/canonical/gen/v4"
)

func TestRequestFromCompositeReadsLenientInlineImages(t *testing.T) {
	t.Parallel()
	pngHeader := []byte("\x89PNG\r\n\x1a\n")
	dataURL := "data:image/png;base64,iVBORw0KGgo"
	req := &composite.Request{Kind: composite.KindImage, Image: &composite.ImageRequest{ImageModelCallOptions: v4.ImageModelCallOptions{
		Prompt: strPtr("a cat"),
		Files: []v4.ImageModelFile{
			{Type: v4.ImageModelFileTypeFile, Data: "iVBORw0KGgo", MediaType: strPtr("image/png")},
			{Type: v4.ImageModelFileTypeFile, Data: "iVBO Rw0K\nGgo=", MediaType: strPtr("image/png")},
			{Type: v4.ImageModelFileTypeURL, URL: &dataURL},
		},
	}}}
	got, err := RequestFromComposite(req, "", ClientOpenAI, false)
	require.NoError(t, err)
	require.Len(t, got.Image.Sources, 3)
	for i, ref := range got.Image.Sources {
		require.Equal(t, pngHeader, ref.Data, "file %d", i)
		require.Equal(t, "image/png", ref.MIMEType, "file %d", i)
	}
}
