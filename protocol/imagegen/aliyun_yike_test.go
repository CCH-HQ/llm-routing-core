// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imagegen

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/protocol"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

func TestAliyunYikeAdapterReferenceURLGuards(t *testing.T) {
	t.Parallel()
	bound, err := protocol.BindEndpoint(NewFormatAdapter(FormatAliyunYike), "aliyun_yike.image.generate")
	require.NoError(t, err)

	for _, tc := range []struct {
		name string
		ref  canonical.MediaRef
	}{
		{name: "inline bytes rejected", ref: canonical.MediaRef{Kind: canonical.MediaKindImage, MIMEType: "image/png", Inline: []byte{0x89, 0x50, 0x4e, 0x47}}},
		{name: "data URI rejected", ref: canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: "data:image/png;base64,iVBORw0KGgo="}},
		{name: "ftp scheme rejected", ref: canonical.MediaRef{Kind: canonical.MediaKindImage, SourcePath: "ftp://example.com/ref.png"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := &canonical.Request{
				Model: "wan2.7-image",
				Image: &canonical.ImageRequest{
					Verb:         canonical.ImageVerbEdit,
					Prompt:       "restyle",
					SourceImages: []canonical.MediaRef{tc.ref},
				},
			}
			_, err := bound.EncodeRequest(req)
			require.Error(t, err)
			re, ok := routingerr.As(err)
			require.True(t, ok)
			require.Equal(t, routingerr.KindUnprocessable, re.Kind)
		})
	}

	qp, ok := bound.(protocol.OutboundQueryProvider)
	require.True(t, ok)
	for _, remoteURL := range []string{
		"https://cdn.example.com/ref.png",
		"oss://yike-bucket/inputs/ref.png",
	} {
		t.Run("accepts "+remoteURL, func(t *testing.T) {
			req := &canonical.Request{
				Model: "wan2.7-image",
				Image: &canonical.ImageRequest{
					Verb:         canonical.ImageVerbEdit,
					Prompt:       "restyle",
					SourceImages: []canonical.MediaRef{{Kind: canonical.MediaKindImage, SourcePath: remoteURL}},
				},
			}
			body, err := bound.EncodeRequest(req)
			require.NoError(t, err)
			require.Empty(t, body)
			q := qp.OutboundQuery(req)
			require.Equal(t, "image_to_image", q.Get("JobType"))
			require.Equal(t, remoteURL, gjson.Parse(q.Get("Input")).Get("Medias.0.URL").String())
		})
	}
}
