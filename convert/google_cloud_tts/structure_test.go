// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package googlecloudtts_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	googlecloudtts "github.com/CCH-HQ/llm-routing-core/convert/google_cloud_tts"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

func TestGoogleCloudTTSInputXORValidation(t *testing.T) {
	t.Parallel()
	call := structure.Call{Model: "en-US-Neural2-A", Endpoint: "google.audio.speech~cloud"}

	for _, badBody := range []string{
		`{"input":{"text":"hello","ssml":"<speak>hello</speak>"},"audioConfig":{"audioEncoding":"MP3"}}`,
		`{"input":{},"audioConfig":{"audioEncoding":"MP3"}}`,
		`{"input":{"text":""},"audioConfig":{"audioEncoding":"MP3"}}`,
	} {
		x := &structure.Exchange{
			Call:      call,
			Canonical: &structure.Doc{JSON: []byte("{}")},
			Wire:      &structure.Wire{Body: []byte(badBody)},
		}
		err := googlecloudtts.DecodeRequest(x)
		var unsup *structure.UnsupportedError
		require.True(t, errors.As(err, &unsup), "expected UnsupportedError for %s, got %v", badBody, err)
	}

	encX := &structure.Exchange{
		Call:      call,
		Canonical: &structure.Doc{JSON: []byte(`{"text":""}`)},
		Wire:      &structure.Wire{Body: []byte("{}")},
	}
	err := googlecloudtts.EncodeRequest(encX)
	var unsup *structure.UnsupportedError
	require.ErrorAs(t, err, &unsup)

	decX := &structure.Exchange{
		Call:      call,
		Canonical: &structure.Doc{JSON: []byte("{}")},
		Wire:      &structure.Wire{Body: []byte(`{"input":{"ssml":"<speak>hi</speak>"},"voice":{"languageCode":"en-US"},"audioConfig":{"audioEncoding":"MP3"}}`)},
	}
	require.NoError(t, googlecloudtts.DecodeRequest(decX))
	rtX := &structure.Exchange{Call: call, Canonical: decX.Canonical, Wire: &structure.Wire{Body: []byte("{}")}}
	require.NoError(t, googlecloudtts.EncodeRequest(rtX))
	outBody := rtX.Wire.Bytes()
	require.Equal(t, "<speak>hi</speak>", gjson.GetBytes(outBody, "input.ssml").String())
	require.False(t, gjson.GetBytes(outBody, "input.text").Exists())
}
