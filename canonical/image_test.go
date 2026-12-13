package canonical

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestImageRequestJSONRoundTrip(t *testing.T) {
	n, compression, partial := 3, 80, 2
	seed := int64(42)
	watermark, extend := false, true
	original := ImageRequest{
		Verb:              ImageVerbEdit,
		Prompt:            "make it brighter",
		NegativePrompt:    "blur",
		N:                 &n,
		Size:              "1536x1024",
		AspectRatio:       "3:2",
		Resolution:        ImageResolution2K,
		Quality:           "high",
		Style:             "vivid",
		ResponseFormat:    "b64_json",
		Background:        "transparent",
		OutputFormat:      "webp",
		OutputCompression: &compression,
		Moderation:        "low",
		User:              "user-c",
		Seed:              &seed,
		InputFidelity:     "high",
		PartialImages:     &partial,
		PersonGeneration:  "ALLOW_ADULT",
		SourceImages: []MediaRef{
			{Kind: MediaKindImage, MIMEType: "image/png", Filename: "in.png", BodyRef: &BodyRef{SpoolPath: "/spool/in.png", SizeBytes: 2048}},
		},
		Mask:         &MediaRef{Kind: MediaKindImage, MIMEType: "image/png", Inline: []byte("\x89PNGmask")},
		MaskMode:     "MASK_MODE_USER_PROVIDED",
		EditMode:     "EDIT_MODE_INPAINT_INSERTION",
		Watermark:    &watermark,
		PromptExtend: &extend,
		Extras:       Extras{"vendor_x": json.RawMessage(`{"k":"v"}`)},
	}
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var round ImageRequest
	if err := json.Unmarshal(data, &round); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !reflect.DeepEqual(round, original) {
		t.Fatalf("round trip diff:\n got %+v\nwant %+v", round, original)
	}
}

func TestImageRequestOutputCount(t *testing.T) {
	zero, four := 0, 4
	for _, tc := range []struct {
		req  *ImageRequest
		want int
	}{{nil, 1}, {&ImageRequest{}, 1}, {&ImageRequest{N: &zero}, 1}, {&ImageRequest{N: &four}, 4}} {
		if got := tc.req.OutputCount(); got != tc.want {
			t.Fatalf("OutputCount(%+v) = %d, want %d", tc.req, got, tc.want)
		}
	}
}

func encodeTestImage(t *testing.T, format string, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	switch format {
	case "png":
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
	case "jpeg":
		if err := jpeg.Encode(&buf, img, nil); err != nil {
			t.Fatal(err)
		}
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestImageMediaType(t *testing.T) {
	jpegData := encodeTestImage(t, "jpeg", 4, 3)
	pngData := encodeTestImage(t, "png", 4, 3)
	webpHeader := base64.StdEncoding.EncodeToString([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "))
	for _, tc := range []struct{ format, data, want string }{
		{"webp", pngData, "image/webp"},
		{"jpeg", "", "image/jpeg"},
		{"", jpegData, "image/jpeg"},
		{"", "data:image/png;base64," + pngData, "image/png"},
		{"", webpHeader, "image/webp"},
		{"", "not base64!", "image/png"},
		{"", "", "image/png"},
	} {
		if got := ImageMediaType(tc.format, tc.data); got != tc.want {
			t.Fatalf("ImageMediaType(%q, %.20q) = %q, want %q", tc.format, tc.data, got, tc.want)
		}
	}
}

func TestDecodeImageDimensions(t *testing.T) {
	for _, format := range []string{"png", "jpeg"} {
		w, h, ok := DecodeImageDimensions("data:image/" + format + ";base64," + encodeTestImage(t, format, 40, 30))
		if !ok || w != 40 || h != 30 {
			t.Fatalf("%s: dims = %d x %d ok=%v", format, w, h, ok)
		}
	}
	if _, _, ok := DecodeImageDimensions("aGVsbG8="); ok {
		t.Fatal("non-image decoded")
	}
}

func TestImageSizeConversions(t *testing.T) {
	if w, h, ok := ParseImageSize("1792x1024"); !ok || w != 1792 || h != 1024 {
		t.Fatalf("ParseImageSize = %d %d %v", w, h, ok)
	}
	if _, _, ok := ParseImageSize("auto"); ok {
		t.Fatal("auto parsed")
	}
	for _, tc := range []struct {
		w, h int64
		want string
	}{
		{1024, 1024, "1:1"}, {1536, 1024, "3:2"}, {1024, 1536, "2:3"}, {1792, 1024, "16:9"},
		{1024, 1792, "9:16"}, {2560, 1080, "21:9"}, {1024, 768, "4:3"}, {1080, 1350, "4:5"},
	} {
		if got := NearestAspectRatio(tc.w, tc.h, GeminiImageAspectRatios); got != tc.want {
			t.Fatalf("NearestAspectRatio(%d,%d) = %q, want %q", tc.w, tc.h, got, tc.want)
		}
	}
	if got := NearestAspectRatio(1536, 1024, ImagenAspectRatios); got != "4:3" {
		t.Fatalf("imagen 1536x1024 = %q, want 4:3", got)
	}
	for _, tc := range []struct {
		edge int64
		want string
	}{{0, ""}, {256, "0.5K"}, {512, "0.5K"}, {1024, "1K"}, {1536, "2K"}, {1792, "2K"}, {3840, "4K"}, {4096, "4K"}, {8192, "8K"}, {12000, "8K"}} {
		if got := ImageResolutionFor(tc.edge); got != tc.want {
			t.Fatalf("ImageResolutionFor(%d) = %q, want %q", tc.edge, got, tc.want)
		}
	}
	if ImageResolutionLongEdge("2k") != 2048 || ImageResolutionLongEdge("512px") != 512 || ImageResolutionLongEdge("8K") != 8192 || ImageResolutionLongEdge("16K") != 0 {
		t.Fatal("ImageResolutionLongEdge")
	}
	if ImageFormatOf("image/svg+xml") != "svg" || ImageFormatMediaType("svg") != "image/svg+xml" || ImageMediaType(ImageFormatOf("image/svg+xml"), "") != "image/svg+xml" {
		t.Fatal("SVG media type round-trip")
	}
	if w, h := ImageDimensionsFor("16:9", 2048); w != 2048 || h != 1152 {
		t.Fatalf("16:9 @2K = %dx%d", w, h)
	}
	if w, h := ImageDimensionsFor("9:16", 1024); w != 576 || h != 1024 {
		t.Fatalf("9:16 @1K = %dx%d", w, h)
	}
	if w, h := ImageRequestDimensions(&ImageRequest{AspectRatio: "3:4"}); w != 768 || h != 1024 {
		t.Fatalf("3:4 default 1K = %dx%d", w, h)
	}
	if w, h := ImageRequestDimensions(&ImageRequest{Size: "auto"}); w != 0 || h != 0 {
		t.Fatalf("auto = %dx%d", w, h)
	}
}

func TestImageRequestSizeFixed(t *testing.T) {
	for _, tc := range []struct {
		req  *ImageRequest
		want bool
	}{
		{&ImageRequest{Size: "1024x1024"}, true},
		{&ImageRequest{Size: "512*512"}, true},
		{&ImageRequest{Resolution: "4K"}, true},
		{&ImageRequest{Resolution: "8K"}, true},
		{&ImageRequest{Resolution: "512", AspectRatio: "16:9"}, true},
		{&ImageRequest{AspectRatio: "16:9"}, false},
		{&ImageRequest{Size: "auto"}, false},
		{&ImageRequest{Resolution: "16K"}, false},
		{&ImageRequest{}, false},
		{nil, false},
	} {
		if got := ImageRequestSizeFixed(tc.req); got != tc.want {
			t.Fatalf("ImageRequestSizeFixed(%+v) = %v, want %v", tc.req, got, tc.want)
		}
	}
	if ImageLargestLongEdge != 8192 {
		t.Fatalf("ImageLargestLongEdge = %d", ImageLargestLongEdge)
	}
}

func TestNormalizeImageQuality(t *testing.T) {
	for in, want := range map[string]string{"LOW": "low", "medium": "medium", "high": "high", "hd": "hd", "xhigh": "xhigh", "max": "max", "standard": "", "auto": "", "": ""} {
		if got := NormalizeImageQuality(in); got != want {
			t.Fatalf("NormalizeImageQuality(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMediaRefImageContentRoundTrip(t *testing.T) {
	data := encodeTestImage(t, "png", 2, 2)
	ref, err := MediaRefFromImage(ImageContent{Data: "data:image/png;base64," + data})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := base64.StdEncoding.DecodeString(data)
	if !bytes.Equal(ref.Inline, raw) || ref.MIMEType != "image/png" || ref.SizeBytes != int64(len(raw)) {
		t.Fatalf("ref = %+v", ref)
	}
	back, err := ref.ImageContent()
	if err != nil || back.Data != "data:image/png;base64,"+data {
		t.Fatalf("back = %+v, %v", back, err)
	}
	remote, err := MediaRefFromImage(ImageContent{URL: "https://example.com/a.jpg", MediaType: "image/jpeg"})
	if err != nil || remote.SourcePath != "https://example.com/a.jpg" || len(remote.Inline) != 0 {
		t.Fatalf("remote = %+v, %v", remote, err)
	}
	if ic, err := remote.ImageContent(); err != nil || ic.URL != "https://example.com/a.jpg" {
		t.Fatalf("remote image content = %+v, %v", ic, err)
	}
	if _, err := MediaRefFromImage(ImageContent{Data: "%%%"}); err == nil {
		t.Fatal("bad base64 accepted")
	}
	path := filepath.Join(t.TempDir(), "spooled.png")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	spooled := MediaRef{Kind: MediaKindImage, MIMEType: "image/png", BodyRef: &BodyRef{SpoolPath: path, SizeBytes: int64(len(raw))}}
	if got, err := spooled.ReadBytes(); err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("spooled read = %v", err)
	}
	if _, err := (MediaRef{}).ImageContent(); err == nil {
		t.Fatal("empty ref converted")
	}
}

func TestRequestNonConversationSubRequestsAreOptional(t *testing.T) {
	r := &Request{}
	if r.Image != nil || r.Embedding != nil || r.Video != nil || r.TokenCount != nil || r.Realtime != nil {
		t.Fatalf("defaults = %+v, want all nil", r)
	}
	r.Image = &ImageRequest{}
	r.Embedding = &EmbeddingRequest{}
	r.Video = &VideoRequest{}
	r.TokenCount = &TokenCountRequest{}
	r.Realtime = &RealtimeRequest{}
	if r.Image == nil || r.Embedding == nil || r.Video == nil || r.TokenCount == nil || r.Realtime == nil {
		t.Fatalf("setters did not stick: %+v", r)
	}
}
