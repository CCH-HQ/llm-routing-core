// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/convert/imaging"
)

func TestOpenAIBothUserAndSafetyIdentifierPreservedAndAudited(t *testing.T) {
	t.Parallel()
	oaiEp, err := imaging.ForEndpoint("openai.image.generate")
	require.NoError(t, err)
	azV1Ep, err := imaging.ForEndpoint("azure.image.generate")
	require.NoError(t, err)
	azDatedEp, err := imaging.ForEndpoint("azure.image.generate~dated")
	require.NoError(t, err)
	xaiEp, err := imaging.ForEndpoint("xai.image.generate")
	require.NoError(t, err)

	req, err := oaiEp.DecodeRequest(
		[]byte(`{"model":"gpt-image-1","prompt":"cube","user":"legacy-user","safety_identifier":"safe-42"}`),
		http.Header{"Content-Type": {"application/json"}},
		"gpt-image-1",
	)
	require.NoError(t, err)
	require.Equal(t, "safe-42", req.Image.User)

	// 1) openai.image.generate & azure.image.generate preserve BOTH user and safety_identifier.
	for _, ep := range []*imaging.Endpoint{oaiEp, azV1Ep} {
		rec := &imaging.AuditRecorder{}
		outWire, err := ep.EncodeRequest(req, rec)
		require.NoError(t, err, ep.Catalog().Key)
		require.Empty(t, rec.Entries, ep.Catalog().Key)
		require.Equal(t, "safe-42", gjson.GetBytes(outWire.Body, "safety_identifier").String(), ep.Catalog().Key)
		require.Equal(t, "legacy-user", gjson.GetBytes(outWire.Body, "user").String(), ep.Catalog().Key)
	}

	// 2) azure.image.generate~dated preserves user and audits safety_identifier as lossy.
	datedRec := &imaging.AuditRecorder{}
	datedWire, err := azDatedEp.EncodeRequest(req, datedRec)
	require.NoError(t, err)
	require.Equal(t, "legacy-user", gjson.GetBytes(datedWire.Body, "user").String())
	require.False(t, gjson.GetBytes(datedWire.Body, "safety_identifier").Exists())
	require.NotEmpty(t, datedRec.Entries)

	// 3) xai.image.generate emits safety_identifier into user and audits overridden user as lossy.
	xaiRec := &imaging.AuditRecorder{}
	xaiWire, err := xaiEp.EncodeRequest(req, xaiRec)
	require.NoError(t, err)
	require.Equal(t, "safe-42", gjson.GetBytes(xaiWire.Body, "user").String())
	require.NotEmpty(t, xaiRec.Entries)
}
