// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type noopAuditor struct{}

func (noopAuditor) AuditLossy(string, string)    {}
func (noopAuditor) AuditDropped(string, string)  {}
func (noopAuditor) AuditDegraded(string, string) {}

func TestAliyunYikeImageCodecReferenceURLGuards(t *testing.T) {
	t.Parallel()
	ep := &catgen.Endpoint{Key: "aliyun_yike.image.generate", Operation: "image.generate"}
	codec := aliyunYikeCodec{}

	for _, tc := range []struct {
		name   string
		source Ref
	}{
		{name: "inline bytes rejected", source: Ref{Data: []byte{0x89, 0x50, 0x4e, 0x47}, MIMEType: "image/png"}},
		{name: "data URI rejected", source: Ref{Source: "data:image/png;base64,iVBORw0KGgo="}},
		{name: "ftp scheme rejected", source: Ref{Source: "ftp://example.com/ref.png"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := &Request{
				Model: "wan2.7-image",
				Image: &Params{
					Prompt:  "restyle as ink wash",
					Sources: []Ref{tc.source},
				},
			}
			wire := &structure.Wire{Header: http.Header{}}
			err := codec.encodeRequest(ep, req, noopAuditor{}, wire)
			require.Error(t, err)
			var unproc *structure.UnprocessableError
			require.True(t, errors.As(err, &unproc))
		})
	}

	for _, remoteURL := range []string{
		"https://cdn.example.com/ref.png",
		"oss://yike-bucket/inputs/ref.png",
	} {
		t.Run("accepts "+remoteURL, func(t *testing.T) {
			req := &Request{
				Model: "wan2.7-image",
				Image: &Params{
					Prompt:  "restyle as ink wash",
					Sources: []Ref{{Source: remoteURL}},
				},
			}
			wire := &structure.Wire{Header: http.Header{}}
			require.NoError(t, codec.encodeRequest(ep, req, noopAuditor{}, wire))
			require.Empty(t, wire.Body)
			require.Equal(t, "image_to_image", wire.Query.Get("JobType"))
			in := gjson.Parse(wire.Query.Get("Input"))
			require.Equal(t, remoteURL, in.Get("Medias.0.URL").String())
		})
	}
}
