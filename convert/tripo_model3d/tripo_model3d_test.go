// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package tripomodel3d_test

import (
	"errors"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const endpoint = "tripo.model3d.generate"

func TestRoundTrip(t *testing.T) {
	cases := []string{
		`{"type":"text_to_model","prompt":"a small cat","negative_prompt":"low poly","face_limit":10000,"texture":true,"pbr":true,"texture_quality":"detailed","quad":false,"model_seed":42,"style":"person:person2cartoon","auto_size":true}`,
		`{"type":"image_to_model","file":{"type":"jpg","url":"https://example.com/cat.jpg"},"texture_seed":7,"orientation":"align_image"}`,
		`{"type":"image_to_model","file":{"type":"png","file_token":"tok-1"}}`,
		`{"type":"multiview_to_model","files":[{"type":"jpg","url":"https://example.com/front.jpg"},{},{"type":"jpg","url":"https://example.com/back.jpg"},{}],"quad":true}`,
		`{"type":"texture_model","original_model_task_id":"task-1","texture_quality":"standard"}`,
	}
	for _, body := range cases {
		formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, endpoint, "v2.5-20250123", body)))
	}
	req, _ := formattest.Decode(t, endpoint, "v2.5", `{"type":"multiview_to_model","files":[{"type":"jpg","url":"https://example.com/front.jpg"},{},{"type":"jpg","url":"https://example.com/back.jpg"},{}]}`)
	if imgs := req.Model3D.Images; len(imgs) != 2 || *imgs[1].View != ext.Model3DImageViewBack {
		t.Fatalf("images = %+v", imgs)
	}
}

func TestCrossFormat(t *testing.T) {
	var unsupported *structure.UnsupportedError
	refine, _ := formattest.Decode(t, "meshy.model3d.generate", "meshy-6", `{"mode":"refine","preview_task_id":"p-1","texture_prompt":"wood"}`)
	if _, _, err := formattest.Encode(t, endpoint, "v2.5", "meshy_model3d", refine); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
	inline, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"data:image/png;base64,aW1n"}`)
	if _, _, err := formattest.Encode(t, endpoint, "v2.5", "meshy_model3d", inline); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
	preview, _ := formattest.Decode(t, "meshy.model3d.generate", "meshy-6", `{"mode":"preview","prompt":"a monster mask","topology":"quad","target_polycount":30000,"art_style":"realistic","seed":5,"target_formats":["glb","fbx"]}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "v2.5", "meshy_model3d", preview)
	formattest.JSONEqual(t, `{"type":"text_to_model","prompt":"a monster mask","quad":true,"face_limit":30000,"model_seed":5}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "providerOptions.meshy.art_style") || !formattest.HasFeature(warnings, "outputFormats") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}

func TestMultiviewSlotMinimumTextureQualityAndP1Guards(t *testing.T) {
	var unsupported *structure.UnsupportedError

	oneView, _ := formattest.Decode(t, endpoint, "v2.5", `{"type":"multiview_to_model","files":[{"type":"png","url":"https://example.com/front.png"},{},{},{}]}`)
	if _, _, err := formattest.Encode(t, endpoint, "v2.5", "hunyuan3d", oneView); !errors.As(err, &unsupported) {
		t.Fatalf("expected <2 multiview images rejection, got %v", err)
	}

	foreignTQ, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"https://example.com/a.png","texture_resolution":"4k"}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "v2.5", "meshy_model3d", foreignTQ)
	formattest.JSONEqual(t, `{"type":"image_to_model","file":{"type":"png","url":"https://example.com/a.png"}}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "textureQuality") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}

	p1Req, _ := formattest.Decode(t, "meshy.model3d.generate", "meshy-6", `{"mode":"preview","prompt":"a chair","topology":"quad","enable_pbr":true}`)
	wire, warnings = formattest.MustEncode(t, endpoint, "P1-20260311", "meshy_model3d", p1Req)
	formattest.JSONEqual(t, `{"type":"text_to_model","prompt":"a chair"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "topology") || !formattest.HasFeature(warnings, "pbr") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
