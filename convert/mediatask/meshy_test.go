// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package mediatask

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical/composite"
	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

func TestMeshyLowPolyTask(t *testing.T) {
	const primary = `"status":"SUCCEEDED","model_urls":{"glb":"https://example.com/main.glb"}`
	const optional = `"low_poly":{"id":"secondary","status":"SUCCEEDED","model_urls":{"glb":"https://example.com/low.glb","fbx":"https://example.com/low.fbx","usdz":"https://example.com/low.usdz"},"thumbnail_url":"https://example.com/low.png","task_error":null}`
	const failed = `"low_poly":{"id":null,"status":"FAILED","model_urls":null,"thumbnail_url":null,"task_error":{"message":"No low-poly model","code":"mesh","type":"generation","doc_url":"https://example.com/help"}}`
	for _, endpoint := range []string{"meshy.model3d.generate", "meshy.model3d.generate~image"} {
		t.Run(endpoint, func(t *testing.T) {
			codec := lookup(t, endpoint)
			image := endpoint == "meshy.model3d.generate~image"
			extra := ""
			if image {
				extra = `,"target_polycount":8000,"depth_map_url":"https://example.com/depth.png"`
			}
			body := `{` + primary + `,"consumed_credits":40,` + optional + extra + `}`
			snap := status(t, codec, Bound{}, body)
			wantState(t, snap, ext.TaskStatusStateSucceeded, "")
			require.Equal(t, int64(40000), *snap.Usage.Ext.Model3dCreditsMilli)
			require.Nil(t, snap.Assets[0].Quality)
			for i, format := range []string{"glb", "fbx", "usdz"} {
				a := snap.Assets[i+1]
				require.Equal(t, "low_poly", *a.Quality)
				require.Equal(t, format, *a.Format)
				require.Equal(t, "https://example.com/low."+format, *a.UpstreamURL)
				require.Nil(t, a.FaceCount)
			}
			require.Equal(t, ext.MediaAssetRoleImage, snap.Assets[4].Role)
			if image {
				require.Equal(t, int64(8000), *snap.Assets[0].FaceCount)
				require.Equal(t, ext.MediaAssetRoleImage, snap.Assets[5].Role)
				require.Equal(t, "https://example.com/depth.png", *snap.Assets[5].UpstreamURL)
			}
			client, err := LookupClient(endpoint)
			require.NoError(t, err)
			task := composite.MediaTask{Assets: snap.Assets, Status: snap.Status}
			links := goldenLinks("public")
			answer, err := client.EncodeTask(AnswerGet, task, links)
			require.NoError(t, err)
			doc := gjson.ParseBytes(answer.Body)
			require.Equal(t, links.ContentURL(0), doc.Get("model_urls.glb").Str)
			require.False(t, doc.Get("model_urls.fbx").Exists())
			require.Equal(t, links.ContentURL(1), doc.Get("low_poly.model_urls.glb").Str)
			require.Equal(t, links.ContentURL(4), doc.Get("low_poly.thumbnail_url").Str)
			if image {
				require.Equal(t, links.ContentURL(5), doc.Get("depth_map_url").Str)
			}
			require.Equal(t, image, doc.Get("target_polycount").Exists())
			fal, err := LookupClient("fal.model3d.generate")
			require.NoError(t, err)
			other, err := fal.EncodeTask(AnswerGet, task, links)
			require.NoError(t, err)
			require.Equal(t, links.ContentURL(0), gjson.GetBytes(other.Body, "model_urls.glb.url").Str)
			require.False(t, gjson.GetBytes(other.Body, "model_urls.fbx").Exists())

			partial := status(t, codec, Bound{}, `{`+primary+`,"consumed_credits":30,`+failed+`}`)
			wantState(t, partial, ext.TaskStatusStateSucceeded, "")
			require.Len(t, partial.Assets, 1)
			require.Equal(t, int64(30000), *partial.Usage.Ext.Model3dCreditsMilli)
			answer, err = client.EncodeTask(AnswerGet, composite.MediaTask{Status: partial.Status, Assets: partial.Assets, LowPolyFailed: partial.LowPolyFailed}, links)
			require.NoError(t, err)
			doc = gjson.ParseBytes(answer.Body)
			require.Equal(t, "SUCCEEDED", doc.Get("status").Str)
			require.Equal(t, "FAILED", doc.Get("low_poly.status").Str)
			require.Equal(t, "null", doc.Get("low_poly.model_urls").Raw)
			require.NotEmpty(t, doc.Get("low_poly.task_error.message").Str)
			require.NotContains(t, string(answer.Body), "https://example.com/")
			request := model3dReq("meshy-7.5", func(m *composite.Model3DRequest) {
				m.ProviderOptions = json.RawMessage(`{"meshy":{"add_low_poly":true}}`)
			})
			reserved := predict(t, endpoint, request)
			expected := int64(30000)
			if image {
				expected = 40000
			}
			require.Equal(t, expected, *reserved.Ext.Model3dCreditsMilli)
		})
	}
}
