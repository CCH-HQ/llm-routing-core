// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package falmodel3d

import (
	"path"

	"github.com/CCH-HQ/llm-routing-core/canonical/gen/ext"
)

type shape struct {
	image, images string

	views    map[ext.Model3DImageView]string
	required []ext.Model3DImageView

	seed string

	texture      string
	textureNames [2]string
	untextured   [2]string

	pbr, faceLimit, quad, topology string
}

var defaultShape = shape{image: "image_url", seed: "seed"}

var (
	sideViews = map[ext.Model3DImageView]string{
		ext.Model3DImageViewBack: "back_image_url", ext.Model3DImageViewLeft: "left_image_url", ext.Model3DImageViewRight: "right_image_url",
	}
	allViews = map[ext.Model3DImageView]string{
		ext.Model3DImageViewFront: "front_image_url", ext.Model3DImageViewBack: "back_image_url",
		ext.Model3DImageViewLeft: "left_image_url", ext.Model3DImageViewRight: "right_image_url",
	}
	meshyImage = shape{image: "image_url", texture: "should_texture", pbr: "enable_pbr", faceLimit: "target_polycount", topology: "topology"}
	meshyMulti = shape{images: "image_urls", texture: "should_texture", pbr: "enable_pbr", faceLimit: "target_polycount", topology: "topology"}
	meshyText  = shape{seed: "seed", pbr: "enable_pbr", faceLimit: "target_polycount", topology: "topology"}

	meshyOldImage = shape{image: "image_url", texture: "should_texture", pbr: "enable_pbr", faceLimit: "target_polycount"}
	meshyOldText  = shape{seed: "seed", pbr: "enable_pbr", faceLimit: "target_polycount"}
	hi3dImage     = shape{image: "image_url", texture: "enable_texture", pbr: "enable_pbr", faceLimit: "face_count"}
	hi3dViews     = shape{views: allViews, texture: "enable_texture", pbr: "enable_pbr", faceLimit: "face_count"}
	tripoH        = shape{image: "image_url", seed: "model_seed", texture: "texture", pbr: "pbr", faceLimit: "face_limit", quad: "quad"}
	tripoV25      = shape{image: "image_url", seed: "seed", texture: "texture", textureNames: [2]string{"no", "standard"}, pbr: "pbr", faceLimit: "face_limit", quad: "quad"}
	hunyuanV2     = shape{image: "input_image_url", seed: "seed", texture: "textured_mesh"}
)

var shapes = []struct {
	pattern string
	shape   shape
}{

	{"fal-ai/hunyuan3d/v2/multi-view", shape{
		views:    map[ext.Model3DImageView]string{ext.Model3DImageViewFront: "front_image_url", ext.Model3DImageViewBack: "back_image_url", ext.Model3DImageViewLeft: "left_image_url"},
		required: []ext.Model3DImageView{ext.Model3DImageViewFront, ext.Model3DImageViewBack, ext.Model3DImageViewLeft},
		seed:     "seed", texture: "textured_mesh",
	}},
	{"fal-ai/hunyuan3d/v2/multi-view/*", shape{
		views:    map[ext.Model3DImageView]string{ext.Model3DImageViewFront: "front_image_url", ext.Model3DImageViewBack: "back_image_url", ext.Model3DImageViewLeft: "left_image_url"},
		required: []ext.Model3DImageView{ext.Model3DImageViewFront, ext.Model3DImageViewBack, ext.Model3DImageViewLeft},
		seed:     "seed", texture: "textured_mesh",
	}},
	{"fal-ai/hunyuan3d/v2", hunyuanV2},
	{"fal-ai/hunyuan3d/v2/*", hunyuanV2},
	{"fal-ai/hunyuan3d/v2/*/*", hunyuanV2},
	{"fal-ai/hunyuan3d-v21", hunyuanV2},

	{"fal-ai/hunyuan3d-v3/*", shape{image: "input_image_url", views: sideViews, pbr: "enable_pbr", faceLimit: "face_count", untextured: [2]string{"generate_type", "Geometry"}}},
	{"fal-ai/hunyuan-3d/*/pro/*", shape{
		image: "input_image_url",
		views: map[ext.Model3DImageView]string{
			ext.Model3DImageViewBack: "back_image_url", ext.Model3DImageViewLeft: "left_image_url", ext.Model3DImageViewRight: "right_image_url",
			ext.Model3DImageViewTop: "top_image_url", ext.Model3DImageViewBottom: "bottom_image_url",
		},
		pbr: "enable_pbr", faceLimit: "face_count", untextured: [2]string{"generate_type", "Geometry"},
	}},
	{"fal-ai/hunyuan-3d/*/rapid/*", shape{image: "input_image_url", pbr: "enable_pbr", untextured: [2]string{"enable_geometry", "true"}}},

	{"fal-ai/hyper3d/rodin/v2.5", shape{images: "image_urls", seed: "seed"}},
	{"fal-ai/hyper3d/rodin/v2.5/*", shape{images: "image_urls", seed: "seed"}},
	{"fal-ai/hyper3d/rodin/v2.5/*/*", shape{images: "image_urls", seed: "seed"}},
	{"fal-ai/hyper3d/rodin", shape{images: "input_image_urls", seed: "seed"}},
	{"fal-ai/hyper3d/rodin/*", shape{images: "input_image_urls", seed: "seed"}},

	{"fal-ai/trellis/multi", shape{images: "image_urls", seed: "seed"}},
	{"fal-ai/reconviagen-*", shape{images: "image_urls", seed: "seed"}},

	{"tripo3d/tripo/v2.5/multiview-to-3d", shape{
		views: allViews, required: []ext.Model3DImageView{ext.Model3DImageViewFront},
		seed: "seed", texture: "texture", textureNames: [2]string{"no", "standard"}, pbr: "pbr", faceLimit: "face_limit", quad: "quad",
	}},
	{"tripo3d/tripo/v2.5/*", tripoV25},
	{"tripo3d/*/multiview-to-3d", shape{images: "image_urls", seed: "model_seed", texture: "texture", pbr: "pbr", faceLimit: "face_limit", quad: "quad"}},
	{"tripo3d/p1/*", shape{image: "image_url", seed: "model_seed", texture: "texture", faceLimit: "face_limit"}},
	{"tripo3d/h*/*", tripoH},
	{"tripo3d/p*/*", tripoH},

	{"meshy/t2*/text-to-3d", meshyOldText},
	{"meshy/t2*/image-to-3d", meshyOldImage},
	{"meshy/*/text-to-3d", meshyText},
	{"meshy/*/image-to-3d", meshyImage},
	{"meshy/*/multi-image-to-3d", meshyMulti},
	{"fal-ai/meshy/*/text-to-3d", meshyText},
	{"fal-ai/meshy/*/image-to-3d", meshyImage},
	{"fal-ai/meshy/*/multi-image-to-3d", meshyMulti},

	{"hitem3d/hi3d/multi-view-to-3d", hi3dViews},
	{"hitem3d/hi3d/*/multi-view-to-3d", hi3dViews},
	{"hitem3d/hi3d/image-to-3d", hi3dImage},
	{"hitem3d/hi3d/*/image-to-3d", hi3dImage},
}

func shapeOf(model string) shape {
	for i := range shapes {
		if ok, _ := path.Match(shapes[i].pattern, model); ok {
			return shapes[i].shape
		}
	}
	return defaultShape
}
