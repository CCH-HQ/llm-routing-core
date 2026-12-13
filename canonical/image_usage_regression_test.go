package canonical

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
)

func TestAddImageOutputSaturatesOnDimensionOverflow(t *testing.T) {
	// 128-bit intermediate product (1<<32 * 1<<32 = 2^64) previously wrapped signed int64 to 0!
	var u Usage
	u.AddImageOutput(ImageOutputFact{
		Count:   2,
		Width:   1 << 32,
		Height:  1 << 32,
		Quality: ImageQualityHigh,
	})
	const wantExact128 = int64(36893488147419104)
	if u.ImageOutputMegapixelMillis != wantExact128 {
		t.Fatalf("ImageOutputMegapixelMillis = %d, want %d", u.ImageOutputMegapixelMillis, wantExact128)
	}
	if u.ImageOutputCount != 2 {
		t.Fatalf("ImageOutputCount = %d, want 2", u.ImageOutputCount)
	}

	// Dimensions whose megapixel-millis exceed MaxInt64 saturate cleanly to MaxInt64.
	var uHuge Usage
	uHuge.AddImageOutput(ImageOutputFact{
		Count:  1,
		Width:  1 << 40,
		Height: 1 << 40,
	})
	if uHuge.ImageOutputMegapixelMillis != math.MaxInt64 {
		t.Fatalf("ImageOutputMegapixelMillis huge dims = %d, want MaxInt64", uHuge.ImageOutputMegapixelMillis)
	}

	var u2 Usage
	u2.AddImageOutput(ImageOutputFact{
		Count:  math.MaxInt64,
		Width:  2048,
		Height: 2048,
	})
	if u2.ImageOutputMegapixelMillis != math.MaxInt64 {
		t.Fatalf("ImageOutputMegapixelMillis count overflow = %d, want MaxInt64", u2.ImageOutputMegapixelMillis)
	}
}

func TestImageDimensionsForLargeEdgeAndFractionalAspectNoOverflow(t *testing.T) {
	w, h := ImageDimensionsFor("999999.9999:1", 1_000_000_000)
	if w != 1_000_000_000 || h <= 0 {
		t.Fatalf("ImageDimensionsFor overflowed: w=%d h=%d", w, h)
	}
}

func TestCanonicalImageDecodesMIMEWrappedUnpaddedAndURLSafeBase64(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.NRGBA{R: 255, G: 128, B: 64, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	rawBytes := buf.Bytes()

	std := base64.StdEncoding.EncodeToString(rawBytes)
	var wrapped strings.Builder
	for i := 0; i < len(std); i += 16 {
		end := min(i+16, len(std))
		wrapped.WriteString(std[i:end])
		wrapped.WriteString("\r\n")
	}
	unpadded := base64.RawStdEncoding.EncodeToString(rawBytes)
	urlSafe := base64.RawURLEncoding.EncodeToString(rawBytes)

	for name, payload := range map[string]string{
		"mime_wrapped": wrapped.String(),
		"unpadded":     unpadded,
		"url_safe":     urlSafe,
	} {
		if mt := ImageMediaType("", payload); mt != "image/png" {
			t.Fatalf("%s: ImageMediaType = %q, want image/png", name, mt)
		}
		w, h, ok := DecodeImageDimensions(payload)
		if !ok || w != 3 || h != 2 {
			t.Fatalf("%s: DecodeImageDimensions = (%d, %d, %v), want (3, 2, true)", name, w, h, ok)
		}
		ref, err := MediaRefFromImage(ImageContent{Data: payload})
		if err != nil {
			t.Fatalf("%s: MediaRefFromImage err = %v", name, err)
		}
		if ref.MIMEType != "image/png" || !bytes.Equal(ref.Inline, rawBytes) {
			t.Fatalf("%s: unexpected MediaRef mime=%q bytes=%d", name, ref.MIMEType, len(ref.Inline))
		}
	}

	if _, err := MediaRefFromImage(ImageContent{Data: "YWJj===="}); err == nil {
		t.Fatal("MediaRefFromImage accepted malformed ==== padding")
	}
}
