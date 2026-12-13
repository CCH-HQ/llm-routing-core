// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package rodin_test

import (
	"errors"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const endpoint = "rodin.model3d.generate"

func wireOf(t *testing.T, form *structure.Form) *structure.Wire {
	t.Helper()
	body, contentType, err := form.Encode()
	if err != nil {
		t.Fatal(err)
	}
	read, err := structure.ReadForm(body, contentType)
	if err != nil {
		t.Fatal(err)
	}
	return &structure.Wire{Form: read}
}

func TestRoundTrip(t *testing.T) {
	in := &structure.Form{}
	in.AddFile("images", structure.FormFile{Filename: "chair.png", MediaType: "image/png", Data: []byte("\x89PNG chair")})
	in.Add("prompt", "a wooden chair")
	in.Add("tier", "Gen-2.5-Low")
	in.Add("geometry_file_format", "glb")
	in.Add("material", "PBR")
	in.Add("mesh_mode", "Quad")
	in.Add("quality", "medium")
	in.Add("seed", "7")
	req, _ := formattest.DecodeWire(t, endpoint, "Gen-2.5-Low", wireOf(t, in))
	out, _ := formattest.MustEncode(t, endpoint, "Gen-2.5-Low", "rodin", req)
	if out.Form == nil {
		t.Fatal("the Rodin request must be multipart")
	}
	files := out.Form.Files("images")
	if len(files) != 1 || string(files[0].Data) != "\x89PNG chair" || files[0].MediaType != "image/png" {
		t.Fatalf("files = %+v", files)
	}
	for name, want := range map[string]string{"prompt": "a wooden chair", "geometry_file_format": "glb", "material": "PBR", "mesh_mode": "Quad", "quality": "medium", "seed": "7"} {
		if got, _ := out.Form.Value(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestCrossFormat(t *testing.T) {
	inline, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"data:image/png;base64,aW1n","enable_pbr":true,"target_formats":["fbx"]}`)
	wire, _ := formattest.MustEncode(t, endpoint, "Gen-2.5-Low", "meshy_model3d", inline)
	if files := wire.Form.Files("images"); len(files) != 1 || string(files[0].Data) != "img" {
		t.Fatalf("files = %+v", files)
	}
	if f, _ := wire.Form.Value("geometry_file_format"); f != "fbx" {
		t.Fatalf("format = %q", f)
	}
	var unsupported *structure.UnsupportedError
	remote, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"https://example.com/a.png"}`)
	if _, _, err := formattest.Encode(t, endpoint, "Gen-2.5-Low", "meshy_model3d", remote); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
	text, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"text_to_model","prompt":"a lamp","texture":false}`)
	wire, _ = formattest.MustEncode(t, endpoint, "Gen-2.5-Low", "tripo_model3d", text)
	if p, _ := wire.Form.Value("prompt"); p != "a lamp" {
		t.Fatalf("prompt = %q", p)
	}
	if m, _ := wire.Form.Value("material"); m != "None" {
		t.Fatalf("material = %q", m)
	}
}

func TestSymmetryMaterialAllAndSeedFaceBounds(t *testing.T) {

	in := &structure.Form{}
	in.Add("prompt", "a symmetric vase")
	in.Add("material", "All")
	in.Add("is_symmetric", "symmetric")
	req, _ := formattest.DecodeWire(t, endpoint, "Gen-2.5-Low", wireOf(t, in))
	out, _ := formattest.MustEncode(t, endpoint, "Gen-2.5-Low", "rodin", req)
	if m, _ := out.Form.Value("material"); m != "All" {
		t.Fatalf("material = %q, want All", m)
	}
	if s, _ := out.Form.Value("is_symmetric"); s != "symmetric" {
		t.Fatalf("is_symmetric = %q, want symmetric", s)
	}

	bigSeed, _ := formattest.Decode(t, "meshy.model3d.generate", "meshy-6", `{"mode":"preview","prompt":"castle","seed":99999,"topology":"quad","target_polycount":300000,"symmetry_mode":"auto"}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "Gen-2.5-Low", "meshy_model3d", bigSeed)
	if _, hasSeed := wire.Form.Value("seed"); hasSeed {
		t.Fatal("out-of-range seed >65535 must be dropped")
	}
	if q, _ := wire.Form.Value("quality_override"); q != "200000" {
		t.Fatalf("quality_override = %q, want 200000", q)
	}
	if sym, _ := wire.Form.Value("is_symmetric"); sym != "balanced" {
		t.Fatalf("is_symmetric = %q, want balanced", sym)
	}
	if !formattest.HasFeature(warnings, "seed") || !formattest.HasFeature(warnings, "faceLimit") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
