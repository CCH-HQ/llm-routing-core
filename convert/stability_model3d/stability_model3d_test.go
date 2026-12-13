// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package stabilitymodel3d_test

import (
	"errors"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const endpoint = "stability.model3d.generate"

func TestRoundTrip(t *testing.T) {
	in := &structure.Form{}
	in.AddFile("image", structure.FormFile{Filename: "cat.png", MediaType: "image/png", Data: []byte("\x89PNG cat")})
	in.Add("texture_resolution", "1024")
	in.Add("foreground_ratio", "0.85")
	in.Add("remesh", "quad")
	in.Add("vertex_count", "10000")
	body, contentType, err := in.Encode()
	if err != nil {
		t.Fatal(err)
	}
	form, err := structure.ReadForm(body, contentType)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := formattest.DecodeWire(t, endpoint, "stable-fast-3d", &structure.Wire{Form: form})
	out, _ := formattest.MustEncode(t, endpoint, "stable-fast-3d", "stability_model3d", req)
	if files := out.Form.Files("image"); len(files) != 1 || string(files[0].Data) != "\x89PNG cat" {
		t.Fatalf("files = %+v", files)
	}
	for name, want := range map[string]string{"texture_resolution": "1024", "foreground_ratio": "0.85", "remesh": "quad", "vertex_count": "10000"} {
		if got, _ := out.Form.Value(name); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestCrossFormat(t *testing.T) {
	inline, _ := formattest.Decode(t, "fal.model3d.generate", "fal-ai/trellis", `{"image_url":"data:image/png;base64,aW1n","seed":1}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "stable-fast-3d", "fal_model3d", inline)
	if files := wire.Form.Files("image"); len(files) != 1 || string(files[0].Data) != "img" {
		t.Fatalf("files = %+v", files)
	}
	if !formattest.HasFeature(warnings, "seed") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
	var unsupported *structure.UnsupportedError
	text, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"text_to_model","prompt":"a lamp"}`)
	if _, _, err := formattest.Encode(t, endpoint, "stable-fast-3d", "tripo_model3d", text); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
	remote, _ := formattest.Decode(t, "fal.model3d.generate", "fal-ai/trellis", `{"image_url":"https://example.com/a.png"}`)
	if _, _, err := formattest.Encode(t, endpoint, "stable-fast-3d", "fal_model3d", remote); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}

	meshyImg, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"data:image/png;base64,aW1n","target_polycount":50000,"texture_resolution":"4k"}`)
	wire, warnings = formattest.MustEncode(t, endpoint, "stable-fast-3d", "meshy_model3d", meshyImg)
	if _, hasVC := wire.Form.Value("vertex_count"); hasVC {
		t.Fatal("polygon faceLimit must not be emitted as Stability vertex_count")
	}
	if _, hasTR := wire.Form.Value("texture_resolution"); hasTR {
		t.Fatal("4k must not be emitted as Stability texture_resolution")
	}
	if !formattest.HasFeature(warnings, "faceLimit") || !formattest.HasFeature(warnings, "textureQuality") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
