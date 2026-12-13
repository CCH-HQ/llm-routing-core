// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package meshymodel3d_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	text  = "meshy.model3d.generate"
	image = "meshy.model3d.generate~image"
)

func TestRoundTrip(t *testing.T) {
	cases := []struct{ endpoint, body string }{
		{text, `{"mode":"preview","prompt":"a monster mask","negative_prompt":"low quality","art_style":"realistic","topology":"quad","target_polycount":30000,"symmetry_mode":"auto","should_remesh":true}`},
		{text, `{"mode":"refine","preview_task_id":"018a210d-8ba4-705c-b111-1f1776f7f578","texture_prompt":"dark wood","enable_pbr":true,"texture_resolution":"4k"}`},
		{image, `{"image_url":"https://example.com/shoe.png","should_texture":true,"texture_prompt":"leather","enable_pbr":false,"target_formats":["glb","usdz"],"topology":"triangle","target_polycount":10000}`},
	}
	for _, tc := range cases {
		formattest.JSONEqual(t, tc.body, string(formattest.RoundTrip(t, tc.endpoint, "meshy-6", tc.body)))
	}
	refine, _ := formattest.Decode(t, text, "meshy-6", cases[1].body)
	if refine.Model3D.Task != ext.Model3DRequestTaskRefine || refine.Model3D.Ext.TaskRef.TaskID != "018a210d-8ba4-705c-b111-1f1776f7f578" {
		t.Fatalf("refine = %+v", refine.Model3D)
	}
}

func TestCrossFormat(t *testing.T) {
	var unsupported *structure.UnsupportedError
	tripoImage, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"image_to_model","file":{"type":"png","url":"https://example.com/cat.png"},"texture":true,"pbr":true,"face_limit":5000,"texture_seed":3}`)
	if _, _, err := formattest.Encode(t, text, "meshy-6", "tripo_model3d", tripoImage); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
	wire, warnings := formattest.MustEncode(t, image, "meshy-6", "tripo_model3d", tripoImage)
	formattest.JSONEqual(t, `{"image_url":"https://example.com/cat.png","should_texture":true,"enable_pbr":true,"target_polycount":5000}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "providerOptions.tripo.texture_seed") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	multi, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"multiview_to_model","files":[{"type":"jpg","url":"https://example.com/f.jpg"},{"type":"jpg","url":"https://example.com/l.jpg"},{},{}]}`)

	wire, warnings = formattest.MustEncode(t, image, "meshy-6", "tripo_model3d", multi)
	formattest.JSONEqual(t, `{"image_url":"https://example.com/f.jpg"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "images") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	tripoText, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"text_to_model","prompt":"a small cat","negative_prompt":"blur","model_seed":9}`)
	wire, warnings = formattest.MustEncode(t, text, "meshy-6", "tripo_model3d", tripoText)
	formattest.JSONEqual(t, `{"mode":"preview","prompt":"a small cat","negative_prompt":"blur"}`, string(wire.Body))
	require.True(t, formattest.HasFeature(warnings, "seed"))
}

func TestLowPolyAndSmartTopology(t *testing.T) {
	for _, tc := range []struct{ endpoint, model, body string }{
		{text, "meshy-7.5", `{"mode":"preview","prompt":"mask","add_low_poly":true,"low_poly_detail":"low","low_poly_target_formats":["glb","fbx"],"thumbnail_resolution":512}`},
		{image, "meshy-7.5", `{"image_url":"https://example.com/m.png","add_low_poly":true,"low_poly_detail":"high","low_poly_target_formats":["usdz"],"thumbnail_resolution":1024,"texture_model":"meshy-7"}`},
		{image, "meshy-t3-preview", `{"image_url":"https://example.com/m.png","model_type":"smart-topology","auto_polycount":true}`},
	} {
		formattest.JSONEqual(t, tc.body, string(formattest.RoundTrip(t, tc.endpoint, tc.model, tc.body)))
		req, _ := formattest.Decode(t, tc.endpoint, tc.model, tc.body)
		_, warnings := formattest.MustEncode(t, "tripo.model3d.generate", "v2.5", "meshy_model3d", req)
		for _, field := range []string{"add_low_poly", "low_poly_detail", "low_poly_target_formats", "thumbnail_resolution", "auto_polycount", "texture_model"} {
			if (&structure.Wire{Body: []byte(tc.body)}).Get(field).Exists() {
				require.True(t, formattest.HasFeature(warnings, "providerOptions.meshy."+field), field)
			}
		}
	}
	old, _ := formattest.Decode(t, text, "meshy-6", `{"mode":"preview","prompt":"mask","count":2,"model_id":"old","seed":2}`)
	wire, warnings := formattest.MustEncode(t, text, "meshy-6", "meshy_model3d", old)
	for _, field := range []string{"count", "model_id", "seed"} {
		require.False(t, wire.Get(field).Exists())
		require.True(t, formattest.HasFeature(warnings, field))
	}
	removed, _ := formattest.Decode(t, text, "meshy-6", `{"mode":"preview","prompt":"mask","model_type":"lowpoly"}`)
	_, _, err := formattest.Encode(t, text, "meshy-6", "meshy_model3d", removed)
	var unsupported *structure.UnsupportedError
	require.ErrorAs(t, err, &unsupported)
	require.Equal(t, "model_type", unsupported.Field)
}

func TestImageOmitsSeedTextureResolutionAndMutualExclusion(t *testing.T) {

	req, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"image_to_model","file":{"type":"png","url":"https://example.com/a.png"},"model_seed":77}`)
	req.Model3D.TextureQuality = structure.Ptr("4k")
	wire, warnings := formattest.MustEncode(t, image, "meshy-6", "tripo_model3d", req)
	formattest.JSONEqual(t, `{"image_url":"https://example.com/a.png","texture_resolution":"4k"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "seed") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}

	bothTex, _ := formattest.Decode(t, text, "meshy-6", `{"mode":"refine","preview_task_id":"p-1","texture_prompt":"gold","texture_image_url":"https://example.com/tex.png"}`)
	wire, warnings = formattest.MustEncode(t, text, "meshy-6", "meshy_model3d", bothTex)
	formattest.JSONEqual(t, `{"mode":"refine","preview_task_id":"p-1","texture_image_url":"https://example.com/tex.png"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "prompt") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}

	var unsupported *structure.UnsupportedError
	t2Quad, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"text_to_model","prompt":"box","quad":true,"face_limit":12000}`)
	wire, warnings = formattest.MustEncode(t, text, "meshy-t2", "tripo_model3d", t2Quad)
	formattest.JSONEqual(t, `{"mode":"preview","prompt":"box","target_polycount":12000}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "topology") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}

	tooManyFaces, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"text_to_model","prompt":"box","face_limit":50000}`)
	if _, _, err := formattest.Encode(t, text, "meshy-t2", "tripo_model3d", tooManyFaces); !errors.As(err, &unsupported) {
		t.Fatalf("expected meshy-t2 polycount >15000 rejection, got %v", err)
	}
}
