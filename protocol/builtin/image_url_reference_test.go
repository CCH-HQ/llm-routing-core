// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package builtin

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func editTargets() []string {
	out := []string{"openai.image.edit"}
	for _, c := range ImageConversions() {
		if c.InboundCatalogEndpointID == "openai.image.edit" {
			out = append(out, c.OutboundCatalogEndpointID)
		}
	}
	return out
}

func TestImageURLReferenceFollowsTheEncoders(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		endpoint     string
		source, mask bool
	}{
		{"openai.image.edit", true, true},
		{"azure.image.edit", false, false},
		{"azure.image.edit~dated", false, false},
		{"deepinfra.image.edit", false, false},
		{"xai.image.generate", false, false},
		{"xai.image.edit", true, true},
		{"ark.image.generate", true, true},
		{"fal.image.generate", true, true},
		{"stability.image.edit", false, false},
		{"google.image.generate~vertex", false, false},
		{"aliyun_yike.image.generate", true, false},
	} {
		require.Equal(t, tc.source, ImageURLReferenceCarried(tc.endpoint, true, false), "%s: remote reference image", tc.endpoint)
		require.Equal(t, tc.mask, ImageURLReferenceCarried(tc.endpoint, false, true), "%s: remote mask", tc.endpoint)
		require.True(t, ImageURLReferenceCarried(tc.endpoint, false, false), "%s: no remote reference", tc.endpoint)
	}

	require.True(t, ImageURLReferenceServedBy("stability.image.edit", "stability.image.edit", true, true))
	require.True(t, ImageURLReferenceServedBy("openai.image.edit", "openai.image.edit", true, true))
	require.False(t, ImageURLReferenceServedBy("openai.image.edit", "azure.image.edit", true, false))
	require.False(t, ImageURLReferenceServedBy("openai.image.edit", "azure.image.edit~dated", true, false))
	require.False(t, ImageURLReferenceServedBy("openai.image.edit", "deepinfra.image.edit", true, false))
	require.False(t, ImageURLReferenceServedBy("openai.image.edit", "stability.image.edit", true, false))
	require.True(t, ImageURLReferenceServedBy("openai.image.edit", "ark.image.generate", true, false))
	require.True(t, ImageURLReferenceServedBy("openai.image.edit", "openai.conversation.chat_completions.create", true, true))
	require.False(t, ImageURLReferenceServedBy("openai.image.edit", "no.such.endpoint", true, false))
}

func TestImageURLProbeIsAcceptedByEveryEditTarget(t *testing.T) {
	t.Parallel()
	inline := canonical.MediaRef{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: imageURLProbePNG, SizeBytes: int64(len(imageURLProbePNG))}
	remote := canonical.MediaRef{Kind: canonical.MediaKindImage, MIMEType: "image/png", SourcePath: imageURLProbe}
	for _, key := range editTargets() {
		ep, ok := catalog.EndpointByID(key)
		require.True(t, ok, key)
		_, err := encodeImageProbe(ep.Key, []canonical.MediaRef{inline}, nil)
		if ep.RequestBodyKind == catgen.EndpointRequestBodyKindNone {
			require.Error(t, err, "%s: bodyless query-string endpoint must reject inline bytes", key)
		} else {
			require.NoError(t, err, "%s: an edit with an inline reference image must encode", key)
		}

		body, err := encodeImageProbe(ep.Key, []canonical.MediaRef{remote}, nil)
		carried := err == nil && string(body) != "" && ImageURLReferenceCarried(key, true, false)
		if carried {
			require.Contains(t, string(body), imageURLProbe, "%s: reported as carrying the URL", key)
		} else {
			require.False(t, ImageURLReferenceCarried(key, true, false), key)
		}
	}
}
