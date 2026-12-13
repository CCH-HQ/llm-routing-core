// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package hunyuan3d_test

import (
	"errors"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const (
	pro   = "hunyuan3d.model3d.generate"
	rapid = "hunyuan3d.model3d.generate~rapid"
)

func TestRoundTrip(t *testing.T) {
	cases := []struct{ endpoint, body string }{
		{pro, `{"Model":"3.1","Prompt":"一只小猫","EnablePBR":true,"FaceCount":200000}`},
		{pro, `{"ImageUrl":"https://example.com/front.png","MultiViewImages":[{"ViewType":"left","ViewImageUrl":"https://example.com/left.png"},{"ViewType":"back","ViewImageBase64":"YmFjaw=="}],"GenerateType":"Geometry"}`},
		{pro, `{"Model":"3.1","ImageUrl":"https://example.com/front.png","MultiViewImages":[{"ViewType":"top","ViewImageUrl":"https://example.com/top.png"},{"ViewType":"left_front","ViewImageUrl":"https://example.com/lf.png"}]}`},
		{pro, `{"ImageUrl":"https://example.com/sketch.png","Prompt":"a wooden lamp","GenerateType":"Sketch"}`},
		{pro, `{"Prompt":"a teapot","ResultFormat":"STL"}`},
		{pro, `{"ImageBase64":"aW1n","GenerateType":"LowPoly","PolygonType":"quadrilateral"}`},
		{rapid, `{"Prompt":"a chair","ResultFormat":"GLB","EnablePBR":false}`},
		{rapid, `{"ImageUrl":"https://example.com/a.png","EnableGeometry":true}`},
	}
	for _, c := range cases {
		formattest.JSONEqual(t, c.body, string(formattest.RoundTrip(t, c.endpoint, "hunyuan-3d", c.body)))
	}
}

func TestCrossFormat(t *testing.T) {
	text, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"text_to_model","prompt":"a lamp","face_limit":5000,"pbr":true,"negative_prompt":"blurry"}`)
	wire, warnings := formattest.MustEncode(t, pro, "hunyuan-3d", "tripo_model3d", text)
	formattest.JSONEqual(t, `{"Prompt":"a lamp","FaceCount":5000,"EnablePBR":true}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "negativePrompt") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	image, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"https://example.com/a.png","target_formats":["fbx"]}`)
	wire, _ = formattest.MustEncode(t, rapid, "hunyuan-3d-rapid", "meshy_model3d", image)
	formattest.JSONEqual(t, `{"ImageUrl":"https://example.com/a.png","ResultFormat":"FBX"}`, string(wire.Body))

	var unsupported *structure.UnsupportedError
	multi, _ := formattest.Decode(t, pro, "hunyuan-3d", `{"ImageUrl":"https://example.com/f.png","MultiViewImages":[{"ViewType":"left","ViewImageUrl":"https://example.com/l.png"}]}`)

	wire, warnings = formattest.MustEncode(t, rapid, "hunyuan-3d-rapid", "tripo_model3d", multi)
	formattest.JSONEqual(t, `{"ImageUrl":"https://example.com/f.png"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "images") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	both, _ := formattest.Decode(t, "fal.model3d.generate", "fal-ai/trellis", `{"image_url":"https://example.com/a.png","prompt":"x"}`)
	if _, _, err := formattest.Encode(t, pro, "hunyuan-3d", "fal_model3d", both); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
	refine, _ := formattest.Decode(t, "meshy.model3d.generate", "meshy-6", `{"mode":"refine","preview_task_id":"p-1"}`)
	if _, _, err := formattest.Encode(t, pro, "hunyuan-3d", "meshy_model3d", refine); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
}

func TestMultiViewMemberNames(t *testing.T) {
	tripo, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"multiview_to_model","files":[{"type":"png","url":"https://example.com/front.png"},{"type":"png","url":"https://example.com/left.png"},{"type":"png","url":"https://example.com/back.png"},{}]}`)
	wire, _ := formattest.MustEncode(t, pro, "hunyuan-3d", "tripo_model3d", tripo)
	formattest.JSONEqual(t, `{"ImageUrl":"https://example.com/front.png","MultiViewImages":[{"ViewType":"left","ViewImageUrl":"https://example.com/left.png"},{"ViewType":"back","ViewImageUrl":"https://example.com/back.png"}]}`, string(wire.Body))

	top, _ := formattest.Decode(t, pro, "3.1", `{"Model":"3.1","ImageUrl":"https://example.com/front.png","MultiViewImages":[{"ViewType":"top","ViewImageUrl":"https://example.com/top.png"}]}`)
	top.Model3D.ModelVersion = nil
	wire, warnings := formattest.MustEncode(t, pro, "hunyuan-3d", "rodin", top)
	formattest.JSONEqual(t, `{"ImageUrl":"https://example.com/front.png"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "images") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}

func TestProOptionsAcrossFormats(t *testing.T) {
	fbx, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"https://example.com/a.png","target_formats":["glb","fbx"]}`)
	wire, _ := formattest.MustEncode(t, pro, "hunyuan-3d", "meshy_model3d", fbx)
	formattest.JSONEqual(t, `{"ImageUrl":"https://example.com/a.png","ResultFormat":"FBX"}`, string(wire.Body))

	quad, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"text_to_model","prompt":"a lamp","quad":true,"face_limit":900}`)
	wire, warnings := formattest.MustEncode(t, pro, "hunyuan-3d", "tripo_model3d", quad)
	formattest.JSONEqual(t, `{"Prompt":"a lamp","GenerateType":"LowPoly","PolygonType":"quadrilateral"}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "faceLimit") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}

	quad.Model3D.ModelVersion = structure.Ptr("3.1")
	wire, warnings = formattest.MustEncode(t, pro, "hunyuan-3d", "tripo_model3d", quad)
	formattest.JSONEqual(t, `{"Prompt":"a lamp","Model":"3.1","FaceCount":3000}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "topology") || !formattest.HasFeature(warnings, "faceLimit") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}

func TestDataURLStrippingPromptLimitAndFrontRequired(t *testing.T) {

	meshyData, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"data:image/png;base64,aW1n"}`)
	wire, _ := formattest.MustEncode(t, pro, "hunyuan-3d", "meshy_model3d", meshyData)
	formattest.JSONEqual(t, `{"ImageBase64":"aW1n"}`, string(wire.Body))

	var unsupported *structure.UnsupportedError
	longText := ""
	for range 201 {
		longText += "猫"
	}
	longReq, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"text_to_model","prompt":"`+longText+`"}`)
	if _, _, err := formattest.Encode(t, rapid, "hunyuan-3d-rapid", "tripo_model3d", longReq); !errors.As(err, &unsupported) {
		t.Fatalf("expected rapid >200 rune prompt rejection, got %v", err)
	}

	sideOnly, _ := formattest.Decode(t, pro, "hunyuan-3d", `{"MultiViewImages":[{"ViewType":"left","ViewImageUrl":"https://example.com/l.png"}]}`)
	if _, _, err := formattest.Encode(t, pro, "hunyuan-3d", "tripo_model3d", sideOnly); !errors.As(err, &unsupported) {
		t.Fatalf("expected multi-view without front image rejection, got %v", err)
	}
}
