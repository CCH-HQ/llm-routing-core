// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package vendorformat

import (
	"bytes"
	"encoding/base64"
	"mime/multipart"
	"net/textproto"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/routingerr"
)

var (
	pngBytes  = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	jpegBytes = []byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00")
)

type multipartPart struct {
	name, contentType string
	data              []byte
}

func systemOneMultipart(t *testing.T, request string, parts ...multipartPart) (string, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", `form-data; name="request"`)
	header.Set("Content-Type", "application/json")
	part, err := w.CreatePart(header)
	require.NoError(t, err)
	_, err = part.Write([]byte(request))
	require.NoError(t, err)
	for _, p := range parts {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", `form-data; name="`+p.name+`"; filename="`+p.name+`"`)
		if p.contentType != "" {
			header.Set("Content-Type", p.contentType)
		}
		part, err := w.CreatePart(header)
		require.NoError(t, err)
		_, err = part.Write(p.data)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return w.FormDataContentType(), buf.Bytes()
}

func TestNormalizeSystemOneMultipart(t *testing.T) {
	contentType, body := systemOneMultipart(t, `{"model":"jev-preview","state":{"door":"a3f1-door","badge":"77b0-badge"},
		"questions":{"person":{"type":"noul","instructions":"Is there a person in door?"}},
		"assets":{"a3f1-door":{"type":"image","part":"asset-0"},"77b0-badge":{"type":"image","part":"asset-1"},
			"c9-inline":{"type":"image","format":"png","data_base64":"iVBORw0KGgo="}}}`,
		multipartPart{name: "asset-0", contentType: "image/jpeg", data: jpegBytes},
		multipartPart{name: "asset-1", data: pngBytes})
	normalized, err := NormalizeSystemOneMultipart(contentType, body)
	require.NoError(t, err)
	assert.JSONEq(t, `{"model":"jev-preview","state":{"door":"a3f1-door","badge":"77b0-badge"},
		"questions":{"person":{"type":"noul","instructions":"Is there a person in door?"}},
		"assets":{
			"a3f1-door":{"type":"image","format":"jpg","data_base64":"`+base64.StdEncoding.EncodeToString(jpegBytes)+`"},
			"77b0-badge":{"type":"image","format":"png","data_base64":"`+base64.StdEncoding.EncodeToString(pngBytes)+`"},
			"c9-inline":{"type":"image","format":"png","data_base64":"iVBORw0KGgo="}}}`, string(normalized))

	req, _, err := DecodeEvaluationRequest(canonical.EvaluationFormatSystemOne, normalized)
	require.NoError(t, err)
	assert.Len(t, req.State, 4)
	assert.Equal(t, "true", SystemOneHeaders(req).Get(HeaderTypeSafeImages))
}

func TestNormalizeSystemOneMultipartRejectsInvalidBodies(t *testing.T) {
	request := `{"model":"jev-preview","state":"x","questions":{"a":{"type":"noul","instructions":"?"}},"assets":{"img":{"type":"image","part":"asset-0"}}}`
	cases := map[string]struct {
		request string
		parts   []multipartPart
		text    string
	}{
		"unclaimed part": {
			request: `{"model":"jev-preview","state":"x","questions":{"a":{"type":"noul","instructions":"?"}}}`,
			parts:   []multipartPart{{name: "asset-0", data: pngBytes}},
			text:    `part "asset-0" is not used by any asset`,
		},
		"missing part": {request: request, text: `names part "asset-0", which the request does not have`},
		"claimed twice": {
			request: `{"model":"jev-preview","state":"x","questions":{"a":{"type":"noul","instructions":"?"}},"assets":{"a":{"part":"asset-0"},"b":{"part":"asset-0"}}}`,
			parts:   []multipartPart{{name: "asset-0", data: pngBytes}},
			text:    `part "asset-0" is used by more than one asset`,
		},
		"not an image":       {request: request, parts: []multipartPart{{name: "asset-0", data: []byte("GIF89a....")}}, text: "is not a PNG or JPEG image"},
		"wrong content type": {request: request, parts: []multipartPart{{name: "asset-0", contentType: "text/plain", data: pngBytes}}, text: `has content type "text/plain"`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			contentType, body := systemOneMultipart(t, tc.request, tc.parts...)
			_, err := NormalizeSystemOneMultipart(contentType, body)
			appErr, _ := routingerr.As(err)
			require.NotNil(t, appErr, "err = %v", err)
			assert.Equal(t, routingerr.KindInvalidParam, appErr.Kind)
			assert.Contains(t, appErr.Message, tc.text)
		})
	}

	_, err := NormalizeSystemOneMultipart("application/json", []byte(`{}`))
	require.Error(t, err)
}
