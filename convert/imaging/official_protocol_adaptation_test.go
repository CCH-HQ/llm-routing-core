// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package imaging

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/CCH-HQ/llm-routing-core/canonical"
	"github.com/CCH-HQ/llm-routing-core/catalog"
	catgen "github.com/CCH-HQ/llm-routing-core/catalog/gen"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

type testAudit struct {
	lossy map[string]string
}

func newTestAudit() *testAudit                 { return &testAudit{lossy: map[string]string{}} }
func newTestWire() *structure.Wire             { return &structure.Wire{Header: http.Header{}} }
func testIntPtr(v int) *int                    { return &v }
func testBoolPtr(v bool) *bool                 { return &v }
func (a *testAudit) AuditExact(string, string) {}
func (a *testAudit) AuditLossy(path, reason string) {
	a.lossy[path] = reason
}

func mustEP(t *testing.T, key string) *catgen.Endpoint {
	t.Helper()
	ep, ok := catalog.EndpointByID(key)
	if !ok {
		t.Fatalf("unknown endpoint %q", key)
	}
	return ep
}

func TestSVGSniffingDimensionsAndGeminiExtremeRatios(t *testing.T) {
	t.Parallel()

	t.Run("media helpers map svg and include 4 Gemini extreme ratios", func(t *testing.T) {
		if got := FormatMediaType("svg"); got != "image/svg+xml" {
			t.Fatalf("FormatMediaType(svg) = %q, want image/svg+xml", got)
		}
		if got := FormatOf("image/svg+xml"); got != "svg" {
			t.Fatalf("FormatOf(image/svg+xml) = %q, want svg", got)
		}
		for _, want := range []string{"1:4", "4:1", "1:8", "8:1"} {
			if !slices.Contains(GeminiAspectRatios, want) {
				t.Fatalf("GeminiAspectRatios missing %q: %v", want, GeminiAspectRatios)
			}
		}
	})

	t.Run("MediaType and DecodeDimensions handle SVG prologs and viewBox", func(t *testing.T) {
		cases := []struct {
			name  string
			raw   []byte
			wantW int64
			wantH int64
		}{
			{
				name:  "basic svg width/height",
				raw:   []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="800" height="600"><rect/></svg>`),
				wantW: 800, wantH: 600,
			},
			{
				name:  "utf8 bom + xml prolog + comment + viewBox",
				raw:   append([]byte{0xEF, 0xBB, 0xBF}, []byte("<?xml version=\"1.0\"?>\n<!-- hi -->\n<svg viewBox=\"0 0 1024 768\"><circle/></svg>")...),
				wantW: 1024, wantH: 768,
			},
			{
				name:  "doctype + svg:svg namespace prefix",
				raw:   []byte("<!DOCTYPE svg PUBLIC \"-//W3C//DTD SVG 1.1//EN\" \"http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd\">\n<svg:svg width=\"512px\" height=\"256px\"></svg:svg>"),
				wantW: 512, wantH: 256,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				b64 := base64.StdEncoding.EncodeToString(tc.raw)
				if got := MediaType("", b64); got != "image/svg+xml" {
					t.Fatalf("MediaType = %q, want image/svg+xml", got)
				}
				if got := canonical.ImageMediaType("", b64); got != "image/svg+xml" {
					t.Fatalf("canonical.ImageMediaType = %q, want image/svg+xml", got)
				}
				w, h, ok := DecodeDimensions(b64)
				if !ok || w != tc.wantW || h != tc.wantH {
					t.Fatalf("DecodeDimensions = (%d,%d,%v), want (%d,%d,true)", w, h, ok, tc.wantW, tc.wantH)
				}
				cw, ch, cok := canonical.DecodeImageDimensions(b64)
				if !cok || cw != tc.wantW || ch != tc.wantH {
					t.Fatalf("canonical.DecodeImageDimensions = (%d,%d,%v), want (%d,%d,true)", cw, ch, cok, tc.wantW, tc.wantH)
				}
			})
		}
		// Non-SVG XML must NOT be sniffed as image/svg+xml.
		htmlB64 := base64.StdEncoding.EncodeToString([]byte(`<?xml version="1.0"?><html><body>nope</body></html>`))
		if got := MediaType("", htmlB64); got == "image/svg+xml" {
			t.Fatalf("non-SVG XML sniffed as image/svg+xml")
		}
	})
}

func TestOpenAIGPTImage26OfficialFieldsAndExclusions(t *testing.T) {
	t.Parallel()
	c := openAICodec{}
	genEP := mustEP(t, "openai.image.generate")
	editEP := mustEP(t, "openai.image.edit")
	azureDatedEP := mustEP(t, "azure.image.generate~dated")
	azureDatedEditEP := mustEP(t, "azure.image.edit~dated")

	t.Run("GIF generation rounds frame_duration_ms to 10ms, clamps frame_count, enforces exclusions", func(t *testing.T) {
		audit := newTestAudit()
		wire := newTestWire()
		req := &Request{
			Model:  "gpt-image-2.6-sunburst",
			Stream: true,
			Image: &Params{
				Prompt:            "steaming coffee loop",
				OutputFormat:      "gif",
				Background:        "transparent",
				Complexity:        "high",
				FrameCount:        testIntPtr(20),  // clamps to 16
				FrameDurationMs:   testIntPtr(125), // rounds to 130
				PartialImages:     testIntPtr(2),
				OutputCompression: testIntPtr(80),
			},
		}
		if err := c.encodeRequest(genEP, req, audit, wire); err != nil {
			t.Fatalf("encodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire.Body)
		if doc.Get("output_format").String() != "gif" {
			t.Fatalf("output_format = %q, want gif", doc.Get("output_format").String())
		}
		if doc.Get("frame_count").Int() != 16 {
			t.Fatalf("frame_count = %d, want 16", doc.Get("frame_count").Int())
		}
		if doc.Get("frame_duration_ms").Int() != 130 {
			t.Fatalf("frame_duration_ms = %d, want 130", doc.Get("frame_duration_ms").Int())
		}
		if doc.Get("complexity").String() != "high" {
			t.Fatalf("complexity = %q, want high", doc.Get("complexity").String())
		}
		for _, forbidden := range []string{"background", "stream", "partial_images", "output_compression"} {
			if doc.Get(forbidden).Exists() {
				t.Fatalf("gif must forbid %s; body=%s", forbidden, wire.Body)
			}
		}
		decoded := &Request{Image: &Params{}}
		if err := c.decodeRequest(genEP, wire.Body, http.Header{"Content-Type": {"application/json"}}, decoded); err != nil {
			t.Fatalf("decodeRequest: %v", err)
		}
		if decoded.Image.OutputFormat != "gif" || decoded.Image.Complexity != "high" {
			t.Fatalf("decoded = %+v", decoded.Image)
		}
		if decoded.Image.FrameCount == nil || *decoded.Image.FrameCount != 16 {
			t.Fatalf("decoded.FrameCount = %v, want 16", decoded.Image.FrameCount)
		}
		if decoded.Image.FrameDurationMs == nil || *decoded.Image.FrameDurationMs != 130 {
			t.Fatalf("decoded.FrameDurationMs = %v, want 130", decoded.Image.FrameDurationMs)
		}
	})

	t.Run("SVG generation enforces n=1, encodes svg.model, forbids stream/partial_images/compression", func(t *testing.T) {
		wire := newTestWire()
		req := &Request{
			Model:  "gpt-image-2.6-sunburst",
			Stream: true,
			Image: &Params{
				Prompt:            "flat compass vector icon",
				OutputFormat:      "svg",
				SVGModel:          "gpt-5.2",
				N:                 testIntPtr(4),
				PartialImages:     testIntPtr(1),
				OutputCompression: testIntPtr(60),
			},
		}
		if err := c.encodeRequest(genEP, req, newTestAudit(), wire); err != nil {
			t.Fatalf("encodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire.Body)
		if doc.Get("output_format").String() != "svg" || doc.Get("n").Int() != 1 || doc.Get("svg.model").String() != "gpt-5.2" {
			t.Fatalf("svg wire = %s", wire.Body)
		}
		for _, forbidden := range []string{"stream", "partial_images", "output_compression"} {
			if doc.Get(forbidden).Exists() {
				t.Fatalf("svg must forbid %s; body=%s", forbidden, wire.Body)
			}
		}
		decoded := &Request{Image: &Params{}}
		if err := c.decodeRequest(genEP, wire.Body, http.Header{"Content-Type": {"application/json"}}, decoded); err != nil {
			t.Fatalf("decodeRequest: %v", err)
		}
		if decoded.Image.SVGModel != "gpt-5.2" {
			t.Fatalf("decoded.SVGModel = %q, want gpt-5.2", decoded.Image.SVGModel)
		}
	})

	t.Run("GIF and SVG rejected on /v1/images/edits and Azure dated rejects webp/gif/svg", func(t *testing.T) {
		for _, outFmt := range []string{"gif", "svg"} {
			err := c.encodeRequest(editEP, &Request{
				Model: "gpt-image-2.6-sunburst",
				Image: &Params{
					Prompt:       "edit",
					OutputFormat: outFmt,
					Sources:      []Ref{{MIMEType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n")}},
				},
			}, newTestAudit(), newTestWire())
			if err == nil {
				t.Fatalf("edit with %s: expected error, got nil", outFmt)
			}
		}
		for _, outFmt := range []string{"webp", "gif", "svg"} {
			err := c.encodeRequest(azureDatedEP, &Request{
				Model: "gpt-image-1",
				Image: &Params{Prompt: "test", OutputFormat: outFmt},
			}, newTestAudit(), newTestWire())
			if err == nil {
				t.Fatalf("azure~dated with %s: expected error, got nil", outFmt)
			}
		}
	})

	t.Run("background=transparent with jpeg stripped and multipart edit preserves moderation on OpenAI only", func(t *testing.T) {
		audit := newTestAudit()
		wire := newTestWire()
		if err := c.encodeRequest(genEP, &Request{
			Model: "gpt-image-2.6-flare",
			Image: &Params{Prompt: "cat", Background: "transparent", OutputFormat: "jpeg"},
		}, audit, wire); err != nil {
			t.Fatalf("encodeRequest: %v", err)
		}
		if gjson.GetBytes(wire.Body, "background").Exists() {
			t.Fatalf("transparent+jpeg must omit background; body=%s", wire.Body)
		}

		// OpenAI multipart edit MUST include moderation.
		editReq := &Request{
			Model: "gpt-image-2.6-flare",
			Image: &Params{
				Prompt:     "change sky",
				Moderation: "low",
				Sources:    []Ref{{MIMEType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n")}},
			},
		}
		mpWire := newTestWire()
		if err := c.encodeRequest(editEP, editReq, newTestAudit(), mpWire); err != nil {
			t.Fatalf("multipart edit: %v", err)
		}
		if mpWire.Form == nil {
			t.Fatalf("expected multipart Form, got nil")
		}
		var gotModeration string
		for _, f := range mpWire.Form.Fields {
			if f.Name == "moderation" {
				gotModeration = f.Value
			}
		}
		if gotModeration != "low" {
			t.Fatalf("OpenAI multipart edit moderation = %q, want low", gotModeration)
		}

		// Azure dated multipart edit MUST omit moderation.
		azWire := newTestWire()
		if err := c.encodeRequest(azureDatedEditEP, editReq, newTestAudit(), azWire); err != nil {
			t.Fatalf("azure~dated multipart edit: %v", err)
		}
		if azWire.Form == nil {
			t.Fatalf("expected azure~dated multipart Form, got nil")
		}
		for _, f := range azWire.Form.Fields {
			if f.Name == "moderation" {
				t.Fatalf("azure~dated multipart edit must omit moderation, got %q", f.Value)
			}
		}
	})

	t.Run("response background auto and SVG decoding work cleanly", func(t *testing.T) {
		svgRaw := `<svg xmlns="http://www.w3.org/2000/svg" width="640" height="480"><rect width="640" height="480"/></svg>`
		svgB64 := base64.StdEncoding.EncodeToString([]byte(svgRaw))
		respWire := []byte(`{"created":1700000000,"background":"auto","output_format":"svg","data":[{"b64_json":"` + svgB64 + `"}]}`)
		decoded, err := c.decodeResponse(genEP, respWire, nil)
		if err != nil {
			t.Fatalf("decodeResponse: %v", err)
		}
		if len(decoded.Content) != 1 || decoded.Content[0].Image == nil {
			t.Fatalf("decoded.Content = %+v", decoded.Content)
		}
		img := decoded.Content[0].Image
		if img.Background != "auto" || img.OutputFormat != "svg" || img.MediaType != "image/svg+xml" || img.Width != 640 || img.Height != 480 {
			t.Fatalf("decoded image = %+v, want background=auto svg image/svg+xml 640x480", img)
		}
		reencoded, _, err := c.encodeResponse(genEP, decoded)
		if err != nil {
			t.Fatalf("encodeResponse: %v", err)
		}
		if gjson.GetBytes(reencoded, "background").String() != "auto" {
			t.Fatalf("reencoded background = %q, want auto", gjson.GetBytes(reencoded, "background").String())
		}
	})
}

func TestArkSeedream55OfficialFieldsAndExclusions(t *testing.T) {
	t.Parallel()
	c := arkCodec{}
	ep := mustEP(t, "ark.image.generate")

	t.Run("transparent auto-enforces png output_format and coerces jpeg", func(t *testing.T) {
		audit := newTestAudit()
		wire := newTestWire()
		if err := c.encodeRequest(ep, &Request{
			Model: "doubao-seedream-5-5-260701",
			Image: &Params{
				Prompt:       "product sticker",
				Background:   "transparent",
				OutputFormat: "jpeg",
				AspectRatio:  "1:1",
			},
		}, audit, wire); err != nil {
			t.Fatalf("encodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire.Body)
		if doc.Get("background").String() != "transparent" {
			t.Fatalf("background = %q, want transparent", doc.Get("background").String())
		}
		if doc.Get("output_format").String() != "png" {
			t.Fatalf("output_format = %q, want png (coerced from jpeg)", doc.Get("output_format").String())
		}
		if doc.Get("size").String() != "1920x1920" {
			t.Fatalf("seedream 5.5 2K floor size = %q, want 1920x1920 (3.68MP minimum)", doc.Get("size").String())
		}
		if _, ok := audit.lossy["$.image.output_format"]; !ok {
			t.Fatalf("expected lossy audit for jpeg->png coercion; got %+v", audit.lossy)
		}
	})

	t.Run("layer_decomposition encodes options and enforces hard mutual exclusions", func(t *testing.T) {
		wire := newTestWire()
		if err := c.encodeRequest(ep, &Request{
			Model: "doubao-seedream-5-5-260701",
			Image: &Params{
				Prompt:               "poster layout",
				Background:           "transparent",
				LayerDecomposition:   testBoolPtr(true),
				LayerMaxImages:       testIntPtr(150), // clamps to 100
				LayerTextRecognition: testBoolPtr(true),
				Extras:               map[string]json.RawMessage{"sequential_image_generation": json.RawMessage(`"auto"`)},
			},
		}, newTestAudit(), wire); err != nil {
			t.Fatalf("encodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire.Body)
		if !doc.Get("layer_decomposition").Bool() {
			t.Fatalf("layer_decomposition missing; body=%s", wire.Body)
		}
		if doc.Get("layer_decomposition_options.max_images").Int() != 100 || !doc.Get("layer_decomposition_options.text_recognition").Bool() {
			t.Fatalf("layer_decomposition_options = %s", doc.Get("layer_decomposition_options").Raw)
		}
		if doc.Get("background").Exists() || doc.Get("sequential_image_generation").Exists() {
			t.Fatalf("layer_decomposition must strip background & sequential_image_generation; body=%s", wire.Body)
		}

		decoded := &Request{Image: &Params{}}
		if err := c.decodeRequest(ep, wire.Body, http.Header{"Content-Type": {"application/json"}}, decoded); err != nil {
			t.Fatalf("decodeRequest: %v", err)
		}
		if decoded.Image.LayerDecomposition == nil || !*decoded.Image.LayerDecomposition || *decoded.Image.LayerMaxImages != 100 || !*decoded.Image.LayerTextRecognition {
			t.Fatalf("decoded = %+v", decoded.Image)
		}
	})

	t.Run("sequential_image_generation omitted on 5.0 Pro/Flash/5.5 but allowed on 4.5/5.0 Lite", func(t *testing.T) {
		for _, tc := range []struct {
			model     string
			wantSeqIG bool
		}{
			{"doubao-seedream-4-5-251128", true},
			{"doubao-seedream-5-0-lite-260128", true},
			{"doubao-seedream-5-0-pro-260501", false},
			{"doubao-seedream-5-0-flash-260501", false},
			{"doubao-seedream-5-5-260701", false},
		} {
			wire := newTestWire()
			if err := c.encodeRequest(ep, &Request{
				Model: tc.model,
				Image: &Params{Prompt: "storyboard", N: testIntPtr(3)},
			}, newTestAudit(), wire); err != nil {
				t.Fatalf("%s encodeRequest: %v", tc.model, err)
			}
			got := gjson.GetBytes(wire.Body, "sequential_image_generation").Exists()
			if got != tc.wantSeqIG {
				t.Fatalf("%s sequential_image_generation exists=%v, want %v; body=%s", tc.model, got, tc.wantSeqIG, wire.Body)
			}
		}
	})

	t.Run("response decodes and re-encodes z_index, bounding_box, text_recognition", func(t *testing.T) {
		respWire := []byte(`{
			"model":"doubao-seedream-5-5",
			"created":1700000000,
			"data":[
				{"url":"https://cdn.example/bg.png","size":"2048x2048","z_index":0,"bounding_box":[0,0,2048,2048]},
				{"url":"https://cdn.example/title.png","size":"2048x2048","z_index":1,"bounding_box":[100,80,900,260],"text_recognition":{"text":"SALE"}}
			]
		}`)
		decoded, err := c.decodeResponse(ep, respWire, nil)
		if err != nil {
			t.Fatalf("decodeResponse: %v", err)
		}
		if len(decoded.Content) != 2 {
			t.Fatalf("len(Content) = %d, want 2", len(decoded.Content))
		}
		l0, l1 := decoded.Content[0].Image, decoded.Content[1].Image
		if l0.ZIndex == nil || *l0.ZIndex != 0 || l0.LayerRole != "background" {
			t.Fatalf("layer 0 = %+v", l0)
		}
		if l1.ZIndex == nil || *l1.ZIndex != 1 || l1.LayerRole != "foreground" || gjson.GetBytes(l1.BoundingBox, "#").Int() != 4 || gjson.GetBytes(l1.BoundingBox, "2").Int() != 900 {
			t.Fatalf("layer 1 = %+v", l1)
		}
		if gjson.GetBytes(l1.TextRecognition, "text").String() != "SALE" {
			t.Fatalf("text_recognition = %s", l1.TextRecognition)
		}
		reencoded, _, err := c.encodeResponse(ep, decoded)
		if err != nil {
			t.Fatalf("encodeResponse: %v", err)
		}
		if gjson.GetBytes(reencoded, "data.1.z_index").Int() != 1 || gjson.GetBytes(reencoded, "data.1.text_recognition.text").String() != "SALE" {
			t.Fatalf("reencoded = %s", reencoded)
		}
	})
}

func TestRunwayFalAndRemainingConvertersOfficialAdaptation(t *testing.T) {
	t.Parallel()

	t.Run("Runway GIF/SVG enforces ratio:auto and omits referenceImages, keeps seedream5_pro_layers", func(t *testing.T) {
		c := runwayCodec{}
		ep := mustEP(t, "runway.image.generate")
		wire := newTestWire()
		if err := c.encodeRequest(ep, &Request{
			Model: "gpt_image_2.6",
			Image: &Params{
				Prompt:          "dancing robot loop",
				AspectRatio:     "16:9",
				OutputFormat:    "gif",
				Background:      "transparent",
				FrameCount:      testIntPtr(8),
				FrameDurationMs: testIntPtr(155), // rounds to 160
				Sources:         []Ref{{Source: "https://example.com/ref.png"}},
			},
		}, newTestAudit(), wire); err != nil {
			t.Fatalf("runway gif encodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire.Body)
		if doc.Get("outputFormat").String() != "gif" || doc.Get("ratio").String() != "auto" {
			t.Fatalf("runway wire = %s", wire.Body)
		}
		if doc.Get("frameCount").Int() != 8 || doc.Get("frameDurationMs").Int() != 160 {
			t.Fatalf("frameCount=%d frameDurationMs=%d; body=%s", doc.Get("frameCount").Int(), doc.Get("frameDurationMs").Int(), wire.Body)
		}
		if doc.Get("referenceImages").Exists() || doc.Get("background").Exists() {
			t.Fatalf("runway gif must omit referenceImages and background=transparent; body=%s", wire.Body)
		}

		layersWire := newTestWire()
		if err := c.encodeRequest(ep, &Request{
			Model: "seedream5_pro_layers",
			Image: &Params{Prompt: "decompose", AspectRatio: "16:9"},
		}, newTestAudit(), layersWire); err != nil {
			t.Fatalf("seedream5_pro_layers: %v", err)
		}
		if gjson.GetBytes(layersWire.Body, "ratio").Exists() {
			t.Fatalf("seedream5_pro_layers must omit ratio; body=%s", layersWire.Body)
		}
	})

	t.Run("fal.ai wires background/compression, audits unsupported gif, decodes multi-layer RGBA", func(t *testing.T) {
		c := falCodec{}
		ep := mustEP(t, "fal.image.generate")
		wire := newTestWire()
		if err := c.encodeRequest(ep, &Request{
			Model: "fal-ai/qwen-image-layered",
			Image: &Params{
				Prompt:            "product shot",
				Background:        "transparent",
				OutputFormat:      "webp",
				OutputCompression: testIntPtr(85),
			},
		}, newTestAudit(), wire); err != nil {
			t.Fatalf("fal encodeRequest: %v", err)
		}
		doc := gjson.ParseBytes(wire.Body)
		if doc.Get("background").String() != "transparent" || doc.Get("output_format").String() != "webp" || doc.Get("output_compression").Int() != 85 {
			t.Fatalf("fal wire = %s", wire.Body)
		}

		gifAudit := newTestAudit()
		gifWire := newTestWire()
		if err := c.encodeRequest(ep, &Request{
			Model: "fal-ai/flux/dev",
			Image: &Params{Prompt: "loop", OutputFormat: "gif"},
		}, gifAudit, gifWire); err != nil {
			t.Fatalf("fal gif: %v", err)
		}
		if gjson.GetBytes(gifWire.Body, "output_format").Exists() {
			t.Fatalf("fal gif must omit output_format; body=%s", gifWire.Body)
		}
		if _, ok := gifAudit.lossy["$.image.output_format"]; !ok {
			t.Fatalf("expected lossy audit for fal output_format=gif; got %+v", gifAudit.lossy)
		}

		respWire := []byte(`{"layers":[{"url":"https://fal.media/bg.png","width":1024,"height":1024,"content_type":"image/png"},{"url":"https://fal.media/fg.png","width":1024,"height":1024,"content_type":"image/png"}]}`)
		decoded, err := c.decodeResponse(ep, respWire, nil)
		if err != nil {
			t.Fatalf("fal decodeResponse: %v", err)
		}
		if len(decoded.Content) != 2 || decoded.Content[0].Image.LayerRole != "background" || decoded.Content[1].Image.LayerRole != "foreground" {
			t.Fatalf("decoded layers = %+v", decoded.Content)
		}
	})

	t.Run("all remaining converters record lossy cleanly for new unsupported fields", func(t *testing.T) {
		richReq := &Request{
			Model: "test-model",
			Image: &Params{
				Prompt:               "a futuristic city",
				OutputFormat:         "gif",
				Background:           "transparent",
				Task:                 "svg_layering",
				Complexity:           "high",
				FrameCount:           testIntPtr(8),
				FrameDurationMs:      testIntPtr(200),
				SVGModel:             "gpt-5.2",
				LayerDecomposition:   testBoolPtr(true),
				LayerMaxImages:       testIntPtr(10),
				LayerTextRecognition: testBoolPtr(true),
			},
		}
		targets := []struct {
			name string
			c    codec
			key  string
		}{
			{"dashscope", dashScopeCodec{}, "dashscope.image.generate"},
			{"aliyun_yike", aliyunYikeCodec{}, "aliyun_yike.image.generate"},
			{"xai", xaiCodec{}, "xai.image.generate"},
			{"stability", stabilityCodec{}, "stability.image.generate"},
			{"kling", klingCodec{}, "kling.image.generate"},
			{"minimax", miniMaxCodec{}, "minimax.image.generate"},
			{"siliconflow", siliconFlowCodec{}, "siliconflow.image.generate"},
			{"replicate", replicateCodec{}, "replicate.image.generate"},
			{"imagen", imagenCodec{}, "google.image.generate~vertex"},
		}
		for _, tc := range targets {
			t.Run(tc.name, func(t *testing.T) {
				audit := newTestAudit()
				if err := tc.c.encodeRequest(mustEP(t, tc.key), richReq, audit, newTestWire()); err != nil {
					t.Fatalf("%s encodeRequest: %v", tc.name, err)
				}
				for _, want := range []string{
					"$.image.task",
					"$.image.complexity",
					"$.image.frame_count",
					"$.image.frame_duration_ms",
					"$.image.svg_model",
					"$.image.layer_decomposition",
					"$.image.layer_max_images",
					"$.image.layer_text_recognition",
				} {
					if _, ok := audit.lossy[want]; !ok {
						t.Fatalf("%s missing lossy audit for %s; got %+v", tc.name, want, audit.lossy)
					}
				}
			})
		}
	})

	t.Run("Review regressions: large SVG single-pass decode, azure dated complexity omission, ark null metadata", func(t *testing.T) {
		// 1. Multi-hundred-KB valid SVG decodes cleanly via single-pass bounded head in both imaging and canonical.
		largeSVG := `<svg xmlns="http://www.w3.org/2000/svg" width="800" height="600"><path d="` + strings.Repeat("M0 0 ", 30000) + `"/></svg>`
		largeB64 := base64.StdEncoding.EncodeToString([]byte(largeSVG))
		if w, h, ok := DecodeDimensions(largeB64); !ok || w != 800 || h != 600 {
			t.Fatalf("DecodeDimensions(largeSVG) = (%d,%d,%v), want (800,600,true)", w, h, ok)
		}
		if w, h, ok := canonical.DecodeImageDimensions(largeB64); !ok || w != 800 || h != 600 {
			t.Fatalf("canonical.DecodeImageDimensions(largeSVG) = (%d,%d,%v), want (800,600,true)", w, h, ok)
		}

		// 2. Azure dated endpoint omits complexity and records lossy audit on JSON generate and multipart edit.
		oa := openAICodec{}
		azGenEP := mustEP(t, "azure.image.generate~dated")
		azAudit := newTestAudit()
		azWire := newTestWire()
		if err := oa.encodeRequest(azGenEP, &Request{
			Model: "gpt-image-2.6",
			Image: &Params{Prompt: "poster", Complexity: "high"},
		}, azAudit, azWire); err != nil {
			t.Fatalf("azure~dated generate with complexity: %v", err)
		}
		if gjson.GetBytes(azWire.Body, "complexity").Exists() {
			t.Fatalf("azure~dated generate must omit complexity; body=%s", azWire.Body)
		}
		if _, ok := azAudit.lossy["$.image.complexity"]; !ok {
			t.Fatalf("expected lossy audit for $.image.complexity on azure~dated; got %+v", azAudit.lossy)
		}

		azEditEP := mustEP(t, "azure.image.edit~dated")
		azEditAudit := newTestAudit()
		azEditWire := newTestWire()
		if err := oa.encodeRequest(azEditEP, &Request{
			Model:     "gpt-image-2.6",
			Operation: OperationEdit,
			Image: &Params{
				Prompt:     "brighten",
				Complexity: "medium",
				Sources:    []Ref{{MIMEType: "image/png", Data: []byte("\x89PNG\r\n\x1a\n")}},
			},
		}, azEditAudit, azEditWire); err != nil {
			t.Fatalf("azure~dated edit with complexity: %v", err)
		}
		if azEditWire.Form != nil {
			for _, f := range azEditWire.Form.Fields {
				if f.Name == "complexity" {
					t.Fatalf("azure~dated multipart edit must omit complexity")
				}
			}
		}
		if _, ok := azEditAudit.lossy["$.image.complexity"]; !ok {
			t.Fatalf("expected lossy audit for $.image.complexity on azure~dated edit; got %+v", azEditAudit.lossy)
		}

		// 3. Ark encodeResponse strips literal JSON "null" from BoundingBox and TextRecognition.
		ark := arkCodec{}
		arkEP := mustEP(t, "ark.image.generate")
		z0 := 0
		encoded, _, err := ark.encodeResponse(arkEP, &Response{
			Model: "doubao-seedream-5-5",
			Content: []Content{{
				Image: &Image{
					URL:             "https://example.com/layer0.png",
					ZIndex:          &z0,
					BoundingBox:     json.RawMessage("null"),
					TextRecognition: json.RawMessage("  null \n"),
				},
			}},
		})
		if err != nil {
			t.Fatalf("ark encodeResponse: %v", err)
		}
		item := gjson.GetBytes(encoded, "data.0")
		if item.Get("bounding_box").Exists() || item.Get("text_recognition").Exists() {
			t.Fatalf("ark encodeResponse must omit literal JSON null layer fields; got %s", encoded)
		}
	})
}
