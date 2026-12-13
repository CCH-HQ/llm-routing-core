// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package replicatemodel3d_test

import (
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
)

const endpoint = "replicate.model3d.generate"

func TestRoundTrip(t *testing.T) {
	body := `{"input":{"images":["https://example.com/a.png","https://example.com/b.png"],"seed":0,"texture_size":2048,"generate_model":true}}`
	formattest.JSONEqual(t, body, string(formattest.RoundTrip(t, endpoint, "firtoz/trellis", body)))
	req, _ := formattest.Decode(t, endpoint, "firtoz/trellis", `{"input":{"images":["https://example.com/a.png"]},"webhook":"https://client.example/hook"}`)
	if cb := req.Model3D.Ext.ClientCallback; cb == nil || cb.URL != "https://client.example/hook" {
		t.Fatalf("client callback = %+v", req.Model3D.Ext)
	}
}

func TestCrossFormat(t *testing.T) {
	image, _ := formattest.Decode(t, "meshy.model3d.generate~image", "meshy-6", `{"image_url":"https://example.com/a.png","ai_model":"meshy-6","seed":4,"art_style":"realistic"}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "firtoz/trellis", "meshy_model3d", image)
	formattest.JSONEqual(t, `{"input":{"images":["https://example.com/a.png"],"seed":4,"generate_model":true}}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "providerOptions.meshy.art_style") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}

func TestPerModelInputShapes(t *testing.T) {
	single, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"image_to_model","file":{"type":"png","url":"https://example.com/cat.png"},"model_seed":9}`)
	wire, _ := formattest.MustEncode(t, endpoint, "prunaai/hunyuan3d-2", "tripo_model3d", single)
	formattest.JSONEqual(t, `{"input":{"image_path":"https://example.com/cat.png","generator_seed":9}}`, string(wire.Body))

	wire, _ = formattest.MustEncode(t, endpoint, "adirik/wonder3d", "tripo_model3d", single)
	formattest.JSONEqual(t, `{"input":{"image":"https://example.com/cat.png","random_seed":9}}`, string(wire.Body))

	wire, _ = formattest.MustEncode(t, endpoint, "tencent/hunyuan-3d-3.1", "tripo_model3d", single)
	formattest.JSONEqual(t, `{"input":{"image":"https://example.com/cat.png","seed":9}}`, string(wire.Body))

	multi, _ := formattest.Decode(t, "tripo.model3d.generate", "v2.5", `{"type":"multiview_to_model","files":[{"type":"png","url":"https://example.com/f.png"},{"type":"png","url":"https://example.com/l.png"},{"type":"png","url":"https://example.com/b.png"},{}]}`)
	wire, _ = formattest.MustEncode(t, endpoint, "tencent/hunyuan3d-2mv", "tripo_model3d", multi)
	formattest.JSONEqual(t, `{"input":{"front_image":"https://example.com/f.png","left_image":"https://example.com/l.png","back_image":"https://example.com/b.png"}}`, string(wire.Body))
}
