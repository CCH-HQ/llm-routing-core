package openaicompat

import (
	"net/http"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/canonical"
)

func TestImageDecodeGenerateFillsImageRequest(t *testing.T) {
	a := NewAdapter()
	body := []byte(`{"model":"dall-e-3","prompt":"a red cube","n":2,"size":"1024x1024","user":"u-1"}`)
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/images/generations")
	headers.Set("Content-Type", "application/json")

	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Image == nil {
		t.Fatal("Image nil")
	}
	img := req.Image
	if img.Verb != canonical.ImageVerbGenerate {
		t.Fatalf("Verb = %q, want generate", img.Verb)
	}
	if img.User != "u-1" {
		t.Fatalf("User = %q", img.User)
	}
	if img.N == nil || *img.N != 2 || img.OutputCount() != 2 {
		t.Fatalf("N = %v", img.N)
	}

	if img.SourceImages != nil {
		t.Fatalf("SourceImages should be nil for generate; got %+v", img.SourceImages)
	}
}

func TestImageEditDecodeMultipartFillsSourceImages(t *testing.T) {
	a := NewAdapter()
	body := buildMultipartImageEdit(t)
	headers := http.Header{}
	headers.Set("X-Gateway-Request-Path", "/v1/images/edits")
	headers.Set("Content-Type", `multipart/form-data; boundary=---testboundary`)

	req, err := a.DecodeRequest(body, headers)
	if err != nil {
		t.Fatalf("DecodeRequest: %v", err)
	}
	if req.Image == nil {
		t.Fatal("Image nil")
	}
	img := req.Image
	if img.Verb != canonical.ImageVerbEdit {
		t.Fatalf("Verb = %q, want edit", img.Verb)
	}
	if len(img.SourceImages) != 1 {
		t.Fatalf("SourceImages = %+v, want one multipart image", img.SourceImages)
	}
	ref := img.SourceImages[0]
	if ref.Kind != canonical.MediaKindImage || ref.MIMEType != "image/png" || ref.Filename != "in.png" {
		t.Fatalf("SourceImages[0] = %+v, want image/png in.png", ref)
	}
	if string(ref.Inline) != "\x89PNGfakebytes" {
		t.Fatalf("SourceImages[0].Inline = %q, want raw file bytes", ref.Inline)
	}
}

func TestImageVerbForOperation(t *testing.T) {
	cases := map[string]string{
		"image.generate":  canonical.ImageVerbGenerate,
		"image.edit":      canonical.ImageVerbEdit,
		"image.variation": canonical.ImageVerbVariation,
	}
	for op, want := range cases {
		if got := imageVerbForOperation(op); got != want {
			t.Errorf("imageVerbForOperation(%q) = %q, want %q", op, got, want)
		}
	}
}

func buildMultipartImageEdit(t *testing.T) []byte {
	t.Helper()
	// boundary = "---testboundary"
	body := []byte("-----testboundary\r\n" +
		"Content-Disposition: form-data; name=\"image\"; filename=\"in.png\"\r\n" +
		"Content-Type: image/png\r\n" +
		"\r\n" +
		"\x89PNGfakebytes\r\n" +
		"-----testboundary\r\n" +
		"Content-Disposition: form-data; name=\"prompt\"\r\n" +
		"\r\n" +
		"make it brighter\r\n" +
		"-----testboundary--\r\n")
	return body
}
