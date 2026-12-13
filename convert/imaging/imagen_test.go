// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
)

func TestImagenResponseGCSURIMustBeCloudStorage(t *testing.T) {
	t.Parallel()
	ep := &catgen.Endpoint{Key: "google.image.generate~vertex", Operation: "image.generate"}
	codec := imagenCodec{}

	for _, body := range []string{
		`{"predictions":[{"gcsUri":"0"}]}`,
		`{"predictions":[{"gcsUri":"https://cdn.example.test/a.png"}]}`,
		`{"predictions":[{"bytesBase64Encoded":"aGk=","mimeType":"image/png"},{"gcsUri":"https://cdn.example.test/a.png"}]}`,
	} {
		_, err := codec.decodeResponse(ep, []byte(body), nil)
		require.ErrorContains(t, err, "is not a gs:// URI", body)
	}

	_, err := codec.decodeResponse(ep, []byte(`{"predictions":[{"raiFilteredReason":"blocked","gcsUri":" "}]}`), nil)
	require.ErrorContains(t, err, "blocked all predictions")

	resp, err := codec.decodeResponse(ep, []byte(`{"predictions":[{"gcsUri":" gs://b/o.png ","mimeType":"image/png"}]}`), nil)
	require.NoError(t, err)
	wire, _, err := codec.encodeResponse(ep, resp)
	require.NoError(t, err)
	require.Equal(t, "gs://b/o.png", gjson.GetBytes(wire, "predictions.0.gcsUri").String())
}
