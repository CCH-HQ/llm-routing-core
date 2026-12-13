// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package falmodel3d_test

import (
	"errors"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const endpoint = "fal.model3d.generate~app"

func TestRoundTrip(t *testing.T) {
	formattest.JSONEqual(t,
		`{"image_url":"https://example.com/chair.png","seed":3,"ss_sampling_steps":12,"texture_size":1024}`,
		string(formattest.RoundTrip(t, "fal.model3d.generate", "fal-ai/trellis", `{"image_url":"https://example.com/chair.png","seed":3,"ss_sampling_steps":12,"texture_size":1024}`)))
	formattest.JSONEqual(t,
		`{"input_image_url":"https://example.com/robot.png","textured_mesh":true,"num_inference_steps":50}`,
		string(formattest.RoundTrip(t, endpoint, "fal-ai/hunyuan3d/v2", `{"input_image_url":"https://example.com/robot.png","textured_mesh":true,"num_inference_steps":50}`)))
}

func TestCrossFormat(t *testing.T) {
	image, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"https://example.com/a.png","should_texture":true,"target_polycount":20000}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "fal-ai/hunyuan3d/v2", "meshy_model3d", image)
	formattest.JSONEqual(t, `{"input_image_url":"https://example.com/a.png","textured_mesh":true}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "faceLimit") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	var unsupported *structure.UnsupportedError
	multi, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"multiview_to_model","files":[{"type":"jpg","url":"https://example.com/f.jpg"},{},{"type":"jpg","url":"https://example.com/b.jpg"},{}]}`)
	wire, warnings = formattest.MustEncode(t, endpoint, "fal-ai/hunyuan3d/v2", "tripo_model3d", multi)
	formattest.JSONEqual(t, `{"input_image_url":"https://example.com/f.jpg"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "images") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	refine, _ := formattest.Decode(t, "meshy.model3d.generate", "meshy-6", `{"mode":"refine","preview_task_id":"p-1"}`)
	if _, _, err := formattest.Encode(t, endpoint, "fal-ai/trellis", "meshy_model3d", refine); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
}

func TestRequestShapePerModel(t *testing.T) {
	multi := `{"type":"multiview_to_model","files":[{"type":"png","url":"https://example.com/front.png"},{"type":"png","url":"https://example.com/left.png"},{"type":"png","url":"https://example.com/back.png"},{}],"model_seed":7,"texture":false,"pbr":true,"face_limit":9000,"quad":true}`
	cases := []struct {
		model, want string
		warnings    []string
	}{

		{"fal-ai/hunyuan3d/v2/multi-view", `{"front_image_url":"https://example.com/front.png","left_image_url":"https://example.com/left.png","back_image_url":"https://example.com/back.png","seed":7,"textured_mesh":false}`, []string{"pbr", "faceLimit", "topology"}},

		{"fal-ai/hunyuan-3d/v3.1/pro/image-to-3d", `{"input_image_url":"https://example.com/front.png","left_image_url":"https://example.com/left.png","back_image_url":"https://example.com/back.png","generate_type":"Geometry","enable_pbr":true,"face_count":9000}`, []string{"seed", "topology"}},

		{"fal-ai/hunyuan-3d/v3.1/rapid/image-to-3d", `{"input_image_url":"https://example.com/front.png","enable_geometry":true,"enable_pbr":true}`, []string{"images", "seed", "faceLimit", "topology"}},

		{"fal-ai/hyper3d/rodin", `{"input_image_urls":["https://example.com/front.png","https://example.com/left.png","https://example.com/back.png"],"seed":7}`, []string{"texture", "pbr", "faceLimit", "topology"}},
		{"fal-ai/hyper3d/rodin/v2.5", `{"image_urls":["https://example.com/front.png","https://example.com/left.png","https://example.com/back.png"],"seed":7}`, []string{"texture", "pbr", "faceLimit", "topology"}},

		{"tripo3d/h3.1/multiview-to-3d", `{"image_urls":["https://example.com/front.png","https://example.com/left.png","https://example.com/back.png"],"model_seed":7,"texture":false,"pbr":true,"face_limit":9000,"quad":true}`, nil},

		{"tripo3d/tripo/v2.5/multiview-to-3d", `{"front_image_url":"https://example.com/front.png","left_image_url":"https://example.com/left.png","back_image_url":"https://example.com/back.png","seed":7,"texture":"no","pbr":true,"face_limit":9000,"quad":true}`, nil},

		{"meshy/v7/multi-image-to-3d", `{"image_urls":["https://example.com/front.png","https://example.com/left.png","https://example.com/back.png"],"should_texture":false,"enable_pbr":true,"target_polycount":9000,"topology":"quad"}`, []string{"seed"}},

		{"hitem3d/hi3d/multi-view-to-3d", `{"front_image_url":"https://example.com/front.png","left_image_url":"https://example.com/left.png","back_image_url":"https://example.com/back.png","enable_texture":false,"enable_pbr":true,"face_count":9000}`, []string{"seed", "topology"}},

		{"fal-ai/trellis", `{"image_url":"https://example.com/front.png","seed":7}`, []string{"images", "texture", "pbr", "faceLimit", "topology"}},
	}
	for _, c := range cases {
		req, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", multi)
		wire, warnings := formattest.MustEncode(t, endpoint, c.model, "tripo_model3d", req)
		formattest.JSONEqual(t, c.want, string(wire.Body))
		for _, feature := range c.warnings {
			if !formattest.HasFeature(warnings, feature) {
				t.Errorf("%s: no warning for %s: %v", c.model, feature, formattest.Features(warnings))
			}
		}

		formattest.JSONEqual(t, c.want, string(formattest.RoundTrip(t, endpoint, c.model, c.want)))
	}
}

func TestRequestShapeRejections(t *testing.T) {
	var unsupported *structure.UnsupportedError
	single, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"https://example.com/lamp.png"}`)
	for _, model := range []string{"fal-ai/hunyuan3d/v2/multi-view", "meshy/v7/text-to-3d"} {
		if _, _, err := formattest.Encode(t, endpoint, model, "meshy_model3d", single); !errors.As(err, &unsupported) || unsupported.Field != "images" {
			t.Fatalf("%s: err = %v", model, err)
		}
	}
}
