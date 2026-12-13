// SPDX-License-Identifier: MIT
// Copyright the cchp contributors.

package runwayvideo_test

import (
	"errors"
	"testing"

	"github.com/CCH-HQ/llm-routing-core/convert/mediaformat/formattest"
	"github.com/CCH-HQ/llm-routing-core/convert/structure"
)

const endpoint = "runway.video.generate"

func TestRoundTrip(t *testing.T) {
	gen := `{"promptImage":"https://example.com/cat.png","promptText":"the cat stretches","ratio":"1280:720","duration":5,"seed":7,"contentModeration":{"publicFigureThreshold":"low"}}`
	formattest.JSONEqual(t, gen, string(formattest.RoundTrip(t, endpoint, "gen4.5", gen)))
	veo := `{"promptImage":[{"uri":"https://example.com/a.png","position":"first"},{"uri":"https://example.com/b.png","position":"last"}],"promptText":"morph","ratio":"1080:1920","duration":8,"audio":false,"negativePrompt":"text"}`
	formattest.JSONEqual(t, veo, string(formattest.RoundTrip(t, endpoint, "veo3.1", veo)))
}

func TestCrossFormat(t *testing.T) {
	textOnly, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x"}`)
	var unsupported *structure.UnsupportedError
	if _, _, err := formattest.Encode(t, endpoint, "gen4.5", "openai_video", textOnly); !errors.As(err, &unsupported) {
		t.Fatalf("err = %v", err)
	}
	req, _ := formattest.Decode(t, "openai.video.generate", "sora-2", `{"prompt":"x","seconds":"8","size":"1792x1024","input_reference":{"image_url":"https://example.com/f.png"}}`)
	wire, _ := formattest.MustEncode(t, endpoint, "gen4.5", "openai_video", req)
	formattest.JSONEqual(t, `{"promptImage":"https://example.com/f.png","promptText":"x","ratio":"1280:720","duration":8}`, string(wire.Body))

	veo, _ := formattest.Decode(t, "google.video.generate", "veo", `{"instances":[{"prompt":"y","image":{"gcsUri":"gs://b/f.png","mimeType":"image/png"},"lastFrame":{"gcsUri":"gs://b/l.png","mimeType":"image/png"}}],"parameters":{"durationSeconds":6,"resolution":"1080p","aspectRatio":"9:16"}}`)
	wire, warnings := formattest.MustEncode(t, endpoint, "gen4_turbo", "google_video", veo)
	formattest.JSONEqual(t, `{"promptImage":"gs://b/f.png","promptText":"y","ratio":"720:1280","duration":6}`, string(wire.Body))
	if !formattest.HasFeature(warnings, "frameImages.last_frame") {
		t.Fatalf("warnings = %v", formattest.Features(warnings))
	}
}
